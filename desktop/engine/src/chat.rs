//! The conversation of an agent that runs: a worker that drives its claude,
//! and what the app is shown of it (the orchestrator of Go, as far as one
//! agent talking to the user goes).
use std::collections::{HashMap, HashSet, VecDeque};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError, Sender, TryRecvError};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use serde_json::{json, Value};

use crate::apps_cli;
use crate::accounts;
use crate::apps;
use crate::usage;
use crate::acp;
use crate::again;
use crate::agents::{self, BUILTIN};
use crate::background;
use crate::boards;
use crate::files;
use crate::workflows;
use crate::ask::{self, Asked};
use crate::claude::{self, Input, Options, Process};
use crate::db;
use crate::entries;
use crate::events::{self, Assembler};
use crate::mcp;
use crate::memory;
use crate::notes;
use crate::providers::Tools;
use crate::session::{self, Block, Marker, Message};
use crate::skills;
use crate::skills_install;
use crate::library;
use crate::listed::{self, Lists};
use crate::marks;
use crate::permit;
use crate::admin;
use crate::rooms;
use crate::tasks;
use crate::team;
use crate::tools;
use crate::ui;

const CHECK_LIMIT: Duration = Duration::from_secs(30);
const INTERRUPT_LIMIT: Duration = Duration::from_secs(2);

/// What the worker tells the engine.
pub enum Report {
    /// A message of the conversation, as soon as it is complete.
    Message(Message),
    /// A piece of the text being written.
    Text(String),
    /// A piece of what the model says it is thinking; never saved.
    Thought(String),
    /// The tool that runs now, and what it was given.
    Tool(Option<(String, Value)>),
    /// A notice ("info") or a failure ("error"), shown and not saved.
    Note(&'static str, String),
    /// The turn that runs answers what was said in a call.
    Spoken,
    /// The turn changed the folder. `at` is its message; empty, it failed or
    /// was stopped, and the notice that says so takes it.
    Code { at: String, code: Value },
    /// The second value: the turn was given by a colleague.
    End(End, bool),
}

/// Runs a call of the team's tools, in the engine.
pub type TeamCall = Arc<dyn Fn(&str, &Value) -> Result<String, String> + Send + Sync>;

/// Shows the user a call that waits for them, in the engine.
pub type AskUser = Arc<dyn Fn(Pending) + Send + Sync>;

/// What a turn in a group or in a thread is given besides its message.
#[derive(Clone)]
pub struct Aside {
    pub system: String,
    pub tools: Vec<String>,
    /// The message of the user that may call a skill with "/name"; empty in
    /// a turn that does not come from one.
    pub called: String,
}

/// A call that waits for the user.
pub struct Pending {
    pub id: String,
    pub tool: String,
    pub input: Value,
    /// The folder the agent works in: what "always" covers for a file.
    pub workdir: PathBuf,
    pub card: permit::Card,
    pub answer: Sender<bool>,
}

pub enum End {
    Done(Option<Asked>),
    Stopped,
    Failed,
}

/// What the app is shown of a running conversation.
pub struct Live {
    say: Sender<Input>,
    worker: Option<JoinHandle<()>>,
    /// How many saved messages came before this run of the app.
    pub base: usize,
    shown: Vec<Message>,
    /// The turns of this run that changed the folder, each with the message
    /// its button goes on; None: waiting for the notice.
    code: Vec<(Option<String>, Value)>,
    /// The text of the message being written.
    partial: String,
    /// The end of what the model last said it was thinking. It often comes
    /// whole, just before the text or the call: it stays until another.
    thought: String,
    /// What came last was a piece of a thought: the next goes on with it.
    thinking: bool,
    /// What came last was a piece of the answer.
    writing: bool,
    /// Sent and not yet part of the conversation.
    waiting: Vec<String>,
    pub state: &'static str,
    pub question: Option<Asked>,
    tool: Option<(String, Value)>,
    pub since: String,
    pub task: String,
    pub last: String,
    pub last_at: String,
    /// The last text the agent wrote in the turn, whole.
    pub said: String,
    /// When the messages of the user in the turn were sent.
    pub asked: Vec<String>,
    /// Why the turn failed.
    pub failed: String,
    /// The call that waits for the user.
    pub permit: Option<Pending>,
    /// What it does now came from who must ask, so it asks too.
    pub careful: Arc<AtomicBool>,
    /// The turn that runs was started by a message of the user.
    pub from_user: Arc<AtomicBool>,
    /// What goes ahead of the instructions, and the tools, outside the chat.
    pub aside: Arc<Mutex<Option<Aside>>>,
    /// The messages said in a call that no turn took yet.
    pub voiced: Arc<Mutex<Vec<String>>>,
}

fn now() -> String {
    chrono::Local::now().to_rfc3339()
}

fn message(role: &str, text: &str) -> Message {
    Message { role: role.into(), blocks: Some(vec![Block { text: text.into(), ..Default::default() }]), at: now(), ..Default::default() }
}

fn text_of(message: &Message) -> Option<&str> {
    message.blocks.as_deref()?.iter().find(|b| !b.text.is_empty()).map(|b| b.text.as_str())
}

impl Live {
    pub fn start(home: PathBuf, path: String, tools: Tools, team: TeamCall, ask_user: AskUser, report: impl Fn(Report) + Send + 'static) -> Live {
        let base = session::load(&home, &path).map_or(0, |m| m.len());
        let question = ask::load(&home, &path);
        // What was sent and never read goes before anything new.
        let waiting = session::queued(&home, &path);
        let (say, heard) = mpsc::channel();
        for text in &waiting {
            let _ = say.send(Input::Say(text.clone()));
        }
        let lines = say.clone();
        let careful = Arc::new(AtomicBool::new(session::careful(&home, &path) || session::carry_careful(&home, &path)));
        let shared = careful.clone();
        let from_user: Arc<AtomicBool> = Default::default();
        let started_by = from_user.clone();
        let aside: Arc<Mutex<Option<Aside>>> = Default::default();
        let given = aside.clone();
        let voiced: Arc<Mutex<Vec<String>>> = Default::default();
        let said_aloud = voiced.clone();
        let worker = thread::spawn(move || {
            let agent = rooms::agent_of(&path).to_string();
            let mut worker = Worker { voiced: said_aloud, home, path, agent, aside: given, tools, team, ask_user, careful: shared, from_user: started_by, delivery: false, heard, lines, report: Box::new(report), process: None, acp: None, granted: Default::default(), telling: Default::default(), listing: Default::default(), ran: Default::default(), stop: Default::default(), turns: Default::default(), queue: VecDeque::new(), asked: Default::default(), checks: 0, delegated: Default::default(), pass: Default::default(), limited: None, answered: Default::default() };
            worker.run();
        });
        Live {
            say,
            worker: Some(worker),
            base,
            shown: Vec::new(),
            code: Vec::new(),
            partial: String::new(),
            thought: String::new(),
            thinking: false,
            writing: false,
            waiting,
            state: if question.is_some() { "esperando você" } else { "parado" },
            question,
            tool: None,
            since: String::new(),
            task: String::new(),
            last: String::new(),
            last_at: String::new(),
            said: String::new(),
            asked: Vec::new(),
            failed: String::new(),
            permit: None,
            careful,
            from_user,
            aside,
            voiced,
        }
    }

    pub fn working(&self) -> bool {
        self.state == "trabalhando"
    }

    /// What the screen is told: one stopped at a call waits for the user.
    pub fn shown_state(&self) -> &'static str {
        if self.permit.is_some() {
            "esperando você"
        } else {
            self.state
        }
    }

    /// What the agent is at now, as the screen tells it.
    pub fn activity(&self) -> Value {
        let (tool, input) = self.tool.as_ref().map_or((None, None), |(name, input)| (Some(name.clone()), Some(input.to_string())));
        let mut activity = crate::wire::object([("since", self.since.clone().into()), ("runningTool", tool.into())]);
        if let Some(input) = input {
            activity["runningInput"] = input.into();
        }
        if !self.thought.trim().is_empty() {
            activity["thought"] = self.thought.clone().into();
        }
        if self.writing {
            activity["writing"] = true.into();
        }
        activity
    }

    pub fn submit(&mut self, text: String) {
        if !self.working() {
            (self.state, self.since, self.task) = ("trabalhando", now(), files::split(&text).0);
        }
        self.question = None;
        self.waiting.push(text.clone());
        let _ = self.say.send(Input::Say(text));
    }

    /// Puts a message of the user in the conversation with no turn of the
    /// agent: its answer is elsewhere. Says when it was kept.
    pub fn keep(&mut self, home: &Path, path: &str, text: &str) -> Result<String, String> {
        let kept = Message { careful: self.careful.load(Ordering::SeqCst), ..message("user", text) };
        session::append(home, path, &kept)?;
        let at = kept.at.clone();
        self.shown.push(kept);
        Ok(at)
    }

    /// A turn a colleague gives.
    pub fn deliver(&mut self, text: String) {
        (self.state, self.since) = ("trabalhando", now());
        self.task = text.lines().nth(1).unwrap_or_default().into();
        self.waiting.push(text.clone());
        let _ = self.say.send(Input::Deliver(text));
    }

    pub fn stop(&self) {
        let _ = self.say.send(Input::Stop);
    }

    pub fn rest(&self) {
        let _ = self.say.send(Input::Rest);
    }

    /// Ends the worker and its claude.
    pub fn close(&mut self) {
        let _ = self.say.send(Input::Close);
        if let Some(worker) = self.worker.take() {
            let _ = worker.join();
        }
    }

    pub fn heard(&mut self, report: Report) {
        match report {
            Report::Spoken => {}
            Report::Text(piece) => {
                (self.thinking, self.writing) = (false, true);
                self.partial.push_str(&piece);
            }
            Report::Thought(piece) => {
                if !self.thinking {
                    self.thought.clear();
                }
                (self.thinking, self.writing) = (true, false);
                self.thought = tail(&(std::mem::take(&mut self.thought) + &piece), THOUGHT).into();
            }
            Report::Tool(tool) => {
                (self.thinking, self.writing) = (false, false);
                self.tool = tool.map(|(name, input)| (name, brief(&input)));
            }
            Report::Note(kind, text) => {
                if kind == "error" {
                    self.failed.clone_from(&text);
                }
                let note = message(kind, &text);
                if kind == "error" {
                    self.take_code(&note.at);
                }
                self.shown.push(note);
            }
            Report::Code { at, code } => self.code.push(((!at.is_empty()).then_some(at), code)),
            Report::Message(m) => {
                match (m.role.as_str(), text_of(&m)) {
                    ("assistant", text) => {
                        self.writing = false;
                        self.partial.clear();
                        if let Some(text) = text {
                            self.said = text.into();
                            (self.last, self.last_at) = (text.lines().next().unwrap_or_default().chars().take(200).collect(), m.at.clone());
                        }
                    }
                    ("user", Some(text)) => {
                        if let Some(at) = self.waiting.iter().position(|w| w == text) {
                            self.waiting.remove(at);
                        }
                    }
                    _ => {}
                }
                self.shown.push(m);
            }
            Report::End(end, _) => {
                self.permit = None;
                (self.tool, self.task) = (None, String::new());
                self.partial.clear();
                self.thought.clear();
                (self.thinking, self.writing) = (false, false);
                match end {
                    End::Done(question) => {
                        self.state = if question.is_some() { "esperando você" } else { "terminou" };
                        self.question = question;
                    }
                    End::Failed => self.state = "com falha",
                    End::Stopped => {
                        // What still waited was not read, and will not be.
                        self.shown.extend(self.waiting.drain(..).map(|t| message("user", &t)));
                        let note = message("info", "interrompido");
                        self.take_code(&note.at);
                        self.shown.push(note);
                        self.state = "parado";
                    }
                }
                if !self.waiting.is_empty() {
                    (self.state, self.since, self.question) = ("trabalhando", now(), None);
                }
            }
        }
    }

    /// Gives the notice the turn that still waits for one.
    fn take_code(&mut self, at: &str) {
        if let Some((waiting, _)) = self.code.iter_mut().find(|(at, _)| at.is_none()) {
            *waiting = Some(at.into());
        }
    }

    /// The entries of this run, with what is being written and what waits.
    pub fn lines(&self) -> Vec<Value> {
        let partial = (!self.partial.is_empty()).then(|| message("assistant", &self.partial));
        let waiting: Vec<Message> = self.waiting.iter().map(|t| message("user", t)).collect();
        let mut lines = entries::entries(self.shown.iter().chain(&partial).chain(&waiting));
        let code: Vec<(String, Value)> = self.code.iter().filter_map(|(at, code)| Some((at.clone()?, code.clone()))).collect();
        crate::code::attach(&mut lines, &code);
        // Those carry the time of now, which would send them again and again.
        let settled = entries::entries(&self.shown).len();
        for line in lines.iter_mut().skip(settled) {
            if let Some(line) = line.as_object_mut() {
                line.remove("at");
            }
        }
        lines
    }
}

/// How much of a thought the screen is given, in bytes.
const THOUGHT: usize = 800;

/// The last `most` bytes of the text, not cutting a letter.
fn tail(text: &str, most: usize) -> &str {
    let from = (text.len().saturating_sub(most)..=text.len()).find(|at| text.is_char_boundary(*at)).unwrap_or(0);
    &text[from..]
}

/// Of what a call was given, the words that tell what it is about: a whole
/// file being written does not go to the screen with every piece of news.
fn brief(input: &Value) -> Value {
    const TOLD: [&str; 13] = ["description", "path", "file_path", "command", "url", "name", "title", "query", "to", "agent", "text", "source", "file"];
    let told = TOLD.iter().filter_map(|k| Some((k.to_string(), input[*k].as_str()?.chars().take(300).collect::<String>().into())));
    Value::Object(told.collect())
}

/// Puts in the conversation what waited, without running it.
pub fn shelve(home: &Path, path: &str) -> Result<(), String> {
    for text in session::queued(home, path) {
        keep_unread(home, path, &text)?;
        session::dequeue(home, path, &text)?;
    }
    Ok(())
}

/// Puts one message in the conversation, without running it.
pub fn keep_unread(home: &Path, path: &str, text: &str) -> Result<(), String> {
    session::append(home, path, &message("user", text))
}

/// The entries of messages that no conversation took yet.
pub fn unsent(texts: Vec<String>) -> Vec<Value> {
    let mut lines = entries::entries(&texts.iter().map(|t| message("user", t)).collect::<Vec<_>>());
    lines.iter_mut().filter_map(Value::as_object_mut).for_each(|l| {
        l.remove("at");
    });
    lines
}

#[path = "chat_acp.rs"]
mod over_acp;

/// What the user answered for a call before it ran: tool, input, yes.
/// The calls that ran, by name and input, for a program that does not say them.
type Ran = Arc<Mutex<Vec<(String, Value)>>>;

type Granted = Arc<Mutex<Vec<Grant>>>;

struct Grant {
    tool: String,
    input: Value,
    yes: bool,
    /// The file the card showed.
    target: Option<PathBuf>,
    /// For install_skill: the copy the user saw, or why nothing is installed.
    skill: Option<Result<Value, String>>,
}

struct Worker {
    voiced: Arc<Mutex<Vec<String>>>,
    /// The session of an agent that runs over ACP.
    acp: Option<acp::Session>,
    granted: Granted,
    ran: Ran,
    home: PathBuf,
    /// Where the conversation is kept: the agent, or the agent in a group.
    path: String,
    agent: String,
    aside: Arc<Mutex<Option<Aside>>>,
    tools: Tools,
    heard: Receiver<Input>,
    lines: Sender<Input>,
    report: Box<dyn Fn(Report) + Send>,
    process: Option<Process>,
    /// Cuts the tool that runs.
    stop: Arc<AtomicBool>,
    /// Counts the turns: `stop` is lowered at each, so it alone does not tell
    /// what was left running by one already stopped.
    turns: Arc<AtomicU64>,
    /// Reactions given to the model, which has said nothing since.
    telling: marks::Told,
    listing: Listing,
    /// What waits for a turn; true when a colleague gave it.
    queue: VecDeque<(String, bool)>,
    team: TeamCall,
    ask_user: AskUser,
    careful: Arc<AtomicBool>,
    from_user: Arc<AtomicBool>,
    /// The turn that runs was given by a colleague.
    delivery: bool,
    /// What the turn asked.
    asked: Arc<Mutex<Option<Asked>>>,
    checks: u64,
    /// The turn left work with another: its answer says what comes next.
    delegated: Arc<AtomicBool>,
    pass: Pass,
    /// When the limit of the account comes back, in seconds since 1970,
    /// when the last thing claude said of it is that it ran out.
    limited: Option<i64>,
    /// The last message of the agent saved in the turn.
    answered: std::cell::RefCell<String>,
}

/// What one run of the agent on one input wrote and used.
#[derive(Default)]
struct Pass {
    /// The text of its last message.
    last: String,
    wrote: bool,
    /// The tools it called, each with the start of what it was given.
    steps: Vec<String>,
}

impl Pass {
    fn read(&mut self, message: &Message) {
        let blocks = message.blocks.iter().flatten();
        for call in blocks.clone().filter_map(|b| b.tool_use.as_ref()) {
            let input: String = call.input.as_ref().map_or("", |i| i.get()).chars().take(200).collect();
            self.steps.push(format!("{} {input}", call.name));
        }
        if message.role == "assistant" {
            self.last = blocks.map(|b| b.text.as_str()).collect::<String>().trim().to_string();
            self.wrote |= !self.last.is_empty();
        }
    }
}

/// What a rate_limit_event says, when it can be read: when the limit comes
/// back, or None when it has not run out. Both windows must be back.
fn ran_out(event: &Value) -> Option<Option<i64>> {
    let windows: Vec<(f64, i64, bool)> = ["five_hour", "seven_day"]
        .iter()
        .filter_map(|name| {
            let w = &event["rate_limit_info"]["unifiedWindows"][name];
            let used = w["utilization"].as_f64().filter(|u| *u >= 0.0)?;
            let back = w["resetsAt"].as_i64().filter(|t| *t > 0)?;
            Some((used, back, w["status"] == "rejected"))
        })
        .collect();
    (!windows.is_empty()).then(|| windows.iter().filter(|w| w.2 || w.0 >= 1.0).map(|w| w.1).max())
}

/// Tools that leave work with someone else.
fn delegates(name: &str) -> bool {
    ["send_message", "start_task", "message_task", "channel_assign", "channel_transfer", background::START].contains(&name)
}

/// Why a turn did not reach its end.
enum Cut {
    Stopped,
    /// The engine is closing.
    Closed,
    Failed(String),
    /// The limit of the account ran out: when it comes back.
    Limited(i64),
    /// claude could not load the session to resume.
    Lost,
}

impl From<String> for Cut {
    fn from(why: String) -> Cut {
        Cut::Failed(why)
    }
}

/// What the lead's choice of who answers is asked with.
pub fn router(home: &Path, lead: &str, tools: &Tools) -> Result<(Options, String), String> {
    let (mut options, account, _) = prepare(home, lead, None, tools)?;
    if options.kind != "claude-code" {
        return Err("por enquanto o líder do grupo precisa ser um agente do Claude".into());
    }
    (options.system, options.tools) = (rooms::ROUTE_SYSTEM.into(), Vec::new());
    Ok((options, account))
}

/// One question to the model of the agent, with no tools and no history.
/// `cheap` takes the place of the model on an account of Claude.
pub fn aside_ask(home: &Path, agent: &str, system: &str, input: &str, tools: &Tools, cheap: Option<&str>) -> Result<String, String> {
    const PATIENCE: Duration = Duration::from_secs(90);
    let (mut options, account, _) = prepare(home, agent, None, tools)?;
    (options.system, options.tools, options.apps) = (system.into(), Vec::new(), Vec::new());
    if options.kind != "claude-code" {
        return over_acp::ask_alone(home, agent, options, &account, input, tools, PATIENCE);
    }
    if let Some(model) = cheap {
        (options.model, options.effort) = (model.into(), String::new());
    }
    let (said, spent) = claude::ask(&options, input, PATIENCE)?;
    usage::spend(home, agent, &account, usage::once(&spent));
    Ok(said)
}

/// The folder the turns of an agent run in: its own, else the one of its
/// space, else the user's.
pub fn workdir(home: &Path, path: &str) -> Result<PathBuf, String> {
    let loaded = agents::load(home, &accounts::load(home));
    let agent = loaded.agents.into_iter().find(|a| a.path == path).ok_or_else(|| format!("agente desconhecido: {path}"))?;
    let db = db::open(home)?;
    let parts: Vec<&str> = path.split('/').collect();
    let mut set = agent.workdir;
    if set.is_empty() {
        for i in (1..parts.len()).rev() {
            let space = agents::space(&db, &parts[..i].join("/"))?;
            if let Some(dir) = space.as_ref().and_then(|s| s.get("workdir")).and_then(Value::as_str).filter(|d| !d.is_empty()) {
                set = dir.into();
                break;
            }
        }
    }
    Ok(match set.as_str() {
        "" => PathBuf::from(std::env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).unwrap_or_default()),
        set => PathBuf::from(set),
    })
}

/// What the engine puts ahead of an agent's instructions in its own chat.
fn rules(path: &str, talks: bool) -> Vec<&'static str> {
    let mut rules = Vec::new();
    if talks {
        rules.push(team::GUIDANCE);
    }
    // Only Veronica, in her own chat, changes the team.
    if path == BUILTIN {
        rules.push(admin::GUIDANCE);
    }
    rules.extend([tasks::GUIDANCE, memory::GUIDANCE]);
    rules
}

/// agent.kept: the text the user cannot change, to be read on the agent's page.
pub fn kept(home: &Path, path: &str) -> Result<String, String> {
    let all = accounts::load(home);
    let agent = agents::load(home, &all).agents.into_iter().find(|a| a.path == path).ok_or_else(|| format!("agente desconhecido: {path}"))?;
    let mut kept = rules(path, team::talks(&agent));
    kept.push(boards::GUIDANCE);
    Ok(kept.join("\n\n"))
}

/// The lists of a turn: those in the instructions and the ones of today.
#[derive(Default)]
struct Listing {
    shown: Lists,
    now: Lists,
    /// The tools they were chosen with.
    tools: Vec<String>,
    /// What the message takes of them to a session that has others.
    note: String,
}

/// What the agent's file and its spaces say a process is started with.
fn prepare(home: &Path, path: &str, aside: Option<Aside>, tools: &Tools) -> Result<(Options, String, Listing), String> {
    let all = accounts::load(home);
    let loaded = agents::load(home, &all);
    let agent = loaded.agents.into_iter().find(|a| a.path == path).ok_or_else(|| format!("agente desconhecido: {path}"))?;
    let account = accounts::of_agent(&all, &agent.backend, &agent.provider)
        .filter(|a| matches!(a.kind.as_str(), "claude-code" | "codex" | "muse" | "gemini"))
        .ok_or("por enquanto só agentes em uma conta do Claude, do GPT, do Muse ou do Gemini respondem no Beta; troque o modelo do agente")?;
    if account.kind == "claude-code" && !tools.installed("claude-code") {
        return Err("baixe o Claude Code na página de provedores".into());
    }
    let (mut system, mut workdir) = (String::new(), agent.workdir.clone());
    let parts: Vec<&str> = path.split('/').collect();
    let mut inherited = String::new();
    let db = db::open(home)?;
    for i in 1..parts.len() {
        let name = parts[..i].join("/");
        let space = agents::space(&db, &name)?.ok_or_else(|| format!("espaço {name}: não foi lido"))?;
        let said = |key: &str| space.get(key).and_then(Value::as_str).unwrap_or_default();
        if !said("contexto").trim().is_empty() {
            system.push_str(&format!("## Contexto do espaço {name}\n{}\n\n", said("contexto").trim()));
        }
        if !said("workdir").is_empty() {
            inherited = said("workdir").into();
        }
    }
    system.push_str(&agent.instructions);
    let now = [memory::instructions(home, path, aside.is_none())?, skills::guidance(home).unwrap_or_default(), library::guidance(home).unwrap_or_default()];
    let head = system.len();
    // In the chat and in its tasks, which are given the tools aside.
    if aside.as_ref().is_none_or(|a| a.tools.iter().any(|t| boards::NAMES.contains(&t.as_str()))) {
        system.insert_str(0, &format!("{}\n\n", boards::GUIDANCE));
    }
    let summary = session::carry(home, path)?.filter(|_| aside.is_none());
    // Outside the chat it does not talk to the others, nor changes the team.
    let talks = aside.is_none() && team::talks(&agent);
    let chief = aside.is_none() && path == BUILTIN;
    if aside.is_none() {
        system.insert_str(0, &format!("{}\n\n", rules(path, talks).join("\n\n")));
    }
    if let Some(aside) = &aside {
        system.insert_str(0, &format!("{}\n", aside.system));
    }
    // Where the notes go, once the tools say which lists are shown.
    let notes_at = system.len() - head;
    if let Some(summary) = summary {
        system.push_str(&format!("\n\n{}", again::carried(&summary)));
    }
    if workdir.is_empty() {
        workdir = inherited;
    }
    let workdir = match workdir.as_str() {
        "" => PathBuf::from(std::env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).unwrap_or_default()),
        set => PathBuf::from(set),
    };
    let in_chat = aside.is_none();
    // The team tools come with part 4; asking the user is every agent's.
    // Every agent has the file and shell tools, but those its instructions take away; a line that cannot be read takes all.
    let taken = agents::restrictions(&agent.instructions).unwrap_or_else(|_| agents::restrictable());
    let mut given: Vec<String> = tools::NAMES.iter().filter(|n| !taken.contains(n)).map(|n| n.to_string()).collect();
    match aside {
        Some(aside) => given.extend(aside.tools),
        None => {
            given.push(ask::TOOL.into());
            given.push(ui::TOOL.into());
            given.push(again::NEW_CHAT.into());
            given.extend(tasks::NAMES.map(String::from));
            given.extend(memory::NAMES.map(String::from));
            given.extend(boards::NAMES.map(String::from));
            given.extend(workflows::TOOLS.map(String::from));
            if given.iter().any(|t| t == "shell") {
                given.extend(background::NAMES.map(String::from));
            }
        }
    }
    if talks {
        given.extend(team::NAMES.map(String::from));
    }
    if chief {
        given.extend(admin::NAMES.map(String::from));
    }
    // Only in the chat does the user ask for a skill to be installed.
    if in_chat {
        given.push(skills_install::TOOL.into());
    }
    // Every turn of every agent, outside the chat too.
    if !now[1].is_empty() {
        given.push(skills::TOOL.into());
    }
    if !now[2].is_empty() {
        given.extend(library::NAMES.map(String::from));
        given.push(library::WRITE.into());
    }
    // A file goes to a card, or comes from one, only by who reads or writes files.
    let (reads, writes) = (given.iter().any(|t| t == "read_file"), given.iter().any(|t| t == "write_file"));
    given.retain(|t| (t != "attach_file" || reads) && (t != "get_attachment" || writes));
    let marker = session::marker(home, path);
    let kept = listed::kept(&marker, &account.id, &given, &now, chrono::Utc::now().timestamp()).filter(|_| account.kind == "claude-code");
    let shown = kept.unwrap_or(&now).clone();
    if !shown[0].is_empty() {
        system.insert_str(notes_at, &format!("{}\n\n", shown[0]));
    }
    for list in shown[1..].iter().filter(|l| !l.is_empty()) {
        system.push_str(&format!("\n\n{list}"));
    }
    let note = kept.and(marker.told.as_ref()).map(|told| listed::note(told, &now)).unwrap_or_default();
    let listing = Listing { shown, now, tools: given.clone(), note };
    let options = Options {
        kind: account.kind.clone(),
        bin: match account.kind.as_str() {
            "codex" => tools.adapter.clone(),
            "muse" => tools.muse.clone(),
            "gemini" => tools.gemini.clone(),
            _ => tools.claude.clone(),
        },
        workdir,
        config: account.home.clone(),
        model: agent.model.clone(),
        effort: agent.effort.clone(),
        system,
        tools: given,
        apps: Vec::new(),
        confirm: agent.confere_termino != Some(false),
    };
    Ok((options, account.id.clone(), listing))
}

impl Worker {
    fn run(&mut self) {
        loop {
            if let Some((text, delivery)) = self.queue.pop_front() {
                self.delivery = delivery;
                self.from_user.store(!delivery, Ordering::SeqCst);
                let ended = |report: &dyn Fn(Report), end| report(Report::End(end, delivery));
                match self.turn(&text) {
                    Ok(question) => ended(&self.report, End::Done(question)),
                    Err(Cut::Closed) => break,
                    Err(Cut::Stopped) => {
                        self.queue.clear();
                        if let Err(why) = session::drop_queue(&self.home, &self.path) {
                            (self.report)(Report::Note("error", why));
                        }
                        ended(&self.report, End::Stopped);
                    }
                    Err(Cut::Failed(why)) => {
                        (self.report)(Report::Note("error", why));
                        ended(&self.report, End::Failed);
                    }
                    // Told apart before here.
                    Err(Cut::Lost | Cut::Limited(_)) => ended(&self.report, End::Failed),
                }
                continue;
            }
            match self.heard.recv() {
                Ok(Input::Say(text)) => self.queue.push_back((text, false)),
                Ok(Input::Deliver(text)) => self.queue.push_back((text, true)),
                Ok(Input::Line(number, None)) => self.ended(number),
                Ok(Input::Rest) => (self.process, self.acp) = (None, None),
                Ok(Input::Close) | Err(_) => break,
                _ => {}
            }
        }
    }

    /// What a message said in a call takes with it, told to who listens.
    fn spoken(&self, text: &str) -> &'static str {
        let mut voiced = self.voiced.lock().unwrap_or_else(|e| e.into_inner());
        let Some(at) = voiced.iter().position(|v| v == text) else { return "" };
        voiced.remove(at);
        (self.report)(Report::Spoken);
        crate::call::NOTE
    }

    /// The reactions that go with a message of the user.
    fn tell(&mut self) -> Result<String, String> {
        marks::tell(&self.home, &self.path, &mut self.telling)
    }

    fn save(&self, message: &Message) -> Result<(), Cut> {
        let careful = self.careful.load(Ordering::SeqCst);
        let kept = Message { careful, usage: message.usage.clone(), stop_reason: message.stop_reason.clone(), ..copy(message) };
        session::append(&self.home, &self.path, &kept)?;
        if message.role == "assistant" {
            self.answered.borrow_mut().clone_from(&message.at);
        }
        // It is part of the conversation now: no longer waiting.
        if let Some(text) = text_of(message).filter(|_| message.role == "user") {
            session::dequeue(&self.home, &self.path, text)?;
        }
        Ok(())
    }

    fn turn(&mut self, text: &str) -> Result<Option<Asked>, Cut> {
        self.turns.fetch_add(1, Ordering::SeqCst);
        self.stop.store(false, Ordering::SeqCst);
        // A turn that failed before the model answered told nothing.
        self.telling.clear();
        *self.asked.lock().unwrap_or_else(|e| e.into_inner()) = None;
        let started = Instant::now();
        let user = message("user", text);
        self.save(&user)?;
        (self.report)(Report::Message(user));
        if ask::answers_delivery(&self.home, &self.path, text) {
            self.from_user.store(false, Ordering::SeqCst);
        }
        ask::save(&self.home, &self.path, None, false)?;
        let aside = self.aside.lock().unwrap_or_else(|e| e.into_inner()).clone();
        // The model may get a skill with the message; only what was typed is
        // saved. A colleague calls none: what is delivered calls only by the
        // message of the user it came from.
        let called = match &aside {
            _ if !self.delivery => text,
            Some(aside) => &aside.called,
            None => "",
        };
        let mut given = skills::attach(&self.home, called, text);
        if !called.is_empty() {
            given += &self.tell()?;
        }
        given += self.spoken(text);
        let (mut options, account, listing) = prepare(&self.home, &self.agent, aside.clone(), &self.tools)?;
        given += &listing.note;
        self.listing = listing;
        self.offer_apps(&mut options);
        self.delegated.store(false, Ordering::SeqCst);
        self.limited = None;
        // Only the turns of the chat itself tell what they changed.
        let direct = aside.is_none() && !self.path.starts_with(['#', '~', '!']);
        let before = direct.then(|| crate::code::before(&self.home, &options.workdir)).flatten();
        self.answered.borrow_mut().clear();
        let end = self.go_on(text, given, options, account, started);
        if let Some(before) = before.filter(|_| !matches!(end, Err(Cut::Closed))) {
            let at = if end.is_ok() { self.answered.borrow().clone() } else { String::new() };
            if let Some(code) = crate::code::after(&self.home, &self.path, before, &at) {
                (self.report)(Report::Code { at, code });
            }
        }
        end?;
        self.questions()
    }

    /// Adds the tools of the apps marked on the agent. It may go to the
    /// network, so only a turn does it, not the choice of who answers.
    fn offer_apps(&mut self, options: &mut Options) {
        let loaded = agents::load(&self.home, &accounts::load(&self.home));
        let marked = loaded.agents.into_iter().find(|a| a.path == self.agent).map(|a| a.mcp).unwrap_or_default();
        if marked.is_empty() {
            return;
        }
        let (found, warnings) = apps::tools(&self.home, &marked);
        for why in warnings {
            (self.report)(Report::Note("info", why));
        }
        options.tools.extend(found.iter().map(|t| t.name.clone()));
        options.apps = found;
    }

    /// Runs the agent on `given`, and again while the turn is not one to end:
    /// with no text where one was to be read, or with the request not done.
    fn go_on(&mut self, request: &str, mut given: String, options: Options, account: String, started: Instant) -> Result<(), Cut> {
        let (mut wrote, mut retried, mut continues, mut idle) = (false, false, 0, 0);
        let mut steps = Vec::new();
        let mut waits = 0;
        loop {
            self.pass = Pass::default();
            match self.run_pass(&given, options.clone(), account.clone(), started) {
                Err(Cut::Limited(back)) => {
                    waits += 1;
                    self.wait_limit(back, waits)?;
                    // A run that wrote and called nothing did nothing: the
                    // same goes again. Else the agent goes on from there.
                    let done = std::mem::take(&mut self.pass);
                    if done.wrote || !done.steps.is_empty() {
                        wrote |= done.wrote;
                        steps.extend(done.steps);
                        given = again::limit_note();
                        let saved = message("user", &given);
                        self.save(&saved)?;
                        (self.report)(Report::Message(saved));
                    }
                    continue;
                }
                done => done?,
            }
            let pass = std::mem::take(&mut self.pass);
            wrote |= pass.wrote;
            let used = !pass.steps.is_empty();
            steps.extend(pass.steps);
            // A question, work left with another, or something new from the
            // user already say what comes next.
            let asked = self.asked.lock().unwrap_or_else(|e| e.into_inner()).is_some();
            if asked || self.delegated.load(Ordering::SeqCst) || self.queue.iter().any(|q| !q.1) {
                return Ok(());
            }
            let note = if !wrote {
                let read_report = request.starts_with(&format!("{} — relatório", team::NOTICE));
                if !self.from_user.load(Ordering::SeqCst) && !read_report {
                    return Ok(());
                }
                if retried {
                    self.info(again::EMPTY_WARNING.into());
                    return Ok(());
                }
                retried = true;
                self.info("o turno terminou sem nenhum texto: o agente foi chamado mais uma vez para responder".into());
                again::empty_note()
            } else {
                if !options.confirm || pass.last.is_empty() || !self.answers_someone(request) {
                    return Ok(());
                }
                if continues > 0 {
                    idle = if used { 0 } else { idle + 1 };
                    if idle >= again::MAX_IDLE {
                        self.info("continuação automática: parou depois de duas continuações sem nenhum passo".into());
                        return Ok(());
                    }
                }
                if continues == again::MAX_CONTINUES {
                    self.info(format!("continuação automática: limite de {} continuações atingido", again::MAX_CONTINUES));
                    return Ok(());
                }
                let n = continues + 1;
                let (note, line) = if again::stopped_before_next_step(&pass.last) {
                    (again::step_note(n), format!("continuação automática: continua {n} de {} (anunciou o próximo passo e parou)", again::MAX_CONTINUES))
                } else {
                    let Some(missing) = self.check_done(&options, &account, again::check_input(request, &steps, &pass.last))? else { return Ok(()) };
                    (again::check_note(&missing, n), format!("conferência de término: continua {n} de {}. Falta: {missing}", again::MAX_CONTINUES))
                };
                // Veronica goes on where the agent asked the user: from here
                // the turn asks before acting, and so does who it hands work.
                if again::asks_leave(&pass.last) {
                    (self.team)(team::CAREFUL, &Value::Null)?;
                }
                continues = n;
                // The answer is the one of the pass that follows.
                wrote = false;
                self.info(line);
                note
            };
            let saved = message("user", &note);
            self.save(&saved)?;
            (self.report)(Report::Message(saved));
            given = note;
        }
    }

    /// Waits for the limit of the account to come back, hearing Stop.
    fn wait_limit(&mut self, back: i64, n: usize) -> Result<(), Cut> {
        let now = chrono::Local::now();
        let wait = again::limit_wait(Some(back - now.timestamp()), true, n);
        let at = |t: chrono::DateTime<chrono::Local>, form: &str| t.format(form).to_string();
        if n > again::MAX_WAITS {
            self.info(format!("o provedor continua recusando depois de {} esperas: o turno termina com falha", again::MAX_WAITS));
            return Err(Cut::Failed("o limite de uso da conta acabou".into()));
        }
        if wait > Duration::from_secs(24 * 3600) {
            let back = chrono::DateTime::from_timestamp(back, 0).map_or_else(|| now, |t| t.into());
            self.info(format!("o limite de uso só volta em {}: o turno não espera tanto e termina com falha", at(back, "%d/%m %H:%M")));
            return Err(Cut::Failed("o limite de uso da conta acabou".into()));
        }
        let until = at(now + wait, "%H:%M");
        self.info(format!("o limite de uso da conta acabou: o turno espera até {until} e continua sozinho (espera {n} de {}; Stop desiste)", again::MAX_WAITS));
        (self.report)(Report::Tool(Some((format!("esperando o provedor até {until}"), json!({})))));
        let end = Instant::now() + wait / self.tools.pace.max(1);
        while Instant::now() < end {
            self.wait_a_little(end.saturating_duration_since(Instant::now()))?;
        }
        (self.report)(Report::Tool(None));
        self.info("a espera acabou: o turno continua".into());
        Ok(())
    }

    fn info(&self, text: String) {
        (self.report)(Report::Note("info", text));
    }

    /// Whether someone waits for this turn to do what was asked.
    fn answers_someone(&self, request: &str) -> bool {
        self.from_user.load(Ordering::SeqCst)
            || request.starts_with("[sala ")
            || tasks::split(&self.path).is_some()
            || (self.team)(team::OWES, &Value::Null).is_ok_and(|said| !said.is_empty())
    }

    /// Asks the model whether the request is done: what is missing when it is
    /// not. In doubt, and when the question fails, it is done.
    fn check_done(&mut self, options: &Options, account: &str, input: String) -> Result<Option<String>, Cut> {
        let options = Options { system: again::CHECK_SYSTEM.into(), tools: Vec::new(), apps: Vec::new(), ..options.clone() };
        if options.kind != "claude-code" {
            return match self.ask_acp(options, account, &input, again::CHECK_PATIENCE) {
                Ok(answer) => Ok(answer.as_deref().and_then(again::verdict)),
                Err(Cut::Failed(why)) => {
                    self.info(format!("conferência de término não rodou: {why}"));
                    Ok(None)
                }
                Err(cut) => Err(cut),
            };
        }
        // It only classifies: the cheap model does, whatever the agent runs on.
        let options = Options { model: "haiku".into(), ..options };
        let (say, said) = mpsc::channel();
        let (home, agent, account) = (self.home.clone(), self.agent.clone(), account.to_string());
        thread::spawn(move || {
            say.send(claude::ask(&options, &input, again::CHECK_PATIENCE).map(|(said, spent)| {
                usage::spend(&home, &agent, &account, usage::once(&spent));
                said
            }))
        });
        loop {
            match said.try_recv() {
                Ok(Ok(answer)) => return Ok(again::verdict(&answer)),
                Ok(Err(why)) => {
                    self.info(format!("conferência de término não rodou: {why}"));
                    return Ok(None);
                }
                Err(TryRecvError::Disconnected) => return Ok(None),
                Err(TryRecvError::Empty) => self.wait_a_little(Duration::from_millis(50))?,
            }
        }
    }

    /// Waits outside a run of the program, hearing Stop and keeping what
    /// arrives for later.
    fn wait_a_little(&mut self, most: Duration) -> Result<(), Cut> {
        match self.heard.recv_timeout(most) {
            Ok(Input::Say(text)) => self.queue.push_back((text, false)),
            Ok(Input::Deliver(text)) => self.queue.push_back((text, true)),
            Ok(Input::Stop) => return Err(Cut::Stopped),
            Ok(Input::Close) | Err(RecvTimeoutError::Disconnected) => return Err(Cut::Closed),
            Ok(Input::Line(number, None)) => self.ended(number),
            _ => {}
        }
        Ok(())
    }

    /// The program of this number ended while nothing was asked of it.
    fn ended(&mut self, number: u64) {
        if self.process.as_ref().is_some_and(|p| p.number == number) {
            self.process = None;
        }
        if self.acp.as_ref().is_some_and(|s| s.number == number) {
            self.acp = None;
        }
    }

    /// One run of the agent on one input.
    fn run_pass(&mut self, given: &str, options: Options, account: String, started: Instant) -> Result<(), Cut> {
        if self.process.as_ref().is_some_and(|p| p.options != options) {
            self.process = None;
        }
        if options.kind != "claude-code" {
            self.process = None;
            return self.turn_acp(given, options, account, started);
        }
        self.acp = None;
        let mut marker = session::marker(&self.home, &self.path);
        let mut begun = false;
        if self.process.is_none() {
            let resume = Some(marker.claude_session_id.clone()).filter(|id| !id.is_empty() && marker.account == account);
            let fresh = match self.start(options.clone(), resume.as_deref()) {
                Err(Cut::Lost) => {
                    (self.report)(Report::Note("info", "não deu para retomar a sessão anterior do claude; começou uma nova".into()));
                    self.start(options.clone(), None)?
                }
                other => other?,
            };
            begun = !fresh.is_empty();
            marker = Marker { backend: "claude-code".into(), claude_session_id: resume.filter(|_| fresh.is_empty()).unwrap_or(fresh), account, ..marker };
        }
        let Some(mut process) = self.process.take() else { return Err(Cut::Failed("o claude não iniciou".into())) };
        process.write(&json!({"type": "user", "message": {"role": "user", "content": files::claude_content(&self.home, &self.path, given)}}))?;
        // A session just begun had no message to take what changed.
        let listing = &self.listing;
        let told = if begun { &listing.shown } else { &listing.now };
        (marker.told, marker.listed, marker.tools) = (Some(told.clone()), Some(listing.shown.clone()), listing.tools.clone());
        marker.at = chrono::Utc::now().timestamp();
        session::save_marker(&self.home, &self.path, &marker)?;

        let mut turn = Turn { assembler: Assembler::default(), held: None, context: 0 };
        let end = self.follow(&mut process, &mut turn, &mut marker);
        // What was seen is kept, however the turn ended.
        let mut rest = Vec::new();
        turn.assembler.finish(&mut rest);
        self.keep(&mut turn, rest)?;
        if let Some(mut last) = turn.held.take() {
            if let Ok(result) = &end {
                last.usage = Some(spent_on(result, &options.model, turn.context, started.elapsed()));
            }
            self.save(&last)?;
        }
        marker.at = chrono::Utc::now().timestamp();
        session::save_marker(&self.home, &self.path, &marker)?;
        let result = match end {
            Ok(result) => {
                self.process = Some(process);
                result
            }
            Err(cut) => return Err(cut),
        };
        if result["is_error"] == true {
            // Another process goes on after the wait, from the same session.
            if let Some(back) = self.limited.take() {
                self.process = None;
                return Err(Cut::Limited(back));
            }
            return Err(Cut::Failed(failure(&result)));
        }
        Ok(())
    }

    /// What the turn asked, kept for when the app opens again.
    fn questions(&mut self) -> Result<Option<Asked>, Cut> {
        let asked = self.asked.lock().unwrap_or_else(|e| e.into_inner()).take();
        if let Some(what) = &asked {
            ask::save(&self.home, &self.path, Some((what, &now())), !self.from_user.load(Ordering::SeqCst))?;
        }
        Ok(asked)
    }

    /// The server of the tools of the agent, as `options` says.
    fn tool_server(&mut self, options: &Options) -> Result<mcp::Server, String> {
        let apps = options.apps.clone();
        let specs = options
            .tools
            .iter()
            .filter_map(|name| {
                if let Some(app) = apps.iter().find(|a| a.name == *name) {
                    return Some((app.name.clone(), app.description.clone(), app.schema.clone()));
                }
                let (description, schema) = if name == ask::TOOL { Some(ask::spec()) } else if name == ui::TOOL { Some(ui::spec()) } else if name == again::NEW_CHAT { Some(again::new_chat_spec()) } else { tools::spec(name).or_else(|| team::spec(name)).or_else(|| rooms::spec(name)).or_else(|| tasks::spec(name)).or_else(|| memory::spec(name)).or_else(|| boards::spec(name)).or_else(|| workflows::spec(name)).or_else(|| admin::spec(name)).or_else(|| background::spec(name)).or_else(|| skills::spec(name)).or_else(|| skills_install::spec(name)).or_else(|| library::spec(name)) }?;
                Some((name.clone(), description.to_string(), schema))
            })
            .collect();
        let (workdir, stop, asked) = (options.workdir.clone(), self.stop.clone(), self.asked.clone());
        let team = self.team.clone();
        let (home, agent) = (self.home.clone(), self.agent.clone());
        // What was answered before the tool ran is not asked again.
        let (ask_user, granted) = (self.ask_user.clone(), self.granted.clone());
        let ask_user = move |pending: Pending| {
            let mut granted = granted.lock().unwrap_or_else(|e| e.into_inner());
            match granted.iter().position(|g| g.tool == pending.tool && g.input == pending.input) {
                Some(at) => {
                    let grant = granted.remove(at);
                    // The file may have been swapped since the card.
                    let _ = pending.answer.send(grant.yes && grant.target == pending.card.target);
                }
                None => ask_user(pending),
            }
        };
        let delegated = self.delegated.clone();
        let careful = self.careful.clone();
        let from_user = self.from_user.clone();
        let decided = self.granted.clone();
        let github = self.tools.github.clone();
        let turns = self.turns.clone();
        // Only Gemini does not say what it passed to a tool.
        let ran = (options.kind == "gemini").then(|| self.ran.clone());
        mcp::Server::start(
            specs,
            Box::new(move |name, input| {
                if delegates(name) {
                    delegated.store(true, Ordering::SeqCst);
                }
                if let Some(ran) = &ran {
                    ran.lock().unwrap_or_else(|e| e.into_inner()).push((name.to_string(), input.clone()));
                }
                // It only reads inside skills/: there is nothing to ask.
                if name == skills::TOOL {
                    let done = skills::read(&home, input["name"].as_str().unwrap_or_default(), input["file"].as_str());
                    permit::record(&home, &agent, name, input, true, &done);
                    return done;
                }
                // They only read inside the libraries: there is nothing to ask.
                if library::NAMES.contains(&name) {
                    let done = library::call(&home, name, input);
                    permit::record(&home, &agent, name, input, true, &done);
                    return done;
                }
                // Asked of every agent, the free ones too: what is written here
                // is read by all of them.
                if name == library::WRITE {
                    // Over ACP the card was asked before the call: what was
                    // shown there is what is written, over the version of then.
                    let before = {
                        let mut all = decided.lock().unwrap_or_else(|e| e.into_inner());
                        let same = |g: &Grant| g.tool == name && ["library", "path", "content"].iter().all(|k| g.input[*k] == input[*k]);
                        all.iter().position(same).map(|at| all.remove(at))
                    };
                    let (shown, yes) = match before {
                        Some(grant) => (grant.input, grant.yes && !stop.load(Ordering::SeqCst)),
                        None => {
                            let (shown, file) = match library::propose(&home, input) {
                                Ok(proposal) => proposal,
                                Err(why) => {
                                    let done = Err(why);
                                    permit::record(&home, &agent, name, input, false, &done);
                                    return done;
                                }
                            };
                            let (answer, heard) = mpsc::channel();
                            let card = permit::Card { target: Some(file), outside: false, always: false, app: None };
                            ask_user(Pending { id: claude::uuid(), tool: name.into(), input: shown.clone(), workdir: workdir.clone(), card, answer });
                            (shown, permit::wait(heard, &stop))
                        }
                    };
                    let done = match yes {
                        true => library::apply(&home, &shown),
                        false => Err(format!("{name}: o usuário não permitiu; nada foi gravado")),
                    };
                    permit::record(&home, &agent, name, input, yes, &done);
                    return done;
                }
                // It only reads the steps of the workflows.
                if name == workflows::LIST {
                    let done = team(name, input);
                    permit::record(&home, &agent, name, input, true, &done);
                    return done;
                }
                // What it writes runs later, alone: asked of every agent, the
                // free ones too, and only in a turn the user started.
                if name == workflows::SAVE {
                    let allowed = || -> Result<Value, String> {
                        if !from_user.load(Ordering::SeqCst) {
                            return Err(format!("{name}: só atende pedido do usuário: este turno não veio de uma mensagem dele"));
                        }
                        // Over ACP the card was asked before the call: what was
                        // shown there is what is written.
                        let before = {
                            let mut all = decided.lock().unwrap_or_else(|e| e.into_inner());
                            let same = |g: &Grant| g.tool == name && ["workflowId", "name", "cron", "steps"].iter().all(|k| g.input[*k] == input[*k]);
                            all.iter().position(same).map(|at| all.remove(at))
                        };
                        let (shown, yes) = match before {
                            Some(grant) => (grant.input, grant.yes && !stop.load(Ordering::SeqCst)),
                            None => {
                                let shown = workflows::prepare(&home, input)?;
                                let (answer, heard) = mpsc::channel();
                                let card = permit::Card { target: None, outside: false, always: false, app: None };
                                ask_user(Pending { id: claude::uuid(), tool: name.into(), input: shown.clone(), workdir: workdir.clone(), card, answer });
                                (shown, permit::wait(heard, &stop))
                            }
                        };
                        yes.then_some(shown).ok_or_else(|| format!("{name}: o usuário não permitiu; nada foi gravado"))
                    }();
                    let approved = allowed.is_ok();
                    let done = allowed.and_then(|shown| team(name, &shown));
                    permit::record(&home, &agent, name, input, approved, &done);
                    return done;
                }
                if name == again::NEW_CHAT {
                    // As an essential note: only what the user asked writes
                    // the instructions of the next conversation.
                    let allowed = from_user.load(Ordering::SeqCst) && !careful.load(Ordering::SeqCst);
                    let done = match allowed {
                        true => again::summary(input).and_then(|summary| team(name, &json!({ "summary": summary }))),
                        false => Err("só atende turno de mensagem do usuário".into()),
                    }
                    .map_err(|why| format!("{name}: {why}"));
                    permit::record(&home, &agent, name, input, allowed, &done);
                    return done;
                }
                // They touch the agent's folder: decided as the tools of files are.
                if notes::IN_FOLDER.contains(&name) {
                    // The folder is the engine's to say: what was sent there is dropped.
                    let mut input = input.clone();
                    if let Err(why) = notes::prepare(&home, &workdir, name, &mut input) {
                        let done = Err(format!("{name}: {why}"));
                        permit::record(&home, &agent, name, &input, false, &done);
                        return done;
                    }
                    let question = |tool: &str, input: &Value, card: permit::Card| {
                        let (answer, heard) = mpsc::channel();
                        ask_user(Pending { id: claude::uuid(), tool: tool.into(), input: input.clone(), workdir: workdir.clone(), card, answer });
                        heard
                    };
                    let caller = permit::Caller { home: &home, agent: &agent, workdir: &workdir, stop: &stop };
                    return permit::run(caller, name, &input, &question, || Some(team(name, &input)));
                }
                if team::NAMES.contains(&name) || rooms::NAMES.contains(&name) || tasks::NAMES.contains(&name) || memory::NAMES.contains(&name) || boards::NAMES.contains(&name) || name == background::STOP {
                    let done = team(name, input);
                    permit::record(&home, &agent, name, input, true, &done);
                    return done;
                }
                if let Some(app) = apps.iter().find(|a| a.name == name) {
                    let question = |tool: &str, input: &Value, card: permit::Card| {
                        let (answer, heard) = mpsc::channel();
                        ask_user(Pending { id: claude::uuid(), tool: tool.into(), input: input.clone(), workdir: workdir.clone(), card, answer });
                        heard
                    };
                    let caller = permit::Caller { home: &home, agent: &agent, workdir: &workdir, stop: &stop };
                    return permit::app_run(caller, name, input, app.read_only, &question, || match apps_cli::is(&app.app) {
                        true => apps_cli::call(&home, name, input, &workdir, &stop),
                        false => apps::call_same(&home, name, input, &app.revision),
                    });
                }
                if name == skills_install::TOOL {
                    let turn = turns.load(Ordering::SeqCst);
                    // Over ACP the card was asked before the call, not here.
                    let before = {
                        let mut all = decided.lock().unwrap_or_else(|e| e.into_inner());
                        all.iter().position(|g| g.skill.is_some() && g.input == *input).and_then(|at| all.remove(at).skill)
                    };
                    let ready = match before {
                        Some(ready) => ready,
                        None if !from_user.load(Ordering::SeqCst) => Err(skills_install::NOT_ASKED.into()),
                        None => skills_install::offer(&home, input["source"].as_str().unwrap_or_default(), &github, &Default::default(), |shown| {
                            // The download may outlive the turn that asked.
                            if turns.load(Ordering::SeqCst) != turn {
                                return false;
                            }
                            let (answer, heard) = mpsc::channel();
                            let card = permit::Card { target: None, outside: false, always: false, app: None };
                            ask_user(Pending { id: claude::uuid(), tool: name.into(), input: shown, workdir: workdir.clone(), card, answer });
                            permit::wait(heard, &stop)
                        }),
                    };
                    let approved = ready.is_ok();
                    // The engine installs, one at a time with Settings.
                    let done = ready.and_then(|call| team(name, &call)).map_err(|why| format!("{name}: {why}"));
                    permit::record(&home, &agent, name, input, approved, &done);
                    return done;
                }
                if admin::NAMES.contains(&name) {
                    let allowed = || -> Result<Value, String> {
                        if admin::reads(name) {
                            return Ok(input.clone());
                        }
                        if !from_user.load(Ordering::SeqCst) {
                            return Err("só atende pedido do usuário: este turno não veio de uma mensagem dele".into());
                        }
                        let input = admin::prepare(&home, name, input)?;
                        let mut shown = input.clone();
                        if let Some(note) = admin::note(&home, name, &input) {
                            shown["aviso"] = note.into();
                        }
                        let (answer, heard) = mpsc::channel();
                        let card = permit::Card { target: None, outside: false, always: false, app: None };
                        ask_user(Pending { id: claude::uuid(), tool: name.into(), input: shown, workdir: workdir.clone(), card, answer });
                        if permit::wait(heard, &stop) {
                            Ok(input)
                        } else {
                            Err("o usuário não permitiu".into())
                        }
                    }();
                    let approved = allowed.is_ok();
                    let done = allowed.and_then(|input| team(name, &input)).map_err(|why| format!("{name}: {why}"));
                    permit::record(&home, &agent, name, input, approved, &done);
                    return done;
                }
                // It only draws on the screen: there is nothing to ask.
                if name == ui::TOOL {
                    let shown = ui::parse(input).map_err(|e| format!("{name}: {e}"))?;
                    if shown.fields.is_empty() {
                        return Ok(ui::SHOWN.into());
                    }
                    let mut asked = asked.lock().unwrap_or_else(|e| e.into_inner());
                    if asked.is_some() {
                        return Err(format!("{name}: {}", ui::TWICE));
                    }
                    *asked = Some(Asked::Form(ui::Form { id: claude::uuid(), title: shown.title, fields: shown.fields }));
                    return Ok(ui::ASKED.into());
                }
                if name != ask::TOOL {
                    // The card and the record show the limit that will count.
                    let mut input = input.clone();
                    if name == background::START {
                        input["minutes"] = background::minutes(&input["minutes"]).into();
                    }
                    let input = &input;
                    let question = |tool: &str, input: &Value, card: permit::Card| {
                        let (answer, heard) = mpsc::channel();
                        ask_user(Pending { id: claude::uuid(), tool: tool.into(), input: input.clone(), workdir: workdir.clone(), card, answer });
                        heard
                    };
                    let caller = permit::Caller { home: &home, agent: &agent, workdir: &workdir, stop: &stop };
                    // What runs aside is started by the engine, which outlives the turn.
                    let aside = || {
                        (name == background::START).then(|| team(name, &json!({"command": input["command"], "minutes": input["minutes"], "workdir": workdir.display().to_string()})))
                    };
                    return permit::run(caller, name, input, &question, aside);
                }
                let questions = ask::parse(input).map_err(|e| format!("{name}: {e}"))?;
                let mut asked = asked.lock().unwrap_or_else(|e| e.into_inner());
                // Questions may be asked again, but not over a form.
                if matches!(*asked, Some(Asked::Form(_))) {
                    return Err(format!("{name}: {}", ui::TWICE));
                }
                *asked = Some(Asked::Questions(questions));
                Ok(ask::ASKED.into())
            }),
        )
    }

    /// Starts and checks a process. Returns the id of the new session, or ""
    /// when `resume` goes on.
    fn start(&mut self, options: Options, resume: Option<&str>) -> Result<String, Cut> {
        let server = self.tool_server(&options)?;
        let fresh = if resume.is_none() { claude::uuid() } else { String::new() };
        let mut process = Process::start(options, server, resume, &fresh, self.lines.clone())?;
        self.check(&mut process, resume.is_some())?;
        self.process = Some(process);
        Ok(fresh)
    }

    /// Before the first message: the process has only the agent's tools.
    fn check(&mut self, process: &mut Process, resuming: bool) -> Result<(), Cut> {
        let ask = |pending: &mut HashMap<String, &'static str>, checks: &mut u64, process: &mut Process, subtype: &'static str| {
            *checks += 1;
            let id = format!("veronica-check-{checks}");
            // A failed write is not final: the reason comes in what it wrote.
            let _ = process.control(&id, subtype);
            pending.insert(id, subtype);
        };
        let mut pending = HashMap::new();
        for subtype in ["get_context_usage", "mcp_status"] {
            ask(&mut pending, &mut self.checks, process, subtype);
        }
        let limit = Instant::now() + CHECK_LIMIT;
        while !pending.is_empty() {
            let line = match self.heard.recv_timeout(limit.saturating_duration_since(Instant::now())) {
                Ok(Input::Line(number, line)) if number == process.number => line,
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
                Ok(_) => continue,
                Err(RecvTimeoutError::Timeout) => return Err(Cut::Failed("o claude não respondeu à conferência das ferramentas".into())),
            };
            let Some(line) = line else { return Err(Cut::Failed("o claude fechou antes de começar; confira se a conta está logada".into())) };
            let Ok(event) = serde_json::from_str::<Value>(&line) else { continue };
            match event["type"].as_str() {
                Some("control_response") => {
                    let response = &event["response"];
                    let Some(subtype) = response["request_id"].as_str().and_then(|id| pending.remove(id)) else { continue };
                    if !claude::check_control(subtype, response, &process.options.tools)? {
                        thread::sleep(Duration::from_millis(200));
                        ask(&mut pending, &mut self.checks, process, subtype);
                    }
                }
                Some("result") => {
                    let why = event["errors"][0].as_str().unwrap_or_default();
                    let lost = why.starts_with("No conversation found") || why.contains("--resume requires a valid session");
                    if resuming && lost {
                        return Err(Cut::Lost);
                    }
                    return Err(Cut::Failed(failure(&event)));
                }
                _ => {}
            }
        }
        Ok(())
    }

    /// Saves what is complete, holding the newest message of the agent: the
    /// last one of the turn takes its usage.
    fn keep(&mut self, turn: &mut Turn, messages: Vec<Message>) -> Result<(), Cut> {
        if !messages.is_empty() && !self.telling.is_empty() {
            marks::told(&self.home, &self.path, &std::mem::take(&mut self.telling))?;
        }
        for mut m in messages {
            m.at = now();
            self.pass.read(&m);
            (self.report)(Report::Message(copy(&m)));
            if let Some(held) = turn.held.take() {
                self.save(&held)?;
            }
            if m.role == "assistant" {
                turn.held = Some(m);
            } else {
                self.save(&m)?;
            }
        }
        Ok(())
    }

    /// The events of the turn, until its result.
    fn follow(&mut self, process: &mut Process, turn: &mut Turn, marker: &mut Marker) -> Result<Value, Cut> {
        let mut running: HashSet<String> = HashSet::new();
        let mut unread: HashMap<String, String> = HashMap::new();
        let mut interrupted: Option<Instant> = None;
        loop {
            // A message joins the turn only while a tool runs: written while
            // the model writes, it would start a turn of its own.
            // Never into a colleague's turn: its answer goes back to them.
            while !self.delivery && process.replays && interrupted.is_none() && !running.is_empty() {
                if self.queue.front().is_none_or(|q| q.1) {
                    break;
                }
                let Some((text, _)) = self.queue.pop_front() else { break };
                let id = claude::uuid();
                unread.insert(id.clone(), text.clone());
                let given = skills::attach(&self.home, &text, &text) + &self.tell()? + self.spoken(&text);
                process.write(&json!({"type": "user", "uuid": id, "message": {"role": "user", "content": files::claude_content(&self.home, &self.path, &given)}}))?;
            }
            let wait = interrupted.map_or(Duration::from_secs(3600), |d| d.saturating_duration_since(Instant::now()));
            let line = match self.heard.recv_timeout(wait) {
                Ok(Input::Line(number, line)) if number == process.number => line,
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
                        if process.control("veronica-stop", "interrupt").is_err() {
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
                return Err(if interrupted.is_some() { Cut::Stopped } else { Cut::Failed("o claude fechou no meio da resposta".into()) });
            };
            let event: Value = serde_json::from_str(&line).map_err(|_| Cut::Failed("o claude escreveu uma linha que não é um evento".into()))?;
            let top = !events::sub_agent(&event);
            match event["type"].as_str().unwrap_or_default() {
                "control_response" => continue,
                "rate_limit_event" => {
                    usage::save_limits(&self.home, &marker.account, &event);
                    if let Some(limited) = ran_out(&event) {
                        self.limited = limited;
                    }
                }
                "system" if event["subtype"] == "init" => {
                    claude::check_init(&event, &process.options.tools)?;
                }
                "result" => {
                    usage::spend(&self.home, &self.agent, &marker.account, usage::claude(&event));
                    if let Some(id) = event["session_id"].as_str() {
                        marker.claude_session_id = id.into();
                    }
                    if interrupted.is_some() {
                        return Err(Cut::Stopped);
                    }
                    // Read too late for this answer: claude answers it at
                    // once, as the rest of this turn.
                    if !unread.is_empty() && event["is_error"] != true {
                        continue;
                    }
                    return Ok(event);
                }
                "stream_event" if top => {
                    let delta = &event["event"]["delta"];
                    if let Some(piece) = delta["thinking"].as_str().filter(|p| !p.is_empty()) {
                        (self.report)(Report::Thought(piece.into()));
                    }
                    if delta["type"] == "text_delta" {
                        if let Some(piece) = delta["text"].as_str() {
                            (self.report)(Report::Text(piece.into()));
                        }
                    }
                }
                "assistant" if top => {
                    let used = &event["message"]["usage"];
                    if used.is_object() {
                        turn.context = ["input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"].iter().map(|k| used[*k].as_u64().unwrap_or(0)).sum();
                    }
                }
                _ => {}
            }
            let mut complete = Vec::new();
            if let Some(text) = event["uuid"].as_str().filter(|_| event["isReplay"] == true).and_then(|id| unread.remove(id)) {
                turn.assembler.note(&text, &mut complete);
                self.keep(turn, complete)?;
                continue;
            }
            if top {
                let mut changed = false;
                for b in event["message"]["content"].as_array().into_iter().flatten() {
                    match (b["type"].as_str(), b["id"].as_str(), b["tool_use_id"].as_str()) {
                        (Some("tool_use"), Some(id), _) => {
                            changed = running.insert(id.into());
                            let name = b["name"].as_str().unwrap_or_default();
                            (self.report)(Report::Tool(Some((name.strip_prefix(events::PREFIX).unwrap_or(name).into(), b["input"].clone()))));
                        }
                        (Some("tool_result"), _, Some(id)) => changed = running.remove(id),
                        _ => {}
                    }
                }
                if changed && running.is_empty() {
                    (self.report)(Report::Tool(None));
                }
            }
            turn.assembler.feed(&event, &mut complete);
            self.keep(turn, complete)?;
        }
    }
}

struct Turn {
    assembler: Assembler,
    held: Option<Message>,
    /// The input of the last call to the model.
    context: u64,
}

fn copy(m: &Message) -> Message {
    let blocks = m.blocks.as_ref().map(|blocks| {
        blocks.iter().map(|b| Block { text: b.text.clone(), tool_use: b.tool_use.clone(), tool_result: b.tool_result.clone() }).collect()
    });
    Message { role: m.role.clone(), blocks, at: m.at.clone(), ..Default::default() }
}

/// What the turn spent, as Go saves it.
fn spent_on(result: &Value, model: &str, context: u64, took: Duration) -> Value {
    let tokens = |k: &str| result["usage"][k].as_u64().unwrap_or(0);
    let mut out = json!({"duration_ms": took.as_millis() as u64});
    let window = result["modelUsage"][model]["contextWindow"].as_u64().unwrap_or(0);
    for (key, n) in [
        ("input_tokens", tokens("input_tokens")),
        ("output_tokens", tokens("output_tokens")),
        ("cache_read_tokens", tokens("cache_read_input_tokens")),
        ("cache_write_tokens", tokens("cache_creation_input_tokens")),
        ("context_used", context),
        ("context_window", window),
    ] {
        if n > 0 {
            out[key] = n.into();
        }
    }
    out
}

/// Why a turn ended with an error. When the API refused it (a limit, no
/// credit) claude's result is the reason itself.
fn failure(result: &Value) -> String {
    if result["subtype"] == "success" && result["terminal_reason"] == "api_error" {
        if let Some(why) = result["result"].as_str().filter(|w| !w.trim().is_empty()) {
            return why.split_whitespace().collect::<Vec<_>>().join(" ").chars().take(300).collect();
        }
    }
    format!("o turno terminou com erro ({})", result["subtype"].as_str().unwrap_or("desconhecido"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_tela_recebe_so_o_que_diz_da_acao() {
        let given = json!({"path": "a.md", "content": "x".repeat(9000), "command": "é".repeat(900), "limit": 3});
        assert_eq!(brief(&given), json!({"path": "a.md", "command": "é".repeat(300)}));
        assert_eq!(brief(&Value::Null), json!({}));
        assert_eq!((tail("ação", 3), tail("ação", 99), tail("", 3)), ("ão", "ação", ""));
    }

    #[test]
    fn o_pensamento_fica_ate_vir_outro() {
        let home = std::env::temp_dir().join(format!("veronica-chat-thought-{}", std::process::id()));
        let tools = Tools { claude: "nao".into(), codex: "nao".into(), muse: "nao".into(), adapter: "nao".into(), gemini: "nao".into(), installers: Default::default(), verifiers: Default::default(), marks: home.clone(), pace: 1, github: Default::default(), apps: None, releases: None, voice: Default::default() };
        let mut live = Live::start(home, "ana".into(), tools, Arc::new(|_, _| Ok(String::new())), Arc::new(|_| {}), |_| {});
        let mut after = |report| {
            live.heard(report);
            let a = live.activity();
            (a["thought"].as_str().unwrap_or_default().to_string(), a["writing"] == true)
        };
        assert_eq!(after(Report::Thought("Vou ".into())), ("Vou ".into(), false));
        assert_eq!(after(Report::Thought("ler.".into())), ("Vou ler.".into(), false));
        assert_eq!(after(Report::Text("Leio".into())), ("Vou ler.".into(), true));
        assert_eq!(after(Report::Tool(Some(("shell".into(), json!({}))))), ("Vou ler.".into(), false));
        assert_eq!(after(Report::Tool(None)), ("Vou ler.".into(), false));
        assert_eq!(after(Report::Thought("Li.".into())), ("Li.".into(), false));
        assert_eq!(after(Report::End(End::Done(None), false)), (String::new(), false));
        live.close();
    }

    #[test]
    fn com_mensagem_na_fila_a_pergunta_ja_nao_espera() {
        let home = std::env::temp_dir().join(format!("veronica-chat-live-{}", std::process::id()));
        let tools = Tools { claude: "nao".into(), codex: "nao".into(), muse: "nao".into(), adapter: "nao".into(), gemini: "nao".into(), installers: Default::default(), verifiers: Default::default(), marks: home.clone(), pace: 1, github: Default::default(), apps: None, releases: None, voice: Default::default() };
        let mut live = Live::start(home, "ana".into(), tools, Arc::new(|_, _| Ok(String::new())), Arc::new(|_| {}), |_| {});
        live.waiting.push("outra coisa".into());
        live.heard(Report::End(End::Done(Some(Asked::Questions(vec![Default::default()]))), false));
        assert_eq!((live.state, live.question.is_none()), ("trabalhando", true));
        live.close();
    }
}
