//! A program that speaks ACP (Agent Client Protocol) on stdio: the connector
//! of Codex, Muse and Gemini CLI. Their own tools are turned off; they use veronica's.
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::mpsc::Sender;
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::Duration;

use serde_json::{json, Value};

use crate::accounts;
use crate::claude::{self, Input, Options};
use crate::mcp;
use crate::process;
use crate::session;

/// The version of the connector that was tried: another may bring back a
/// terminal of its own.
const CONNECTOR: &str = "@agentclientprotocol/codex-acp@2.17.0";

/// What the program is told before the instructions of the agent.
pub const GUIDANCE: &str = "Você não tem terminal próprio: rode comandos e leia arquivos com as ferramentas da Veronica (shell, read_file). Uma ferramenta pode demorar; se ainda estiver rodando, continue esperando e não a encerre. Para o que demora vários minutos, use start_background. Para mover ou renomear arquivos use a shell, não o apply_patch.";

/// The same for Muse, which has no tools but veronica's.
pub const MUSE_GUIDANCE: &str = "Suas únicas ferramentas são as da Veronica: rode comandos com shell, leia com read_file e escreva com write_file e edit_file. A pasta de trabalho do agente é a delas, não a pasta desta sessão. Para o que demora vários minutos, use start_background.";

/// How the program is called in what the user reads.
pub fn who(kind: &str) -> &'static str {
    match kind {
        "muse" => "Muse",
        "gemini" => "Gemini",
        _ => "GPT",
    }
}

/// The folder Gemini is run from, with nothing of a project or of the user,
/// and the key its account keeps.
///
/// What keeps its own tools off is the list of those that exist, which names
/// only veronica's. It goes in the settings of the user, of a folder of its
/// own: on Windows the ones of system and the rules of administrator are
/// ignored without a word.
fn gemini_run(account: &str, run: &Path, system: &str, name: &str, tools: &[String], server: &mcp::Server) -> Result<String, String> {
    let key = fs::read_to_string(Path::new(account).join(accounts::KEY_FILE))
        .ok()
        .filter(|k| !account.is_empty() && !k.trim().is_empty())
        .ok_or("a conta do Gemini não tem chave; cole a chave em Configurações, Provedores")?;
    // One that does not exist is named when there is none: an empty list is all.
    let mut only: Vec<String> = tools.iter().map(|t| format!("mcp_{name}_{t}")).collect();
    if only.is_empty() {
        only.push("nenhuma".into());
    }
    let settings = json!({
        "security": {"auth": {"selectedType": "gemini-api-key"}, "blockGitExtensions": true},
        "privacy": {"usageStatisticsEnabled": false},
        "telemetry": {"enabled": false},
        "tools": {"core": only},
        // A day: a card waits as long as the person takes.
        "mcpServers": {name: {"httpUrl": server.url(), "headers": {"Authorization": server.authorization()}, "timeout": 86_400_000}},
    });
    let user = run.join("casa/.gemini");
    // The empty .env keeps one from above, which could send the key elsewhere,
    // from being read. A word after @ would be taken as a file to bring in.
    fs::create_dir_all(run.join(".git"))
        .and_then(|()| fs::create_dir_all(&user))
        .and_then(|()| fs::write(run.join(".env"), ""))
        .map_err(|e| format!("não deu para preparar {}: {e}", run.display()))?;
    // For the owner only: the agent's notes, and the token of the tools.
    session::replace(&run.join("GEMINI.md"), system.replace('@', "@\u{200b}").as_bytes())?;
    session::replace(&user.join("settings.json"), settings.to_string().as_bytes())?;
    Ok(key.trim().to_string())
}

/// The stdin of the program: answers are written from other threads too.
#[derive(Clone)]
pub struct Line(Arc<Mutex<ChildStdin>>, &'static str);

impl Line {
    pub fn send(&self, mut message: Value) -> Result<(), String> {
        message["jsonrpc"] = "2.0".into();
        let mut stdin = self.0.lock().unwrap_or_else(|e| e.into_inner());
        writeln!(stdin, "{message}").and_then(|()| stdin.flush()).map_err(|_| format!("o {} não está mais ouvindo", self.1))
    }
}

pub struct Session {
    pub number: u64,
    pub options: Options,
    pub line: Line,
    /// The session inside the program.
    pub id: String,
    /// The name veronica's tools go by in this process: one no config can
    /// have taken.
    pub name: String,
    /// It said it takes images in a prompt.
    pub images: bool,
    asked: u64,
    child: Child,
    server: mcp::Server,
    #[cfg(windows)]
    _tie: Option<process::tie::Tie>,
}

fn home_folder() -> PathBuf {
    std::env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).map(PathBuf::from).unwrap_or_default()
}

/// The servers of tools a config of codex names; no file is none.
fn servers(file: &Path) -> Result<Vec<String>, String> {
    let text = match fs::read_to_string(file) {
        Ok(text) => text,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(Vec::new()),
        Err(e) => return Err(format!("não deu para ler {}: {e}", file.display())),
    };
    let config: toml::Table = text.parse().map_err(|_| format!("{} não é um TOML que dê para conferir", file.display()))?;
    Ok(config.get("mcp_servers").and_then(toml::Value::as_table).map(|t| t.keys().cloned().collect()).unwrap_or_default())
}

/// Codex with nothing that acts without going through veronica.
fn config(account: &str, workdir: &Path) -> Result<Value, String> {
    let off = ["shell_tool", "unified_exec", "apps", "plugins", "browser_use", "computer_use", "image_generation", "multi_agent", "hooks"];
    let mut config = json!({"web_search": "disabled", "approval_policy": "on-request", "sandbox_mode": "read-only"});
    config["features"] = off.iter().map(|f| (f.to_string(), Value::Bool(false))).collect::<serde_json::Map<_, _>>().into();
    let own = if account.is_empty() { home_folder().join(".codex") } else { account.into() };
    for name in servers(&own.join("config.toml"))? {
        config["mcp_servers"][name]["enabled"] = false.into();
    }
    // What a project brings is not trusted, and one that brings tools of its
    // own is not worked in: they would run without a card.
    let real = fs::canonicalize(workdir).unwrap_or_else(|_| workdir.into());
    for folder in workdir.ancestors().chain(real.ancestors()) {
        let file = folder.join(".codex/config.toml");
        if folder.join(".codex") != own && folder != home_folder() && !servers(&file)?.is_empty() {
            return Err(format!("a pasta de trabalho tem ferramentas próprias do Codex em {}, que rodariam sem cartão. Tire o mcp_servers de lá ou escolha outra pasta", file.display()));
        }
        config["projects"][folder.display().to_string()]["trust_level"] = "untrusted".into();
    }
    Ok(config)
}

/// The folder Muse is run from, empty of anything of a project or of the
/// user: it loads and starts whatever it finds where it is run. The agent's
/// instructions go there, the only way it takes them.
fn muse_run(account: &str, run: &Path, system: &str) -> Result<PathBuf, String> {
    let settings = if account.is_empty() { home_folder().join(".config") } else { account.into() };
    let file = settings.join("muse/settings.json");
    match fs::read(&file) {
        Ok(data) => {
            let read: Value = serde_json::from_slice(&data).map_err(|_| format!("{} não é um JSON que dê para conferir", file.display()))?;
            // Many settings start programs by themselves, with no card: only
            // those known to start nothing are taken.
            let known = ["schema_version", "model", "provider", "reasoning_effort", "reasoningEffort", "theme", "tui"];
            if let Some(key) = read.as_object().and_then(|o| o.keys().find(|k| !known.contains(&k.as_str()))) {
                return Err(format!("a conta do Muse tem \"{key}\" em {}, que pode rodar programas sem cartão. Tire de lá para usar na Veronica", file.display()));
            }
        }
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
        Err(e) => return Err(format!("não deu para ler {}: {e}", file.display())),
    }
    // A repository of its own, so nothing above it counts as the project's.
    fs::create_dir_all(run.join(".git"))
        .and_then(|()| fs::create_dir_all(run.join("casa")))
        .map_err(|e| format!("não deu para preparar {}: {e}", run.display()))?;
    session::replace(&run.join("AGENTS.md"), system.as_bytes())?;
    Ok(settings)
}

/// On Windows `muse` is a script that starts PowerShell, which may update the
/// program and spoils quoted arguments: the program it names is run instead.
fn muse_program(bin: &Path) -> PathBuf {
    if bin.extension().is_some_and(|e| e == "cmd") {
        if let Ok(version) = fs::read_to_string(bin.with_file_name(".muse-version")) {
            let program = bin.with_file_name(format!("muse-bin-{}.exe", version.trim()));
            if program.is_file() {
                return program;
            }
        }
    }
    bin.into()
}

/// Downloads the connector beside veronica's data, when it is not there.
pub fn install(connector: &Path, control: &process::Control) -> Result<(), String> {
    let prefix = connector.ancestors().nth(5).ok_or("conector do GPT sem pasta")?;
    fs::create_dir_all(prefix).map_err(|e| format!("não deu para criar {}: {e}", prefix.display()))?;
    let mut npm = Command::new(if cfg!(windows) { "npm.cmd" } else { "npm" });
    npm.args(["install", "--ignore-scripts", "--no-audit", "--no-fund", "--prefix"]).arg(prefix).arg(CONNECTOR);
    let mut last = String::new();
    let end = process::run(&mut npm, control, Duration::from_secs(300), |l| last = l.into())
        .map_err(|_| "o GPT precisa do Node.js neste computador; instale e tente de novo".to_string())?;
    match end {
        process::End::Done(Some(0)) if connector.is_file() => Ok(()),
        _ => Err(format!("não deu para baixar o conector do GPT: {last}")),
    }
}

impl Session {
    pub fn start(options: Options, run: &Path, system: &str, server: mcp::Server, to: Sender<Input>) -> Result<Session, String> {
        let who = who(&options.kind);
        let muse = options.kind == "muse";
        let gemini = options.kind == "gemini";
        // Underscores in it would confuse Gemini's rules.
        let name = format!("veronica{}{}", if gemini { "-" } else { "_" }, &claude::uuid()[..8]);
        let said = |e: std::io::Error| format!("não deu para iniciar o {who}: {e}");
        if !options.workdir.is_dir() {
            return Err(format!(
                "a pasta de trabalho {} não existe neste computador. Edite o agente e escolha outra pasta, ou troque em Configurações onde a Veronica roda",
                options.workdir.display()
            ));
        }
        let mut command = if options.bin.extension().is_some_and(|e| e == "js") {
            let mut node = Command::new("node");
            node.arg(&options.bin);
            node
        } else {
            Command::new(muse_program(&options.bin))
        };
        process::hide(&mut command);
        // A key of the machine would be billed instead of the subscription,
        // and a setting of it would change what the program may do.
        for (key, _) in std::env::vars_os() {
            let name = key.to_string_lossy().to_uppercase();
            if name.ends_with("_API_KEY") || name.ends_with("_BASE_URL") || name == "CLAUDE_CONFIG_DIR" || name == "NODE_OPTIONS" || ["CODEX_", "MUSE_", "TBH_", "GEMINI_", "GOOGLE_"].iter().any(|p| name.starts_with(p)) {
                command.env_remove(&key);
            }
        }
        if gemini {
            let key = gemini_run(&options.config, run, system, &name, &options.tools, &server)?;
            command.args(["--acp", "-e", "none"]);
            command.env("GEMINI_API_KEY", key).env("GEMINI_CLI_SYSTEM_SETTINGS_PATH", run.join("sem-sistema.json")).env("GEMINI_CLI_SYSTEM_DEFAULTS_PATH", run.join("padroes.json"));
            command.env("GEMINI_CLI_HOME", run.join("casa")).env("HOME", run.join("casa")).env("USERPROFILE", run.join("casa"));
            // Its connections give up after a minute by themselves, which would
            // cut a tool that waits for the person.
            command.env("GEMINI_API_HEADERS_TIMEOUT_MS", "86400000");
            command.env("GEMINI_CLI_TRUST_WORKSPACE", "true").env("GEMINI_CLI_NO_RELAUNCH", "true").current_dir(run);
        } else if muse {
            let settings = muse_run(&options.config, run, system)?;
            // No tool of its own, and no judge answering in the user's place.
            command.args(["acp", "--preset", "empty", "--trust-workspace", "--disable-shell", "--disable-write", "--disable-request-user-input"]);
            command.env("XDG_CONFIG_HOME", settings).env("XDG_DATA_HOME", run.join("dados")).env("XDG_STATE_HOME", run.join("estado"));
            // Nothing of what the user keeps for other programs is read.
            command.env("HOME", run.join("casa")).env("USERPROFILE", run.join("casa"));
            command.env("MUSE_NO_AUTO_UPDATE", "1").env("MUSE_DISABLE_APPROVAL_JUDGE", "1").current_dir(run);
        } else {
            if !options.config.is_empty() {
                command.env("CODEX_HOME", &options.config);
            }
            let ours = config(&options.config, &options.workdir)?;
            command.env("CODEX_CONFIG", ours.to_string()).env("INITIAL_AGENT_MODE", "read-only").env("NO_BROWSER", "1").current_dir(&options.workdir);
        }
        command.stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null());
        let mut child = command.spawn().map_err(said)?;
        #[cfg(windows)]
        let tie = process::tie::Tie::new(&child);
        let (Some(stdin), Some(stdout)) = (child.stdin.take(), child.stdout.take()) else {
            process::kill_tree(&mut child);
            return Err(format!("não deu para falar com o {who}"));
        };
        let number = claude::next_number();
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
        Ok(Session {
            number,
            options,
            line: Line(Arc::new(Mutex::new(stdin)), who),
            id: String::new(),
            name,
            images: false,
            asked: 0,
            child,
            server,
            #[cfg(windows)]
            _tie: tie,
        })
    }

    /// Whether it asked veronica for her tools.
    pub fn listed(&self) -> bool {
        self.server.listed()
    }

    /// Sends a request; its answer comes with the id returned.
    pub fn request(&mut self, method: &str, params: Value) -> Result<u64, String> {
        self.asked += 1;
        self.line.send(json!({"id": self.asked, "method": method, "params": params}))?;
        Ok(self.asked)
    }
}

impl Drop for Session {
    fn drop(&mut self) {
        process::kill_tree(&mut self.child);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn o_muse_cmd_vira_o_programa_que_ele_nomeia() {
        let dir = std::env::temp_dir().join(format!("veronica-muse-cmd-{}", std::process::id()));
        fs::create_dir_all(&dir).unwrap();
        let script = dir.join("muse.cmd");
        assert_eq!(muse_program(&script), script);
        fs::write(dir.join(".muse-version"), "1.2\r\n").unwrap();
        fs::write(dir.join("muse-bin-1.2.exe"), "").unwrap();
        assert_eq!(muse_program(&script), dir.join("muse-bin-1.2.exe"));
        let _ = fs::remove_dir_all(dir);
    }
}
