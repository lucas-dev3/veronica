//! A turn of an agent that runs over ACP (GPT, Muse and Gemini).
use std::collections::{HashMap, HashSet};
use std::path::Path;
use std::sync::atomic::Ordering;
use std::sync::mpsc::{self, RecvTimeoutError};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use serde_json::value::to_raw_value;
use serde_json::{json, Value};

use super::{AskUser, Cut, Grant, Report, TeamCall, Turn, Worker, CHECK_LIMIT, INTERRUPT_LIMIT};
use crate::providers::Tools;
use crate::notes;
use crate::files;
use crate::acp::{self, Session};
use crate::claude::{self, Input, Options};
use crate::session::{self, Block, Marker, Message, ToolResult, ToolUse};
use crate::{accounts, admin, ask, background, library, permit, process, skills_install, ui, workflows, Pending};

/// ask_acp with no conversation running: a worker of its own for the one
/// question, apart from the one of the agent.
pub(super) fn ask_alone(home: &Path, agent: &str, options: Options, account: &str, input: &str, tools: &Tools, patience: Duration) -> Result<String, String> {
    let (lines, heard) = mpsc::channel();
    let team: TeamCall = Arc::new(|_, _| Ok(String::new()));
    let ask_user: AskUser = Arc::new(|_| {});
    let mut worker = Worker {
        telling: Default::default(),
        home: home.into(),
        // Its run folder is not the one of the finish check, which may be running.
        path: format!("{agent}#rascunho-{}", &claude::uuid()[..8]),
        agent: agent.into(),
        aside: Default::default(),
        tools: tools.clone(),
        team,
        ask_user,
        careful: Default::default(),
        from_user: Default::default(),
        delivery: false,
        heard,
        lines,
        report: Box::new(|_| {}),
        process: None,
        acp: None,
        granted: Default::default(),
        ran: Default::default(),
        stop: Default::default(),
        turns: Default::default(),
        queue: Default::default(),
        asked: Default::default(),
        checks: 0,
        delegated: Default::default(),
        pass: Default::default(),
        limited: None,
        answered: Default::default(),
    };
    let run = |kind: &str| home.join(kind).join(worker_folder(&worker.path));
    let folders = [run("gemini-run"), run("muse-run")];
    let answer = worker.ask_acp(options, account, input, patience);
    for folder in folders {
        let _ = std::fs::remove_dir_all(folder);
    }
    match answer {
        Ok(Some(said)) => Ok(said),
        Err(Cut::Failed(why)) => Err(why),
        _ => Err("o modelo não respondeu".into()),
    }
}

/// The name of the folder an ACP session with no tools runs in.
fn worker_folder(path: &str) -> String {
    path.replace('/', "+").replace([':', '#'], "~") + "~conferencia"
}

fn outside(who: &str) -> Cut {
    Cut::Failed(format!("o {who} usou uma ferramenta própria, que não passa pelo cartão; o turno foi interrompido"))
}

/// A call the program announced.
#[derive(Clone)]
struct Call {
    /// A tool of veronica, by name and input; None for an edit of its own.
    ours: Option<(String, Value)>,
    /// An edit of its own, which only happens after it is allowed.
    edit: bool,
    /// Each file the edit touches, as the card of it.
    edits: Vec<(&'static str, Value)>,
}

/// The card of each file the edit touches; empty when some of it cannot be
/// shown, and then it is refused.
fn edits(update: &Value) -> Vec<(&'static str, Value)> {
    let mut found = Vec::new();
    for change in update["content"].as_array().into_iter().flatten() {
        let (Some("diff"), Some(path), Some(new)) = (change["type"].as_str(), change["path"].as_str(), change["newText"].as_str()) else { return Vec::new() };
        // A patch in another form comes with empty texts.
        if change["_meta"].as_object().is_some_and(|m| m.keys().any(|k| k != "kind")) {
            return Vec::new();
        }
        let old = change["oldText"].as_str();
        // Only the forms known: a card never guesses what will happen.
        found.push(match (change["_meta"]["kind"].as_str(), old) {
            (Some("delete"), Some(old)) => ("delete_file", json!({"path": path, "content": old})),
            (Some("add"), None) => ("write_file", json!({"path": path, "content": new})),
            (Some("update"), Some(old)) if !old.is_empty() || !new.is_empty() => ("edit_file", json!({"path": path, "old": old, "new": new})),
            _ => return Vec::new(),
        });
    }
    // A file named without what changes in it: a change too large to come, or
    // one being moved.
    let hidden = update["locations"].as_array().into_iter().flatten().any(|place| !found.iter().any(|(_, input)| input["path"] == place["path"]));
    if hidden {
        found.clear();
    }
    found
}

/// The tool at the start of what follows the server in a call id of Gemini. A
/// tool of an app has "__" of its own, so the ones offered are tried first.
fn gemini_tool<'a>(rest: &'a str, offered: &[String]) -> Option<&'a str> {
    let ours = offered.iter().filter(|t| rest.strip_prefix(t.as_str()).is_some_and(|after| after.starts_with("__"))).max_by_key(|t| t.len());
    ours.map(|t| &rest[..t.len()]).or_else(|| rest.split_once("__").map(|(tool, _)| tool))
}

fn said(role: &str, block: Block) -> Message {
    Message { role: role.into(), blocks: Some(vec![block]), ..Default::default() }
}

/// The message of the assistant with what it wrote and, if any, one call.
fn wrote(text: &mut String, call: Option<ToolUse>) -> Option<Message> {
    let mut blocks = Vec::new();
    if !text.trim().is_empty() {
        blocks.push(Block { text: std::mem::take(text), ..Default::default() });
    }
    text.clear();
    if let Some(call) = call {
        blocks.push(Block { tool_use: Some(call), ..Default::default() });
    }
    (!blocks.is_empty()).then(|| Message { role: "assistant".into(), blocks: Some(blocks), ..Default::default() })
}

impl Worker {
    /// The answer to a request made before the turn.
    fn answer_of(&mut self, who: &str, number: u64, id: u64) -> Result<Result<Value, String>, Cut> {
        let limit = Instant::now() + CHECK_LIMIT;
        loop {
            let line = match self.heard.recv_timeout(limit.saturating_duration_since(Instant::now())) {
                Ok(Input::Line(from, line)) if from == number => line,
                Ok(Input::Say(text)) => {
                    self.queue.push_back((text, false));
                    continue;
                }
                Ok(Input::Deliver(text)) => {
                    self.queue.push_back((text, true));
                    continue;
                }
                Ok(Input::Stop) => return Err(Cut::Stopped),
                Ok(Input::Close) | Err(RecvTimeoutError::Disconnected) => return Err(Cut::Closed),
                // The program of the conversation, while another is opened.
                Ok(Input::Line(other, None)) => {
                    self.ended(other);
                    continue;
                }
                Ok(_) => continue,
                Err(RecvTimeoutError::Timeout) => return Err(Cut::Failed(format!("o {who} não respondeu"))),
            };
            let Some(line) = line else { return Err(Cut::Failed(format!("o {who} fechou antes de começar; confira se a conta está logada"))) };
            let Ok(message) = serde_json::from_str::<Value>(&line) else { continue };
            if message["id"] == id && message["method"].is_null() {
                return Ok(match message.get("error") {
                    Some(error) => Err(error["message"].as_str().unwrap_or("erro sem descrição").to_string()),
                    None => Ok(message["result"].clone()),
                });
            }
        }
    }

    /// Downloads the connector, without leaving Stop and Close unheard.
    fn install(&mut self, options: &Options) -> Result<(), Cut> {
        let control = process::Control::default();
        let (done, finished) = mpsc::channel();
        let (connector, held) = (options.bin.clone(), control.clone());
        thread::spawn(move || done.send(acp::install(&connector, &held)));
        let mut cut = None;
        loop {
            if let Ok(end) = finished.try_recv() {
                return match cut {
                    Some(cut) => Err(cut),
                    None => Ok(end?),
                };
            }
            match self.heard.recv_timeout(Duration::from_millis(100)) {
                Ok(Input::Say(text)) => self.queue.push_back((text, false)),
                Ok(Input::Deliver(text)) => self.queue.push_back((text, true)),
                Ok(Input::Stop) => {
                    control.stop();
                    cut = Some(Cut::Stopped);
                }
                Ok(Input::Close) | Err(RecvTimeoutError::Disconnected) => {
                    control.stop();
                    cut = Some(Cut::Closed);
                }
                _ => {}
            }
        }
    }

    /// Starts the program and opens or goes on with the session.
    pub(super) fn open_session(&mut self, options: Options, account: &str, resume: Option<String>) -> Result<Session, Cut> {
        let muse = options.kind == "muse";
        let who = acp::who(&options.kind);
        // One still downloading, or not checked, is not run.
        if muse && !self.tools.installed("muse") {
            return Err(Cut::Failed("baixe o Muse na página de provedores".into()));
        }
        let gemini = options.kind == "gemini";
        if gemini && !self.tools.installed("gemini") {
            return Err(Cut::Failed("baixe o Gemini CLI na página de provedores".into()));
        }
        if !options.bin.is_file() {
            (self.report)(Report::Note("info", "baixando o conector do GPT, só na primeira vez…".into()));
            self.install(&options)?;
        }
        let server = self.tool_server(&options)?;
        let (url, authorization) = (server.url(), server.authorization());
        // With no tools it only answers a question of veronica's, apart from
        // the folder of the conversation.
        let asking = options.tools.is_empty();
        let system = match asking {
            true => options.system.clone(),
            false => format!("{}\n\n{}", if muse || gemini { acp::MUSE_GUIDANCE } else { acp::GUIDANCE }, options.system),
        };
        // One per conversation and always the same, for the session to be found again.
        let run = self.home.join(if gemini { "gemini-run" } else { "muse-run" }).join(if asking { worker_folder(&self.path) } else { self.path.replace('/', "+").replace([':', '#'], "~") });
        let workdir = options.workdir.clone();
        let mut session = Session::start(options, &run, &system, server, self.lines.clone())?;
        let workdir = if muse || gemini { run } else { workdir };
        // Gemini takes its server from its settings, where the time it waits is.
        let tools = if gemini { json!([]) } else { json!([{"type": "http", "name": session.name, "url": url, "headers": [{"name": "Authorization", "value": authorization}]}]) };
        let params = json!({"cwd": workdir, "mcpServers": tools, "systemPrompt": {"mode": "append", "content": [{"type": "text", "text": system}]}});
        let number = session.number;
        let refused = |why: String| Cut::Failed(format!("o {who} recusou: {why}"));
        let id = session.request("initialize", json!({"protocolVersion": 1, "clientCapabilities": {}}))?;
        let started = self.answer_of(who, number, id)?.map_err(refused)?;
        session.images = started["agentCapabilities"]["promptCapabilities"]["image"] == true;
        let mut opened = None;
        if let Some(resume) = resume {
            let mut params = params.clone();
            params["sessionId"] = resume.clone().into();
            let id = session.request("session/load", params)?;
            match self.answer_of(who, number, id)? {
                Ok(result) => (session.id, opened) = (resume, Some(result)),
                Err(_) => (self.report)(Report::Note("info", format!("não deu para retomar a sessão anterior do {who}; começou uma nova"))),
            }
        }
        let opened = match opened {
            Some(result) => result,
            None => {
                let id = session.request("session/new", params)?;
                let result = self.answer_of(who, number, id)?.map_err(refused)?;
                session.id = result["sessionId"].as_str().ok_or_else(|| Cut::Failed(format!("o {who} não abriu a sessão")))?.into();
                result
            }
        };
        // Its server is in the same file as what keeps its own tools off:
        // not asking for it, that file was not read.
        if gemini {
            let limit = Instant::now() + Duration::from_secs(10);
            while !session.listed() {
                if Instant::now() > limit {
                    return Err(Cut::Failed("o Gemini não carregou os ajustes da Veronica; a mensagem não foi enviada".into()));
                }
                match self.heard.recv_timeout(Duration::from_millis(100)) {
                    Ok(Input::Say(text)) => self.queue.push_back((text, false)),
                    Ok(Input::Deliver(text)) => self.queue.push_back((text, true)),
                    Ok(Input::Stop) => return Err(Cut::Stopped),
                    Ok(Input::Close) | Err(RecvTimeoutError::Disconnected) => return Err(Cut::Closed),
                    _ => {}
                }
            }
        }
        // Without this it decides on its own when to ask.
        let mode = match session.options.kind.as_str() {
            "muse" => "promptUnmatched",
            "gemini" => "default",
            _ => "read-only",
        };
        let id = session.request("session/set_mode", json!({"sessionId": session.id, "modeId": mode}))?;
        self.answer_of(who, number, id)?.map_err(refused)?;
        let offered = |id: &str| -> Vec<(String, String)> {
            opened["configOptions"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|o| o["id"] == id)
                .flat_map(|o| o["options"].as_array().into_iter().flatten())
                .filter_map(|v| Some((v["value"].as_str()?.to_string(), v["name"].as_str().unwrap_or_default().to_string())))
                .collect()
        };
        let models: Vec<(String, String)> = if gemini {
            let listed = opened["models"]["availableModels"].as_array().into_iter().flatten();
            listed.filter_map(|m| Some((m["modelId"].as_str()?.to_string(), m["name"].as_str().unwrap_or_default().to_string()))).collect()
        } else {
            offered("model")
        };
        accounts::learn(&self.home, account, &models);
        let wanted = session.options.model.clone();
        if gemini && wanted != accounts::DEFAULT_MODEL && models.iter().any(|(id, _)| *id == wanted) {
            let id = session.request("session/set_model", json!({"sessionId": session.id, "modelId": wanted}))?;
            self.answer_of(who, number, id)?.map_err(refused)?;
        }
        for (option, wanted) in [("model", session.options.model.clone()), ("reasoning_effort", session.options.effort.clone())] {
            if wanted.is_empty() || wanted == accounts::DEFAULT_MODEL || !offered(option).iter().any(|(v, _)| *v == wanted) {
                continue;
            }
            let id = session.request("session/set_config_option", json!({"sessionId": session.id, "configId": option, "value": wanted}))?;
            self.answer_of(who, number, id)?.map_err(refused)?;
        }
        Ok(session)
    }

    /// One question to the model in a session of its own, with no tools;
    /// None when it gave no answer to rely on.
    pub(super) fn ask_acp(&mut self, options: Options, account: &str, input: &str, patience: Duration) -> Result<Option<String>, Cut> {
        let mut session = self.open_session(options, account, None)?;
        let prompt = session.request("session/prompt", json!({"sessionId": session.id, "prompt": [{"type": "text", "text": input}]}))?;
        let limit = Instant::now() + patience;
        let mut said = String::new();
        while Instant::now() < limit {
            let line = match self.heard.recv_timeout(Duration::from_millis(100)) {
                Ok(Input::Line(number, Some(line))) if number == session.number => line,
                Ok(Input::Line(number, None)) if number == session.number => break,
                Ok(Input::Say(text)) => {
                    self.queue.push_back((text, false));
                    continue;
                }
                Ok(Input::Deliver(text)) => {
                    self.queue.push_back((text, true));
                    continue;
                }
                Ok(Input::Stop) => return Err(Cut::Stopped),
                Ok(Input::Close) | Err(RecvTimeoutError::Disconnected) => return Err(Cut::Closed),
                Ok(Input::Line(number, None)) => {
                    self.ended(number);
                    continue;
                }
                _ => continue,
            };
            let Ok(message) = serde_json::from_str::<Value>(&line) else { continue };
            if message["method"].is_null() && message["id"] == prompt {
                crate::usage::spend(&self.home, &self.agent, account, crate::usage::acp(&message["result"]["usage"], &session.options.model));
                return Ok(message.get("result").map(|_| said));
            }
            // It has nothing to run: whatever asks to is not answered.
            let update = &message["params"]["update"];
            if message["method"] == "session/request_permission" || update["sessionUpdate"] == "tool_call" {
                break;
            }
            if update["sessionUpdate"] == "agent_message_chunk" {
                said.push_str(update["content"]["text"].as_str().unwrap_or_default());
            }
        }
        Ok(None)
    }

    pub(super) fn turn_acp(&mut self, text: &str, options: Options, account: String, started: Instant) -> Result<(), Cut> {
        if self.acp.as_ref().is_some_and(|s| s.options != options) {
            self.acp = None;
        }
        let mut session = match self.acp.take() {
            Some(session) => session,
            None => {
                let marker = session::marker(&self.home, &self.path);
                let resume = Some(marker.claude_session_id).filter(|id| !id.is_empty() && marker.account == account && marker.backend == options.kind);
                self.open_session(options, &account, resume)?
            }
        };
        self.granted.lock().unwrap_or_else(|e| e.into_inner()).clear();
        session::save_marker(&self.home, &self.path, &Marker { backend: session.options.kind.clone(), claude_session_id: session.id.clone(), account: account.clone() })?;
        let mut turn = Turn { assembler: Default::default(), held: None, context: 0 };
        let mut written = String::new();
        let mut open = Vec::new();
        // Calls of Gemini that have not ended, by id and tool.
        let mut pending = Vec::new();
        let end = self.follow_acp(&mut session, text, &mut turn, &mut written, &mut open, &mut pending);
        // What was seen is kept, however the turn ended.
        let mut rest: Vec<Message> = open.into_iter().map(|id: String| said("user", Block { tool_result: Some(ToolResult { tool_use_id: id, content: "(cancelado)".into(), is_error: true }), ..Default::default() })).collect();
        for (id, name) in pending {
            let input = {
                let mut ran = self.ran.lock().unwrap_or_else(|e| e.into_inner());
                ran.iter().position(|(n, _)| *n == name).map_or_else(|| json!({}), |at| ran.remove(at).1)
            };
            rest.extend(wrote(&mut written, Some(ToolUse { id: id.clone(), name, input: to_raw_value(&input).ok() })));
            rest.push(said("user", Block { tool_result: Some(ToolResult { tool_use_id: id, content: "(cancelado)".into(), is_error: true }), ..Default::default() }));
        }
        rest.extend(wrote(&mut written, None));
        self.keep(&mut turn, rest)?;
        if let Ok(result) = &end {
            crate::usage::spend(&self.home, &self.agent, &account, crate::usage::acp(&result["usage"], &session.options.model));
        }
        if let Some(mut last) = turn.held.take() {
            if let Ok(result) = &end {
                let mut usage = json!({"duration_ms": started.elapsed().as_millis() as u64});
                for (key, from) in [("input_tokens", "inputTokens"), ("output_tokens", "outputTokens"), ("cache_read_tokens", "cachedReadTokens")] {
                    if let Some(n) = result["usage"][from].as_u64().filter(|n| *n > 0) {
                        usage[key] = n.into();
                    }
                }
                if turn.context > 0 {
                    usage["context_used"] = turn.context.into();
                }
                last.usage = Some(usage);
            }
            self.save(&last)?;
        }
        end.map(|_| self.acp = Some(session))
    }

    fn follow_acp(&mut self, session: &mut Session, text: &str, turn: &mut Turn, written: &mut String, open: &mut Vec<String>, pending: &mut Vec<(String, String)>) -> Result<Value, Cut> {
        let who = acp::who(&session.options.kind);
        // Muse names a tool of veronica by the server and the tool.
        let prefix = format!("mcp__{}__", session.name);
        let gemini = session.options.kind == "gemini";
        // Gemini names a call by the server and the tool, inside its id.
        let gemini_prefix = format!("mcp_{}_", session.name);
        self.ran.lock().unwrap_or_else(|e| e.into_inner()).clear();
        let (given, images) = files::acp_parts(&self.home, &self.path, text);
        if !images.is_empty() && !session.images {
            return Err(Cut::Failed(format!("o {who} não aceita imagem; mande sem ela ou use outro modelo")));
        }
        let text = given.as_str();
        let mut parts = vec![json!({"type": "text", "text": text})];
        // These programs run by themselves what starts like a command of
        // theirs, with no card, after trimming what each sees fit: anything
        // not starting with a letter or a number gets something before it.
        if !text.starts_with(char::is_alphanumeric) {
            parts.insert(0, json!({"type": "text", "text": "(mensagem do usuário)\n"}));
        }
        parts.extend(images);
        let prompt = session.request("session/prompt", json!({"sessionId": session.id, "prompt": parts}))?;
        let mut calls: HashMap<String, Call> = HashMap::new();
        // The edits that were allowed.
        let allowed: Arc<Mutex<HashSet<String>>> = Default::default();
        let mut interrupted: Option<Instant> = None;
        loop {
            let wait = interrupted.map_or(Duration::from_secs(3600), |d| d.saturating_duration_since(Instant::now()));
            let line = match self.heard.recv_timeout(wait) {
                Ok(Input::Line(number, line)) if number == session.number => line,
                Ok(Input::Say(text)) => {
                    self.queue.push_back((text, false));
                    continue;
                }
                Ok(Input::Deliver(text)) => {
                    self.queue.push_back((text, true));
                    continue;
                }
                Ok(Input::Stop) => {
                    if interrupted.is_none() {
                        self.stop.store(true, Ordering::SeqCst);
                        interrupted = Some(Instant::now() + INTERRUPT_LIMIT);
                        if session.line.send(json!({"method": "session/cancel", "params": {"sessionId": session.id}})).is_err() {
                            return Err(Cut::Stopped);
                        }
                    }
                    continue;
                }
                Ok(Input::Close) | Err(RecvTimeoutError::Disconnected) => {
                    self.stop.store(true, Ordering::SeqCst);
                    return Err(Cut::Closed);
                }
                Ok(_) => continue,
                Err(RecvTimeoutError::Timeout) if interrupted.is_some() => return Err(Cut::Stopped),
                Err(RecvTimeoutError::Timeout) => continue,
            };
            let Some(line) = line else {
                return Err(if interrupted.is_some() { Cut::Stopped } else { Cut::Failed(format!("o {who} fechou no meio da resposta")) });
            };
            let Ok(message) = serde_json::from_str::<Value>(&line) else { continue };
            match message["method"].as_str() {
                None if message["id"] == prompt => {
                    if interrupted.is_some() {
                        return Err(Cut::Stopped);
                    }
                    if let Some(error) = message.get("error") {
                        let why = error["message"].as_str().unwrap_or("erro sem descrição");
                        return Err(Cut::Failed(match why.starts_with("not logged in") {
                            true => format!("a conta do {who} não está logada; entre em Configurações, Provedores"),
                            false => format!("o {who} falhou: {why}"),
                        }));
                    }
                    if message["result"]["stopReason"] == "cancelled" {
                        // Codex ends its turn when an edit is refused.
                        (self.report)(Report::Note("info", format!("edição não permitida; o {who} encerrou a vez")));
                    }
                    return Ok(message["result"].clone());
                }
                None => {}
                Some("session/update") => {
                    let update = &message["params"]["update"];
                    let id = update["toolCallId"].as_str().unwrap_or_default().to_string();
                    match update["sessionUpdate"].as_str().unwrap_or_default() {
                        "agent_message_chunk" => {
                            if let Some(piece) = update["content"]["text"].as_str() {
                                written.push_str(piece);
                                (self.report)(Report::Text(piece.into()));
                            }
                        }
                        "agent_thought_chunk" => {
                            if let Some(piece) = update["content"]["text"].as_str().filter(|p| !p.is_empty()) {
                                (self.report)(Report::Thought(piece.into()));
                            }
                        }
                        "usage_update" => turn.context = update["used"].as_u64().unwrap_or(turn.context),
                        "tool_call" if gemini => match id.strip_prefix(&gemini_prefix).and_then(|rest| gemini_tool(rest, &session.options.tools)) {
                            Some(tool) => {
                                (self.report)(Report::Tool(Some((tool.into(), json!({})))));
                                pending.push((id.clone(), tool.into()));
                                calls.insert(id.clone(), Call { ours: Some((tool.into(), json!({}))), edit: false, edits: Vec::new() });
                            }
                            None if update["status"] == "failed" => {}
                            None => return Err(outside(who)),
                        },
                        // It does not say what it passed: what ran does, and
                        // the call is kept once it ended.
                        "tool_call_update" if gemini && matches!(update["status"].as_str(), Some("completed" | "failed")) => {
                            let Some(Call { ours: Some((name, _)), .. }) = calls.remove(&id) else { continue };
                            pending.retain(|(p, _)| *p != id);
                            let input = {
                                let mut ran = self.ran.lock().unwrap_or_else(|e| e.into_inner());
                                ran.iter().position(|(n, _)| *n == name).map_or_else(|| json!({}), |at| ran.remove(at).1)
                            };
                            let failed = update["status"] == "failed";
                            let content = update["content"].as_array().into_iter().flatten().filter_map(|c| c["content"]["text"].as_str()).collect::<Vec<_>>().join("\n");
                            let used = ToolUse { id: id.clone(), name, input: to_raw_value(&input).ok() };
                            let result = ToolResult { tool_use_id: id, content: if content.is_empty() { "(vazio)".into() } else { content }, is_error: failed };
                            let mut said_now: Vec<Message> = wrote(written, Some(used)).into_iter().collect();
                            said_now.push(said("user", Block { tool_result: Some(result), ..Default::default() }));
                            self.keep(turn, said_now)?;
                            (self.report)(Report::Tool(None));
                        }
                        "tool_call" => {
                            let raw = &update["rawInput"];
                            let call = if session.options.kind == "muse" {
                                match update["name"].as_str().and_then(|n| n.strip_prefix(&prefix)) {
                                    Some(tool) => {
                                        let input = if raw.is_object() { raw.clone() } else { json!({}) };
                                        Call { ours: Some((tool.into(), input)), edit: false, edits: Vec::new() }
                                    }
                                    // One it does not have, asked for all the
                                    // same: nothing ran.
                                    None if update["status"] == "failed" => continue,
                                    None => return Err(outside(who)),
                                }
                            } else if update["_meta"]["is_mcp_tool_call"] == true {
                                if raw["server"] != session.name.as_str() {
                                    return Err(outside(acp::who(&session.options.kind)));
                                }
                                let input = if raw["arguments"].is_object() { raw["arguments"].clone() } else { json!({}) };
                                Call { ours: Some((raw["tool"].as_str().unwrap_or_default().into(), input)), edit: false, edits: Vec::new() }
                            } else if matches!(update["kind"].as_str(), Some("edit" | "think")) {
                                Call { ours: None, edit: update["kind"] == "edit", edits: edits(update) }
                            } else {
                                return Err(outside(acp::who(&session.options.kind)));
                            };
                            let (name, input) = call.ours.clone().or_else(|| call.edits.first().map(|(n, i)| (n.to_string(), json!({"path": i["path"]})))).unwrap_or_else(|| ("edit_file".into(), json!({})));
                            (self.report)(Report::Tool(Some((name.clone(), input.clone()))));
                            let used = ToolUse { id: id.clone(), name, input: to_raw_value(&input).ok() };
                            calls.insert(id.clone(), call);
                            open.push(id);
                            let message = wrote(written, Some(used));
                            self.keep(turn, message.into_iter().collect())?;
                        }
                        "tool_call_update" if matches!(update["status"].as_str(), Some("completed" | "failed")) => {
                            let Some(at) = open.iter().position(|o| *o == id) else { continue };
                            open.remove(at);
                            let failed = update["status"] == "failed";
                            let own = calls.get(&id).is_some_and(|c| c.edit);
                            if own && !failed && !allowed.lock().unwrap_or_else(|e| e.into_inner()).contains(&id) {
                                return Err(outside(acp::who(&session.options.kind)));
                            }
                            let mut content = update["rawOutput"]["result"]["content"].as_array().into_iter().flatten().filter_map(|c| c["text"].as_str()).collect::<Vec<_>>().join("\n");
                            if content.is_empty() {
                                content = update["content"].as_array().into_iter().flatten().filter_map(|c| c["content"]["text"].as_str()).collect::<Vec<_>>().join("\n");
                            }
                            if content.is_empty() {
                                content = if failed { "não permitido".into() } else { "(vazio)".into() };
                            }
                            let result = ToolResult { tool_use_id: id, content, is_error: failed };
                            self.keep(turn, vec![said("user", Block { tool_result: Some(result), ..Default::default() })])?;
                            if open.is_empty() {
                                (self.report)(Report::Tool(None));
                            }
                        }
                        _ => {}
                    }
                }
                Some("session/request_permission") => {
                    let id = message["params"]["toolCall"]["toolCallId"].as_str().unwrap_or_default();
                    if gemini {
                        // Our tools ask their own card when they run.
                        let wanted = if calls.contains_key(id) && !self.stop.load(Ordering::SeqCst) { "allow_once" } else { "reject_once" };
                        let chosen = message["params"]["options"].as_array().into_iter().flatten().find(|o| o["kind"] == wanted).map(|o| o["optionId"].clone());
                        let outcome = chosen.map_or_else(|| json!({"outcome": "cancelled"}), |id| json!({"outcome": "selected", "optionId": id}));
                        session.line.send(json!({"id": message["id"], "result": {"outcome": outcome}}))?;
                        continue;
                    }
                    let call = calls.get(id).map(|c| (id.to_string(), c.clone()));
                    self.decide(session, message["id"].clone(), call, allowed.clone(), &message["params"]["options"]);
                }
                Some(_) if !message["id"].is_null() => {
                    session.line.send(json!({"id": message["id"], "error": {"code": -32601, "message": "not supported"}}))?;
                }
                Some(_) => {}
            }
        }
    }

    /// Answers a request for permission, from a thread: the card may wait and
    /// the turn goes on being heard. The program waits here as long as it
    /// takes, which it would not do inside a tool.
    fn decide(&self, session: &Session, request: Value, call: Option<(String, Call)>, approved: Arc<Mutex<HashSet<String>>>, options: &Value) {
        let option = |kind: &str| options.as_array().into_iter().flatten().find(|o| o["kind"] == kind).map(|o| o["optionId"].clone());
        let (allow, refuse) = (option("allow_once"), option("reject_once"));
        let line = session.line.clone();
        let workdir = session.options.workdir.clone();
        let tools = session.options.tools.clone();
        let apps = session.options.apps.clone();
        let (home, agent, ask_user) = (self.home.clone(), self.agent.clone(), self.ask_user.clone());
        let (careful, from_user, stop, granted) = (self.careful.clone(), self.from_user.clone(), self.stop.clone(), self.granted.clone());
        let github = self.tools.github.clone();
        let (turns, turn) = (self.turns.clone(), self.turns.load(Ordering::SeqCst));
        thread::spawn(move || {
            let question = |tool: &str, input: &Value, card: permit::Card| {
                let (answer, heard) = mpsc::channel();
                ask_user(Pending { id: claude::uuid(), tool: tool.into(), input: input.clone(), workdir: workdir.clone(), card, answer });
                heard
            };
            let same_turn = || turns.load(Ordering::SeqCst) == turn;
            let (id, call) = call.unzip();
            let allowed = match call {
                // A tool of veronica: what it would ask is asked now, and the
                // answer is kept for when it runs.
                Some(Call { ours: Some((name, input)), .. }) if name == skills_install::TOOL => {
                    // Without a message of the user the tool refuses by itself.
                    if from_user.load(Ordering::SeqCst) {
                        let source = input["source"].as_str().unwrap_or_default();
                        let ready = skills_install::offer(&home, source, &github, &Default::default(), |shown| {
                            // The download may outlive the turn that asked.
                            let card = permit::Card { target: None, outside: false, always: false, app: None };
                            same_turn() && permit::wait(question(&name, &shown, card), &stop)
                        });
                        let mut granted = granted.lock().unwrap_or_else(|e| e.into_inner());
                        // Seen under the lock that the new turn clears it with.
                        if same_turn() {
                            granted.push(Grant { tool: name, input, yes: true, target: None, skill: Some(ready) });
                        }
                    }
                    same_turn()
                }
                // One that cannot be proposed says why when it runs.
                Some(Call { ours: Some((name, input)), .. }) if name == library::WRITE => {
                    if let Ok((shown, file)) = library::propose(&home, &input) {
                        let card = permit::Card { target: Some(file), outside: false, always: false, app: None };
                        let yes = permit::wait(question(&name, &shown, card), &stop);
                        let mut granted = granted.lock().unwrap_or_else(|e| e.into_inner());
                        if same_turn() {
                            granted.push(Grant { tool: name, input: shown, yes, target: None, skill: None });
                        }
                    }
                    same_turn()
                }
                // One that cannot be prepared says why when it runs.
                Some(Call { ours: Some((name, input)), .. }) if name == workflows::SAVE => {
                    if from_user.load(Ordering::SeqCst) {
                        if let Ok(shown) = workflows::prepare(&home, &input) {
                            let card = permit::Card { target: None, outside: false, always: false, app: None };
                            let yes = permit::wait(question(&name, &shown, card), &stop);
                            let mut granted = granted.lock().unwrap_or_else(|e| e.into_inner());
                            if same_turn() {
                                granted.push(Grant { tool: name, input: shown, yes, target: None, skill: None });
                            }
                        }
                    }
                    same_turn()
                }
                Some(Call { ours: Some((name, mut input)), .. }) => {
                    let card = if admin::NAMES.contains(&name.as_str()) {
                        (!admin::reads(&name) && from_user.load(Ordering::SeqCst))
                            .then(|| admin::prepare(&home, &name, &input).ok())
                            .flatten()
                            .map(|prepared| {
                                input = prepared;
                                if let Some(note) = admin::note(&home, &name, &input) {
                                    input["aviso"] = note.into();
                                }
                                permit::Card { target: None, outside: false, always: false, app: None }
                            })
                    } else if name == ask::TOOL || name == ui::TOOL {
                        None
                    } else if let Some(app) = apps.iter().find(|a| a.name == name) {
                        permit::app_card_for(&home, &agent, &name, app.read_only)
                    } else {
                        if name == background::START {
                            input["minutes"] = background::minutes(&input["minutes"]).into();
                        }
                        // None for one that cannot run: it says why when it does.
                        let source = if notes::IN_FOLDER.contains(&name.as_str()) { notes::prepare(&home, &workdir, &name, &mut input).ok() } else { Some(false) };
                        source.and_then(|source| permit::card_for(&home, &agent, &workdir, source || careful.load(Ordering::SeqCst), &name, &input))
                    };
                    if let Some(card) = card {
                        let target = card.target.clone();
                        let yes = permit::wait(question(&name, &input, card), &stop);
                        granted.lock().unwrap_or_else(|e| e.into_inner()).push(Grant { tool: name, input, yes, target, skill: None });
                    }
                    true
                }
                // An edit of its own: it goes through the gate of the files.
                Some(Call { edits, .. }) => {
                    // Each file asks for the tool that would do it; removing
                    // one is for who writes files.
                    let has = |name: &str| tools.iter().any(|t| t == if name == "delete_file" { "write_file" } else { name });
                    !stop.load(Ordering::SeqCst)
                        && !edits.is_empty()
                        && edits.iter().all(|(name, _)| has(name))
                        && edits.iter().all(|(name, input)| {
                            let caller = permit::Caller { home: &home, agent: &agent, workdir: &workdir, careful: careful.load(Ordering::SeqCst), stop: &stop };
                            permit::run(caller, name, input, &question, || Some(Ok("edição permitida".into()))).is_ok()
                        })
                }
                None => false,
            };
            // Stopped meanwhile: nothing more runs.
            let allowed = allowed && !stop.load(Ordering::SeqCst);
            // Before the answer: the program may finish the call at once.
            if let Some(id) = id.filter(|_| allowed) {
                approved.lock().unwrap_or_else(|e| e.into_inner()).insert(id);
            }
            let chosen = if allowed { allow } else { refuse };
            let outcome = chosen.map_or_else(|| json!({"outcome": "cancelled"}), |id| json!({"outcome": "selected", "optionId": id}));
            let _ = line.send(json!({"id": request, "result": {"outcome": outcome}}));
        });
    }
}
