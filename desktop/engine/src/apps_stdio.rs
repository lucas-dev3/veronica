//! An MCP server that is a program of this computer: JSON lines on its input
//! and output. It is kept running between calls.
use std::collections::VecDeque;
use std::io::{BufRead, BufReader, Write};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::sync::{Arc, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use serde_json::{json, Value};

use crate::apps_mcp::{Error, Mcp};
use crate::process;

/// What the program gets of the environment of the app, and nothing else: its
/// own settings and keys come from the login.
const KEPT: [&str; 17] = [
    "PATH", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SystemRoot", "TEMP", "TMP", "TMPDIR", "LANG", "PATHEXT", "ComSpec",
    "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE",
];
const MAX_LINE: usize = 8 << 20;

#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Launch {
    pub program: String,
    pub args: Vec<String>,
    pub env: Vec<(String, String)>,
}

pub(crate) struct Program {
    child: Child,
    input: ChildStdin,
    lines: Receiver<String>,
    /// The last lines it wrote aside, to say why it ended.
    said: Arc<Mutex<VecDeque<String>>>,
    secrets: Vec<String>,
    id: u64,
}

impl Drop for Program {
    fn drop(&mut self) {
        process::kill_tree(&mut self.child);
    }
}

fn failed(why: impl Into<String>) -> Error {
    Error::Failed(why.into())
}

impl Program {
    /// Starts it and does the handshake, within `limit`.
    pub fn start(launch: &Launch, secrets: Vec<String>, limit: Duration) -> Result<Program, Error> {
        // On Windows npx is a script, which is not found by its bare name.
        let name = if cfg!(windows) && ["npx", "npm"].contains(&launch.program.as_str()) { format!("{}.cmd", launch.program) } else { launch.program.clone() };
        let mut command = Command::new(&name);
        command.args(&launch.args).env_clear();
        command.envs(KEPT.iter().filter_map(|k| Some((*k, std::env::var_os(k)?))));
        command.envs(launch.env.iter().map(|(k, v)| (k, v)));
        process::hide(&mut command);
        let mut child = command.stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::piped()).spawn().map_err(|e| match e.kind() {
            std::io::ErrorKind::NotFound => failed(format!("não achei o programa \"{}\" onde os agentes rodam; instale e tente de novo", launch.program)),
            _ => failed(format!("não deu para iniciar \"{}\": {e}", launch.program)),
        })?;
        let (Some(input), Some(output), Some(errors)) = (child.stdin.take(), child.stdout.take(), child.stderr.take()) else {
            process::kill_tree(&mut child);
            return Err(failed("não deu para falar com o programa"));
        };
        let (say, lines) = mpsc::channel();
        thread::spawn(move || {
            let mut output = BufReader::new(output);
            let mut bytes = Vec::new();
            while output.read_until(b'\n', &mut bytes).is_ok_and(|n| n > 0) && bytes.len() <= MAX_LINE {
                if say.send(String::from_utf8_lossy(&bytes).into_owned()).is_err() {
                    break;
                }
                bytes.clear();
            }
        });
        let said: Arc<Mutex<VecDeque<String>>> = Default::default();
        let keep = said.clone();
        thread::spawn(move || {
            for line in BufReader::new(errors).lines().map_while(Result::ok) {
                let mut keep = keep.lock().unwrap_or_else(PoisonError::into_inner);
                keep.push_back(line.chars().take(200).collect());
                if keep.len() > 3 {
                    keep.pop_front();
                }
            }
        });
        let mut program = Program { child, input, lines, said, secrets, id: 0 };
        let params = json!({"protocolVersion": "2025-11-25", "capabilities": {}, "clientInfo": {"name": "veronica", "version": "1"}});
        program.ask("initialize", params, limit).map_err(|e| program.clean_error(e))?;
        program.write(&json!({"jsonrpc": "2.0", "method": "notifications/initialized"}))?;
        Ok(program)
    }

    pub fn running(&mut self) -> bool {
        matches!(self.child.try_wait(), Ok(None))
    }

    fn write(&mut self, message: &Value) -> Result<(), Error> {
        writeln!(self.input, "{message}").and_then(|()| self.input.flush()).map_err(|_| self.ended())
    }

    fn ended(&self) -> Error {
        // The thread of the errors may still be reading.
        thread::sleep(Duration::from_millis(100));
        let said = self.said.lock().unwrap_or_else(PoisonError::into_inner).iter().cloned().collect::<Vec<_>>().join(" ");
        failed(if said.trim().is_empty() { "o programa fechou sem responder".to_string() } else { format!("o programa fechou: {said}") })
    }

    fn ask(&mut self, method: &str, params: Value, limit: Duration) -> Result<Value, Error> {
        self.id += 1;
        let id = self.id;
        self.write(&json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params}))?;
        let until = Instant::now() + limit;
        loop {
            let line = match self.lines.recv_timeout(until.saturating_duration_since(Instant::now())) {
                Ok(line) => line,
                Err(RecvTimeoutError::Timeout) => return Err(failed(format!("o programa não respondeu em {} s", limit.as_secs()))),
                Err(RecvTimeoutError::Disconnected) => return Err(self.ended()),
            };
            // Notices, requests of its own and lines that are not ours go by.
            let Ok(message) = serde_json::from_str::<Value>(&line) else { continue };
            if message["id"] != id || !message["method"].is_null() {
                continue;
            }
            if let Some(error) = message.get("error") {
                let why: String = error["message"].as_str().unwrap_or("sem motivo").chars().take(500).collect();
                return Err(failed(format!("o app respondeu: {why}")));
            }
            return Ok(message["result"].clone());
        }
    }
}

impl Mcp for Program {
    fn request(&mut self, method: &str, params: Value, limit: Duration) -> Result<Value, Error> {
        self.ask(method, params, limit)
    }

    fn secrets(&self) -> Vec<String> {
        self.secrets.clone()
    }
}
