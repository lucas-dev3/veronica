//! What an agent may do on its own: asking the user before acting, what was
//! allowed for good, the files of keys no tool reaches and the record of each
//! action.
use std::fs;
use std::io::Write;
use std::path::{Component, Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{Receiver, RecvTimeoutError};
use std::time::Duration;

use serde_json::{json, Value};

use crate::{accounts, agents, apps, apps_cli, db, session, tools};

const RECORD_KEPT: usize = 500;
const DENIED: &str = "o usuário negou esta ação; não tente fazer a mesma coisa por outro caminho: siga sem ela ou diga o que ficou sem fazer";
const CHANGED: &str = "o arquivo que seria mexido mudou enquanto o usuário decidia; nada foi feito";
const KEYS: &str = "esse arquivo guarda chaves ou os dados da Veronica; as ferramentas de arquivo não o alcançam";

/// The call waits for the user: the answer comes by the channel, and none at
/// all is a no.
pub type Question<'a> = &'a dyn Fn(&str, &Value, Card) -> Receiver<bool>;

// The path as the system would open it: links followed and ".." taken after
// them, whether or not the end exists.
fn resolve(path: &Path, depth: u8) -> PathBuf {
    let mut out = PathBuf::new();
    for part in path.components() {
        match part {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            other => {
                out.push(other);
                if let Ok(real) = out.canonicalize() {
                    out = real;
                } else if let Some(to) = fs::read_link(&out).ok().filter(|_| depth < 16) {
                    out.pop();
                    out = resolve(&out.join(to), depth + 1);
                }
            }
        }
    }
    out
}

fn same(text: &std::ffi::OsStr) -> String {
    let text = text.to_string_lossy();
    if cfg!(windows) {
        text.to_lowercase()
    } else {
        text.into_owned()
    }
}

fn parts(path: &Path) -> Vec<String> {
    resolve(path, 0).components().map(|c| same(c.as_os_str())).collect()
}

fn within(target: &[String], folder: &Path) -> bool {
    target.starts_with(&parts(folder))
}

fn user_home() -> PathBuf {
    std::env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).map(PathBuf::from).unwrap_or_default()
}

/// What no file tool reaches: the whole of veronica's folder (keys, data,
/// logins and the record), the folders of the accounts and the logins the
/// programs keep on their own.
fn keys(home: &Path, target: &Path) -> bool {
    let target = parts(target);
    // Without knowing where the logins are, no file is safe to open.
    let Ok(folders) = accounts::folders(home) else { return true };
    // Muse's is its configuration folder, which may hold much else.
    let mut folders = folders.into_iter().map(|(kind, f)| if kind == "muse" { Path::new(&f).join("muse") } else { PathBuf::from(f) });
    // A login by its name, wherever a copy of the folder went.
    let (file, folder) = (target.last().map(String::as_str), target.iter().rev().nth(1).map(String::as_str));
    let login = file == Some(".credentials.json") || (file == Some("auth.json") && matches!(folder, Some(".codex" | "muse")));
    login
        || within(&target, home)
        || folders.any(|f| within(&target, &f))
        || LOGINS.iter().any(|l| within(&target, &user_home().join(l)))
}

/// Where the programs keep their logins, in the folder of the user.
const LOGINS: [&str; 4] = [".claude/.credentials.json", ".claude.json", ".codex/auth.json", ".config/muse/auth.json"];

/// Why a folder cannot be a library: too wide, or veronica's data or a login
/// is in it, or it is in them.
pub fn unfit(home: &Path, folder: &Path) -> Option<&'static str> {
    if wide(folder) {
        return Some("essa pasta é ampla demais: aponte a pasta dos documentos");
    }
    let Ok(accounts) = accounts::folders(home) else { return Some(KEYS) };
    let target = parts(folder);
    let holds = |other: &Path| parts(other).starts_with(&target);
    let ssh = user_home().join(".ssh");
    let held = holds(home)
        || accounts.into_iter().any(|(_, f)| holds(Path::new(&f)))
        || LOGINS.iter().any(|l| holds(&user_home().join(l)))
        || holds(&ssh)
        || within(&target, &ssh);
    (held || keys(home, folder)).then_some("essa pasta guarda chaves ou os dados da Veronica")
}

/// A file that a tool of the boards takes from the folder the agent works in,
/// or makes there: with links and ".." followed it is still inside, and it is
/// none of what no tool reaches.
pub fn reachable(home: &Path, workdir: &Path, given: &str) -> Result<PathBuf, String> {
    // No folder would be a start of every path.
    if !workdir.is_dir() {
        return Err(format!("a pasta de trabalho {} não existe", workdir.display()));
    }
    let file = resolve(&workdir.join(given), 0);
    if keys(home, &file) {
        return Err(KEYS.into());
    }
    if !within(&parts(&file), workdir) {
        return Err("o arquivo está fora da sua pasta de trabalho".into());
    }
    Ok(file)
}

/// The file a call is about, with the links followed.
fn target(workdir: &Path, input: &Value) -> Option<PathBuf> {
    Some(resolve(&workdir.join(input["path"].as_str()?), 0))
}

/// What "always" would allow: the same command, or the changes in the folder
/// the agent works in. None: there is nothing to allow for good. No folder as
/// wide as the user's, and nothing that starts with a dot, which the system
/// or a program may run.
fn rule(workdir: &Path, name: &str, input: &Value) -> Option<(&'static str, String)> {
    if matches!(name, "shell" | "start_background") {
        return Some(("command", input["command"].as_str()?.into()));
    }
    // Removing is asked every time, and so is what exposes a file on a card.
    if matches!(name, "delete_file" | "attach_file") {
        return None;
    }
    let folder = resolve(workdir, 0);
    let file = target(workdir, input)?;
    let inside = file.strip_prefix(&folder).ok()?;
    (!wide(&folder) && !hidden(inside)).then(|| ("files", folder.display().to_string()))
}

/// A folder as wide as the user's, or wider.
fn wide(folder: &Path) -> bool {
    folder.parent().is_none() || within(&parts(&user_home()), folder)
}

/// It goes through something that starts with a dot.
fn hidden(path: &Path) -> bool {
    path.components().any(|c| matches!(c, Component::Normal(part) if part.to_string_lossy().starts_with('.')))
}

/// A copy on a card is read by the other agents: it is asked even of who is
/// free when the folder is wide, or the path goes through something hidden, as
/// it was written or with the links followed. What is refused asks nothing.
fn exposes(home: &Path, workdir: &Path, input: &Value) -> bool {
    let Some(given) = input["path"].as_str().filter(|p| !p.is_empty()) else { return false };
    let Ok(file) = reachable(home, workdir, given) else { return false };
    let folder = resolve(workdir, 0);
    let written = Path::new(given);
    let written = written.strip_prefix(workdir).or_else(|_| written.strip_prefix(&folder)).unwrap_or(written);
    wide(&folder) || hidden(written) || hidden(file.strip_prefix(&folder).unwrap_or(&file))
}

/// Whether a call waits for the user.
fn asks(home: &Path, agent: &str, workdir: &Path, careful: bool, name: &str, input: &Value) -> bool {
    if name == "attach_file" {
        return exposes(home, workdir, input);
    }
    // get_attachment makes a file: it is decided as write_file is.
    let gated = matches!(name, "shell" | "start_background" | "write_file" | "edit_file" | "delete_file" | "get_attachment") && (careful || !free(home, agent));
    gated && !rule(workdir, name, input).is_some_and(|(kind, value)| allowed(home, agent, kind, &value))
}

/// The tools whose "path" is a file they open or make.
fn touches(name: &str) -> bool {
    matches!(name, "read_file" | "write_file" | "edit_file" | "delete_file" | "get_attachment")
}

/// What the card says of a call, besides what was passed.
pub struct Card {
    /// The file that will really be touched.
    pub target: Option<PathBuf>,
    /// It is not in the folder the agent works in.
    pub outside: bool,
    pub always: bool,
    /// The app and account a call goes to.
    pub app: Option<String>,
}

fn card(workdir: &Path, name: &str, input: &Value) -> Card {
    let target = target(workdir, input).filter(|_| !matches!(name, "shell" | "start_background"));
    let outside = target.as_ref().is_some_and(|t| !t.starts_with(resolve(workdir, 0)));
    // Allowing for good from a card of the boards would allow the writing of files.
    let always = !matches!(name, "attach_file" | "get_attachment") && rule(workdir, name, input).is_some();
    Card { target, outside, always, app: None }
}

fn allowed(home: &Path, agent: &str, kind: &str, value: &str) -> bool {
    let found = db::open(home).ok().and_then(|db| {
        db.query_row("select count(*) from allowed where agent = ?1 and kind = ?2 and value = ?3", [agent, kind, value], |r| r.get::<_, i64>(0)).ok()
    });
    found.is_some_and(|n| n > 0)
}

// Read again at each call: a change of the agent counts at once.
pub fn free(home: &Path, agent: &str) -> bool {
    agents::load(home, &accounts::load(home)).agents.iter().any(|a| a.path == agent && a.permissoes == "liberado")
}

/// What was allowed for good to the agent.
pub fn rules(home: &Path, agent: &str) -> Result<Vec<Value>, String> {
    let db = db::open(home)?;
    let mut found = db.prepare("select kind, value from allowed where agent = ?1 order by rowid").map_err(db::said)?;
    let rows = found.query_map([agent], |r| Ok(json!({"kind": r.get::<_, String>(0)?, "value": r.get::<_, String>(1)?}))).map_err(db::said)?;
    rows.collect::<Result<_, _>>().map_err(db::said)
}

/// permit.remove
pub fn remove(home: &Path, agent: &str, kind: &str, value: &str) -> Result<(), String> {
    db::open(home)?.execute("delete from allowed where agent = ?1 and kind = ?2 and value = ?3", [agent, kind, value]).map(|_| ()).map_err(db::said)
}

/// Keeps what the user allowed for good.
pub fn remember(home: &Path, agent: &str, workdir: &Path, name: &str, input: &Value) -> Result<(), String> {
    let db = || db::open(home);
    if apps_cli::runs_anything(name) {
        return Ok(());
    }
    if apps::split(name).is_some() {
        return db()?.execute("insert or ignore into allowed values (?1, ?2, ?3)", [agent, "app", name]).map(|_| ()).map_err(db::said);
    }
    // Only these can be allowed for good.
    let rule = rule(workdir, name, input).filter(|_| matches!(name, "shell" | "start_background" | "write_file" | "edit_file"));
    let Some((kind, value)) = rule else { return Ok(()) };
    db()?.execute("insert or ignore into allowed values (?1, ?2, ?3)", [agent, kind, &value]).map(|_| ()).map_err(db::said)
}

fn short(text: &str) -> String {
    let mut short: String = text.chars().take(RECORD_KEPT).collect();
    if short.len() < text.len() {
        short.push('…');
    }
    short
}

fn cut(value: &Value) -> Value {
    match value {
        Value::String(text) => short(text).into(),
        Value::Array(many) => many.iter().map(cut).collect(),
        Value::Object(fields) => fields.iter().map(|(k, v)| (k.clone(), cut(v))).collect::<serde_json::Map<_, _>>().into(),
        other => other.clone(),
    }
}

/// One line of audit.jsonl, as Go writes it.
pub fn record(home: &Path, agent: &str, tool: &str, input: &Value, allowed: bool, result: &Result<String, String>) {
    let mut entry = json!({"time": chrono::Local::now().to_rfc3339(), "agent": agent, "tool": tool, "input": cut(input), "allowed": allowed});
    let (said, failed) = match result {
        Ok(text) => (text, false),
        Err(text) => (text, true),
    };
    entry["result"] = short(said).into();
    if failed {
        entry["is_error"] = true.into();
    }
    let file = session::private().append(true).create(true).open(home.join("audit.jsonl"));
    // A record that cannot be written does not stop the work.
    let _ = file.and_then(|mut f| writeln!(f, "{entry}"));
}

/// Who is calling a tool, and from where.
pub struct Caller<'a> {
    pub home: &'a Path,
    pub agent: &'a str,
    pub workdir: &'a Path,
    /// What it does now came from who must ask, so it asks too.
    pub careful: bool,
    pub stop: &'a AtomicBool,
}

/// The card a call of a tool shows before it runs; None when it does not ask.
pub fn card_for(home: &Path, agent: &str, workdir: &Path, careful: bool, name: &str, input: &Value) -> Option<Card> {
    let keys_there = touches(name) && input["path"].as_str().is_some_and(|p| keys(home, &workdir.join(p)));
    (!keys_there && asks(home, agent, workdir, careful, name, input)).then(|| card(workdir, name, input))
}

/// The card of a tool of an app; None when it does not ask. What the service
/// does not mark as only reading asks, even a free agent: it changes what is
/// not on this computer.
pub fn app_card_for(home: &Path, agent: &str, name: &str, read_only: bool) -> Option<Card> {
    let always = !apps_cli::runs_anything(name);
    (!read_only && !(always && allowed(home, agent, "app", name))).then(|| {
        let app = apps::split(name).and_then(|(id, _)| apps::name_of(home, id).ok());
        Card { target: None, outside: false, always, app }
    })
}

/// Runs a tool of an app, by the same rules of asking and recording.
pub fn app_run(caller: Caller, name: &str, input: &Value, read_only: bool, ask: Question, act: impl FnOnce() -> Result<String, String>) -> Result<String, String> {
    let Caller { home, agent, stop, .. } = caller;
    let yes = app_card_for(home, agent, name, read_only).is_none_or(|card| wait(ask(name, input, card), stop));
    let done = if yes { act() } else { Err(format!("{name}: {DENIED}")) };
    record(home, agent, name, input, yes, &done);
    done
}

/// Runs a tool of the agent: asks first when it must, keeps the keys out of
/// reach and records what happened.
pub fn run(caller: Caller, name: &str, input: &Value, ask: Question, act: impl FnOnce() -> Option<Result<String, String>>) -> Result<String, String> {
    let Caller { home, agent, workdir, careful, stop } = caller;
    let touches_keys = || touches(name) && input["path"].as_str().is_some_and(|p| keys(home, &workdir.join(p)));
    let mut refusal = None;
    if touches_keys() {
        refusal = Some(KEYS);
    } else if asks(home, agent, workdir, careful, name, input) {
        let shown = card(workdir, name, input);
        let approved = shown.target.clone();
        if !wait(ask(name, input, shown), stop) {
            refusal = Some(DENIED);
        } else if approved.is_some() && approved != target(workdir, input) {
            refusal = Some(CHANGED);
        }
    }
    // What a link points at may have changed while the user thought.
    if refusal.is_none() && touches_keys() {
        refusal = Some(KEYS);
    }
    let done = match refusal {
        Some(why) => Err(format!("{name}: {why}")),
        None => act().unwrap_or_else(|| tools::run(workdir, name, input, stop)),
    };
    record(home, agent, name, input, refusal.is_none(), &done);
    done
}

pub fn wait(answer: Receiver<bool>, stop: &AtomicBool) -> bool {
    loop {
        match answer.recv_timeout(Duration::from_millis(100)) {
            Ok(yes) => return yes && !stop.load(Ordering::SeqCst),
            Err(RecvTimeoutError::Timeout) if !stop.load(Ordering::SeqCst) => {}
            Err(_) => return false,
        }
    }
}

#[cfg(test)]
mod tests {
    use std::sync::mpsc;

    #[test]
    fn a_folder_that_holds_a_login_is_no_library() {
        // The home of veronica is elsewhere: what refuses is the login itself.
        let home = std::env::temp_dir().join(format!("veronica-unfit-{}/home", std::process::id()));
        std::fs::create_dir_all(&home).unwrap();
        for folder in [".claude", ".codex", ".config", ".config/muse", ".ssh", ".ssh/dentro"] {
            assert!(super::unfit(&home, &super::user_home().join(folder)).is_some(), "{folder}");
        }
        assert_eq!(super::unfit(&home, &super::user_home().join("projeto/docs")), None);
    }

    use super::*;

    #[test]
    fn a_ferramenta_de_app_que_altera_pergunta_ate_de_quem_e_liberado() {
        let home = crate::apps::tests::home("permissao");
        db::open(&home).unwrap().execute("insert into agents values ('ana', '{\"name\":\"ana\",\"permissoes\":\"liberado\"}')", []).unwrap();
        assert!(free(&home, "ana"));
        let stop = AtomicBool::new(false);
        let (asked, ran) = (std::cell::Cell::new(0), std::cell::Cell::new(0));
        let call = |name: &str, read_only: bool, answer: bool| {
            let question = |_: &str, _: &Value, card: Card| {
                assert!(card.always);
                asked.set(asked.get() + 1);
                let (send, heard) = mpsc::channel();
                send.send(answer).unwrap();
                heard
            };
            let caller = Caller { home: &home, agent: "ana", workdir: &home, careful: false, stop: &stop };
            app_run(caller, name, &json!({"t": "x"}), read_only, &question, || {
                ran.set(ran.get() + 1);
                Ok("feito".into())
            })
        };
        assert_eq!(call("linear__list_issues", true, false).unwrap(), "feito");
        assert_eq!((asked.get(), ran.get()), (0, 1));
        assert!(call("linear__create_issue", false, false).unwrap_err().contains("negou"));
        assert_eq!((asked.get(), ran.get()), (1, 1));
        assert_eq!(call("linear__create_issue", false, true).unwrap(), "feito");
        remember(&home, "ana", &home, "linear__create_issue", &json!({})).unwrap();
        assert_eq!(rules(&home, "ana").unwrap(), [json!({"kind": "app", "value": "linear__create_issue"})]);
        assert_eq!(call("linear__create_issue", false, false).unwrap(), "feito");
        assert_eq!((asked.get(), ran.get()), (2, 3));
        // Allowed for that tool and that agent only.
        assert!(app_card_for(&home, "ana", "linear__delete_issue", false).is_some());
        assert!(app_card_for(&home, "bia", "linear__create_issue", false).is_some());
        let log = fs::read_to_string(home.join("audit.jsonl")).unwrap();
        let allowed: Vec<bool> = log.lines().map(|l| serde_json::from_str::<Value>(l).unwrap()["allowed"] == true).collect();
        assert_eq!(allowed, [true, false, true, true]);
    }

    #[test]
    fn sem_a_lista_de_contas_nada_se_le() {
        let home = std::env::temp_dir().join(format!("veronica-permit-{}", std::process::id()));
        db::open(&home).unwrap().execute("insert into accounts (position, id, definition) values (1, 'x', 'quebrada')", []).unwrap();
        assert!(keys(&home, &std::env::temp_dir().join("qualquer.txt")));
    }

    #[test]
    fn o_cartao_diz_a_conta_e_o_sempre_vale_so_para_ela() {
        let home = crate::apps::tests::home("permissao-conta");
        let id = crate::apps_accounts::reserve(&home, "linear", "Pessoal").unwrap();
        crate::apps_accounts::activate(&home, &id).unwrap();
        let shown = |name: &str| app_card_for(&home, "ana", name, false).map(|c| c.app);
        assert_eq!(shown("linear_2__create_issue"), Some(Some("Linear · Pessoal".into())));
        assert_eq!(shown("linear__create_issue"), Some(Some("Linear".into())));
        remember(&home, "ana", &home, "linear_2__create_issue", &json!({})).unwrap();
        assert_eq!(shown("linear_2__create_issue"), None);
        assert_eq!(shown("linear__create_issue"), Some(Some("Linear".into())));
    }
}
