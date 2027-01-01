//! The engine of the app: lines of the protocol in, lines out. What the Go
//! server does, over a database of its own.
mod accounts;
mod again;
mod answers;
mod acp;
mod admin;
mod agents;
pub mod apps;
mod apps_accounts;
mod apps_cli;
mod apps_servers;
mod apps_stdio;
#[cfg(test)]
mod apps_fake;
mod apps_mcp;
mod apps_oauth;
mod archive;
mod ask;
mod background;
mod boards;
mod call;
mod calling;
mod chat;
mod claude;
pub mod code;
mod db;
mod draft;
mod edit;
mod entries;
mod events;
mod files;
mod floor;
pub mod home;
pub mod place;
mod library;
mod limits;
mod listed;
mod marks;
mod mcp;
mod memory;
mod model;
mod mouth;
mod notes;
mod permit;
mod process;
mod rooms;
mod schedule;
mod providers;
mod session;
mod skills;
mod skills_github;
mod skills_install;
mod tasks;
mod team;
mod terminal;
mod threads;
mod tools;
mod ui;
mod usage;
mod wire;
pub mod ear;
pub mod voice;
mod workflow_walk;
mod workflows;

use std::collections::HashMap;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::Ordering;
use std::sync::mpsc::{self, Sender};
use std::thread::{self, JoinHandle};

use serde::Deserialize;
use serde_json::{json, Value};

use std::time::Instant;
use chat::{Aside, AskUser, End, Live, Pending, Report, TeamCall};
use base64::prelude::{Engine as _, BASE64_STANDARD};
use process::Control;
pub use providers::Tools;
pub use skills_github::Bases as GitHub;

/// The version of the messages.
const PROTOCOL: u32 = 1;
const MAX_REQUEST: usize = 4 << 20;
/// Of attachment.add: 10 MB of a file in base64, and what goes around it.
const MAX_UPLOAD: usize = 15 << 20;
/// How long a new conversation waits for its agent to be free.
const NEW_CHAT_WAIT: std::time::Duration = std::time::Duration::from_secs(600);
const SLOW: &[&str] = &["code.status", "code.view", "code.diff", "code.file", "code.folder", "code.save", "code.branches", "code.switch", "code.branch", "code.commit", "code.push", "code.pull", "code.open", "provider.install", "provider.updates", "account.check", "account.login", "account.usage", "skill.inspect", "app.connect", "app.save", "draft.refine", "draft.suggest", "draft.starters", "voice.install", "voice.transcribe", "call.check", "call.key", "call.voices", "call.sample", "call.hear", "call.install"];

/// What the Go engine does and this one does not yet.
const LATER: &[&str] = &[
    
];

#[derive(Deserialize)]
struct Request {
    #[serde(default)]
    id: u64,
    #[serde(default)]
    method: String,
    #[serde(default)]
    params: Value,
}

const BUSY_CHANNEL: &str = "há agentes trabalhando no grupo; espere ou pare antes";

enum Event {
    Line(String),
    /// From work that runs aside: a message, or the end of a request.
    Say(Value),
    Done { id: u64, job: String, result: Result<Option<Value>, String> },
    /// From the conversation of an agent.
    Chat(String, Report),
    /// A team tool called by the claude of an agent.
    Team { from: String, name: String, input: Value, answer: Sender<Result<String, String>> },
    /// The lead of a group said who answers.
    Routed { room: String, message: String, epoch: u64, out: Result<String, String> },
    /// A call of a tool that waits for the user.
    Permit { from: String, pending: Pending },
    /// A command left running ended.
    Ran(background::Ran),
    /// The model said whether the rule of a condition of a workflow holds.
    Judged { run: String, node: String, out: Result<String, String> },
    /// The clock of the workflows that run by the hour.
    Tick,
    Close,
}

/// How often the schedules are looked at; the smallest gap taken is 15 minutes.
const TICK: std::time::Duration = std::time::Duration::from_secs(30);

/// The engine, on a thread of its own: nothing it reads holds the window.
pub struct Engine {
    say: Sender<Event>,
    thread: JoinHandle<()>,
}

impl Engine {
    pub fn start(home: PathBuf, version: String, on_line: impl FnMut(String) + Send + 'static) -> Engine {
        Engine::start_with(home, version, Tools::from_env(), on_line)
    }

    /// With the providers' programs somewhere else.
    pub fn start_with(home: PathBuf, version: String, tools: Tools, on_line: impl FnMut(String) + Send + 'static) -> Engine {
        let (say, heard) = mpsc::channel::<Event>();
        let back = say.clone();
        let thread = thread::spawn(move || {
            let mut server = Server {
                home,
                out: Box::new(on_line),
                sent: Sent::default(),
                watch: None,
                room: None,
                rooms: Default::default(),
                thread: None,
                task: None,
                board: None,
                workflow: None,
                run: None,
                flows: Default::default(),
                tasks: Default::default(),
                tools,
                back,
                jobs: HashMap::new(),
                unasked: 0,
                unheard: None,
                chats: HashMap::new(),
                fields: Vec::new(),
                team: Default::default(),
                new_chats: Default::default(),
                background: Default::default(),
                terminals: terminal::Terminals::new(),
                call: None,
            };
            // What was working when the app closed is told, not run again.
            let recovered = answers::recover(&server.home).and_then(|()| tasks::recover(&server.home)).and_then(|()| background::recover(&server.home)).and_then(|()| workflows::recover(&server.home));
            let restored = server.restore_team();
            server.write(&json!({"type": "hello", "protocol": PROTOCOL, "version": version}));
            if let Err(why) = recovered {
                server.write(&json!({"type": "provider", "kind": "team", "line": why}));
            }
            if let Err(why) = restored {
                server.write(&json!({"type": "provider", "kind": "team", "line": why}));
            }
            // The steps that waited for their turn go on.
            server.dispatch();
            server.push();
            // The window may be closed: the clock does not depend on it. It
            // ends by itself once no one hears it.
            let clock = server.back.clone();
            thread::spawn(move || {
                while clock.send(Event::Tick).is_ok() {
                    thread::sleep(TICK);
                }
            });
            for event in heard {
                match event {
                    Event::Line(line) => server.hear(&line),
                    Event::Say(message) => server.write(&message),
                    Event::Done { id, job, result } => {
                        server.jobs.remove(&job);
                        // Nobody waits for it: get_call tells how it ended.
                        if let Some(why) = result.as_ref().err().filter(|why| id == 0 && *why != "login cancelado" && *why != "cancelado") {
                            server.unheard = Some(why.clone());
                        }
                        server.push();
                        server.respond(id, result);
                    }
                    Event::Chat(path, report) => server.hear_chat(&path, report),
                    // It asks ElevenLabs for the voices: not on this thread.
                    Event::Team { from, name, answer, .. } if name == "get_call" && from == agents::BUILTIN => server.report_call(answer),
                    Event::Team { from, name, input, answer } => {
                        let _ = answer.send(server.hear_team(&from, &name, &input));
                    }
                    Event::Permit { from, pending } => server.hear_permit(&from, pending),
                    Event::Routed { room, message, epoch, out } => {
                        let next = server.rooms.routed(&server.home, &room, &message, epoch, out);
                        server.run_rooms(next);
                        server.push();
                    }
                    Event::Ran(ran) => {
                        let agent_report = server.background.ended(&server.home, ran);
                        if let Err(why) = agent_report {
                            server.write(&json!({"type": "provider", "kind": "team", "line": why}));
                        }
                        server.dispatch();
                        server.look_away();
                        server.push();
                    }
                    Event::Judged { run, node, out } => {
                        let next = workflows::judged(&server.home, &run, &node, out);
                        server.run_flows(next);
                        server.dispatch();
                        server.push();
                    }
                    Event::Tick => server.tick(),
                    Event::Close => break,
                }
                server.call_watch();
            }
            // Before the turns are cut: what runs is kept as running.
            server.keep_team();
            server.close_threads();
            server.rooms.close(&server.home);
            server.close_chats();
            server.background.close();
            server.stop_jobs();
            drop(std::mem::take(&mut server.terminals));
        });
        Engine { say, thread }
    }

    pub fn send(&self, line: String) {
        let _ = self.say.send(Event::Line(line));
    }

    pub fn close(self) {
        let _ = self.say.send(Event::Close);
        let _ = self.thread.join();
    }
}

struct Server {
    home: PathBuf,
    out: Box<dyn FnMut(String) + Send>,
    sent: Sent,
    watch: Option<Watched>,
    /// The open group.
    room: Option<String>,
    rooms: rooms::Rooms,
    /// The open thread.
    thread: Option<String>,
    /// The task open beside the chat.
    task: Option<String>,
    /// The board open on the screen.
    board: Option<String>,
    /// The workflow open on the screen.
    workflow: Option<String>,
    /// The run of a workflow open on the screen.
    run: Option<String>,
    flows: workflows::Workflows,
    tasks: tasks::Tasks,
    tools: Tools,
    back: Sender<Event>,
    /// What runs aside, by what it is about: one at a time for each.
    jobs: HashMap<String, (Control, JoinHandle<()>)>,
    /// Jobs the engine started by itself, for their names.
    unasked: u64,
    /// Why the last of those failed.
    unheard: Option<String>,
    /// The agents that talked in this run of the app.
    chats: HashMap<String, Live>,
    /// What the next response says about each field of a form.
    fields: Vec<(&'static str, String)>,
    team: team::Team,
    /// The new conversations asked and not opened yet: summary and when.
    new_chats: std::collections::HashMap<String, (String, Instant)>,
    background: background::Background,
    terminals: terminal::Terminals,
    /// The call that is on: one at a time.
    call: Option<calling::Call>,
}

fn shown_permit(p: &Pending) -> Value {
    json!({"id": p.id, "tool": p.tool, "input": p.input, "always": p.card.always, "folder": p.workdir, "target": p.card.target, "outside": p.card.outside, "app": p.card.app})
}

/// The messages that go whole, as last sent.
#[derive(Default)]
struct Sent {
    jobs: String,
    agents: String,
    threads: String,
    thread: String,
    marks: String,
    answers: String,
    room: String,
    tasks: String,
    task: String,
    boards: String,
    board: String,
    workflows: String,
    workflow: String,
    run: String,
    /// The revision of the boards the two above were read at; empty: read again.
    revision: String,
    /// The messages between agents as last written to the database.
    team: String,
}

/// The open conversation and what of it was sent.
struct Watched {
    path: String,
    /// What was saved before this run of the app.
    history: Vec<Value>,
    lines: Vec<String>,
    /// State, error, question and activity; empty: nothing was sent.
    head: String,
}

fn changed(out: &mut Box<dyn FnMut(String) + Send>, last: &mut String, message: Value) {
    let message = message.to_string();
    if message != *last {
        last.clone_from(&message);
        out(message);
    }
}

impl Server {
    fn write(&mut self, message: &Value) {
        (self.out)(message.to_string());
    }

    /// Sends what changed since the last time.
    fn push(&mut self) {
        self.keep_team();
        let accounts = accounts::load(&self.home);
        let loaded = agents::load(&self.home, &accounts);
        let chats = &self.chats;
        let asked = session::waiting_answer(&self.home);
        let asking: std::collections::HashSet<&str> = self
            .chats
            .iter()
            .filter(|(key, c)| c.permit.is_some() && (threads::split(key).is_some() || tasks::split(key).is_some()))
            .map(|(key, _)| rooms::agent_of(key))
            .collect();
        let agents = wire::agents(&loaded, &accounts, self.group_list(), |path| match chats.get(path) {
            Some(c) if !asking.contains(path) => wire::Running { state: c.shown_state(), task: &c.task, last: &c.last, last_at: &c.last_at },
            Some(c) => wire::Running { state: "esperando você", task: &c.task, last: &c.last, last_at: &c.last_at },
            None => wire::Running { state: if asked.contains(path) || asking.contains(path) { "esperando você" } else { "parado" }, ..Default::default() },
        });
        let commands = background::list(&self.home);
        let mut agents = agents;
        for row in agents["agents"].as_array_mut().into_iter().flatten() {
            let running = self.background.running(row["path"].as_str().unwrap_or_default());
            if running > 0 {
                row["commands"] = running.into();
            }
        }
        changed(&mut self.out, &mut self.sent.agents, agents);
        // Nothing to say until there is a command.
        if !self.sent.jobs.is_empty() || !commands.is_empty() {
            changed(&mut self.out, &mut self.sent.jobs, json!({"type": "jobs", "jobs": commands}));
        }
        self.push_conversation();
        if let Some(path) = self.watch.as_ref().map(|w| w.path.clone()) {
            let list: Vec<Value> = answers::list(&self.home, &path).into_iter().map(|(at, a)| json!({"at": at, "emoji": a["emoji"]})).collect();
            // Nothing to say until there is one.
            if !self.sent.answers.is_empty() || !list.is_empty() {
                changed(&mut self.out, &mut self.sent.answers, json!({"type": "answers", "path": path, "answers": list}));
            }
        }
        if let Some(view) = self.room_view() {
            changed(&mut self.out, &mut self.sent.room, view);
        }
        let chats = &self.chats;
        let state = |key: &str| chats.get(key).map_or((false, false, ""), |c| (c.working(), c.permit.is_some(), c.shown_state()));
        changed(&mut self.out, &mut self.sent.threads, threads::list(&self.home, state));
        if let Some(view) = self.thread_view() {
            changed(&mut self.out, &mut self.sent.thread, view);
        }
        let chats = &self.chats;
        let asks = |key: &str| chats.get(key).is_some_and(|c| c.permit.is_some());
        let list = tasks::list(&self.home, asks);
        // Nothing to say until there is a task.
        if !self.sent.tasks.is_empty() || list["tasks"].as_array().is_some_and(|t| !t.is_empty()) {
            changed(&mut self.out, &mut self.sent.tasks, list);
        }
        if let Some(view) = self.task.as_deref().and_then(|id| tasks::view(&self.home, id)) {
            changed(&mut self.out, &mut self.sent.task, view);
        }
        self.push_boards();
        self.push_workflows();
        changed(&mut self.out, &mut self.sent.marks, marks::all(&self.home));
    }

    /// Sends the boards and the open one, read only after a change.
    fn push_boards(&mut self) {
        let Some(revision) = boards::revision(&self.home).filter(|r| *r != self.sent.revision) else { return };
        let Some(list) = boards::list(&self.home) else { return };
        // Nothing to say until there is a board.
        if !self.sent.boards.is_empty() || list["boards"].as_array().is_some_and(|b| !b.is_empty()) {
            changed(&mut self.out, &mut self.sent.boards, list);
        }
        if let Some(view) = self.board.as_deref().and_then(|id| boards::view(&self.home, id)) {
            changed(&mut self.out, &mut self.sent.board, view);
        }
        self.sent.revision = revision;
    }

    /// Sends the workflows, the open one and the open run.
    fn push_workflows(&mut self) {
        let chats = &self.chats;
        let home = &self.home;
        // What the agent, or a task of it, waits for the user to say.
        let asking = |agent: &str| {
            chats.iter().any(|(key, c)| c.permit.is_some() && (key == agent || tasks::split(key).is_some_and(|(_, of)| of == agent)))
                || chats.get(agent).map_or_else(|| ask::load(home, agent).is_some(), |c| c.question.is_some())
        };
        let Some(list) = workflows::list(home, asking) else { return };
        // Nothing to say until there is a workflow.
        if !self.sent.workflows.is_empty() || list["workflows"].as_array().is_some_and(|w| !w.is_empty()) {
            changed(&mut self.out, &mut self.sent.workflows, list);
        }
        if let Some(view) = self.workflow.as_deref().and_then(|id| workflows::view(home, id, asking)) {
            changed(&mut self.out, &mut self.sent.workflow, view);
        }
        if let Some(view) = self.run.as_deref().and_then(|id| workflows::run_view(home, id, asking)) {
            changed(&mut self.out, &mut self.sent.run, view);
        }
    }

    /// Sends what changed of the open conversation.
    fn push_conversation(&mut self) {
        let Some(w) = self.watch.as_mut() else { return };
        let live = self.chats.get(&w.path);
        // With nothing running, only what was never read is left to show.
        let lines = live.map_or_else(|| chat::unsent(session::queued(&self.home, &w.path)), Live::lines);
        let question = match live {
            Some(c) => c.question.clone(),
            None => ask::load(&self.home, &w.path),
        };
        let state = live.map_or(if question.is_some() { "esperando você" } else { "parado" }, Live::shown_state);
        let mut c = json!({"type": "conversation", "path": w.path, "state": state});
        let held = self.team.held_with(&w.path);
        if !held.is_empty() {
            c["held"] = held.into();
        }
        // What its tasks wait to do is asked here, with the task's name.
        let mut asked: Vec<Value> = self
            .chats
            .iter()
            .filter_map(|(key, chat)| {
                let (id, _) = tasks::split(key).filter(|(_, agent)| *agent == w.path)?;
                let mut shown = shown_permit(chat.permit.as_ref()?);
                (shown["task"], shown["path"]) = (tasks::title(&self.home, id).into(), key.clone().into());
                Some(shown)
            })
            .collect();
        asked.sort_by_key(|p| p["path"].to_string());
        if !asked.is_empty() {
            c["taskPermits"] = asked.into();
        }
        let notes = memory::count(&self.home, &w.path);
        if notes > 0 {
            c["notes"] = notes.into();
        }
        if let Some(p) = live.and_then(|c| c.permit.as_ref()) {
            c["permit"] = shown_permit(p);
        }
        match question {
            Some(ask::Asked::Questions(questions)) => c["question"] = json!({ "questions": questions }),
            Some(ask::Asked::Form(form)) => c["form"] = json!(form),
            None => {}
        }
        if let Some(live) = live.filter(|c| c.working()) {
            c["activity"] = live.activity();
        }
        let head = c.to_string();
        // First time, or lines went away: everything again.
        let reset = w.head.is_empty() || lines.len() < w.lines.len();
        if reset {
            c["reset"] = true.into();
            w.lines.clear();
            if !w.history.is_empty() {
                c["history"] = w.history.clone().into();
            }
        }
        let mut new = Vec::new();
        for (i, mut line) in lines.into_iter().enumerate() {
            line["index"] = i.into();
            let text = line.to_string();
            match w.lines.get_mut(i) {
                Some(sent) if *sent == text => continue,
                Some(sent) => *sent = text,
                None => w.lines.push(text),
            }
            new.push(line);
        }
        if !reset && new.is_empty() && head == w.head {
            return;
        }
        if !new.is_empty() {
            c["lines"] = new.into();
        }
        w.head = head;
        self.write(&c);
    }

    fn hear_chat(&mut self, path: &str, report: Report) {
        self.hear_call(path, &report);
        let Some(chat) = self.chats.get_mut(path) else { return };
        // What the group does next, once this conversation is at rest.
        let mut next = None;
        let mut unsaved = None;
        let mut reported = None;
        let mut flowed = None;
        if let (Report::End(end, _), Some(_)) = (&report, tasks::split(path)) {
            let careful = chat.careful.load(Ordering::SeqCst);
            let said = chat.said.clone();
            let end = match end {
                End::Done(_) => Ok(said.as_str()),
                End::Failed => Err(chat.failed.as_str()),
                End::Stopped => Err("foi interrompida"),
            };
            reported = Some(self.tasks.ended(&self.home, path, end, careful));
            chat.said.clear();
        }
        // A message of the user begins to be worked on.
        let begins = |m: &session::Message| {
            let text = m.blocks.iter().flatten().find(|b| b.tool_result.is_none() && !b.text.is_empty())?.text.as_str();
            (m.role == "user" && !entries::is_delivery(text)).then(|| m.at.clone())
        };
        if let Some((id, agent)) = threads::split(path) {
            let conv = format!("thread:{id}");
            match &report {
                Report::Message(m) if begins(m).is_some() => {
                    if let Some(at) = threads::last_asked(&self.home, id) {
                        answers::seen(&self.home, &conv, &at, agent);
                    }
                }
                Report::End(End::Done(Some(_)), _) => answers::settle(&self.home, &conv, agent, None, answers::Outcome::Asked),
                Report::End(End::Done(None), _) => answers::settle(&self.home, &conv, agent, None, answers::Outcome::Answered(&chat.said)),
                Report::End(..) => answers::settle(&self.home, &conv, agent, None, answers::Outcome::None),
                _ => {}
            }
        } else if rooms::split(path).is_none() && tasks::split(path).is_none() {
            if let Report::Message(m) = &report {
                if let Some(at) = begins(m) {
                    answers::seen(&self.home, path, &at, path);
                    chat.asked.push(at);
                }
            }
        }
        if let Some((id, _)) = threads::split(path) {
            let keep = |kind: &str, text: &str| threads::add(&self.home, id, kind, text);
            let kept = match &report {
                Report::Message(m) if m.role == "assistant" => {
                    let blocks = m.blocks.iter().flatten().filter(|b| !b.text.trim().is_empty());
                    { blocks }.try_for_each(|b| keep("agent", &b.text))
                }
                Report::End(End::Done(_), _) if chat.said.is_empty() => keep("error", threads::SILENT),
                Report::End(End::Failed, _) => keep("error", &chat.failed),
                Report::End(End::Stopped, _) => keep("error", threads::INTERRUPTED),
                _ => Ok(()),
            };
            if matches!(report, Report::End(..)) {
                chat.said.clear();
            }
            unsaved = kept.err();
        }
        if let (Report::End(end, delivery), None, None) = (&report, threads::split(path), tasks::split(path)) {
            let step = match end {
                End::Done(Some(_)) => workflows::Ended::Asked,
                End::Done(None) => workflows::Ended::Answer(&chat.said),
                End::Failed => workflows::Ended::Failed(&chat.failed),
                End::Stopped => workflows::Ended::Stopped,
            };
            let end = match end {
                End::Done(Some(_)) => None,
                End::Done(None) => Some(Ok(chat.said.as_str())),
                End::Failed => Some(Err(chat.failed.as_str())),
                // Who stopped it has already dealt with what it owed.
                End::Stopped => Some(Err("foi interrompido")),
            };
            let careful = chat.careful.load(Ordering::SeqCst) || !permit::free(&self.home, rooms::agent_of(path));
            if rooms::split(path).is_some() {
                // One that stopped to ask the user has no answer: it failed.
                let end = end.unwrap_or(Err("parou para perguntar ao usuário"));
                next = Some(self.rooms.ended(&self.home, path, end, careful));
                chat.said.clear();
            } else {
                // With tasks or commands of its own still to report, the colleague waits.
                let pending = || self.background.running(path) > 0 || tasks::working(&self.home).iter().any(|a| a == path);
                let waits = pending() || self.team.awaits(path);
                let asked = std::mem::take(&mut chat.asked);
                let outcome = || match end {
                    None => answers::Outcome::Asked,
                    Some(Ok(text)) => answers::Outcome::Answered(text),
                    Some(Err(_)) => answers::Outcome::None,
                };
                if !waits {
                    answers::settle(&self.home, path, path, None, outcome());
                } else if !matches!(end, Some(Ok(_))) {
                    // The messages before still wait; an answer waits with them.
                    asked.iter().for_each(|at| answers::settle(&self.home, path, path, Some(at), outcome()));
                }
                flowed = Some(self.flows.ended(&self.home, path, *delivery, step, careful, waits));
                let end = end.filter(|_| !(self.team.owes(path) && pending()));
                self.team.ended(path, *delivery, end, careful);
                chat.said.clear();
            }
        }
        let ended = matches!(report, Report::End(..));
        // Text comes in many pieces: only the conversation changes.
        let text = matches!(report, Report::Text(_) | Report::Thought(_) | Report::Tool(_));
        chat.heard(report);
        if ended {
            self.new_chat(path);
        }
        if let Some(why) = unsaved {
            self.write(&json!({"type": "provider", "kind": "team", "line": why}));
        }
        if let Some(next) = next {
            self.run_rooms(next);
        }
        if let Some(reported) = reported {
            self.run_tasks(reported);
        }
        if let Some(flowed) = flowed {
            self.run_flows(flowed);
        }
        if text {
            self.push_conversation();
        } else {
            if ended {
                self.dispatch();
                // Its report may be held: no turn comes to end the wait.
                self.look_away();
            }
            self.push();
        }
    }

    /// What an agent waited for was stopped by the user, and no answer comes
    /// of it: nobody is on the message any more.
    fn look_away(&self) {
        let tasks = tasks::working(&self.home);
        let direct = |path: &str| rooms::split(path).is_none() && threads::split(path).is_none() && tasks::split(path).is_none();
        for (path, _) in self.chats.iter().filter(|(path, c)| direct(path) && !c.working()) {
            if self.background.running(path) == 0 && !tasks.contains(path) && !self.team.awaits(path) {
                answers::settle(&self.home, path, path, None, answers::Outcome::None);
            }
        }
    }

    fn note(&mut self, path: &str, text: String) {
        if let Some(chat) = self.chats.get_mut(path) {
            chat.heard(Report::Note("info", text));
        }
    }

    /// The groups, those with a member waiting for the user marked.
    fn group_list(&self) -> Vec<Value> {
        let mut groups = self.rooms.list(&self.home);
        for group in &mut groups {
            let asks = self.chats.iter().any(|(key, c)| c.permit.is_some() && rooms::split(key).is_some_and(|(name, _)| group["name"] == name));
            if asks {
                group["asking"] = true.into();
            }
        }
        groups
    }

    /// Runs what the tasks decided.
    fn run_tasks(&mut self, actions: Result<Vec<tasks::Action>, String>) {
        let actions = match actions {
            Ok(actions) => actions,
            Err(why) => return self.write(&json!({"type": "provider", "kind": "team", "line": why})),
        };
        for action in actions {
            match action {
                tasks::Action::Run { key, input, careful } => {
                    let chat = self.chat(&key);
                    *chat.aside.lock().unwrap_or_else(|e| e.into_inner()) = Some(Aside { system: tasks::SYSTEM.into(), tools: boards::NAMES.map(String::from).to_vec(), called: String::new() });
                    // What its conversation already read is not forgotten.
                    let careful = careful || chat.careful.load(Ordering::SeqCst) || session::careful(&self.home, &key);
                    self.set_careful(&key, careful);
                    self.chat(&key).deliver(input);
                }
                tasks::Action::Cancel(key) => {
                    if let Some(chat) = self.chats.get(&key).filter(|c| c.working()) {
                        chat.stop();
                    }
                }
            }
        }
    }

    fn post_in_thread(&mut self, id: &str, text: &str) -> Result<(), String> {
        let (agent, careful) = threads::find(&self.home, id).ok_or("a thread não existe mais")?;
        self.known(&agent)?;
        let key = threads::key(id, &agent);
        if self.chats.get(&key).is_some_and(Live::working) {
            return Err("o agente ainda está respondendo nesta thread".into());
        }
        let input = threads::post(&self.home, id, text)?;
        let chat = self.chat(&key);
        *chat.aside.lock().unwrap_or_else(|e| e.into_inner()) = Some(Aside { system: threads::SYSTEM.into(), tools: Vec::new(), called: text.into() });
        self.set_careful(&key, careful);
        self.chat(&key).deliver(input);
        Ok(())
    }

    /// The agent that wrote a message of `conv`, whether who reads it must
    /// ask, and whether it is the last word there.
    fn author(&mut self, conv: &str, said: &threads::Quote) -> Result<(String, bool, bool), String> {
        const GONE: &str = "a mensagem não está mais na conversa";
        if let Some(room) = conv.strip_prefix('#') {
            return self.rooms.author(&self.home, room, said)?.ok_or(GONE.into());
        }
        if let Some(id) = conv.strip_prefix("thread:") {
            let (agent, careful) = threads::find(&self.home, id).ok_or(GONE)?;
            return Ok((agent, careful, threads::ends_with(&self.home, id, &said.text)?));
        }
        self.known(conv)?;
        let messages = session::load(&self.home, conv)?;
        let texts: Vec<_> = messages.iter().flat_map(|m| m.blocks.iter().flatten().filter(|b| !b.text.trim().is_empty()).map(move |b| (m, b))).collect();
        let is = |m: &session::Message, b: &session::Block| m.role == "assistant" && b.text.trim() == said.text.trim();
        // What is not found may have been read anywhere.
        let careful = texts.iter().rev().find(|(m, b)| is(m, b)).is_none_or(|(m, _)| m.careful);
        let idle = self.chats.get(conv).map_or_else(|| ask::load(&self.home, conv).is_none(), |c| !c.working() && c.question.is_none());
        Ok((conv.into(), careful, idle && texts.last().is_some_and(|(m, b)| is(m, b))))
    }

    /// mark.set. A reaction to an agent also leaves a note in its memory, is
    /// told to it with the next message or, with `act`, is sent at once.
    fn mark(&mut self, params: &Value) -> Result<(), String> {
        let react = params["change"]["react"].as_str().unwrap_or_default();
        if react.is_empty() {
            return marks::set(&self.home, params, Default::default());
        }
        let conv = params["conv"].as_str().unwrap_or_default();
        let said: threads::Quote = serde_json::from_value(params["root"].clone()).unwrap_or_default();
        if let Some((note, author)) = marks::reacted(&self.home, params)? {
            marks::set(&self.home, params, Default::default())?;
            if let Some(note) = note {
                let agent = if author.is_empty() { self.author(conv, &said)?.0 } else { author };
                // The user may have deleted it already.
                let _ = memory::forget(&self.home, &agent, &note);
            }
            return Ok(());
        }
        let meaning = marks::meaning(react).ok_or("reação inválida")?;
        if said.kind != "text" || said.text.trim().is_empty() {
            return Err("só dá para reagir a uma mensagem do agente".into());
        }
        let (agent, careful, last) = self.author(conv, &said)?;
        let group = conv.strip_prefix('#');
        let mut reaction = marks::Reaction { author: if group.is_some() { agent.clone() } else { String::new() }, note: None, tell: true };
        if react == marks::NO || params["change"]["act"] == true {
            if react == marks::YES && !last {
                return Err("a conversa já andou: escreva a resposta".into());
            }
            let text = marks::order(react, params["change"]["reason"].as_str().unwrap_or_default(), &said.text, &reaction.author)?;
            match (group, conv.strip_prefix("thread:")) {
                (Some(name), _) => self.handle("channel.post", &json!({"name": name, "text": text}))?,
                (_, Some(id)) => self.handle("thread.post", &json!({"id": id, "text": text}))?,
                _ => self.handle("send", &json!({"path": conv, "text": text}))?,
            };
            reaction.tell = false;
        } else if marks::teaches(react) {
            let text = format!("O usuário reagiu com {react} ({meaning}) a esta resposta sua: \"{}\"", marks::excerpt(&said.text));
            let note = memory::praise(&self.home, &agent, text, react == marks::ALWAYS, careful);
            reaction.note = note.map_err(|why| format!("a reação não foi guardada na memória: {why}"))?;
        }
        let note = reaction.note.clone();
        marks::set(&self.home, params, reaction).inspect_err(|_| {
            if let Some(note) = note {
                let _ = memory::forget(&self.home, &agent, &note);
            }
        })
    }

    /// The open thread, with what waits for the user in it.
    fn thread_view(&self) -> Option<Value> {
        let mut view = threads::view(&self.home, self.thread.as_deref()?)?;
        let key = threads::key(view["id"].as_str()?, view["agent"].as_str()?);
        if let Some(chat) = self.chats.get(&key) {
            if chat.working() {
                view["working"] = true.into();
            }
            if let Some(pending) = &chat.permit {
                let mut shown = shown_permit(pending);
                shown["path"] = key.into();
                view["permit"] = shown;
            }
        }
        Some(view)
    }

    /// What was being answered in a thread is told there.
    fn close_threads(&mut self) {
        for (key, chat) in &self.chats {
            if let Some((id, _)) = threads::split(key).filter(|_| chat.working()) {
                // Nothing to say to a window that is closing.
                let _ = threads::add(&self.home, id, "error", threads::INTERRUPTED);
            }
        }
    }

    /// The open group, with what waits for the user in it.
    fn room_view(&mut self) -> Option<Value> {
        let name = self.room.clone()?;
        let mut view = self.rooms.view(&self.home, &name).ok()?;
        let mut permits: Vec<Value> = self
            .chats
            .iter()
            .filter_map(|(key, chat)| {
                let member = rooms::split(key).filter(|(group, _)| *group == name)?.1;
                let mut shown = shown_permit(chat.permit.as_ref()?);
                (shown["member"], shown["path"]) = (member.into(), key.clone().into());
                Some(shown)
            })
            .collect();
        permits.sort_by_key(|p| p["path"].to_string());
        if !permits.is_empty() {
            view["permits"] = permits.into();
        }
        Some(view)
    }

    /// Runs what a group decided.
    fn run_rooms(&mut self, actions: Result<Vec<rooms::Action>, String>) {
        let actions = match actions {
            Ok(actions) => actions,
            Err(why) => return self.write(&json!({"type": "provider", "kind": "team", "line": why})),
        };
        for action in actions {
            match action {
                rooms::Action::Run(turn) => {
                    let chat = self.chat(&turn.key);
                    *chat.aside.lock().unwrap_or_else(|e| e.into_inner()) = Some(Aside { system: turn.system, tools: turn.tools, called: turn.called });
                    self.set_careful(&turn.key, turn.careful);
                    self.voice_turn(&turn.key, &turn.origin, &turn.input);
                    self.chat(&turn.key).deliver(turn.input);
                }
                rooms::Action::Cancel(key) => {
                    if let Some(chat) = self.chats.get(&key).filter(|c| c.working()) {
                        chat.stop();
                    }
                }
                rooms::Action::Route { room, lead, input, message, epoch } => {
                    let options = chat::router(&self.home, &lead, &self.tools);
                    let back = self.back.clone();
                    let home = self.home.clone();
                    thread::spawn(move || {
                        let out = options.and_then(|(o, account)| {
                            let (said, spent) = claude::ask(&o, &input, std::time::Duration::from_secs(120))?;
                            usage::spend(&home, &lead, &account, usage::once(&spent));
                            Ok(said)
                        });
                        let _ = back.send(Event::Routed { room, message, epoch, out });
                    });
                }
            }
        }
    }

    fn hear_permit(&mut self, from: &str, pending: Pending) {
        // One that is no longer working was stopped: dropping it is a no.
        let Some(chat) = self.chats.get_mut(from).filter(|c| c.working()) else { return };
        chat.permit = Some(pending);
        self.dispatch();
        self.push_conversation();
        self.push();
    }

    /// permit and permit.remove.
    fn permit(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let path = params["path"].as_str().unwrap_or_default();
        let agent = rooms::agent_of(path);
        self.known(agent)?;
        let text = |key: &str| params[key].as_str().unwrap_or_default();
        if method == "permit.remove" {
            permit::remove(&self.home, agent, text("kind"), text("value"))?;
            return Ok(None);
        }
        let gone = "esse pedido de permissão já não está esperando";
        let chat = self.chats.get_mut(path).ok_or(gone)?;
        let pending = chat.permit.take_if(|p| p.id == params["id"].as_str().unwrap_or_default()).ok_or(gone)?;
        let yes = match text("answer") {
            "allow" => true,
            "always" => {
                permit::remember(&self.home, agent, &pending.workdir, &pending.tool, &pending.input)?;
                true
            }
            _ => false,
        };
        // Who stopped waiting hears nothing.
        let _ = pending.answer.send(yes);
        self.push_conversation();
        self.push();
        Ok(None)
    }

    fn set_careful(&mut self, path: &str, careful: bool) {
        // On at once, before the database is read.
        if careful {
            self.chat(path).careful.store(true, Ordering::SeqCst);
        }
        // Whoever gives the turn: a careful summary in the instructions asks.
        let careful = careful || session::carry_careful(&self.home, path);
        self.chat(path).careful.store(careful, Ordering::SeqCst);
        if let Err(why) = session::set_careful(&self.home, path, careful) {
            self.note(path, why);
        }
    }

    fn hear_team(&mut self, from: &str, name: &str, input: &Value) -> Result<String, String> {
        // Already allowed by the user, on the card.
        if name == skills_install::TOOL {
            return skills_install::install(&self.home, input);
        }
        if admin::NAMES.contains(&name) {
            return self.hear_admin(from, name, input);
        }
        if name == again::NEW_CHAT {
            let summary = input["summary"].as_str().unwrap_or_default().to_string();
            self.new_chats.insert(from.into(), (summary, Instant::now()));
            return Ok("conversa nova marcada: ela abre quando este turno terminar e você estiver livre, com o seu resumo no início. Termine o turno agora com a sua resposta ao usuário; não continue o trabalho neste turno.".into());
        }
        if name == team::CAREFUL {
            self.set_careful(from, true);
            return Ok(String::new());
        }
        if name == team::OWES {
            // A step of a workflow waits for the answer too.
            let waited = self.team.owes(from) || workflows::busy(&self.home).iter().any(|a| a == from);
            return Ok(if waited { "sim".into() } else { String::new() });
        }
        if name == background::START {
            let careful = self.chats.get(from).is_some_and(|c| c.careful.load(Ordering::SeqCst));
            let back = self.back.clone();
            let done = self.background.start(&self.home, from, input, careful, move |ran| {
                let _ = back.send(Event::Ran(ran));
            });
            self.push();
            return done;
        }
        if name == background::STOP {
            let done = self.background.cancel(&self.home, from, input);
            self.push();
            return done;
        }
        if tasks::NAMES.contains(&name) {
            let careful = self.chats.get(from).is_some_and(|c| c.careful.load(Ordering::SeqCst));
            let (said, next) = self.tasks.call(&self.home, from, name, input, careful);
            self.run_tasks(Ok(next));
            self.push();
            return said;
        }
        if memory::NAMES.contains(&name) {
            let flag = |of: fn(&Live) -> bool| self.chats.get(from).is_some_and(of);
            let from_user = flag(|c| c.from_user.load(Ordering::SeqCst));
            let careful = flag(|c| c.careful.load(Ordering::SeqCst));
            let done = memory::call(&self.home, from, name, input, from_user, careful)?;
            // Before the answer goes back: what it read is in the turn.
            if done.careful {
                self.set_careful(from, true);
            }
            if let Some(notice) = done.notice {
                self.note(from, notice);
                self.push();
            }
            return Ok(done.said);
        }
        if workflows::TOOLS.contains(&name) {
            let done = workflows::call(&self.home, name, input);
            self.push();
            return done;
        }
        if boards::NAMES.contains(&name) {
            let careful = self.chats.get(from).is_some_and(|c| c.careful.load(Ordering::SeqCst));
            let done = boards::call(&self.home, from, name, input, careful)?;
            // Before the answer goes back: what it read is in the turn.
            if done.careful {
                // The task's row first: it is what is left of a turn that is cut.
                if let Some((id, _)) = tasks::split(from) {
                    tasks::mark_careful(&self.home, id)?;
                }
                self.set_careful(from, true);
            }
            self.push();
            return Ok(done.said);
        }
        if rooms::NAMES.contains(&name) {
            let careful = self.chats.get(from).is_some_and(|c| c.careful.load(Ordering::SeqCst));
            let (said, next, tainted) = self.rooms.call(&self.home, from, name, input, careful);
            // Before the answer goes back: what it read is in the turn.
            if tainted {
                self.set_careful(from, true);
            }
            self.run_rooms(Ok(next));
            self.push();
            return said;
        }
        let careful = self.chats.get(from).is_some_and(|c| c.careful.load(Ordering::SeqCst)) || !permit::free(&self.home, from);
        let (said, notice) = self.team.call(&self.home, from, name, input, careful);
        if let Some(notice) = notice {
            self.note(from, notice);
        }
        for path in self.team.take_cancelled() {
            if let Some(chat) = self.chats.get(&path).filter(|c| c.working()) {
                chat.stop();
            }
        }
        self.dispatch();
        self.push();
        said
    }

    /// Starts what the colleagues asked, as far as there is room.
    fn dispatch(&mut self) {
        self.deliver_reports();
        let max = team::agents_at_once(&self.home);
        // Who waits for the user takes no one's place.
        // Nor do the tasks of an agent: they have their own limit.
        while self.chats.iter().filter(|(key, c)| c.working() && c.permit.is_none() && tasks::split(key).is_none()).count() < max {
            let (chats, home) = (&self.chats, &self.home);
            // One with tasks to report takes no colleague's message: its answer
            // would be mixed with theirs.
            let mut blocked = tasks::working(home);
            let team = &self.team;
            blocked.extend(chats.keys().filter(|path| team.owes(path) && self.background.running(path) > 0).cloned());
            let free = |path: &str| {
                !blocked.iter().any(|a| a == path)
                    && match chats.get(path) {
                        Some(c) => !c.working() && c.question.is_none(),
                        None => ask::load(home, path).is_none(),
                    }
            };
            // A step of a workflow goes before the colleagues. It waits for an
            // agent with nothing of its own to report or to answer.
            let steps = workflows::busy(home);
            let background = &self.background;
            let for_step = |path: &str| free(path) && background.running(path) == 0 && !team.owes(path) && !team.awaits(path);
            if let Some(step) = workflows::next_delivery(home, for_step) {
                self.run_step(step);
                continue;
            }
            // Who is on a step takes no request: its answer would be the step's.
            self.team.on_step = steps;
            let Some(delivery) = self.team.next(free) else { break };
            // A colleague never sets off what waited for the user: it goes
            // to the conversation, unread.
            if !self.chats.contains_key(&delivery.to) {
                if let Err(why) = chat::shelve(&self.home, &delivery.to) {
                    self.team.forget(&delivery.to);
                    self.note(&delivery.to, why);
                    continue;
                }
            }
            let careful = self.careful_of_step(&delivery.to, delivery.careful);
            self.set_careful(&delivery.to, careful);
            self.chat(&delivery.to).deliver(delivery.text);
        }
    }

    /// Whether a delivery to `agent` asks before acting: during a step of a
    /// workflow none lowers what the step or its chat already does.
    fn careful_of_step(&mut self, agent: &str, delivery: bool) -> bool {
        match workflows::careful(&self.home, agent) {
            Some(step) => delivery || step || self.chat(agent).careful.load(Ordering::SeqCst),
            None => delivery,
        }
    }

    /// Gives the chat of the agent its step of a workflow.
    fn run_step(&mut self, step: workflows::Delivery) {
        // As for a colleague, what waited for the user is not set off.
        if !self.chats.contains_key(&step.agent) {
            if let Err(why) = chat::shelve(&self.home, &step.agent) {
                let ended = self.flows.ended(&self.home, &step.agent, true, workflows::Ended::Failed(&why), false, false);
                self.run_flows(ended);
                return self.note(&step.agent, why);
            }
        }
        // After a Stop new reports would be held, and the step waits for its
        // own. Those already held stay held.
        tasks::resume(&self.home, &step.agent);
        // Its own budget of messages to colleagues.
        self.team.step_turn(&step.agent);
        // As with a colleague: what comes in says whether this turn asks.
        self.set_careful(&step.agent, step.careful);
        self.chat(&step.agent).deliver(step.text);
    }

    /// Gives each free agent the report of a task that waits for it.
    fn deliver_reports(&mut self) {
        loop {
            let (chats, home) = (&self.chats, &self.home);
            let free = |path: &str| match chats.get(path) {
                Some(c) => !c.working() && c.question.is_none(),
                None => ask::load(home, path).is_none(),
            };
            let Some(report) = tasks::next_report(&self.home, free) else { return };
            if !self.chats.contains_key(&report.agent) {
                if let Err(why) = chat::shelve(&self.home, &report.agent) {
                    self.note(&report.agent, why);
                    continue;
                }
            }
            let careful = report.careful || self.chat(&report.agent).careful.load(Ordering::SeqCst);
            let careful = self.careful_of_step(&report.agent, careful);
            if workflows::careful(&self.home, &report.agent).is_some() {
                self.team.resume_step(&report.agent);
            }
            self.set_careful(&report.agent, careful);
            self.chat(&report.agent).deliver(report.text);
        }
    }

    /// The messages between agents left by the last run.
    fn restore_team(&mut self) -> Result<(), String> {
        let saved = db::value(&db::open(&self.home)?, "team")?;
        if let Some(saved) = saved {
            self.team = serde_json::from_str(&saved).map_err(|e| format!("as mensagens entre agentes não foram lidas: {e}"))?;
            let accounts = accounts::load(&self.home);
            let loaded = agents::load(&self.home, &accounts);
            let home = &self.home;
            self.team.restore(
                |path| loaded.agents.iter().any(|a| a.path == path),
                |path| session::careful(home, path),
                |path| ask::load(home, path).is_some(),
            );
        }
        self.sent.team = self.team.snapshot();
        Ok(())
    }

    /// Writes what changed of the messages between agents.
    fn keep_team(&mut self) {
        let now = self.team.snapshot();
        if now == self.sent.team {
            return;
        }
        match db::open(&self.home).and_then(|db| db::put(&db, "team", &now)) {
            Ok(()) => self.sent.team = now,
            Err(why) => self.write(&json!({"type": "provider", "kind": "team", "line": why})),
        }
    }

    fn known(&self, path: &str) -> Result<(), String> {
        let accounts = accounts::load(&self.home);
        // Only an agent of the list: the path names files.
        let known = agents::load(&self.home, &accounts).agents.iter().any(|a| a.path == path);
        if !known || !agents::valid_path(path) {
            return Err(format!("agente desconhecido: {path}"));
        }
        Ok(())
    }

    fn chat(&mut self, path: &str) -> &mut Live {
        let (home, tools, back) = (self.home.clone(), self.tools.clone(), self.back.clone());
        let (asker, asks_user) = (path.to_string(), self.back.clone());
        let ask_user: AskUser = std::sync::Arc::new(move |pending| {
            // An engine that is gone drops it, which is a no.
            let _ = asks_user.send(Event::Permit { from: asker.clone(), pending });
        });
        let (from, asks) = (path.to_string(), self.back.clone());
        let team: TeamCall = std::sync::Arc::new(move |name, input| {
            let (answer, heard) = mpsc::channel();
            let event = Event::Team { from: from.clone(), name: name.into(), input: input.clone(), answer };
            asks.send(event).ok().and_then(|()| heard.recv_timeout(std::time::Duration::from_secs(20)).ok()).unwrap_or_else(|| Err("a Veronica não respondeu".into()))
        });
        self.chats.entry(path.into()).or_insert_with(|| {
            let name = path.to_string();
            Live::start(home, path.into(), tools, team, ask_user, move |report| {
                let _ = back.send(Event::Chat(name.clone(), report));
            })
        })
    }

    /// send, answer, form.send, stop and conversation.clear.
    fn talk(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let path = params["path"].as_str().unwrap_or_default();
        self.known(path)?;
        match method {
            "send" => {
                let text = params["text"].as_str().unwrap_or_default();
                let sent = params["files"].as_array().is_some_and(|f| !f.is_empty());
                if text.trim().is_empty() && !sent {
                    return Err("a mensagem está vazia".into());
                }
                // Refused files leave nothing done.
                let line = files::keep(&self.home, path, &params["files"])?;
                let text = &files::joined(text.trim_end(), &line);
                // Before the new one is queued: what waited goes first.
                if !self.chat(path).working() {
                    self.team.user_turn(path);
                    // Only what answers its question is of the step.
                    if self.chat(path).question.is_some() && self.flows.asks(&self.home, path) {
                        self.team.step_reply(path);
                    }
                    self.chat(path);
                    // A careful step stays so: this turn may be the one that ends it.
                    let careful = workflows::careful(&self.home, path) == Some(true);
                    self.set_careful(path, careful);
                }
                session::enqueue(&self.home, path, text)?;
                self.chat(path).submit(text.into());
                tasks::hold(&self.home, path, false);
                self.team.release(path);
                self.dispatch();
            }
            // SPEC_DEVIATION: the design names this method `form`.
            // Reason: `form` already is the one of the agent editor.
            "form.send" => {
                let asked = self.chats.get(path).map_or_else(|| ask::load(&self.home, path), |c| c.question.clone());
                // An old id is of a form that no longer waits.
                let Some(ask::Asked::Form(form)) = asked.filter(|a| matches!(a, ask::Asked::Form(f) if params["id"] == f.id.as_str())) else {
                    return Err("o agente não está esperando resposta".into());
                };
                let values = params["values"].as_object().ok_or("parâmetros ilegíveis: falta values")?;
                let text = ui::answer(&form, values)?;
                self.reply(path, text)?;
            }
            "answer" => {
                let questions = self.chats.get(path).map_or_else(|| ask::load(&self.home, path), |c| c.question.clone());
                let Some(ask::Asked::Questions(questions)) = questions else {
                    return Err("o agente não está esperando resposta".into());
                };
                let answers: Vec<ask::Answer> = serde_json::from_value(params["answers"].clone()).map_err(|e| format!("parâmetros ilegíveis: {e}"))?;
                if answers.len() != questions.len() {
                    return Err(format!("responda as {} pergunta(s)", questions.len()));
                }
                self.reply(path, ask::answer(&questions, &answers))?;
            }
            "stop" => self.stop_agent(path)?,
            _ => {
                if self.chats.get(path).is_some_and(Live::working) {
                    return Err("o agente está trabalhando; pare antes de limpar".into());
                }
                self.new_chats.remove(path);
                self.put_away(path)?;
                // Its threads were about what left.
                let threads: Vec<String> = self.chats.keys().filter(|k| threads::split(k).is_some() && rooms::agent_of(k) == path).cloned().collect();
                for key in threads {
                    if let Some(mut c) = self.chats.remove(&key) {
                        c.close();
                    }
                }
                threads::drop_of(&self.home, path)?;
                let running: Vec<String> = self.chats.keys().filter(|k| tasks::split(k).is_some() && rooms::agent_of(k) == path).cloned().collect();
                for key in running {
                    if let Some(mut c) = self.chats.remove(&key) {
                        c.close();
                    }
                }
                self.tasks.drop_of(&self.home, path)?;
                self.background.drop_of(&self.home, path)?;
                self.team.forget(path);
                // Its step was in the conversation that left.
                let cuts = workflows::stop_agent(&self.home, path)?;
                self.run_flows(Ok(cuts));
                self.dispatch();
            }
        }
        Ok(None)
    }

    /// The stop of the chat of an agent, and of what works for it.
    fn stop_agent(&mut self, path: &str) -> Result<(), String> {
        // Stopped is stopped: a report does not set it off again.
        tasks::hold(&self.home, path, true);
        let working = self.chats.get(path).is_some_and(Live::working);
        let cut = self.team.stop(path, working);
        self.stop_others(path, &cut);
        answers::settle(&self.home, path, path, None, answers::Outcome::None);
        self.stop_turn(path)?;
        // Its step of a workflow stops, and that of who stopped with it.
        let mut cuts = workflows::stop_agent(&self.home, path)?;
        for other in cut.working.iter().filter(|o| *o != path) {
            cuts.extend(workflows::stop_agent(&self.home, other)?);
        }
        self.run_flows(Ok(cuts));
        self.dispatch();
        // Who waited for its answer has none to give.
        self.look_away();
        Ok(())
    }

    /// The step of an agent in a run that ended: only its turn and what it
    /// opened stop. The chains of the user and of other runs go on.
    fn cut_step(&mut self, path: &str) -> Result<(), String> {
        tasks::hold(&self.home, path, true);
        let cut = self.team.stop_step(path);
        if let Some(cut) = &cut {
            self.stop_others(path, cut);
        }
        // A turn the user started in the meantime is not the step's.
        if cut.is_none_or(|cut| cut.working.iter().any(|a| a == path)) {
            self.stop_turn(path)?;
        }
        self.dispatch();
        self.look_away();
        Ok(())
    }

    fn stop_others(&mut self, path: &str, cut: &team::Cut) {
        // Those it had working for it stop too, reports and all.
        for other in &cut.working {
            tasks::hold(&self.home, other, true);
        }
        for other in cut.working.iter().filter(|o| *o != path) {
            if let Some(c) = self.chats.get(other).filter(|c| c.working()) {
                c.stop();
            }
        }
        for other in &cut.waiting {
            // The one working says it when its turn stops.
            if !self.chats.get(other).is_some_and(Live::working) {
                self.note(other, "interrompido".into());
            }
        }
    }

    fn stop_turn(&mut self, path: &str) -> Result<(), String> {
        if let Some(c) = self.chats.get(path).filter(|c| c.working()) {
            c.stop();
        } else {
            // A question that waited is given up.
            ask::save(&self.home, path, None, false)?;
            if let Some(c) = self.chats.get_mut(path) {
                (c.question, c.state) = (None, "parado");
            }
        }
        Ok(())
    }

    fn tick(&mut self) {
        match workflows::tick(&self.home, chrono::Local::now()) {
            Ok((actions, true)) => {
                self.run_flows(Ok(actions));
                self.dispatch();
                self.push();
            }
            Ok(_) => {}
            Err(why) => self.write(&json!({"type": "provider", "kind": "team", "line": why})),
        }
    }

    /// Runs what the workflows decided.
    fn run_flows(&mut self, actions: Result<Vec<workflows::Action>, String>) {
        let actions = match actions {
            Ok(actions) => actions,
            Err(why) => return self.write(&json!({"type": "provider", "kind": "team", "line": why})),
        };
        for action in actions {
            match action {
                workflows::Action::Cut(agent) => {
                    if let Err(why) = self.cut_step(&agent) {
                        self.write(&json!({"type": "provider", "kind": "team", "line": why}));
                    }
                }
                workflows::Action::Judge { run, node, agent, input } => {
                    let (home, tools, back) = (self.home.clone(), self.tools.clone(), self.back.clone());
                    thread::spawn(move || {
                        let out = chat::aside_ask(&home, &agent, workflows::JUDGE, &input, &tools, None);
                        let _ = back.send(Event::Judged { run, node, out });
                    });
                }
            }
        }
    }

    /// Sends what answers the agent. Unlike a new message of the user, what
    /// made the agent ask before acting stays.
    fn reply(&mut self, path: &str, text: String) -> Result<(), String> {
        self.chat(path);
        self.answered_in_call(path, &text);
        session::enqueue(&self.home, path, &text)?;
        self.chat(path).submit(text);
        tasks::hold(&self.home, path, false);
        self.team.release(path);
        self.dispatch();
        Ok(())
    }

    /// Puts the conversation of the agent away; its tasks, commands and
    /// threads stay, which only the user takes away.
    fn put_away(&mut self, path: &str) -> Result<(), String> {
        if let Some(mut c) = self.chats.remove(path) {
            c.close();
        }
        session::clear(&self.home, path)?;
        marks::archive(&self.home, path)?;
        if let Some(w) = self.watch.as_mut().filter(|w| w.path == path) {
            (w.history, w.head) = (Vec::new(), String::new());
        }
        Ok(())
    }

    /// Opens the conversation an agent asked for, once its turn ended well
    /// and nothing waits in it.
    fn new_chat(&mut self, path: &str) {
        let Some(chat) = self.chats.get(path) else { return };
        if chat.working() || chat.question.is_some() {
            return;
        }
        let ended_well = chat.state == "terminou";
        let Some((summary, asked)) = self.new_chats.remove(path) else { return };
        if !ended_well {
            return self.note(path, "a conversa nova pedida pelo agente não foi aberta: o turno não terminou bem".into());
        }
        if asked.elapsed() > NEW_CHAT_WAIT {
            return self.note(path, "a conversa nova pedida pelo agente não foi aberta: ele ficou ocupado por tempo demais".into());
        }
        // A summary of a conversation that asks is one that asks.
        let careful = session::carry_careful(&self.home, path) || session::load(&self.home, path).map_or(true, |all| all.iter().any(|m| m.careful));
        match self.put_away(path).and_then(|()| session::save_carry(&self.home, path, &summary, careful)) {
            Ok(()) => {
                self.set_careful(path, careful);
                self.note(path, format!("o agente abriu uma conversa nova, com este resumo: {summary}"));
            }
            Err(why) => self.note(path, format!("a conversa nova pedida pelo agente não foi aberta: {why}")),
        }
    }

    /// space.create and agent.create, update, duplicate and delete.
    fn edit(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let path = params["path"].as_str().unwrap_or_default().to_string();
        let changes = matches!(method, "agent.update" | "agent.delete");
        // Its conversations: the direct one and those of the groups.
        let its: Vec<String> = self.chats.keys().filter(|k| rooms::agent_of(k) == path).cloned().collect();
        if changes && its.iter().any(|k| self.chats[k].working()) {
            return Err(format!("o agente {path} está trabalhando; espere ou pare antes"));
        }
        let moves = method == "agent.delete"
            || method == "agent.update" && {
                let (space, name) = agents::split(&path);
                let sent = |key: &str| params["agent"][key].as_str();
                sent("name").is_some_and(|n| !n.is_empty() && n != name) || sent("space").is_some_and(|s| s != space)
            };
        if moves && self.rooms.holds(&path) {
            return Err(format!("há agentes trabalhando num canal com {path}; espere ou pare antes"));
        }
        if moves && self.background.running(&path) > 0 {
            return Err(format!("o agente {path} tem comando em segundo plano; espere ou pare antes"));
        }
        let done = match method {
            "space.create" => edit::create_space(&self.home, params).map(|()| None),
            "agent.create" => edit::create(&self.home, params).map(|()| None),
            "agent.update" => edit::update(&self.home, params).map(|new| Some(json!({ "path": new }))),
            "agent.duplicate" => edit::duplicate(&self.home, &path).map(|new| Some(json!({ "path": new }))),
            _ => edit::delete(&self.home, &path, params["history"] == true).map(|()| None),
        };
        match done {
            Ok(result) => {
                // One that stopped talking to agents gets nothing that waited.
                if method == "agent.update" && params["agent"]["falaComAgentes"] == false {
                    self.team.forget(&path);
                }
                if changes {
                    // What ran was set up for the agent as it was.
                    for key in &its {
                        if let Some(mut chat) = self.chats.remove(key) {
                            chat.close();
                        }
                    }
                    let moved = result.as_ref().is_some_and(|r| r["path"] != path.as_str());
                    if method == "agent.delete" {
                        self.tasks.drop_of(&self.home, &path)?;
                        let cuts = workflows::forget_agent(&self.home, &path)?;
                        self.run_flows(Ok(cuts));
                    }
                    if moved || method == "agent.delete" {
                        self.background.drop_of(&self.home, &path)?;
                        self.rooms.forget();
                    }
                    if moved || method == "agent.delete" {
                        self.team.forget(&path);
                        self.watch = self.watch.take().filter(|w| w.path != path);
                    }
                    self.dispatch();
                    self.call_gone();
                }
                Ok(result)
            }
            Err(refusal) => {
                self.fields = refusal.fields;
                Err(refusal.message)
            }
        }
    }

    /// A tool of Veronica's, already allowed by the user when it changes.
    /// Tells the screen an agent or channel is gone, or where it went.
    fn gone(&mut self, kind: &str, path: &str, to: Option<&str>) {
        let mut message = json!({"type": "gone", "kind": kind, "path": path});
        if let Some(to) = to {
            message["to"] = to.into();
        }
        self.write(&message);
    }

    fn agent_paths(&self) -> Vec<String> {
        let accounts = accounts::load(&self.home);
        agents::load(&self.home, &accounts).agents.into_iter().map(|a| a.path).collect()
    }

    fn hear_admin(&mut self, from: &str, name: &str, input: &Value) -> Result<String, String> {
        if from != agents::BUILTIN {
            return Err("só a Veronica cuida da equipe".into());
        }
        if admin::reads(name) {
            return admin::read(&self.home, name, input);
        }
        admin::check(&self.home, name, input)?;
        match name {
            "set_call" => {
                for field in ["speaker", "voice", "localVoice", "ears"] {
                    if let Some(value) = input[field].as_str() {
                        self.on_call("call.choose", &json!({"field": field, "value": value}))?;
                    }
                }
                return Ok("ligação configurada".into());
            }
            // Nobody waits for the answer of these: get_call says how they ended.
            "install_local_voice" => {
                self.unheard = None;
                self.start_job(0, "call.install", &json!({}))?;
                return Ok("download começado; leva alguns minutos e aparece em Configurações, Voz".into());
            }
            "connect_elevenlabs" => {
                self.unheard = None;
                self.start_job(0, "app.connect", &json!({"id": apps::ELEVENLABS}))?;
                return Ok("login aberto no navegador; peça para o usuário autorizar e avisar, e confira com get_call".into());
            }
            _ => {}
        }
        let text = |key: &str| input[key].as_str().unwrap_or_default().to_string();
        let refused = |r: edit::Refusal| r.message;
        let done = match name {
            "create_agent" | "update_agent" => self.admin_agent(name, input),
            "delete_agent" => self.edit("agent.delete", &json!({"path": text("agent"), "history": input["history"] == true})).map(|_| {
                self.gone("agent", &text("agent"), None);
                format!("agente excluído: {}", text("agent"))
            }),
            "create_space" => {
                let mut params = input.clone();
                params["name"] = text("path").into();
                edit::create_space(&self.home, &params).map(|()| format!("espaço criado: {}", text("path"))).map_err(refused)
            }
            "update_space" => self.admin_space(input),
            "delete_space" => edit::delete_space(&self.home, &text("path")).map(|()| format!("espaço excluído: {}", text("path"))).map_err(refused),
            "create_channel" => self.rooms.create(&self.home, input).map(|()| format!("canal criado: {}", text("name"))),
            _ if self.rooms.busy(&text("name")) => Err(BUSY_CHANNEL.into()),
            "update_channel" => self.rooms.update(&self.home, input).map(|()| format!("canal alterado: {}", text("name"))),
            _ => self.delete_channel(&text("name")).map(|()| format!("canal excluído: {}", text("name"))),
        };
        self.fields.clear();
        self.push();
        done
    }

    fn admin_agent(&mut self, name: &str, input: &Value) -> Result<String, String> {
        let mut sent = input.clone();
        let path = sent.as_object_mut().and_then(|o| o.remove("agent")).and_then(|v| v.as_str().map(String::from)).unwrap_or_default();
        // The account was chosen before the card.
        if input["model"].is_string() {
            sent["backend"] = "claude-code".into();
        }
        if name == "create_agent" {
            self.edit("agent.create", &json!({ "agent": sent }))?;
            let space = input["space"].as_str().unwrap_or_default();
            let new = input["name"].as_str().unwrap_or_default();
            return Ok(format!("agente criado: {}{new}", if space.is_empty() { String::new() } else { format!("{space}/") }));
        }
        let done = self.edit("agent.update", &json!({"path": path, "agent": sent}))?;
        let new = done.as_ref().and_then(|d| d["path"].as_str()).unwrap_or(&path).to_string();
        if new != path {
            self.gone("agent", &path, Some(&new));
        }
        Ok(format!("agente alterado: {new}"))
    }

    fn admin_space(&mut self, input: &Value) -> Result<String, String> {
        let space = input["path"].as_str().unwrap_or_default();
        let inside = format!("{space}/");
        let its: Vec<String> = self.chats.keys().filter(|k| rooms::agent_of(k).starts_with(&inside)).cloned().collect();
        if its.iter().any(|k| self.chats[k].working()) {
            return Err("há agentes do espaço trabalhando; espere ou pare antes".into());
        }
        let moved: Vec<String> = self.agent_paths().into_iter().filter(|p| p.starts_with(&inside)).collect();
        let renames = input["new_path"].as_str().is_some_and(|p| !p.is_empty() && p != space);
        if renames && moved.iter().any(|p| self.rooms.holds(p)) {
            return Err("há agentes trabalhando num canal com quem é do espaço; espere ou pare antes".into());
        }
        if renames && moved.iter().any(|p| self.background.running(p) > 0) {
            return Err("há comandos em segundo plano de agentes do espaço; espere ou pare antes".into());
        }
        edit::update_space(&self.home, input).map_err(|r| r.message)?;
        if renames {
            for path in &moved {
                self.background.drop_of(&self.home, path)?;
            }
        }
        // What ran was set up for the space as it was.
        for key in &its {
            if let Some(mut chat) = self.chats.remove(key) {
                chat.close();
            }
        }
        let new = input["new_path"].as_str().filter(|p| !p.is_empty()).unwrap_or(space);
        if new != space {
            // Those with a chat closed too: something may wait for them.
            moved.iter().for_each(|path| self.team.forget(path));
            self.watch = self.watch.take().filter(|w| !w.path.starts_with(&inside));
            self.rooms.forget();
            for path in &moved {
                self.gone("agent", path, Some(&format!("{new}{}", &path[space.len()..])));
            }
        }
        self.dispatch();
        self.call_gone();
        Ok(format!("espaço alterado: {new}"))
    }

    /// The group goes, with its chats and its tab.
    fn delete_channel(&mut self, name: &str) -> Result<(), String> {
        if self.rooms.busy(name) {
            return Err(BUSY_CHANNEL.into());
        }
        self.rooms.delete(&self.home, name)?;
        let its: Vec<String> = self.chats.keys().filter(|k| rooms::split(k).is_some_and(|(room, _)| room == name)).cloned().collect();
        for key in its {
            if let Some(mut chat) = self.chats.remove(&key) {
                chat.close();
            }
        }
        self.gone("channel", name, None);
        self.call_gone();
        Ok(())
    }

    /// What the screen asks about a space or a group it edits.
    fn rooms_and_spaces(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let text = |value: &Value| value.as_str().unwrap_or_default().to_string();
        match method {
            "space.get" => edit::space(&self.home, &text(&params["path"])).map(Some).map_err(|r| r.message),
            "space.update" => self.admin_space(params).map(|_| None),
            "space.delete" => edit::delete_space(&self.home, &text(&params["path"])).map(|()| None).map_err(|r| r.message),
            "channel.get" => self.rooms.get(&self.home, &text(&params["name"])).map(Some),
            "channel.update" if self.rooms.busy(&text(&params["channel"]["name"])) => Err(BUSY_CHANNEL.into()),
            "channel.update" => self.rooms.update(&self.home, &params["channel"]).map(|()| None),
            _ => self.delete_channel(&text(&params["name"])).map(|()| None),
        }
    }

    fn close_chats(&mut self) {
        for (_, mut chat) in self.chats.drain() {
            chat.close();
        }
    }

    fn respond(&mut self, id: u64, result: Result<Option<Value>, String>) {
        let mut response = json!({"type": "response", "id": id});
        match result {
            Ok(Some(value)) => response["result"] = value,
            Ok(None) => {}
            Err(message) => response["error"] = json!({ "message": message }),
        }
        let fields = std::mem::take(&mut self.fields);
        if !fields.is_empty() {
            response["error"]["fields"] = fields.iter().map(|(field, message)| json!({"field": field, "message": message})).collect();
        }
        self.write(&response);
    }

    fn hear(&mut self, line: &str) {
        // A file of the largest size does not fit in a common request.
        let upload = || line.len() <= MAX_UPLOAD && serde_json::from_str::<Request>(line).is_ok_and(|r| r.method == "attachment.add" || r.method == "send");
        if line.len() > MAX_REQUEST && !upload() {
            return self.respond(request_id(line), Err(format!("pedido grande demais (limite de {} MB)", MAX_REQUEST >> 20)));
        }
        if line.trim().is_empty() {
            return;
        }
        match serde_json::from_str::<Request>(line) {
            Err(e) => self.respond(0, Err(format!("pedido ilegível: {e}"))),
            // What the terminals are given and told comes by the thousands and
            // without a request to answer: no response, and nothing to push.
            Ok(r) if self.terminal_traffic(&r.method, &r.params) => {}
            Ok(r) => {
                let result = if SLOW.contains(&r.method.as_str()) {
                    match self.start_job(r.id, &r.method, &r.params) {
                        Ok(()) => return, // answered when it ends
                        Err(e) => Err(e),
                    }
                } else {
                    self.handle(&r.method, &r.params)
                };
                self.push(); // what the request changed comes before its response
                self.respond(r.id, result);
            }
        }
    }

    /// terminal.input, terminal.resize and terminal.ack: whether it was one.
    fn terminal_traffic(&mut self, method: &str, params: &Value) -> bool {
        let Some(id) = params["id"].as_u64() else { return method.starts_with("terminal.") && method != "terminal.open" && method != "terminal.close" };
        match method {
            "terminal.input" => self.terminals.input(id, params["data"].as_str().unwrap_or_default()),
            "terminal.resize" => self.terminals.resize(id, terminal::Size::of(params)),
            "terminal.ack" => self.terminals.ack(id, params["bytes"].as_u64().unwrap_or_default() as usize),
            _ => return false,
        }
        true
    }

    fn open(&mut self, path: &str) -> Result<Option<Value>, String> {
        self.watch = None;
        self.sent.answers.clear();
        self.known(path)?;
        let mut messages = session::load(&self.home, path)?;
        if let Some(c) = self.chats.get(path) {
            messages.truncate(c.base); // the rest goes as lines
        }
        let mut history = entries::entries(&messages);
        code::attach(&mut history, &code::turns(&db::open(&self.home)?, path)?);
        self.watch = Some(Watched { path: path.into(), history, lines: Vec::new(), head: String::new() });
        Ok(None)
    }

    fn archive(&self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let path = params["path"].as_str().unwrap_or_default();
        if !agents::valid_path(path) {
            return Err(format!("agente desconhecido: {path}"));
        }
        match method {
            "archive.list" => archive::list(&self.home, path).map(Some),
            _ => archive::read(&self.home, path, params["id"].as_str().unwrap_or_default()).map(Some),
        }
    }

    /// What reaches out (a download, a browser, a program) runs aside.
    fn start_job(&mut self, id: u64, method: &str, params: &Value) -> Result<(), String> {
        let text = |k: &str| params[k].as_str().unwrap_or_default().to_string();
        // Each asks by itself and ends by itself: nothing to stop or to wait
        // for when the app closes.
        if method.starts_with("draft.") {
            self.known(rooms::agent_of(&text("path")))?;
            let (home, tools, back) = (self.home.clone(), self.tools.clone(), self.back.clone());
            let (method, params) = (method.to_string(), params.clone());
            thread::spawn(move || {
                let result = draft::run(&home, &method, &params, &tools).map(Some);
                let _ = back.send(Event::Done { id, job: String::new(), result });
            });
            return Ok(());
        }
        // git may take seconds: nothing else waits for it.
        if method.starts_with("code.") {
            let (home, back) = (self.home.clone(), self.back.clone());
            let (method, params) = (method.to_string(), params.clone());
            thread::spawn(move || {
                let result = code::request(&home, &method, &params).map(Some);
                let _ = back.send(Event::Done { id, job: String::new(), result });
            });
            return Ok(());
        }
        // Asks the maker's site: nothing else waits for it.
        if method == "provider.updates" {
            let (tools, back) = (self.tools.clone(), self.back.clone());
            thread::spawn(move || {
                let result = Ok(Some(tools.updates(&Control::default())));
                let _ = back.send(Event::Done { id, job: String::new(), result });
            });
            return Ok(());
        }
        if method.starts_with("call.") {
            return self.start_call(id, method, params);
        }
        if method.starts_with("voice.") {
            return self.start_voice(id, method, text("model"), text("data"));
        }
        let (kind, account) = (text("kind"), text("id"));
        let job = match method {
            "provider.install" => format!("install {kind}"),
            "account.login" => format!("login {account}"),
            // Any number at once: the engine spaces them out itself.
            "account.usage" => format!("usage {account} {id}"),
            "skill.inspect" => format!("inspect {}", text("source")),
            "app.save" => {
                format!("save {account} {}", text("name"))
            }
            "app.connect" => {
                apps::name_of(&self.home, &account)?;
                // A new login of an app takes the place of the one that waits.
                self.cancel_app(&account);
                // The request in the name: the end of the old one is not this one's.
                // Those the engine starts have no request: they are counted.
                match id {
                    0 => {
                        self.unasked += 1;
                        format!("app {account} 0.{}", self.unasked)
                    }
                    id => format!("app {account} {id}"),
                }
            }
            _ => format!("check {account} {id}"),
        };
        if self.jobs.contains_key(&job) {
            return Err("isso já está em andamento".into());
        }
        let found = if method.starts_with("account.") { Some(accounts::get(&self.home, &account)?) } else { None };
        let (home, source) = (self.home.clone(), text("source"));
        let name = text("name");
        let values: std::collections::BTreeMap<String, String> = params["values"].as_object().into_iter().flatten().filter_map(|(k, v)| Some((k.clone(), v.as_str()?.to_string()))).collect();
        let (tools, back, control) = (self.tools.clone(), self.back.clone(), Control::default());
        let (held, done_job, method) = (control.clone(), job.clone(), method.to_string());
        // Asked by a page that shows no address of its own, or by no page.
        let open = id == 0 || params["open"] == true;
        let thread = thread::spawn(move || {
            let say = |message: Value| {
                let _ = back.send(Event::Say(message));
            };
            let result = match (method.as_str(), found) {
                ("provider.install", _) => tools
                    .install(&kind, &held, |line| say(json!({"type": "provider", "kind": kind, "line": line})))
                    .map(|()| None),
                ("skill.inspect", _) => inspect_skill(&home, &source, &held).map(Some),
                ("app.save", _) => apps_servers::save(&home, &account, &name, values).map(|id| Some(json!({ "id": id }))),
                ("app.connect", _) => apps::connect_at(&home, &account, tools.apps.as_deref(), held.flag(), |url| {
                    // Asked by no page: the app opens the address itself.
                    say(json!({"type": "app", "id": account, "url": url, "open": open}));
                })
                .map(|()| None),
                ("account.login", Some(a)) => tools
                    .login(&a, &held, |mut shown| {
                        shown["type"] = "login".into();
                        shown["id"] = a.id.clone().into();
                        say(shown);
                    })
                    .map(Some),
                ("account.usage", Some(a)) => {
                    limits::refresh(&home, &tools, &a, &held);
                    Ok(None)
                }
                (_, Some(a)) => Ok(Some(tools.check(&a, &held))),
                _ => Err("pedido sem conta".into()),
            };
            let _ = back.send(Event::Done { id, job: done_job, result });
        });
        self.jobs.insert(job, (control, thread));
        Ok(())
    }

    /// A download of the voice or a transcription: one of each at a time.
    fn start_voice(&mut self, id: u64, method: &str, model: String, data: String) -> Result<(), String> {
        let job = method.replace('.', " ");
        if self.jobs.contains_key(&job) {
            return Err("isso já está em andamento".into());
        }
        let (voice, back, control) = (self.tools.voice.clone(), self.back.clone(), Control::default());
        let (held, done_job, install) = (control.clone(), job.clone(), method == "voice.install");
        let thread = thread::spawn(move || {
            let result = if install {
                voice
                    .install(&model, &held, |percent| {
                        let _ = back.send(Event::Say(json!({"type": "voice", "model": model, "percent": percent})));
                    })
                    .map(|()| None)
            } else {
                voice.transcribe(&data, &held).map(|text| Some(json!({ "text": text })))
            };
            let _ = back.send(Event::Done { id, job: done_job, result });
        });
        self.jobs.insert(job, (control, thread));
        Ok(())
    }

    fn voice(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let text = |k: &str| params[k].as_str().unwrap_or_default();
        match method {
            "voice.status" => Ok(Some(self.tools.voice.status())),
            "voice.prepare" => {
                self.tools.voice.prepare();
                Ok(Some(self.tools.voice.status()))
            }
            "voice.select" => self.tools.voice.select(text("model")).map(|()| None),
            "voice.remove" => self.tools.voice.remove(text("model")).map(|()| None),
            "voice.cancel" => {
                // "install" or "transcribe"; what is not running is left as is.
                if let Some((control, _)) = self.jobs.get(&format!("voice {}", text("what"))) {
                    control.stop();
                }
                Ok(None)
            }
            _ => Err(format!("método desconhecido: {method}")),
        }
    }

    /// Stops the logins of an app that wait.
    fn cancel_app(&self, id: &str) {
        let start = format!("app {id} ");
        self.jobs.iter().filter(|(job, _)| job.starts_with(&start)).for_each(|(_, (control, _))| control.stop());
    }

    fn app(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        if method == "app.list" {
            return apps::list(&self.home).map(Some);
        }
        if method == "app.form" {
            return Ok(Some(apps_servers::form(apps_servers::CUSTOM, None)));
        }
        let id = params["id"].as_str().unwrap_or_default().to_string();
        let id = id.as_str();
        apps::name_of(&self.home, id)?;
        match method {
            // The id the new account will have; it shows once it logs in.
            "app.account" => {
                let account = apps_accounts::reserve(&self.home, id, params["name"].as_str().unwrap_or_default())?;
                let form = apps_servers::FORMS.iter().any(|f| f.0 == id).then(|| apps_servers::form(&account, None));
                return Ok(Some(match form {
                    Some(fields) => json!({"id": account, "fields": fields}),
                    None => json!({"id": account}),
                }));
            }
            "app.rename" => apps_accounts::rename(&self.home, id, params["name"].as_str().unwrap_or_default())?,
            "app.cancel" => self.cancel_app(id),
            "app.disconnect" => {
                self.cancel_app(id);
                apps::disconnect(&self.home, id)?;
            }
            _ => return Err(format!("método desconhecido: {method}")),
        }
        Ok(None)
    }

    fn stop_jobs(&mut self) {
        for (control, _) in self.jobs.values() {
            control.stop();
        }
        for (_, (_, thread)) in self.jobs.drain() {
            let _ = thread.join();
        }
    }

    fn account(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let text = |k: &str| params[k].as_str().unwrap_or_default();
        let id = text("id");
        match method {
            "account.list" => Ok(Some(accounts::list(&self.home))),
            "account.add" => accounts::add(&self.home, id, text("kind"), text("label")).map(|()| None),
            "account.remove" => {
                // A login of it that waits goes with it.
                if let Some((control, _)) = self.jobs.get(&format!("login {id}")) {
                    control.stop();
                }
                accounts::remove(&self.home, id).map(Some)
            }
            "account.rename" => accounts::rename(&self.home, id, text("label")).map(|()| None),
            "account.key" => accounts::set_key(&self.home, id, text("key")).map(|()| None),
            "account.limit" => {
                let tokens = params["tokens"].as_u64().ok_or("o limite é um número de tokens")?;
                accounts::set_limit(&self.home, id, tokens).map(|()| None)
            }
            "account.default" => accounts::set_default(&self.home, id).map(|()| None),
            "account.models" => {
                let enabled = serde_json::from_value(params["enabled"].clone()).map_err(|e| format!("parâmetros ilegíveis: {e}"))?;
                accounts::set_models(&self.home, id, &enabled).map(|()| None)
            }
            "account.refresh" => Ok(Some(json!({"info": "a lista de modelos do Claude já vem com o app"}))),
            "account.code" | "account.cancel" => {
                let (control, _) = self.jobs.get(&format!("login {id}")).ok_or("não há login em andamento")?;
                if method == "account.cancel" {
                    control.stop();
                    return Ok(None);
                }
                let mut input = control.input.lock().unwrap_or_else(|e| e.into_inner());
                let input = input.as_mut().ok_or("o programa não está esperando um código")?;
                writeln!(input, "{}", text("code").trim()).map_err(|e| e.to_string())?;
                Ok(None)
            }
            _ => Err("ainda não disponível na Veronica".into()),
        }
    }

    fn handle(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        match method {
            "terminal.open" => {
                let agent = params["agent"].as_str().filter(|a| !a.is_empty());
                let opened = self.terminals.open(&self.home, agent, terminal::Size::of(params), self.back.clone())?;
                Ok(Some(json!({"id": opened.id, "title": opened.title})))
            }
            "terminal.close" => {
                self.terminals.close(params["id"].as_u64().unwrap_or_default());
                Ok(None)
            }
            "code.enabled" => code::switch(&self.home, params["value"].as_bool()).map(Some),
            "list" => {
                self.sent.agents.clear(); // sent again
                Ok(None)
            }
            "open" => self.open(params["path"].as_str().unwrap_or_default()),
            "close" => {
                self.watch = None;
                self.room = None;
                Ok(None)
            }
            "release" => {
                self.watch = None;
                // The ones that work go on.
                self.chats.values().filter(|c| !c.working()).for_each(Live::rest);
                Ok(None)
            }
            "channel.open" => {
                let name = params["name"].as_str().unwrap_or_default();
                self.rooms.view(&self.home, name)?;
                self.room = Some(name.into());
                self.sent.room.clear();
                Ok(None)
            }
            "channel.create" => self.rooms.create(&self.home, &params["channel"]).map(|()| None),
            "channel.post" | "channel.stop" => {
                let name = params["name"].as_str().unwrap_or_default();
                let actions = if method == "channel.post" {
                    self.rooms.post(&self.home, name, params["text"].as_str().unwrap_or_default())?
                } else {
                    self.rooms.stop(&self.home, name)?
                };
                self.run_rooms(Ok(actions));
                Ok(None)
            }
            "thread.open" => {
                let id = params["id"].as_str().unwrap_or_default();
                threads::find(&self.home, id).ok_or("a thread não existe mais")?;
                self.thread = Some(id.into());
                self.sent.thread.clear();
                Ok(None)
            }
            "thread.create" => {
                let (path, text) = (params["path"].as_str().unwrap_or_default(), params["text"].as_str().unwrap_or_default());
                self.known(path)?;
                if text.trim().is_empty() {
                    return Err("a mensagem está vazia".into());
                }
                // What it quotes came from that conversation, and so does this.
                let careful = self.chats.get(path).map_or_else(|| session::careful(&self.home, path), |c| c.careful.load(Ordering::SeqCst));
                let id = threads::create(&self.home, path, &params["root"], &params["context"], careful)?;
                self.post_in_thread(&id, text)?;
                self.thread = Some(id.clone());
                self.sent.thread.clear();
                Ok(Some(json!({ "id": id })))
            }
            // A message that opens its own thread: it stays in the chat, and
            // only the thread answers it.
            "thread.send" => {
                let (path, text) = (params["path"].as_str().unwrap_or_default(), params["text"].as_str().unwrap_or_default().trim());
                self.known(path)?;
                if text.is_empty() {
                    return Err("a mensagem está vazia".into());
                }
                let home = self.home.clone();
                let chat = self.chat(path);
                let careful = chat.careful.load(Ordering::SeqCst);
                let at = chat.keep(&home, path, text)?;
                let root = json!({"kind": "user", "text": text, "at": at});
                let id = threads::create(&self.home, path, &root, &params["context"], careful)?;
                self.post_in_thread(&id, text)?;
                self.thread = Some(id.clone());
                self.sent.thread.clear();
                Ok(Some(json!({ "id": id })))
            }
            "thread.post" => {
                let text = params["text"].as_str().unwrap_or_default();
                if text.trim().is_empty() {
                    return Err("a mensagem está vazia".into());
                }
                self.post_in_thread(params["id"].as_str().unwrap_or_default(), text)?;
                Ok(None)
            }
            "thread.stop" => {
                let id = params["id"].as_str().unwrap_or_default();
                if let Some((agent, _)) = threads::find(&self.home, id) {
                    if let Some(chat) = self.chats.get(&threads::key(id, &agent)).filter(|c| c.working()) {
                        chat.stop();
                    }
                }
                Ok(None)
            }
            "memory.list" | "memory.forget" => {
                let path = params["path"].as_str().unwrap_or_default();
                self.known(path)?;
                if method == "memory.forget" {
                    memory::forget(&self.home, path, params["id"].as_str().unwrap_or_default())?;
                    self.push();
                }
                memory::list(&self.home, path).map(Some)
            }
            "task.open" => {
                let id = params["id"].as_str().unwrap_or_default();
                tasks::view(&self.home, id).ok_or("a tarefa não existe mais")?;
                self.task = Some(id.into());
                self.sent.task.clear();
                Ok(None)
            }
            "task.close" => {
                self.task = None;
                Ok(None)
            }
            "board.open" => {
                let id = params["id"].as_str().unwrap_or_default();
                boards::view(&self.home, id).ok_or("o quadro não existe mais")?;
                self.board = Some(id.into());
                self.sent.board.clear();
                self.sent.revision.clear();
                Ok(None)
            }
            "board.close" => {
                self.board = None;
                Ok(None)
            }
            m if ["board.", "status.", "card.", "comment.", "attachment."].iter().any(|p| m.starts_with(p)) => {
                let done = boards::command(&self.home, m, params);
                // What was refused may be gone from the screen only: it is sent again.
                if done.is_err() {
                    self.sent.board.clear();
                    self.sent.revision.clear();
                }
                done
            }
            m if m.starts_with("library.") => library::command(&self.home, m, params),
            "workflow.open" => {
                let id = params["id"].as_str().unwrap_or_default();
                workflows::view(&self.home, id, |_| false).ok_or("o workflow não existe mais")?;
                self.workflow = Some(id.into());
                self.sent.workflow.clear();
                Ok(None)
            }
            "workflow.close" => {
                self.workflow = None;
                self.run = None;
                Ok(None)
            }
            "workflow.run.open" => {
                let run = params["run"].as_str().unwrap_or_default();
                workflows::run_view(&self.home, run, |_| false).ok_or("a execução não existe mais")?;
                self.run = Some(run.into());
                self.sent.run.clear();
                Ok(None)
            }
            "workflow.run.close" => {
                self.run = None;
                Ok(None)
            }
            m if m.starts_with("workflow.") => {
                let done = workflows::request(&self.home, m, params);
                // What was refused may be stale on the screen: it is sent again.
                if done.is_err() {
                    self.sent.workflow.clear();
                }
                let (result, actions) = done?;
                self.run_flows(Ok(actions));
                self.dispatch();
                Ok(result)
            }
            "task.stop" => {
                let next = self.tasks.stop(&self.home, params["id"].as_str().unwrap_or_default())?;
                self.run_tasks(Ok(next));
                self.dispatch();
                Ok(None)
            }
            "job.stop" => self.background.stop(params["id"].as_str().unwrap_or_default()).map(|()| None),
            "job.dismiss" => self.background.dismiss(&self.home, params["id"].as_str().unwrap_or_default()).map(|()| None),
            "task.dismiss" => self.tasks.dismiss(&self.home, params["id"].as_str().unwrap_or_default()).map(|()| None),
            "mark.set" => self.mark(params).map(|()| None),
            "thread.close" => {
                self.thread = None;
                Ok(None)
            }
            "provider.list" => Ok(Some(self.tools.list())),
            "provider.cancel" => {
                let job = format!("install {}", params["kind"].as_str().unwrap_or_default());
                self.jobs.get(&job).ok_or("não há download em andamento")?.0.stop();
                Ok(None)
            }
            "skill.list" => Ok(Some(skills::listing(&self.home))),
            "skill.install" => {
                let token = params["token"].as_str().unwrap_or_default();
                let name = skills::install(&self.home, token, params["replace"] == true)?;
                Ok(Some(json!({ "name": name })))
            }
            "skill.remove" => skills::remove(&self.home, params["name"].as_str().unwrap_or_default()).map(|()| None),
            "form" => Ok(Some(model::form(&self.home))),
            "file.get" => {
                let (path, id) = (params["path"].as_str().unwrap_or_default(), params["id"].as_str().unwrap_or_default());
                let (name, bytes) = files::load(&self.home, path, id).ok_or("o anexo não existe mais")?;
                Ok(Some(json!({"name": name, "data": BASE64_STANDARD.encode(bytes)})))
            }
            "agent.get" => model::get(&self.home, params["path"].as_str().unwrap_or_default()).map(Some),
            "agent.kept" => chat::kept(&self.home, params["path"].as_str().unwrap_or_default()).map(|text| Some(json!({ "text": text }))),
            "model.set" => model::set(&self.home, params).map(|()| None),
            "send" | "stop" | "answer" | "form.send" | "conversation.clear" => self.talk(method, params),
            "permit" | "permit.remove" => self.permit(method, params),
            "usage.get" => usage::view(&self.home, chrono::Local::now()).map(Some),
            "usage.limit" => usage::limit(&self.home, params["path"].as_str().unwrap_or_default(), chrono::Local::now()).map(Some),
            "team.limits" => Ok(Some(team::limits(&self.home))),
            "team.set_limits" => {
                team::set_limits(&self.home, params)?;
                self.dispatch();
                Ok(None)
            }
            "space.get" | "space.update" | "space.delete" | "channel.get" | "channel.update" | "channel.delete" => self.rooms_and_spaces(method, params),
            "space.create" | "agent.create" | "agent.update" | "agent.duplicate" | "agent.delete" => self.edit(method, params),
            m if m.starts_with("account.") => self.account(m, params),
            m if m.starts_with("voice.") => self.voice(m, params),
            m if m.starts_with("call.") => self.on_call(m, params),
            m if m.starts_with("app.") => self.app(m, params),
            "archive.list" | "archive.read" => self.archive(method, params),
            m if LATER.contains(&m) || m.starts_with("agent.") => {
                Err("ainda não disponível na Veronica".into())
            }
            m => Err(format!("método desconhecido: {m}")),
        }
    }
}

/// What skill.inspect answers.
fn inspect_skill(home: &Path, source: &str, control: &Control) -> Result<Value, String> {
    Ok(match skills_github::read_source(home, source, &Default::default(), control)? {
        skills_github::Found::Skill(preview) => json!({ "skill": preview }),
        skills_github::Found::Choices(choices) => json!({ "choices": choices }),
    })
}

/// The id of a request too long to be read, when it comes first.
fn request_id(start: &str) -> u64 {
    let rest = start.trim_start().strip_prefix('{').unwrap_or("");
    let Some(rest) = rest.trim_start().strip_prefix("\"id\"") else { return 0 };
    let rest = rest.trim_start().strip_prefix(':').unwrap_or("").trim_start();
    rest[..rest.find(|c: char| !c.is_ascii_digit()).unwrap_or(rest.len())].parse().unwrap_or(0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn o_pedido_de_permissao_leva_o_app_e_a_conta_para_a_tela() {
        let (answer, _heard) = mpsc::channel();
        let card = permit::Card { target: None, outside: false, always: true, app: Some("Linear · Pessoal".into()) };
        let asked = Pending { id: "1".into(), tool: "linear_2__create_issue".into(), input: json!({}), workdir: PathBuf::new(), card, answer };
        assert_eq!(shown_permit(&asked)["app"], "Linear · Pessoal");
    }
}
