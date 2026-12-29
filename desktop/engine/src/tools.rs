//! The tools an agent works with.
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use serde_json::{json, Value};

/// The names of the tools here, in the order they are offered.
pub const NAMES: [&str; 5] = ["read_file", "write_file", "edit_file", "shell", "fetch_url"];

const MAX_READ: usize = 100 * 1024;
const MAX_OUTPUT: usize = 64 * 1024;
const MAX_HTML: u64 = 2 * 1024 * 1024;
const SHELL_LIMIT: Duration = Duration::from_secs(120);
const FETCH_LIMIT: Duration = Duration::from_secs(30);

/// What the model is told of a tool: its description and input.
pub fn spec(name: &str) -> Option<(&'static str, Value)> {
    let text = |d: &str| json!({"type": "string", "description": d});
    let object = |properties: Value, required: &[&str]| json!({"type": "object", "properties": properties, "required": required});
    let path = text("File path, relative to the working directory or absolute");
    let (description, mut schema) = match name {
        "read_file" => ("Read a text file. Output is truncated at 100 KB.", object(json!({"path": path}), &["path"])),
        "write_file" => (
            "Write content to a file, creating parent directories and overwriting any existing file. To change part of a file use edit_file: the user is shown what changed.",
            object(json!({"path": path, "content": text("Full file content")}), &["path", "content"]),
        ),
        "edit_file" => (
            "Replace one exact occurrence of `old` with `new` in a file. Fails if `old` does not appear exactly once. Prefer it to shell commands (sed, a script) for a change of text: the user is shown what changed.",
            object(json!({"path": path, "old": text("Exact text to replace; must occur exactly once"), "new": text("Replacement text")}), &["path", "old", "new"]),
        ),
        "shell" => (
            if bash().is_some() {
                "Run a command with bash in the working directory. Returns combined stdout and stderr plus the exit code. Output is truncated at 64 KB; long-running commands are killed on timeout."
            } else {
                "Run a command with PowerShell in the working directory. Returns combined stdout and stderr plus the exit code. Output is truncated at 64 KB; long-running commands are killed on timeout."
            },
            object(json!({"command": text("Command line to run")}), &["command"]),
        ),
        "fetch_url" => (
            "Fetch an http or https URL. HTML pages are reduced to their text. Output is truncated at 100 KB.",
            object(json!({"url": text("http or https URL")}), &["url"]),
        ),
        _ => return None,
    };
    explained(&mut schema);
    Some((description, schema))
}

/// Asks, with each call, for the words the user reads of it on the screen.
pub(crate) fn explained(schema: &mut Value) {
    schema["properties"]["description"] = json!({"type": "string", "description": "What this call is for, in one short sentence in the user's language. The user reads it on the screen."});
    if let Some(required) = schema["required"].as_array_mut() {
        required.push("description".into());
    }
}

/// Runs one call in the agent's folder. `stop` cuts a command short.
pub fn run(workdir: &Path, name: &str, input: &Value, stop: &AtomicBool) -> Result<String, String> {
    let field = |k: &str| input[k].as_str().ok_or_else(|| format!("{name}: missing required field \"{k}\""));
    let needed = |k: &str| field(k).and_then(|v| if v.is_empty() { Err(format!("{name}: missing required field \"{k}\"")) } else { Ok(v) });
    let failed = |e: std::io::Error| format!("{name}: {e}");
    match name {
        "read_file" => {
            let mut bytes = Vec::new();
            let file = fs::File::open(workdir.join(needed("path")?)).map_err(failed)?;
            file.take(MAX_READ as u64 + 1).read_to_end(&mut bytes).map_err(failed)?;
            let cut = bytes.len() > MAX_READ;
            bytes.truncate(MAX_READ);
            let mut text = whole(&bytes, cut);
            if cut {
                text.push_str("\n[warning: file truncated at 100 KB]");
            }
            Ok(text)
        }
        "write_file" => {
            let (given, content) = (needed("path")?, field("content")?);
            let path = workdir.join(given);
            if let Some(dir) = path.parent() {
                fs::create_dir_all(dir).map_err(failed)?;
            }
            let was = if path.symlink_metadata().is_ok() { " (replaced)" } else { " (new file)" };
            fs::write(&path, content).map_err(failed)?;
            Ok(format!("wrote {} bytes to {given}{was}", content.len()))
        }
        "edit_file" => {
            let (given, old, new) = (needed("path")?, field("old")?, field("new")?);
            if old.is_empty() {
                return Err("edit_file: \"old\" must not be empty".into());
            }
            let path = workdir.join(given);
            let text = fs::read_to_string(&path).map_err(failed)?;
            match text.matches(old).count() {
                0 => Err(format!("edit_file: \"old\" text not found in {given}")),
                1 => {
                    let line = text[..text.find(old).unwrap_or(0)].matches('\n').count() + 1;
                    fs::write(&path, text.replacen(old, new, 1)).map_err(failed)?;
                    Ok(format!("edited {given} (line {line})"))
                }
                n => Err(format!("edit_file: \"old\" text appears {n} times in {given}; it must be unique")),
            }
        }
        "shell" => shell(workdir, needed("command")?, SHELL_LIMIT, stop),
        "fetch_url" => fetch(needed("url")?),
        _ => Err(format!("ferramenta desconhecida: {name}")),
    }
}

/// The text of `bytes`; a letter the cut split in half is left out.
fn whole(bytes: &[u8], cut: bool) -> String {
    let end = match std::str::from_utf8(bytes) {
        Err(e) if cut && e.error_len().is_none() => e.valid_up_to(),
        _ => bytes.len(),
    };
    String::from_utf8_lossy(&bytes[..end]).into_owned()
}

/// The bash of the system. On Windows only Git's: the `bash` of the PATH is
/// the WSL's.
fn bash() -> Option<PathBuf> {
    if !cfg!(windows) {
        return Some("bash".into());
    }
    ["ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"]
        .iter()
        .filter_map(std::env::var_os)
        .flat_map(|root| {
            let root = PathBuf::from(root);
            [root.join(r"Git\bin\bash.exe"), root.join(r"Programs\Git\bin\bash.exe")]
        })
        .find(|p| p.is_file())
}

/// The keys and logins of a provider, which a command does not get.
fn secret_variable(name: &str) -> bool {
    let name = name.to_uppercase();
    name.ends_with("_API_KEY") || name.starts_with("ANTHROPIC_") || name.starts_with("CLAUDE_CODE_")
}

pub fn shell(workdir: &Path, line: &str, limit: Duration, stop: &AtomicBool) -> Result<String, String> {
    if !workdir.is_dir() {
        return Err(format!("shell: working directory {} does not exist", workdir.display()));
    }
    let mut command = match bash() {
        Some(bash) => {
            let mut c = Command::new(bash);
            c.args(["-c", line]);
            c
        }
        None => {
            let mut c = Command::new("powershell.exe");
            c.args(["-NoProfile", "-NonInteractive", "-Command", line]);
            c
        }
    };
    command.current_dir(workdir);
    let (text, status) = spawn(command, "shell", limit, stop, false)?;
    Ok(format!("{text}\nexit code: {status}"))
}

/// Runs `command` without input, within `limit` and while not stopped; gives
/// what it wrote and its exit code. Of what is too long it keeps the start, or
/// the end with `tail`, where a log says what failed.
pub(crate) fn spawn(mut command: Command, label: &str, limit: Duration, stop: &AtomicBool, tail: bool) -> Result<(String, i32), String> {
    command.stdin(Stdio::null()).stdout(Stdio::piped()).stderr(Stdio::piped());
    // Keys of the machine are not the agent's to read.
    for (key, _) in std::env::vars_os() {
        if secret_variable(&key.to_string_lossy()) {
            command.env_remove(&key);
        }
    }
    crate::process::hide(&mut command);
    let mut child = command.spawn().map_err(|e| format!("{label}: {e}"))?;
    // It dies with the app, however the app ends.
    #[cfg(windows)]
    let _tie = crate::process::tie::Tie::new(&child);
    let out = Arc::new(Mutex::new((Vec::new(), false)));
    let pipes: [Option<Box<dyn Read + Send>>; 2] =
        [child.stdout.take().map(|o| Box::new(o) as _), child.stderr.take().map(|o| Box::new(o) as _)];
    let readers: Vec<_> = pipes
        .into_iter()
        .flatten()
        .map(|mut pipe| {
            let out = out.clone();
            thread::spawn(move || {
                let mut chunk = [0; 4096];
                while let Ok(n @ 1..) = pipe.read(&mut chunk) {
                    let mut out = out.lock().unwrap_or_else(|e| e.into_inner());
                    if tail {
                        out.0.extend_from_slice(&chunk[..n]);
                        let over = out.0.len().saturating_sub(MAX_OUTPUT);
                        out.1 |= over > 0;
                        out.0.drain(..over);
                    } else {
                        let room = MAX_OUTPUT - out.0.len();
                        out.1 |= n > room;
                        out.0.extend_from_slice(&chunk[..n.min(room)]);
                    }
                }
            })
        })
        .collect();
    let started = Instant::now();
    let (status, canceled) = loop {
        if let Some(status) = child.try_wait().map_err(|e| format!("{label}: {e}"))? {
            // What it left running in the background goes with it.
            crate::process::kill_tree(&mut child);
            break (Some(status), false);
        }
        let canceled = stop.load(Ordering::SeqCst);
        if canceled || started.elapsed() >= limit {
            crate::process::kill_tree(&mut child);
            break (None, canceled);
        }
        thread::sleep(Duration::from_millis(20));
    };
    // Who escaped the kill and holds a pipe is not waited for.
    let gave_up = Instant::now() + Duration::from_secs(2);
    while readers.iter().any(|r| !r.is_finished()) && Instant::now() < gave_up {
        thread::sleep(Duration::from_millis(10));
    }
    let out = out.lock().unwrap_or_else(|e| e.into_inner());
    let mut text = whole(&out.0, out.1);
    if out.1 && tail {
        text.insert_str(0, "[warning: only the last 64 KB of the output]\n");
    } else if out.1 {
        text.push_str("\n[warning: output truncated at 64 KB]");
    }
    match status {
        Some(status) => Ok((text, status.code().unwrap_or(-1))),
        None if canceled => Err(format!("{label}: canceled")),
        None => Err(format!("{label}: command timed out after {}s and was killed; partial output:\n{text}", limit.as_secs())),
    }
}

fn fetch(url: &str) -> Result<String, String> {
    let lower = url.to_ascii_lowercase();
    if !lower.starts_with("http://") && !lower.starts_with("https://") {
        return Err("fetch_url: unsupported scheme; only http and https are allowed".into());
    }
    let agent: ureq::Agent = ureq::Agent::config_builder().timeout_global(Some(FETCH_LIMIT)).build().into();
    let mut response = agent
        .get(url)
        .header("User-Agent", "veronica/0.1")
        .call()
        .map_err(|e| format!("fetch_url: {e}"))?;
    let is_html = response.headers().get("content-type").and_then(|v| v.to_str().ok()).is_some_and(|v| v.to_ascii_lowercase().contains("html"));
    let limit = if is_html { MAX_HTML } else { MAX_READ as u64 };
    let mut body = Vec::new();
    response.body_mut().as_reader().take(limit + 1).read_to_end(&mut body).map_err(|e| format!("fetch_url: reading body: {e}"))?;
    let mut cut = body.len() as u64 > limit;
    body.truncate(limit as usize);
    let mut text = whole(&body, cut);
    if is_html {
        text = page_text(&text);
    }
    if text.len() > MAX_READ {
        cut = true;
        let mut end = MAX_READ;
        while !text.is_char_boundary(end) {
            end -= 1;
        }
        text.truncate(end);
    }
    if cut {
        text.push_str("\n[warning: content truncated at 100 KB]");
    }
    Ok(text)
}

/// The text of a page: no tags, scripts or styles; one line per block.
fn page_text(html: &str) -> String {
    const BLOCKS: [&str; 19] = ["p", "div", "br", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "section", "article", "header", "footer", "ul", "ol", "table", "pre"];
    let lower = html.to_ascii_lowercase(); // the same offsets
    let mut text = String::new();
    let mut at = 0;
    while let Some(open) = html[at..].find('<') {
        text.push_str(&html[at..at + open]);
        at += open;
        if html[at..].starts_with("<!--") {
            at = html[at + 4..].find("-->").map_or(html.len(), |e| at + 4 + e + 3);
            continue;
        }
        let Some(close) = html[at..].find('>') else {
            at = html.len();
            break;
        };
        let tag = &lower[at + 1..at + close];
        at += close + 1;
        let name = tag.trim_start_matches('/').split([' ', '\t', '\r', '\n', '/']).next().unwrap_or("");
        if (name == "script" || name == "style") && !tag.starts_with('/') {
            at = lower[at..].find(&format!("</{name}")).map_or(html.len(), |e| at + e);
            continue;
        }
        text.push(if BLOCKS.contains(&name) { '\n' } else { ' ' });
    }
    text.push_str(&html[at..]);
    let text = html_escape::decode_html_entities(&text);
    let lines: Vec<String> = text.lines().map(|l| l.split_whitespace().collect::<Vec<_>>().join(" ")).filter(|l| !l.is_empty()).collect();
    lines.join("\n")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn dir(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-tools-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn call(dir: &Path, name: &str, input: Value) -> Result<String, String> {
        run(dir, name, &input, &AtomicBool::new(false))
    }

    #[test]
    fn cada_ferramenta_tem_descricao_e_esquema() {
        for name in NAMES {
            let (description, schema) = spec(name).unwrap();
            assert!(!description.is_empty() && schema["type"] == "object", "{name}");
        }
        assert!(spec("outra").is_none());
    }

    #[test]
    fn escrever_ler_e_editar_um_arquivo() {
        let d = dir("arquivos");
        assert_eq!(call(&d, "write_file", json!({"path": "a/b.txt", "content": "um\ndois\n"})).unwrap(), "wrote 8 bytes to a/b.txt (new file)");
        assert_eq!(call(&d, "edit_file", json!({"path": "a/b.txt", "old": "dois", "new": "três"})).unwrap(), "edited a/b.txt (line 2)");
        assert_eq!(call(&d, "read_file", json!({"path": "a/b.txt"})).unwrap(), "um\ntrês\n");
        let twice = call(&d, "edit_file", json!({"path": "a/b.txt", "old": "\n", "new": ""})).unwrap_err();
        assert!(twice.contains("appears 2 times"), "{twice}");
        assert!(call(&d, "read_file", json!({})).unwrap_err().contains("\"path\""));
    }

    #[test]
    fn arquivo_grande_e_cortado_sem_partir_letra() {
        let d = dir("grande");
        fs::write(d.join("g"), "é".repeat(60 * 1024)).unwrap();
        let text = call(&d, "read_file", json!({"path": "g"})).unwrap();
        assert!(text.ends_with("é\n[warning: file truncated at 100 KB]"));
    }

    #[cfg(unix)]
    #[test]
    fn o_comando_roda_na_pasta_e_diz_como_saiu() {
        let d = dir("shell");
        fs::write(d.join("aqui"), "").unwrap();
        let said = call(&d, "shell", json!({"command": "ls; echo erro >&2; exit 3"})).unwrap();
        assert!(said.contains("aqui") && said.contains("erro") && said.ends_with("exit code: 3"), "{said}");
        assert!(call(&d.join("nao-ha"), "shell", json!({"command": "true"})).unwrap_err().contains("does not exist"));
    }

    #[cfg(unix)]
    #[test]
    fn parar_derruba_o_comando_e_o_que_ele_abriu() {
        let d = dir("parar");
        let stop = Arc::new(AtomicBool::new(false));
        let later = stop.clone();
        thread::spawn(move || {
            thread::sleep(Duration::from_millis(200));
            later.store(true, Ordering::SeqCst);
        });
        let started = Instant::now();
        let e = run(&d, "shell", &json!({"command": "sleep 30 & sleep 30"}), &stop).unwrap_err();
        assert!(e.contains("canceled") && started.elapsed() < Duration::from_secs(5), "{e}");
    }

    #[test]
    fn a_pagina_vira_texto() {
        let html = "<html><style>x{}</style><h1>Um &amp; dois</h1><!-- n --><p>três   &eacute;</p><script>y()</script></html>";
        assert_eq!(page_text(html), "Um & dois\ntrês é");
    }

    #[test]
    fn so_paginas_da_web_sao_buscadas() {
        let e = call(&dir("url"), "fetch_url", json!({"url": "file:///etc/passwd"})).unwrap_err();
        assert!(e.contains("only http and https"), "{e}");
    }

    #[test]
    fn chaves_e_logins_dos_provedores_nao_vao_para_o_comando() {
        for name in ["ANTHROPIC_API_KEY", "openai_api_key", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"] {
            assert!(secret_variable(name), "{name}");
        }
        for name in ["PATH", "GITHUB_TOKEN", "HOME"] {
            assert!(!secret_variable(name), "{name}");
        }
    }
}
