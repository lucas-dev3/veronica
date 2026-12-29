//! A claude process of an agent: started, checked and stopped.
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::mpsc::Sender;
use std::thread;

use serde_json::{json, Value};

use crate::events::PREFIX;
use crate::mcp;
use crate::process;

/// How long a call of a tool may take, the wait for the user included.
pub const PATIENCE_MS: u64 = 86_400_000;

/// What a process was started with: another one needs another process.
#[derive(PartialEq, Clone)]
pub struct Options {
    /// The kind of the account: "claude-code", "codex", "muse" or "gemini".
    pub kind: String,
    pub bin: PathBuf,
    pub workdir: PathBuf,
    /// The account's folder; empty is the program's own.
    pub config: String,
    pub model: String,
    pub effort: String,
    pub system: String,
    pub tools: Vec<String>,
    /// Those of `tools` that are of an app of the store.
    pub apps: Vec<crate::apps::AppTool>,
    /// Whether the end of a turn is checked, and the agent goes on.
    pub confirm: bool,
}

/// What reaches the worker of an agent.
pub enum Input {
    /// A line of the process of this number; None when it ended.
    Line(u64, Option<String>),
    Say(String),
    /// A message of a colleague.
    Deliver(String),
    Stop,
    /// The process may go.
    Rest,
    Close,
}

pub struct Process {
    pub number: u64,
    pub options: Options,
    /// It writes back a user message when it reads it.
    pub replays: bool,
    child: Child,
    stdin: ChildStdin,
    dir: PathBuf,
    _server: mcp::Server,
    #[cfg(windows)]
    _tie: Option<process::tie::Tie>,
}

/// Tells the lines of one process from another's.
pub fn next_number() -> u64 {
    static COUNT: AtomicU64 = AtomicU64::new(0);
    COUNT.fetch_add(1, Ordering::Relaxed) + 1
}

pub fn uuid() -> String {
    let mut b = [0u8; 16];
    // Without randomness there is no process either (the MCP token).
    let _ = getrandom::fill(&mut b);
    b[6] = b[6] & 0x0f | 0x40;
    b[8] = b[8] & 0x3f | 0x80;
    let h: String = b.iter().map(|b| format!("{b:02x}")).collect();
    format!("{}-{}-{}-{}-{}", &h[..8], &h[8..12], &h[12..16], &h[16..20], &h[20..])
}

fn command(options: &Options) -> Command {
    let mut command = Command::new(&options.bin);
    // Nothing of the machine takes the place of the account's login, nor
    // of a claude the app was started from.
    for (key, _) in std::env::vars_os() {
        let name = key.to_string_lossy().to_uppercase();
        if name.starts_with("ANTHROPIC_") || name.starts_with("CLAUDE_CODE_") || ["CLAUDECODE", "CLAUDE_PID", "CLAUDE_EFFORT", "CLAUDE_CONFIG_DIR"].contains(&name.as_str()) {
            command.env_remove(&key);
        }
    }
    if !options.config.is_empty() {
        command.env("CLAUDE_CONFIG_DIR", &options.config);
    }
    // A tool may wait for the user: claude waits a day, in the foreground,
    // instead of giving up after some minutes of silence.
    command.env("MCP_TOOL_TIMEOUT", PATIENCE_MS.to_string());
    command.env("CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT", "0").env("CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS", "0");
    process::hide(&mut command);
    command
}

/// One question to the model, with no tools and no history: `system` and
/// `input` in, text out.
pub fn ask(options: &Options, input: &str, patience: std::time::Duration) -> Result<(String, Value), String> {
    let mut command = command(options);
    command.args(["--print", "--output-format", "json", "--tools", "", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands"]);
    command.args(["--system-prompt", &options.system]);
    if !options.model.is_empty() {
        command.args(["--model", &options.model]);
    }
    if help(options).contains("--no-session-persistence") {
        command.arg("--no-session-persistence");
    }
    command.current_dir(std::env::temp_dir());
    let said = crate::place::answer(&mut command, input.as_bytes().to_vec(), patience).ok_or("o claude não respondeu")?;
    let result: Value = serde_json::from_slice(&said).map_err(|_| "o claude respondeu de um jeito ilegível")?;
    match result["result"].as_str() {
        Some(text) if result["is_error"] != true => Ok((text.into(), result.clone())),
        _ => Err("o claude terminou com erro".into()),
    }
}

/// The --help of this claude: an older one refuses to start with a flag it
/// does not know.
fn help(options: &Options) -> String {
    command(options)
        .arg("--help")
        .stdin(Stdio::null())
        .stderr(Stdio::null())
        .output()
        .map(|o| String::from_utf8_lossy(&o.stdout).into_owned())
        .unwrap_or_default()
}

pub fn private_dir(dir: &Path) -> std::io::Result<()> {
    #[cfg_attr(not(unix), allow(unused_mut))]
    let mut builder = fs::DirBuilder::new();
    #[cfg(unix)]
    std::os::unix::fs::DirBuilderExt::mode(&mut builder, 0o700);
    builder.create(dir)
}

impl Process {
    /// `resume` is the session to go on with; else `fresh` names the new one.
    pub fn start(options: Options, server: mcp::Server, resume: Option<&str>, fresh: &str, to: Sender<Input>) -> Result<Process, String> {
        let number = next_number();
        let said = |e: std::io::Error| format!("não deu para iniciar o claude: {e}");
        if !options.workdir.is_dir() {
            return Err(format!(
                "a pasta de trabalho {} não existe neste computador. Edite o agente e escolha outra pasta, ou troque em Configurações onde a Veronica roda",
                options.workdir.display()
            ));
        }
        let help = help(&options);
        let dir = std::env::temp_dir().join(format!("veronica-claude-{}", uuid()));
        private_dir(&dir).map_err(said)?;
        let write = |name: &str, data: &str| {
            let file = dir.join(name);
            crate::session::replace(&file, data.as_bytes()).map(|()| file)
        };
        let mut command = command(&options);
        command.args(["--print", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages"]);
        command.args(["--tools", "", "--strict-mcp-config", "--mcp-config"]).arg(write("mcp.json", &server.config())?);
        command.args(["--allowedTools", "mcp__veronica", "--permission-prompts", "none", "--permission-mode", "default", "--setting-sources", "", "--disable-slash-commands"]);
        if !options.system.is_empty() {
            // By file: a command line of Windows is short.
            command.arg("--append-system-prompt-file").arg(write("instrucoes.md", &options.system)?);
        }
        if !options.effort.is_empty() {
            command.args(["--effort", &options.effort]);
        }
        if !options.model.is_empty() {
            command.args(["--model", &options.model]);
        }
        match resume {
            Some(id) => command.args(["--resume", id]),
            None => command.args(["--session-id", fresh]),
        };
        // Without this a resumed conversation keeps its first instructions.
        if help.contains("--system-prompt-snapshot") {
            command.args(["--system-prompt-snapshot", "off"]);
        }
        // Else it thinks and says nothing of it. As a setting: an older one
        // passes over a setting it does not know, and refuses such a flag.
        if help.contains("--settings") {
            command.arg("--settings").arg(write("ajustes.json", r#"{"showThinkingSummaries":true}"#)?);
        }
        let replays = help.contains("--replay-user-messages");
        if replays {
            command.arg("--replay-user-messages");
        }
        command.current_dir(&options.workdir).stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null());
        let mut child = command.spawn().map_err(|e| {
            let _ = fs::remove_dir_all(&dir);
            said(e)
        })?;
        #[cfg(windows)]
        let tie = process::tie::Tie::new(&child);
        let (Some(stdin), Some(stdout)) = (child.stdin.take(), child.stdout.take()) else {
            process::kill_tree(&mut child);
            return Err("não deu para falar com o claude".into());
        };
        thread::spawn(move || {
            let mut out = BufReader::new(stdout);
            let mut bytes = Vec::new();
            while out.read_until(b'\n', &mut bytes).is_ok_and(|n| n > 0) {
                if to.send(Input::Line(number, Some(String::from_utf8_lossy(&bytes).into_owned()))).is_err() {
                    return;
                }
                bytes.clear();
            }
            let _ = to.send(Input::Line(number, None));
        });
        Ok(Process {
            number,
            options,
            replays,
            child,
            stdin,
            dir,
            _server: server,
            #[cfg(windows)]
            _tie: tie,
        })
    }

    pub fn write(&mut self, message: &Value) -> Result<(), String> {
        writeln!(self.stdin, "{message}").and_then(|()| self.stdin.flush()).map_err(|_| "o claude não está mais ouvindo".to_string())
    }

    /// A request about the process itself.
    pub fn control(&mut self, id: &str, subtype: &str) -> Result<(), String> {
        self.write(&json!({"type": "control_request", "request_id": id, "request": {"subtype": subtype}}))
    }
}

impl Drop for Process {
    fn drop(&mut self) {
        process::kill_tree(&mut self.child);
        let _ = fs::remove_dir_all(&self.dir);
    }
}

fn ours(name: &str, tools: &[String]) -> bool {
    name.strip_prefix(PREFIX).is_some_and(|n| tools.iter().any(|t| t == n))
}

/// The first event of a turn lists only the agent's tools.
pub fn check_init(event: &Value, tools: &[String]) -> Result<(), String> {
    let listed = event["tools"].as_array().ok_or("o claude não disse que ferramentas tem")?;
    if let Some(other) = listed.iter().find(|t| !t.as_str().is_some_and(|n| ours(n, tools))) {
        return Err(format!("o claude oferece uma ferramenta que não é da Veronica: {other}"));
    }
    match event["mcp_servers"].as_array() {
        Some(s) if s.len() == 1 && s[0]["name"] == "veronica" && s[0]["status"] == "connected" => Ok(()),
        _ => Err("o servidor da Veronica não é o único conectado no claude".into()),
    }
}

/// The answers to the checks made before the first message. Ok(false): the
/// server is still connecting, ask again.
pub fn check_control(subtype: &str, response: &Value, tools: &[String]) -> Result<bool, String> {
    if response["subtype"] != "success" {
        return Err(format!("o claude não passou na conferência {subtype}"));
    }
    let body = &response["response"];
    let bad = |why: &str| Err(format!("conferência do claude: {why}"));
    if subtype == "mcp_status" {
        let Some([server]) = body["mcpServers"].as_array().map(Vec::as_slice) else { return bad("há outros servidores MCP") };
        if server["name"] != "veronica" {
            return bad("há outros servidores MCP");
        }
        return match server["status"].as_str() {
            Some("pending") => Ok(false),
            Some("connected") if server["tools"].as_array().into_iter().flatten().all(|t| tools.iter().any(|n| t["name"] == n.as_str())) => Ok(true),
            Some("connected") => bad("o servidor oferece ferramentas a mais"),
            _ => bad("o servidor da Veronica não conectou"),
        };
    }
    let Some(categories) = body["categories"].as_array().filter(|c| !c.is_empty()) else { return bad("resposta ilegível") };
    if categories.iter().any(|c| c["name"].as_str().is_some_and(|n| n.starts_with("System tools"))) {
        return bad("as ferramentas próprias do claude estão ligadas");
    }
    let extra = body["mcpTools"].as_array().into_iter().flatten().any(|t| t["serverName"] != "veronica" || !t["name"].as_str().is_some_and(|n| ours(n, tools)));
    if extra {
        return bad("há ferramentas que não são da Veronica");
    }
    Ok(true)
}
