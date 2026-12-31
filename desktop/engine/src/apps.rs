//! The apps of the store: the catalog and what is kept of each login, in the
//! table `apps`. The tokens never leave the engine.
use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::atomic::AtomicBool;
use std::sync::{Arc, LazyLock, Mutex, PoisonError};
use std::thread;
use std::time::{Duration, Instant};

use rusqlite::OptionalExtension;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::apps_accounts as accounts;
use crate::apps_mcp::{Client, Error, Limits, Mcp};
pub use crate::apps_mcp::Tool;
use crate::apps_cli as cli;
use crate::apps_oauth::{self, Options};
use crate::apps_servers::{self as servers, Transport};
use crate::apps_stdio::Program;
use crate::db;

pub struct App {
    pub id: &'static str,
    pub name: &'static str,
    /// The MCP server of the service.
    pub url: &'static str,
}

/// The one whose login also speaks in the call. It takes no one that registers
/// by itself: veronica is known to it by a public document.
pub(crate) const ELEVENLABS: &str = "elevenlabs";
const ELEVENLABS_CLIENT: &str = "https://lucas-dev3.github.io/veronica/oauth/client.json";
/// Only what the call needs.
const ELEVENLABS_SCOPE: &str = "text_to_speech user_read";

pub const CATALOG: [App; 21] = [
    App { id: "atlassian", name: "Atlassian", url: "https://mcp.atlassian.com/v2/mcp" },
    App { id: "notion", name: "Notion", url: "https://mcp.notion.com/mcp" },
    App { id: "linear", name: "Linear", url: "https://mcp.linear.app/mcp" },
    App { id: "clickup", name: "ClickUp", url: "https://mcp.clickup.com/mcp" },
    App { id: "monday", name: "monday.com", url: "https://mcp.monday.com/mcp" },
    App { id: "trello", name: "Trello", url: "https://mcp.trello.com/v1" },
    App { id: "todoist", name: "Todoist", url: "https://ai.todoist.net/mcp" },
    App { id: "fireflies", name: "Fireflies", url: "https://api.fireflies.ai/mcp" },
    App { id: "granola", name: "Granola", url: "https://mcp.granola.ai/mcp" },
    App { id: "coda", name: "Coda", url: "https://coda.io/apis/mcp" },
    App { id: "dropbox", name: "Dropbox", url: "https://mcp.dropbox.com/mcp" },
    App { id: "canva", name: "Canva", url: "https://mcp.canva.com/mcp" },
    App { id: "miro", name: "Miro", url: "https://mcp.miro.com/" },
    App { id: "vercel", name: "Vercel", url: "https://mcp.vercel.com" },
    App { id: "netlify", name: "Netlify", url: "https://netlify-mcp.netlify.app/mcp" },
    App { id: "supabase", name: "Supabase", url: "https://mcp.supabase.com/mcp" },
    App { id: "neon", name: "Neon", url: "https://mcp.neon.tech/mcp" },
    App { id: "stripe", name: "Stripe", url: "https://mcp.stripe.com" },
    App { id: "zapier", name: "Zapier", url: "https://mcp.zapier.com/api/v1/connect" },
    App { id: "sentry", name: "Sentry", url: "https://mcp.sentry.dev/mcp" },
    App { id: ELEVENLABS, name: "ElevenLabs", url: "https://api.elevenlabs.io/v1/mcp" },
];

pub(crate) const UNREADABLE: &str = "o registro deste app está ilegível; desconecte e conecte de novo";

/// Between asking whether a login was cancelled and writing it.
pub(crate) static SAVING: Mutex<()> = Mutex::new(());

/// What is kept of a login. No Debug: it must not reach a log.
#[derive(Clone, Serialize, Deserialize)]
pub(crate) struct Record {
    /// The MCP server the token is for.
    pub url: String,
    pub client_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub client_secret: Option<String>,
    pub token_endpoint: String,
    /// The `resource` asked for, sent again on each renewal.
    pub resource: String,
    pub access_token: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub refresh_token: Option<String>,
    /// Seconds since 1970; none when the server did not say.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub expires_at: Option<i64>,
    /// Why the last renewal failed; empty when it did not.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

pub(crate) enum Stored {
    Nothing,
    /// With the text as it is in the database, to change only that.
    Login(Record, String),
    Unreadable,
}

pub fn find(id: &str) -> Result<&'static App, String> {
    CATALOG.iter().find(|a| a.id == id).ok_or_else(|| format!("o app \"{id}\" não existe"))
}

pub(crate) fn load(home: &Path, id: &str) -> Result<Stored, String> {
    let db = db::open(home)?;
    let text: Option<Vec<u8>> = db.query_row("select cast(record as blob) from apps where id = ?1", [id], |r| r.get(0)).optional().map_err(db::said)?;
    let Some(text) = text else { return Ok(Stored::Nothing) };
    let read = String::from_utf8(text).ok().and_then(|t| serde_json::from_str::<Record>(&t).ok().map(|r| Stored::Login(r, t)));
    Ok(read.unwrap_or(Stored::Unreadable))
}

/// Keeps a new login. What cannot be read is left as it is.
pub(crate) fn save(home: &Path, id: &str, record: &Record) -> Result<(), String> {
    if matches!(load(home, id)?, Stored::Unreadable) {
        return Err(UNREADABLE.into());
    }
    db::open(home)?.execute("insert or replace into apps (id, record) values (?1, ?2)", [id, &text(record)?]).map_err(db::said)?;
    Ok(())
}

/// Writes `record` (none deletes) only where the login is still the one read
/// as `old`: who disconnected or logged in again meanwhile is not undone.
/// Says whether it was.
pub(crate) fn replace(home: &Path, id: &str, old: &str, record: Option<&Record>) -> Result<bool, String> {
    let db = db::open(home)?;
    let changed = match record {
        Some(record) => db.execute("update apps set record = ?3 where id = ?1 and record = ?2", [id, old, &text(record)?]),
        None => db.execute("delete from apps where id = ?1 and record = ?2", [id, old]),
    };
    Ok(changed.map_err(db::said)? > 0)
}

fn text(record: &Record) -> Result<String, String> {
    serde_json::to_string(record).map_err(|e| format!("não deu para gravar o login do app: {e}"))
}

fn state(home: &Path, id: &str) -> Result<(&'static str, String), String> {
    Ok(match load(home, id)? {
        Stored::Nothing => ("disconnected", String::new()),
        Stored::Unreadable => ("error", UNREADABLE.into()),
        Stored::Login(record, _) if !record.error.is_empty() => ("error", record.error),
        Stored::Login(..) => ("connected", String::new()),
    })
}

/// Whether there is a login of ElevenLabs. One whose last renewal failed still
/// counts: it is renewed again when used, and a refused one is forgotten.
pub(crate) fn elevenlabs_logged(home: &Path) -> bool {
    matches!(load(home, ELEVENLABS), Ok(Stored::Login(..)))
}

/// The token of that login, renewed when due or when `refused`; none when there
/// is no login.
pub(crate) fn elevenlabs_token(home: &Path, refused: Option<&str>) -> Option<Result<String, String>> {
    let Ok(Stored::Login(record, _)) = load(home, ELEVENLABS) else { return None };
    let options = Options { loopback: record.url.starts_with("http://127.0.0.1:") || record.url.starts_with("http://localhost:"), ..Options::default() };
    Some(apps_oauth::access(home, ELEVENLABS, refused, &options))
}

/// The apps and how each one is, without going to the network.
pub fn list(home: &Path) -> Result<Value, String> {
    let mut apps = Vec::new();
    for app in &CATALOG {
        let (state, reason) = state(home, app.id)?;
        apps.push(json!({"id": app.id, "name": app.name, "state": state, "reason": reason}));
    }
    for (id, name) in cli::APPS {
        let (state, reason) = match servers::load(home, id) {
            Ok(Some(_)) => ("connected", String::new()),
            Ok(None) => ("disconnected", String::new()),
            Err(why) => ("error", why),
        };
        apps.push(json!({"id": id, "name": name, "state": state, "reason": reason, "cli": true}));
    }
    for (id, name) in servers::FORMS {
        apps.push(form_entry(home, id, name)?);
    }
    for (id, server) in servers::own(home)? {
        let (state, reason) = if server.by_browser() { state(home, &id)? } else { ("connected", String::new()) };
        apps.push(json!({"id": id, "name": server.name, "state": state, "reason": reason, "form": servers::form(&id, Some(&server)), "own": true, "browser": server.by_browser()}));
    }
    for entry in &mut apps {
        let id = entry["id"].as_str().unwrap_or_default().to_string();
        if let Some(row) = accounts::get(home, &id)? {
            entry["account"] = row.name.into();
        }
    }
    let catalog = CATALOG.iter().map(|a| (a.id, a.name));
    for (app, name) in catalog.chain(servers::FORMS) {
        for row in accounts::extras(home, app)? {
            let mut entry = if find(app).is_ok() {
                let (state, reason) = state(home, &row.id)?;
                json!({"id": row.id, "name": name, "state": state, "reason": reason})
            } else {
                form_entry(home, &row.id, name)?
            };
            entry["of"] = app.into();
            entry["account"] = row.name.into();
            apps.push(entry);
        }
    }
    Ok(Value::Array(apps))
}

/// How an account of an app that has a form is.
fn form_entry(home: &Path, id: &str, name: &str) -> Result<Value, String> {
    let (state, reason, saved) = match servers::load(home, id) {
        Ok(Some(saved)) if saved.by_browser() => {
            let (state, reason) = state(home, id)?;
            (state, reason, Some(saved))
        }
        Ok(Some(saved)) => ("connected", String::new(), Some(saved)),
        Ok(None) => ("disconnected", String::new(), None),
        Err(why) => ("error", why, None),
    };
    let browser = saved.as_ref().is_some_and(|s| s.by_browser());
    Ok(json!({"id": id, "name": name, "state": state, "reason": reason, "form": servers::form(id, saved.as_ref()), "browser": browser}))
}

/// The name of an app of any kind, when it exists; of an account, with its own.
pub fn name_of(home: &Path, id: &str) -> Result<String, String> {
    let app = accounts::base(id);
    let unknown = || format!("o app \"{id}\" não existe");
    if servers::is_own(id) {
        return servers::load(home, id)?.map(|s| s.name).ok_or_else(unknown);
    }
    let name = match servers::FORMS.iter().chain(&cli::APPS).find(|f| f.0 == app) {
        Some((_, name)) => *name,
        None => find(app).map_err(|_| unknown())?.name,
    };
    let row = accounts::get(home, id)?;
    if app != id && !row.as_ref().is_some_and(|r| accounts::takes(app) && r.state != accounts::REMOVED) {
        return Err(unknown());
    }
    Ok(match row {
        Some(row) => format!("{name} · {}", row.name),
        None => name.into(),
    })
}

/// Forgets the login of the app; a server of the user's own goes away.
pub fn disconnect(home: &Path, id: &str) -> Result<(), String> {
    name_of(home, id)?;
    let _held = SAVING.lock().unwrap_or_else(PoisonError::into_inner);
    let db = db::open(home)?;
    db.execute("delete from apps where id = ?1", [id]).map_err(db::said)?;
    db.execute("delete from servers where id = ?1", [id]).map_err(db::said)?;
    forget_grants(&db, id)?;
    accounts::remove(home, id)?;
    forget(home, id);
    if accounts::base(id) == "kafka" {
        // Written again when the account is used; not there is as good.
        let _ = std::fs::remove_file(home.join(format!("{id}-mcp.yaml")));
    }
    Ok(())
}

/// Takes back every "always allow" of the tools of an app.
pub(crate) fn forget_grants(db: &rusqlite::Connection, id: &str) -> Result<(), String> {
    db.execute("delete from allowed where kind = 'app' and substr(value, 1, length(?1) + 2) = ?1 || '__'", [id]).map_err(db::said)?;
    Ok(())
}

/// Where the login in the browser goes.
fn login_url(home: &Path, id: &str) -> Result<String, String> {
    let app = accounts::base(id);
    if servers::is_own(id) || app == "gitlab" || app == "meta" {
        let server = servers::load(home, id)?.ok_or_else(|| format!("o app \"{id}\" não existe"))?;
        return match servers::transport(home, id, &server)?.0 {
            Transport::Login { url } => Ok(url),
            _ => Err("este servidor não usa login pelo navegador".into()),
        };
    }
    Ok(find(app)?.url.into())
}

/// Logs in to the app in the browser; `show` gets the address to open.
pub fn connect(home: &Path, id: &str, cancel: &AtomicBool, show: impl FnMut(&str)) -> Result<(), String> {
    connect_at(home, id, None, cancel, show)
}

/// As `connect`, with the services at `base` in place of the real ones.
pub(crate) fn connect_at(home: &Path, id: &str, base: Option<&str>, cancel: &AtomicBool, show: impl FnMut(&str)) -> Result<(), String> {
    if cli::is(id) {
        return signed_in(home, id, cli::connect(home, id, cancel, show));
    }
    let real = login_url(home, id)?;
    let url = base.map_or(real, |base| format!("{base}/{id}/mcp"));
    // A server of the user's own on this machine has no certificate.
    let client = match accounts::base(id) {
        "meta" => servers::load(home, id)?.and_then(|s| s.values.get("app_id").cloned()),
        ELEVENLABS => Some(ELEVENLABS_CLIENT.to_string()),
        _ => None,
    };
    let scope = (accounts::base(id) == ELEVENLABS).then_some(ELEVENLABS_SCOPE);
    let options = Options { scope, client: client.as_deref(), loopback: base.is_some() || url.starts_with("http://127.0.0.1:") || url.starts_with("http://localhost:"), ..Options::default() };
    let done = apps_oauth::connect(home, id, &url, &options, cancel, show);
    signed_in(home, id, done)?;
    // One added now shows only here; refused, it leaves no login behind and
    // can be tried again.
    accounts::activate(home, id).inspect_err(|_| {
        let _ = db::open(home).and_then(|db| db.execute("delete from apps where id = ?1", [id]).map_err(db::said));
        forget(home, id);
    })
}

/// What a login leaves behind, when it ended well or not.
fn signed_in(home: &Path, id: &str, done: Result<(), String>) -> Result<(), String> {
    forget(home, id);
    if done.is_ok() {
        forget_grants(&db::open(home)?, id)?;
    }
    done
}

/// The tools the server of a connected app offers.
pub fn server_tools(home: &Path, id: &str) -> Result<Vec<Tool>, String> {
    if accounts::base(id) == ELEVENLABS {
        return Ok(Vec::new());
    }
    with_client(home, id, None, |client| client.list_tools())
}

/// The longest `<app>__<tool>` claude takes behind `mcp__veronica__`.
const NAME: usize = 49;
/// What of a result goes to the model.
const RESULT: usize = 100 << 10;
const MOVED: &str = "este app mudou desde o pedido; peça de novo na próxima mensagem";
const CUT: &str = "\n\n[resultado cortado em 100 KB]";
const FRESH: Duration = Duration::from_secs(300);

/// A tool of an app as an agent gets it.
#[derive(Clone, Debug, PartialEq)]
pub struct AppTool {
    /// `<app>__<tool>`.
    pub name: String,
    pub app: String,
    pub description: String,
    pub schema: Value,
    /// Runs without asking the user.
    pub read_only: bool,
    /// The configuration it was listed with.
    pub revision: String,
}

type Listed = HashMap<(PathBuf, String), (Instant, String, Vec<Tool>)>;
/// The programs that are servers, kept running between calls.
type Running = HashMap<(PathBuf, String), Arc<Mutex<Option<(String, Program)>>>>;
static RUNNING: LazyLock<Mutex<Running>> = LazyLock::new(Default::default);
/// A program may have to be downloaded the first time it is tried.
const DOWNLOAD: Duration = Duration::from_secs(240);
const START: Duration = Duration::from_secs(60);
static LISTED: LazyLock<Mutex<Listed>> = LazyLock::new(Default::default);

pub(crate) fn forget(home: &Path, id: &str) {
    LISTED.lock().unwrap_or_else(PoisonError::into_inner).retain(|k, _| !(k.0 == home && k.1 == id));
    RUNNING.lock().unwrap_or_else(PoisonError::into_inner).retain(|k, _| !(k.0 == home && k.1 == id));
}

/// What a form app or a server of the user's own is set up with now; empty for
/// the ones that log in at the store.
pub fn revision(home: &Path, id: &str) -> String {
    revision_of(servers::load(home, id).ok().flatten().as_ref())
}

fn revision_of(server: Option<&servers::Server>) -> String {
    server.and_then(|s| serde_json::to_string(&s.values).ok()).unwrap_or_default()
}

/// [`call`], refused when the app is no longer set up as when the tool was
/// listed: what the user read and allowed was that one.
pub fn call_same(home: &Path, name: &str, input: &Value, seen: &str) -> Result<String, String> {
    let (id, _) = split(name).ok_or_else(|| format!("ferramenta de app desconhecida: {name}"))?;
    let (_, tool) = split(name).ok_or_else(|| format!("ferramenta de app desconhecida: {name}"))?;
    let done = with_client(home, id, Some(seen), |client| client.call_tool(tool, input)).map(cut).map_err(cut);
    if done.as_ref().is_err_and(|why| why == MOVED) {
        // An "always allow" answered just now was answered for the old one.
        forget_grants(&db::open(home)?, id)?;
        return Err(format!("{name}: {MOVED}"));
    }
    done
}

/// The app of a tool name, and the name its server knows.
pub fn split(name: &str) -> Option<(&str, &str)> {
    let (id, tool) = name.split_once("__")?;
    let app = accounts::base(id);
    let known = servers::is_own(id) || accounts::takes(app) || cli::is(id);
    known.then_some((id, tool))
}

/// The tools of the apps in `ids`, and what to tell the user of what was left
/// out. A name that is of no app is someone else's and is ignored.
pub fn tools(home: &Path, ids: &[String]) -> (Vec<AppTool>, Vec<String>) {
    let mut asked: Vec<(&str, String)> = Vec::new();
    for id in ids {
        if let Ok(name) = name_of(home, id) {
            if !asked.iter().any(|a| a.0 == id) {
                asked.push((id, name));
            }
        }
    }
    // Side by side: one that does not answer holds the turn 10 s, not each.
    let found = thread::scope(|scope| {
        let running: Vec<_> = asked.iter().map(|(id, _)| scope.spawn(move || listed(home, id))).collect();
        running.into_iter().map(|r| r.join().unwrap_or_else(|_| Err("falhou ao ler as ferramentas".into()))).collect::<Vec<_>>()
    });
    let (mut tools, mut warnings) = (Vec::new(), Vec::new());
    for ((id, app), listed) in asked.iter().zip(found) {
        let (revision, listed) = match listed {
            Ok(listed) => listed,
            Err(why) => {
                warnings.push(format!("o {app} ficou de fora deste turno: {why}"));
                continue;
            }
        };
        let mut left = 0;
        for tool in listed {
            let name = format!("{id}__{}", tool.name);
            if name.len() > NAME || !name.chars().all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '-') {
                left += 1;
                continue;
            }
            // Claude refuses the whole turn for a schema that is not an object.
            let schema = if tool.schema["type"] == "object" { tool.schema } else { json!({"type": "object"}) };
            tools.push(AppTool { name, app: (*id).into(), description: format!("[{app}] {}", tool.description), schema, read_only: tool.read_only, revision: revision.clone() });
        }
        if left > 0 {
            warnings.push(format!("o {app} tem {left} ferramenta(s) de nome longo ou inválido, que ficaram de fora"));
        }
    }
    (tools, warnings)
}

/// The tools of one app; kept for five minutes, a failure is not.
fn listed(home: &Path, id: &str) -> Result<(String, Vec<Tool>), String> {
    // Its tools manage the voice agents of ElevenLabs, which was not asked for.
    if accounts::base(id) == ELEVENLABS {
        return Ok((revision(home, id), Vec::new()));
    }
    if cli::is(id) {
        servers::load(home, id)?.ok_or("não está conectado")?;
        return Ok((revision(home, id), cli::tools(id)));
    }
    let key = (home.to_path_buf(), id.to_string());
    // A form is there or not; a login may have been taken back.
    let connected = matches!(load(home, id)?, Stored::Login(..)) || servers::load(home, id)?.is_some_and(|s| !s.by_browser());
    let seen = revision(home, id);
    if let Some((at, was, tools)) = LISTED.lock().unwrap_or_else(PoisonError::into_inner).get(&key) {
        if connected && *was == seen && at.elapsed() < FRESH {
            return Ok((seen, tools.clone()));
        }
    }
    let tools = with_client(home, id, Some(&seen), |client| client.list_tools())?;
    LISTED.lock().unwrap_or_else(PoisonError::into_inner).insert(key, (Instant::now(), seen.clone(), tools.clone()));
    Ok((seen, tools))
}

/// Runs a tool of an app, by the name the agent knows it.
pub fn call(home: &Path, name: &str, input: &Value) -> Result<String, String> {
    let (id, tool) = split(name).ok_or_else(|| format!("ferramenta desconhecida: {name}"))?;
    with_client(home, id, None, |client| client.call_tool(tool, input)).map(cut).map_err(cut)
}

/// Whether a server that is being set up answers.
pub(crate) fn try_out(transport: &Transport, secrets: Vec<String>) -> Result<(), String> {
    let limits = Limits { connect: Duration::from_secs(20), ..Limits::default() };
    let done = match transport {
        Transport::Login { .. } => return Ok(()),
        Transport::Http { url, headers } => Client::connect_with(url, "", headers.clone(), limits).and_then(|mut c| c.list_tools()),
        Transport::Program(launch) => Program::start(launch, secrets, DOWNLOAD).and_then(|mut p| p.list_tools()),
    };
    done.map(|_| ()).map_err(Error::said)
}

/// Does `work` on the program of an app, starting it when it is not running.
fn with_program<T>(home: &Path, id: &str, seen: Option<&str>, work: impl Fn(&mut dyn Mcp) -> Result<T, Error>) -> Result<T, String> {
    let held = RUNNING.lock().unwrap_or_else(PoisonError::into_inner).entry((home.to_path_buf(), id.to_string())).or_default().clone();
    let mut running = held.lock().unwrap_or_else(PoisonError::into_inner);
    // Read with the program held: it may have been removed or changed while
    // this call waited.
    let server = servers::load(home, id)?;
    let now = revision_of(server.as_ref());
    if seen.is_some_and(|seen| seen != now) {
        return Err(MOVED.into());
    }
    let Some((Transport::Program(launch), secrets)) = server.map(|s| servers::transport(home, id, &s)).transpose()? else {
        *running = None;
        return Err("este app foi removido ou mudou; tente de novo".into());
    };
    if !running.as_mut().is_some_and(|(was, program)| *was == now && program.running()) {
        *running = None;
        *running = Some((now, Program::start(&launch, secrets, START).map_err(Error::said)?));
    }
    let done = work(&mut running.as_mut().ok_or("o programa não iniciou")?.1);
    // One that stopped answering is started again the next time.
    if matches!(&done, Err(Error::Failed(why)) if why.starts_with("o programa")) {
        *running = None;
    }
    done.map_err(Error::said)
}

fn cut(mut text: String) -> String {
    if text.len() > RESULT {
        let mut end = RESULT;
        while !text.is_char_boundary(end) {
            end -= 1;
        }
        text.truncate(end);
        text.push_str(CUT);
    }
    text
}

/// Does `work` with the server of the app. A token the service refuses is
/// renewed once; refused means nothing ran, so it can go again.
fn with_client<T>(home: &Path, id: &str, seen: Option<&str>, work: impl Fn(&mut dyn Mcp) -> Result<T, Error>) -> Result<T, String> {
    let name = name_of(home, id)?;
    let server = servers::load(home, id)?;
    if seen.is_some_and(|seen| seen != revision_of(server.as_ref())) {
        return Err(MOVED.into());
    }
    if let Some(server) = server {
        match servers::transport(home, id, &server)? {
            (Transport::Login { .. }, _) => {}
            (Transport::Http { url, headers }, _) => return Client::connect_with(&url, "", headers, Limits::default()).and_then(|mut c| work(&mut c)).map_err(Error::said),
            (Transport::Program(_), _) => return with_program(home, id, seen, work),
        }
    }
    let url = match load(home, id)? {
        Stored::Login(record, _) => record.url,
        Stored::Nothing => return Err(format!("o {name} não está conectado")),
        Stored::Unreadable => return Err(UNREADABLE.into()),
    };
    // Only the fake service of the tests, and one of this machine, is reached
    // without HTTPS.
    let options = Options { loopback: url.starts_with("http://127.0.0.1:") || url.starts_with("http://localhost:"), ..Options::default() };
    let attempt = |token: &str| Client::connect(&url, token, Limits::default()).and_then(|mut c| work(&mut c));
    let token = apps_oauth::access(home, id, None, &options)?;
    match attempt(&token) {
        Err(Error::Unauthorized) => attempt(&apps_oauth::access(home, id, Some(&token), &options)?),
        done => done,
    }
    .map_err(Error::said)
}

#[cfg(test)]
pub(crate) mod tests {
    use std::fs;
    use std::path::PathBuf;

    use super::*;
    use crate::apps_fake::{reply, Fake, Heard, Reply};

    pub(crate) fn home(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-apps-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    pub(crate) fn record() -> Record {
        Record {
            url: "https://mcp.linear.app/mcp".into(),
            client_id: "cliente".into(),
            client_secret: None,
            token_endpoint: "https://linear.example/token".into(),
            resource: "https://mcp.linear.app/mcp".into(),
            access_token: "acesso-1".into(),
            refresh_token: Some("renovacao-1".into()),
            expires_at: None,
            error: String::new(),
        }
    }

    fn states(home: &Path) -> Vec<(String, String, String, String)> {
        let text = |v: &Value| v.as_str().unwrap().to_string();
        list(home).unwrap().as_array().unwrap().iter().map(|a| (text(&a["id"]), text(&a["name"]), text(&a["state"]), text(&a["reason"]))).collect()
    }

    fn state(home: &Path, id: &str) -> (String, String) {
        let found = states(home).into_iter().find(|s| s.0 == id).unwrap();
        (found.2, found.3)
    }

    fn raw(home: &Path, id: &str) -> Option<String> {
        db::open(home).unwrap().query_row("select record from apps where id = ?1", [id], |r| r.get(0)).optional().unwrap()
    }

    #[test]
    fn uma_renovacao_que_falhou_nao_tira_o_login_da_voz() {
        let home = home("voz-renovacao");
        assert!(!elevenlabs_logged(&home));
        save(&home, ELEVENLABS, &Record { error: "o serviço não respondeu ao pedido do token".into(), ..record() }).unwrap();
        assert!(elevenlabs_logged(&home));
        assert!(!accounts::takes(ELEVENLABS), "a voz usa uma conta só");
    }

    #[test]
    fn sem_login_os_apps_aparecem_desconectados() {
        let home = home("catalogo");
        let one = |id: &str, name: &str| (id.to_string(), name.to_string(), "disconnected".to_string(), String::new());
        assert_eq!(states(&home), [one("atlassian", "Atlassian"), one("notion", "Notion"), one("linear", "Linear"), one("clickup", "ClickUp"), one("monday", "monday.com"), one("trello", "Trello"), one("todoist", "Todoist"), one("fireflies", "Fireflies"), one("granola", "Granola"), one("coda", "Coda"), one("dropbox", "Dropbox"), one("canva", "Canva"), one("miro", "Miro"), one("vercel", "Vercel"), one("netlify", "Netlify"), one("supabase", "Supabase"), one("neon", "Neon"), one("stripe", "Stripe"), one("zapier", "Zapier"), one("sentry", "Sentry"), one("elevenlabs", "ElevenLabs"), one("gh", "GitHub CLI"), one("glab", "GitLab CLI"), one("github", "GitHub"), one("gitlab", "GitLab"), one("meta", "Meta Ads"), one("grafana", "Grafana"), one("datadog", "Datadog"), one("kafka", "Kafka")]);
    }

    #[test]
    fn o_estado_vem_do_registro_sem_mostrar_o_token() {
        let home = home("estado");
        save(&home, "linear", &record()).unwrap();
        save(&home, "notion", &Record { error: "o serviço não respondeu".into(), ..record() }).unwrap();
        assert_eq!(state(&home, "linear"), ("connected".into(), String::new()));
        assert_eq!(state(&home, "notion"), ("error".into(), "o serviço não respondeu".into()));
        assert_eq!(state(&home, "atlassian"), ("disconnected".into(), String::new()));
        let shown = list(&home).unwrap().to_string();
        assert!(!shown.contains("acesso-1") && !shown.contains("renovacao-1"), "{shown}");
    }

    #[test]
    fn desconectar_apaga_o_registro() {
        let home = home("desconectar");
        save(&home, "linear", &record()).unwrap();
        disconnect(&home, "linear").unwrap();
        assert_eq!(raw(&home, "linear"), None);
        assert_eq!(state(&home, "linear").0, "disconnected");
        assert_eq!(disconnect(&home, "figma").unwrap_err(), "o app \"figma\" não existe");
    }

    #[test]
    fn o_registro_ilegivel_aparece_como_erro_e_nao_e_sobrescrito() {
        let home = home("ilegivel");
        db::open(&home).unwrap().execute("insert into apps (id, record) values ('linear', 'quebrado {')", []).unwrap();
        assert_eq!(state(&home, "linear"), ("error".into(), UNREADABLE.into()));
        assert_eq!(save(&home, "linear", &record()).unwrap_err(), UNREADABLE);
        assert_eq!(raw(&home, "linear").as_deref(), Some("quebrado {"));
    }

    /// An MCP server with these tools, which only takes the token `takes`.
    fn service(takes: &'static str, tools: Value, answer: Value) -> Fake {
        Fake::start(move |heard: &Heard, _: &str| -> Reply {
            if heard.path == "/token" {
                return reply(200, json!({"access_token": "acesso-2", "refresh_token": "renovacao-2", "token_type": "Bearer"}).to_string());
            }
            if heard.header("Authorization") != format!("Bearer {takes}") {
                return reply(401, "");
            }
            let said = heard.json();
            let result = match said["method"].as_str().unwrap_or_default() {
                "initialize" => json!({"protocolVersion": "2025-11-25", "capabilities": {}}),
                "tools/list" => json!({"tools": tools}),
                "tools/call" => answer.clone(),
                _ => return reply(202, ""),
            };
            reply(200, json!({"jsonrpc": "2.0", "id": said["id"], "result": result}).to_string()).with("Content-Type", "application/json")
        })
    }

    fn connected(home: &Path, id: &str, fake: &Fake) {
        save(home, id, &Record { url: format!("{}/mcp", fake.url), token_endpoint: format!("{}/token", fake.url), ..record() }).unwrap();
    }

    fn ids(ids: &[&str]) -> Vec<String> {
        ids.iter().map(|i| i.to_string()).collect()
    }

    fn lists(fake: &Fake) -> usize {
        fake.heard().iter().filter(|h| h.json()["method"] == "tools/list").count()
    }

    #[test]
    fn as_ferramentas_levam_o_nome_do_app_e_o_que_nao_cabe_fica_de_fora() {
        let home = home("ferramentas");
        let long = "x".repeat(42); // "linear__" + 42 = 50
        let just = "y".repeat(41);
        let fake = service("acesso-1", json!([
            {"name": "list_issues", "description": "Lista", "annotations": {"readOnlyHint": true}},
            {"name": "create_issue", "description": "Cria", "inputSchema": {"type": "object", "properties": {"t": {"type": "string"}}}},
            {"name": long}, {"name": "com.ponto"}, {"name": just}]), json!({}));
        connected(&home, "linear", &fake);
        let (found, warnings) = tools(&home, &ids(&["linear", "outro"]));
        let seen: Vec<(&str, bool)> = found.iter().map(|t| (t.name.as_str(), t.read_only)).collect();
        assert_eq!(seen, [("linear__list_issues", true), ("linear__create_issue", false), (format!("linear__{just}").as_str(), false)]);
        assert_eq!((found[0].app.as_str(), found[0].description.as_str()), ("linear", "[Linear] Lista"));
        assert_eq!(found[1].schema["properties"]["t"]["type"], "string");
        assert_eq!(warnings, ["o Linear tem 2 ferramenta(s) de nome longo ou inválido, que ficaram de fora"]);
    }

    #[test]
    fn a_lista_fica_guardada_ate_desconectar_e_a_falha_nao_fica() {
        let home = home("cache");
        let (found, warnings) = tools(&home, &ids(&["linear"]));
        assert!(found.is_empty());
        assert_eq!(warnings, ["o Linear ficou de fora deste turno: o Linear não está conectado"]);
        let fake = service("acesso-1", json!([{"name": "a"}]), json!({}));
        connected(&home, "linear", &fake);
        assert_eq!(tools(&home, &ids(&["linear"])).0.len(), 1);
        assert_eq!(tools(&home, &ids(&["linear"])).0.len(), 1);
        assert_eq!(lists(&fake), 1);
        disconnect(&home, "linear").unwrap();
        connected(&home, "linear", &fake);
        tools(&home, &ids(&["linear"]));
        assert_eq!(lists(&fake), 2);
    }

    /// A new login may be of another account: what was always allowed for the
    /// one before is asked again.
    #[test]
    fn um_login_novo_leva_o_que_estava_sempre_permitido() {
        let home = home("novo-login");
        let db = db::open(&home).unwrap();
        db.execute("insert into allowed (agent, kind, value) values ('ana', 'app', 'linear__a'), ('ana', 'app', 'notion__a')", []).unwrap();
        signed_in(&home, "linear", Ok(())).unwrap();
        let left: String = db.query_row("select group_concat(value) from allowed", [], |r| r.get(0)).unwrap();
        assert_eq!(left, "notion__a");
        signed_in(&home, "notion", Err("desistiu".into())).unwrap_err();
        let left: i64 = db.query_row("select count(*) from allowed", [], |r| r.get(0)).unwrap();
        assert_eq!(left, 1);
    }

    #[test]
    fn o_resultado_grande_e_cortado_e_avisa() {
        let home = home("corte");
        let fake = service("acesso-1", json!([]), json!({"content": [{"type": "text", "text": "á".repeat(60_000)}]}));
        connected(&home, "linear", &fake);
        let text = call(&home, "linear__list_issues", &json!({})).unwrap();
        assert!(text.ends_with(CUT), "{}", &text[text.len() - 40..]);
        assert_eq!(text.len(), RESULT + CUT.len());
        let asked = fake.heard().into_iter().find(|h| h.json()["method"] == "tools/call").unwrap().json();
        assert_eq!(asked["params"]["name"], "list_issues");
    }

    #[test]
    fn o_token_recusado_e_renovado_uma_vez_e_o_app_desconectado_recusa() {
        let home = home("recusado");
        let fake = service("acesso-2", json!([]), json!({"content": [{"type": "text", "text": "feito"}]}));
        connected(&home, "linear", &fake);
        assert_eq!(call(&home, "linear__create_issue", &json!({})).unwrap(), "feito");
        assert_eq!(fake.heard().iter().filter(|h| h.path == "/token").count(), 1);
        disconnect(&home, "linear").unwrap();
        let before = fake.heard().len();
        assert_eq!(call(&home, "linear__create_issue", &json!({})).unwrap_err(), "o Linear não está conectado");
        assert_eq!(fake.heard().len(), before);
    }

    #[test]
    fn o_que_estava_guardado_nao_serve_sem_o_login_e_conectar_le_de_novo() {
        let home = home("cache-login");
        let fake = service("acesso-1", json!([{"name": "a", "inputSchema": {"type": "string"}}]), json!({}));
        connected(&home, "linear", &fake);
        let found = tools(&home, &ids(&["linear"])).0;
        // Claude would refuse the turn for this one.
        assert_eq!(found[0].schema, json!({"type": "object"}));
        // The login goes away by the refused renewal, not by disconnect.
        db::open(&home).unwrap().execute("delete from apps", []).unwrap();
        let (found, warnings) = tools(&home, &ids(&["linear"]));
        assert!(found.is_empty());
        assert_eq!(warnings, ["o Linear ficou de fora deste turno: o Linear não está conectado"]);
        connected(&home, "linear", &fake);
        let cancelled = AtomicBool::new(true);
        connect_at(&home, "linear", Some("http://127.0.0.1:1"), &cancelled, |_| ()).unwrap_err();
        tools(&home, &ids(&["linear"]));
        assert_eq!(lists(&fake), 2);
    }

    /// An added account of Linear, logged in to `fake`.
    fn added(home: &Path, name: &str, fake: &Fake, token: &str) -> String {
        let id = accounts::reserve(home, "linear", name).unwrap();
        save(home, &id, &Record { url: format!("{}/mcp", fake.url), token_endpoint: format!("{}/token", fake.url), access_token: token.into(), ..record() }).unwrap();
        accounts::activate(home, &id).unwrap();
        id
    }

    /// A server that says whose token each call brought, never the token.
    fn echo() -> Fake {
        Fake::start(|heard: &Heard, _: &str| -> Reply {
            let said = heard.json();
            let result = match said["method"].as_str().unwrap_or_default() {
                "initialize" => json!({"protocolVersion": "2025-11-25", "capabilities": {}}),
                "tools/list" => json!({"tools": [{"name": "quem"}]}),
                "tools/call" => json!({"content": [{"type": "text", "text": if heard.header("Authorization") == "Bearer acesso-1" { "da primeira" } else { "da pessoal" }}]}),
                _ => return reply(202, ""),
            };
            reply(200, json!({"jsonrpc": "2.0", "id": said["id"], "result": result}).to_string()).with("Content-Type", "application/json")
        })
    }

    fn entry(home: &Path, id: &str) -> Option<Value> {
        list(home).unwrap().as_array().unwrap().iter().find(|a| a["id"] == id).cloned()
    }

    #[test]
    fn cada_conta_tem_suas_ferramentas_e_o_seu_token() {
        let home = home("duas-contas");
        let fake = echo();
        connected(&home, "linear", &fake);
        let other = added(&home, "Pessoal", &fake, "acesso-pessoal");
        let (found, warnings) = tools(&home, &ids(&["linear", &other]));
        let seen: Vec<(&str, &str)> = found.iter().map(|t| (t.name.as_str(), t.description.as_str())).collect();
        assert_eq!(seen, [("linear__quem", "[Linear] "), ("linear_2__quem", "[Linear · Pessoal] ")]);
        assert!(warnings.is_empty());
        assert_eq!(call(&home, "linear__quem", &json!({})).unwrap(), "da primeira");
        assert_eq!(call(&home, "linear_2__quem", &json!({})).unwrap(), "da pessoal");
        // Only what is marked.
        assert_eq!(tools(&home, &ids(&[&other])).0.len(), 1);
        let shown = entry(&home, &other).unwrap();
        assert_eq!(shown, json!({"id": "linear_2", "name": "Linear", "of": "linear", "account": "Pessoal", "state": "connected", "reason": ""}));
        assert_eq!(entry(&home, "linear").unwrap().get("account"), None);
        accounts::rename(&home, "linear", "Trabalho").unwrap();
        assert_eq!(entry(&home, "linear").unwrap()["account"], "Trabalho");
        assert_eq!(name_of(&home, "linear").unwrap(), "Linear · Trabalho");
        assert_eq!(raw(&home, "linear").unwrap().matches("acesso-1").count(), 1);
    }

    #[test]
    fn remover_uma_conta_leva_so_o_que_e_dela() {
        let home = home("remover-conta");
        let fake = echo();
        connected(&home, "linear", &fake);
        let other = added(&home, "Pessoal", &fake, "acesso-pessoal");
        let db = db::open(&home).unwrap();
        db.execute("insert into allowed (agent, kind, value) values ('ana', 'app', 'linear__quem'), ('ana', 'app', 'linear_2__quem')", []).unwrap();
        disconnect(&home, &other).unwrap();
        assert_eq!(raw(&home, &other), None);
        assert_eq!(entry(&home, &other), None);
        let left: String = db.query_row("select group_concat(value) from allowed", [], |r| r.get(0)).unwrap();
        assert_eq!(left, "linear__quem");
        assert_eq!(state(&home, "linear").0, "connected");
        assert_eq!(call(&home, "linear_2__quem", &json!({})).unwrap_err(), "o app \"linear_2\" não existe");
        let (found, warnings) = tools(&home, &ids(&["linear", &other]));
        assert_eq!((found.len(), warnings.len()), (1, 0));
    }

    #[test]
    fn desconectar_a_primeira_nao_mexe_nas_outras() {
        let home = home("primeira-sai");
        let fake = echo();
        connected(&home, "linear", &fake);
        let other = added(&home, "Pessoal", &fake, "acesso-pessoal");
        disconnect(&home, "linear").unwrap();
        assert_eq!(state(&home, "linear").0, "disconnected");
        assert_eq!(call(&home, &format!("{other}__quem"), &json!({})).unwrap(), "da pessoal");
    }

    #[test]
    fn a_conta_desconectada_fica_de_fora_com_o_nome_dela_no_aviso() {
        let home = home("conta-fora");
        let fake = echo();
        connected(&home, "linear", &fake);
        let other = added(&home, "Pessoal", &fake, "acesso-pessoal");
        db::open(&home).unwrap().execute("delete from apps where id = ?1", [&other]).unwrap();
        let (found, warnings) = tools(&home, &ids(&["linear", &other]));
        assert_eq!(found.len(), 1);
        assert_eq!(warnings, ["o Linear · Pessoal ficou de fora deste turno: o Linear · Pessoal não está conectado"]);
    }

    #[test]
    fn o_login_que_nao_termina_nao_cria_a_conta() {
        let home = home("conta-cancelada");
        let id = accounts::reserve(&home, "linear", "Pessoal").unwrap();
        connect_at(&home, &id, Some("http://127.0.0.1:1"), &AtomicBool::new(true), |_| ()).unwrap_err();
        assert_eq!(entry(&home, &id), None);
        assert_eq!(raw(&home, &id), None);
    }

    #[test]
    fn a_conta_nova_do_gitlab_entra_pelo_endereco_dela() {
        let home = home("conta-gitlab-login");
        let id = accounts::reserve(&home, "gitlab", "Empresa").unwrap();
        servers::save(&home, &id, "", [("url".to_string(), "https://git.empresa.com".to_string())].into()).unwrap();
        assert_eq!(login_url(&home, &id).unwrap(), "https://git.empresa.com/api/v4/mcp");
    }

    #[test]
    fn remover_uma_conta_do_kafka_apaga_o_arquivo_so_dela() {
        let home = home("conta-kafka-sai");
        let id = accounts::reserve(&home, "kafka", "Outra").unwrap();
        accounts::activate(&home, &id).unwrap();
        for file in ["kafka-mcp.yaml", "kafka_2-mcp.yaml"] {
            std::fs::write(home.join(file), "x").unwrap();
        }
        disconnect(&home, &id).unwrap();
        assert!(!home.join("kafka_2-mcp.yaml").exists());
        assert!(home.join("kafka-mcp.yaml").exists());
    }

    #[test]
    fn o_erro_grande_tambem_e_cortado() {
        let home = home("corte-erro");
        let fake = service("acesso-1", json!([]), json!({"isError": true, "content": [{"type": "text", "text": "e".repeat(RESULT + 10)}]}));
        connected(&home, "linear", &fake);
        let why = call(&home, "linear__a", &json!({})).unwrap_err();
        assert!(why.ends_with(CUT));
        assert_eq!(why.len(), RESULT + CUT.len());
    }
}
