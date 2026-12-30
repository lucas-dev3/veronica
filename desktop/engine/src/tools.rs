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

/// What read_file gives with a `limit` of lines, at most.
const MAX_READ: usize = 100 * 1024;
/// What the output of a program that is not the agent's shell may keep.
const MAX_OUTPUT: usize = 64 * 1024;
/// What an agent is given of a command, of a file or of a page: what it is
/// given stays in its history and is read again by every call after.
const SHORT: usize = 16 * 1024;
/// Of a longer output of the shell: the start, and the end where a failure or
/// a score is.
const HEAD: usize = 4 * 1024;
const TAIL: usize = SHORT - HEAD;
const MAX_HTML: u64 = 2 * 1024 * 1024;
const SHELL_LIMIT: Duration = Duration::from_secs(120);
const FETCH_LIMIT: Duration = Duration::from_secs(30);

/// What the model is told of a tool: its description and input.
pub fn spec(name: &str) -> Option<(&'static str, Value)> {
    let text = |d: &str| json!({"type": "string", "description": d});
    let object = |properties: Value, required: &[&str]| json!({"type": "object", "properties": properties, "required": required});
    let path = text("File path, relative to the working directory or absolute");
    let (description, mut schema) = match name {
        "read_file" => (
            "Read a text file. Gives up to 16 KB from `offset` (first line is 1) without cutting a line; when the file goes on, the end says the offset to continue from. `limit` is a number of lines.",
            object(
                json!({"path": path, "offset": json!({"type": "integer", "description": "Line to start at, from 1; default 1"}), "limit": json!({"type": "integer", "description": "How many lines to give; default as many as fit in 16 KB"})}),
                &["path"],
            ),
        ),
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
                "Run a command with bash in the working directory. Returns combined stdout and stderr plus the exit code. Output over 16 KB keeps its first 4 KB and last 12 KB; filter with grep, head or tail, or write to a file and read it in parts; long-running commands are killed on timeout."
            } else {
                "Run a command with PowerShell in the working directory. Returns combined stdout and stderr plus the exit code. Output over 16 KB keeps its first 4 KB and last 12 KB; filter with grep, head or tail, or write to a file and read it in parts; long-running commands are killed on timeout."
            },
            object(json!({"command": text("Command line to run")}), &["command"]),
        ),
        "fetch_url" => (
            "Fetch an http or https URL. HTML pages are reduced to their text. Only the first 16 KB are given.",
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
            let number = |k: &str| match &input[k] {
                Value::Null => Ok(None),
                v => v.as_u64().map(Some).ok_or_else(|| format!("{name}: \"{k}\" must be a whole number")),
            };
            let offset = number("offset")?.unwrap_or(1);
            if offset == 0 {
                return Err(format!("{name}: \"offset\" starts at 1"));
            }
            let file = fs::File::open(workdir.join(needed("path")?)).map_err(failed)?;
            read_lines(std::io::BufReader::new(file), offset, number("limit")?).map_err(failed)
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

/// The lines of `source` from `offset` (first is 1), `limit` of them or as
/// many as fit; what is left is said at the end, with where to go on.
fn read_lines(mut source: impl std::io::BufRead, offset: u64, limit: Option<u64>) -> std::io::Result<String> {
    let room = if limit.is_some() { MAX_READ } else { SHORT };
    let (mut text, mut taken, mut line, mut stopped) = (String::new(), 0u64, 0u64, false);
    let mut bytes = Vec::new();
    loop {
        bytes.clear();
        if source.read_until(b'\n', &mut bytes)? == 0 {
            break;
        }
        line += 1;
        if line < offset || stopped {
            continue;
        }
        if limit.is_some_and(|l| taken >= l) || (taken > 0 && text.len() + bytes.len() > room) {
            stopped = true;
            continue;
        }
        // A line longer than all there is room for is given cut, not skipped.
        let cut = bytes.len() > room;
        text.push_str(&whole(&bytes[..bytes.len().min(room)], cut));
        taken += 1;
    }
    let total = line;
    if taken == 0 && (offset > total && !(total == 0 && offset == 1)) {
        return Ok(format!("[offset {offset} além do fim: o arquivo tem {total} linhas]"));
    }
    if stopped {
        text.push_str(&format!("\n[arquivo continua: leia a partir de offset={}; total de {total} linhas]", offset + taken));
    }
    Ok(text)
}

/// `bytes` of an output that was longer than it may be: the start, a line that
/// says how much is left out, and the end; no letter is cut.
fn ends(head: &[u8], tail: &[u8], total: usize) -> String {
    let skip = tail.iter().take_while(|b| **b & 0xC0 == 0x80).count();
    let tail = &tail[skip..];
    let omitted = total - head.len() - tail.len();
    format!(
        "{}\n[saída cortada: {} KB omitidos no meio; filtre com grep, head ou tail, ou redirecione para um arquivo e leia por partes]\n{}",
        whole(head, true),
        omitted.div_ceil(1024),
        String::from_utf8_lossy(tail)
    )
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
    let (text, status) = run_command(command, "shell", limit, stop, Keep::Ends)?;
    Ok(format!("{text}\nexit code: {status}"))
}

/// Runs `command` without input, within `limit` and while not stopped; gives
/// what it wrote and its exit code. Of what is too long it keeps the start, or
/// the end with `tail`, where a log says what failed.
pub(crate) fn spawn(command: Command, label: &str, limit: Duration, stop: &AtomicBool, tail: bool) -> Result<(String, i32), String> {
    run_command(command, label, limit, stop, if tail { Keep::Tail } else { Keep::Head })
}

/// What of a long output is kept.
#[derive(Clone, Copy, PartialEq)]
enum Keep {
    /// The first 64 KB.
    Head,
    /// The last 64 KB.
    Tail,
    /// The first 4 KB and the last 12 KB.
    Ends,
}

#[derive(Default)]
struct Output {
    /// What is kept: the start, or all, or the last bytes.
    head: Vec<u8>,
    /// With `Keep::Ends`, the last bytes after the head.
    tail: Vec<u8>,
    total: usize,
    cut: bool,
}

fn run_command(mut command: Command, label: &str, limit: Duration, stop: &AtomicBool, keep: Keep) -> Result<(String, i32), String> {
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
    let out = Arc::new(Mutex::new(Output::default()));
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
                    out.total += n;
                    match keep {
                        Keep::Tail => {
                            out.head.extend_from_slice(&chunk[..n]);
                            let over = out.head.len().saturating_sub(MAX_OUTPUT);
                            out.cut |= over > 0;
                            out.head.drain(..over);
                        }
                        Keep::Head => {
                            let room = MAX_OUTPUT - out.head.len();
                            out.cut |= n > room;
                            out.head.extend_from_slice(&chunk[..n.min(room)]);
                        }
                        Keep::Ends => {
                            let into_head = n.min(HEAD.saturating_sub(out.head.len()));
                            out.head.extend_from_slice(&chunk[..into_head]);
                            out.tail.extend_from_slice(&chunk[into_head..n]);
                            let over = out.tail.len().saturating_sub(TAIL);
                            out.cut |= over > 0;
                            out.tail.drain(..over);
                        }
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
    let text = match keep {
        Keep::Ends if out.cut => ends(&out.head, &out.tail, out.total),
        Keep::Ends => String::from_utf8_lossy(&[out.head.as_slice(), out.tail.as_slice()].concat()).into_owned(),
        Keep::Tail if out.cut => format!("[warning: only the last 64 KB of the output]\n{}", whole(&out.head, false)),
        Keep::Head if out.cut => format!("{}\n[warning: output truncated at 64 KB]", whole(&out.head, true)),
        _ => whole(&out.head, out.cut),
    };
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
    let limit = MAX_HTML;
    let mut body = Vec::new();
    response.body_mut().as_reader().take(limit + 1).read_to_end(&mut body).map_err(|e| format!("fetch_url: reading body: {e}"))?;
    let cut = body.len() as u64 > limit;
    body.truncate(limit as usize);
    let mut text = whole(&body, cut);
    if is_html {
        text = page_text(&text);
    }
    Ok(shorten_page(text))
}

/// The first 16 KB of a page, no letter cut, and how much there was.
fn shorten_page(mut text: String) -> String {
    let total = text.len();
    if total > SHORT {
        let mut end = SHORT;
        while !text.is_char_boundary(end) {
            end -= 1;
        }
        text.truncate(end);
        text.push_str(&format!("\n[página cortada: {} KB no total]", total.div_ceil(1024)));
    }
    text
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
        // One line with no end: it is given cut, and not in the middle of a letter.
        fs::write(d.join("g"), "é".repeat(60 * 1024)).unwrap();
        let text = call(&d, "read_file", json!({"path": "g"})).unwrap();
        assert!(text.len() <= SHORT && text.ends_with('é') && text.chars().all(|c| c == 'é'));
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

    mod saida_curta {
        use super::*;

        const KB: usize = 1024;

        #[cfg(unix)]
        fn shell_of(d: &Path, command: &str) -> String {
            call(d, "shell", json!({"command": command})).unwrap()
        }

        #[cfg(unix)]
        #[test]
        fn dezesseis_kb_exatos_passam_sem_corte_e_um_byte_a_mais_corta() {
            let d = dir("sc-limite");
            let exact = shell_of(&d, "head -c 16384 /dev/zero | tr '\\0' 'a'");
            assert_eq!(exact, format!("{}\nexit code: 0", "a".repeat(16 * KB)));
            let over = shell_of(&d, "head -c 16385 /dev/zero | tr '\\0' 'a'");
            assert!(over.contains("[saída cortada: 1 KB omitidos no meio;"), "{}", &over[4000..4300]);
        }

        #[cfg(unix)]
        #[test]
        fn o_comando_guarda_o_comeco_e_o_fim_e_conta_o_que_tirou() {
            let d = dir("sc-pontas");
            // 100 KB: "<" for 4 KB, "-" in the middle, ">" for the last 12 KB.
            let said = shell_of(&d, "head -c 4096 /dev/zero | tr '\\0' '<'; head -c 86016 /dev/zero | tr '\\0' '-'; head -c 12288 /dev/zero | tr '\\0' '>'");
            let (head, rest) = said.split_once("\n[saída cortada: ").unwrap();
            assert_eq!(head, "<".repeat(4 * KB));
            let (note, tail) = rest.split_once("]\n").unwrap();
            assert_eq!(note, "84 KB omitidos no meio; filtre com grep, head ou tail, ou redirecione para um arquivo e leia por partes");
            assert_eq!(tail, format!("{}\nexit code: 0", ">".repeat(12 * KB)));
        }

        #[cfg(unix)]
        #[test]
        fn o_erro_no_fim_de_uma_saida_longa_aparece() {
            let d = dir("sc-erro");
            let said = shell_of(&d, "seq 1 20000; echo FALHOU >&2; exit 2");
            assert!(said.contains("FALHOU") && said.contains("20000") && said.ends_with("exit code: 2"), "{said}");
            assert!(said.len() < 17 * KB + 300);
        }

        #[test]
        fn acento_na_fronteira_do_corte_nao_quebra_o_utf8() {
            // The cut falls inside a two-byte letter at both ends of the omitted part.
            for shift in 0..2 {
                let text = format!("{}{}{}", "a".repeat(shift), "é".repeat(20 * KB), "ã".repeat(8 * KB));
                let bytes = text.as_bytes();
                let (head, tail) = (&bytes[..HEAD], &bytes[bytes.len() - TAIL..]);
                let said = ends(head, tail, bytes.len());
                assert!(!said.contains('\u{fffd}'), "shift {shift}");
                assert!(said.contains("[saída cortada: "));
            }
        }

        #[cfg(unix)]
        #[test]
        fn saida_com_acento_do_comando_sai_inteira_em_letras() {
            let d = dir("sc-acento");
            let said = shell_of(&d, "for i in $(seq 1 12000); do printf 'é'; done");
            assert!(!said.contains('\u{fffd}'), "{}", said.len());
        }

        fn lines(n: usize) -> String {
            (1..=n).map(|i| format!("linha {i}\n")).collect()
        }

        #[test]
        fn arquivo_que_cabe_sai_igual_sem_aviso() {
            let d = dir("sc-pequeno");
            fs::write(d.join("p"), "um\ntrês\nsem fim").unwrap();
            assert_eq!(call(&d, "read_file", json!({"path": "p"})).unwrap(), "um\ntrês\nsem fim");
            let exact = "x".repeat(SHORT - 1) + "\n";
            fs::write(d.join("e"), &exact).unwrap();
            assert_eq!(call(&d, "read_file", json!({"path": "e"})).unwrap(), exact);
            fs::write(d.join("v"), "").unwrap();
            assert_eq!(call(&d, "read_file", json!({"path": "v"})).unwrap(), "");
        }

        #[test]
        fn arquivo_grande_vem_em_partes_sem_cortar_linha_e_diz_de_onde_seguir() {
            let d = dir("sc-partes");
            fs::write(d.join("g"), lines(5000)).unwrap();
            let first = call(&d, "read_file", json!({"path": "g"})).unwrap();
            let (body, note) = first.split_once("\n[arquivo continua: ").unwrap();
            assert!(body.len() <= SHORT && body.ends_with('\n') && body.starts_with("linha 1\n"), "{}", body.len());
            let next: u64 = note.strip_prefix("leia a partir de offset=").unwrap().split(';').next().unwrap().parse().unwrap();
            assert_eq!(body.lines().count() as u64 + 1, next);
            assert!(note.ends_with("total de 5000 linhas]"), "{note}");
            let second = call(&d, "read_file", json!({"path": "g", "offset": next})).unwrap();
            assert!(second.starts_with(&format!("linha {next}\n")), "{}", &second[..20]);
        }

        #[test]
        fn offset_e_limit_dao_so_as_linhas_pedidas() {
            let d = dir("sc-limit");
            fs::write(d.join("g"), lines(50)).unwrap();
            let got = call(&d, "read_file", json!({"path": "g", "offset": 10, "limit": 3})).unwrap();
            assert_eq!(got, "linha 10\nlinha 11\nlinha 12\n\n[arquivo continua: leia a partir de offset=13; total de 50 linhas]");
            // Up to the end, nothing more is said.
            let end = call(&d, "read_file", json!({"path": "g", "offset": 49, "limit": 10})).unwrap();
            assert_eq!(end, "linha 49\nlinha 50\n");
            assert!(call(&d, "read_file", json!({"path": "g", "offset": 0})).unwrap_err().contains("starts at 1"));
            assert!(call(&d, "read_file", json!({"path": "g", "limit": "x"})).unwrap_err().contains("whole number"));
        }

        #[test]
        fn offset_alem_do_fim_diz_quantas_linhas_o_arquivo_tem() {
            let d = dir("sc-alem");
            fs::write(d.join("g"), lines(3)).unwrap();
            let got = call(&d, "read_file", json!({"path": "g", "offset": 4})).unwrap();
            assert_eq!(got, "[offset 4 além do fim: o arquivo tem 3 linhas]");
            assert_eq!(call(&d, "read_file", json!({"path": "g", "offset": 99, "limit": 2})).unwrap(), "[offset 99 além do fim: o arquivo tem 3 linhas]");
        }

        #[test]
        fn pagina_cortada_tem_os_primeiros_16_kb_e_o_aviso() {
            assert_eq!(shorten_page("a".repeat(SHORT)), "a".repeat(SHORT));
            let said = shorten_page(format!("{}b", "a".repeat(SHORT)));
            assert_eq!(said, format!("{}\n[página cortada: 17 KB no total]", "a".repeat(SHORT)));
            // The cut falls inside a letter.
            let accented = shorten_page(format!("a{}", "é".repeat(SHORT)));
            let (kept, note) = accented.split_once("\n[página cortada: ").unwrap();
            assert!(kept.len() <= SHORT && !kept.contains('\u{fffd}') && note == "33 KB no total]", "{note}");
        }

        #[test]
        fn as_descricoes_dizem_os_limites_novos() {
            for name in NAMES {
                let (description, schema) = spec(name).unwrap();
                assert!(!description.contains("64 KB") && !description.contains("100 KB"), "{name}: {description}");
                if name == "read_file" {
                    assert!(schema["properties"]["offset"].is_object() && schema["properties"]["limit"].is_object());
                    assert_eq!(schema["required"], json!(["path", "description"]));
                }
            }
        }
    }
}
