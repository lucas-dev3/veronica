//! The saved conversations, kept in the database.
use std::collections::{BTreeSet, HashSet};
use std::fs;
use std::io::{ErrorKind, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};

use rusqlite::{Connection, OptionalExtension};
use serde::{Deserialize, Serialize};
use serde_json::value::RawValue;

use crate::agents;
use crate::db::{self, said};

#[derive(Debug, Serialize, Deserialize, Default)]
#[serde(default)]
pub struct Message {
    #[serde(rename = "Role")]
    pub role: String,
    #[serde(rename = "Blocks")]
    pub blocks: Option<Vec<Block>>,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub stop_reason: String,
    pub at: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub usage: Option<serde_json::Value>,
    /// Kept by a turn that had to ask: who reads it again asks too.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub careful: bool,
}

#[derive(Debug, Serialize, Deserialize, Default)]
#[serde(default, rename_all = "PascalCase")]
pub struct Block {
    pub text: String,
    pub tool_use: Option<ToolUse>,
    pub tool_result: Option<ToolResult>,
}

#[derive(Debug, Serialize, Deserialize, Clone)]
pub struct ToolUse {
    #[serde(rename = "ID")]
    pub id: String,
    #[serde(rename = "Name")]
    pub name: String,
    #[serde(rename = "Input")]
    pub input: Option<Box<RawValue>>,
}

#[derive(Debug, Serialize, Deserialize, Default, Clone)]
#[serde(default)]
pub struct ToolResult {
    #[serde(rename = "ToolUseID")]
    pub tool_use_id: String,
    #[serde(rename = "Content")]
    pub content: String,
    #[serde(rename = "IsError")]
    pub is_error: bool,
}

/// The file of an agent's conversation with the extension `ext`; the path
/// must be an agent's (agents::valid_path).
pub fn file(home: &Path, agent: &str, ext: &str) -> PathBuf {
    let mut path = home.join("sessions");
    path.extend(agent.split('/'));
    let mut name = path.into_os_string();
    name.push(ext);
    name.into()
}

/// What the engine writes is its user's alone (on Windows the profile's
/// folder already is).
pub fn make_dir(dir: &Path) -> std::io::Result<()> {
    #[cfg_attr(not(unix), allow(unused_mut))]
    let mut builder = fs::DirBuilder::new();
    builder.recursive(true);
    #[cfg(unix)]
    std::os::unix::fs::DirBuilderExt::mode(&mut builder, 0o700);
    builder.create(dir)
}

pub fn private() -> fs::OpenOptions {
    #[cfg_attr(not(unix), allow(unused_mut))]
    let mut options = fs::OpenOptions::new();
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::mode(&mut options, 0o600);
    options
}

/// Replaces a file whole: a crash leaves the old one.
pub fn replace(file: &Path, data: &[u8]) -> Result<(), String> {
    static COUNT: AtomicU64 = AtomicU64::new(0);
    let said = |e: std::io::Error| format!("não deu para gravar {}: {e}", file.display());
    if let Some(dir) = file.parent() {
        make_dir(dir).map_err(said)?;
    }
    // A new name each time: a file or link already there is never written.
    let now = std::time::UNIX_EPOCH.elapsed().map_or(0, |d| d.as_nanos());
    let mut temp = file.as_os_str().to_owned();
    temp.push(format!(".{}-{now}-{}.tmp", std::process::id(), COUNT.fetch_add(1, Ordering::Relaxed)));
    let temp = PathBuf::from(temp);
    let written = private().write(true).create_new(true).open(&temp).and_then(|mut f| f.write_all(data).and_then(|()| f.sync_all()));
    written.and_then(|()| fs::rename(&temp, file)).map_err(|e| {
        let _ = fs::remove_file(&temp);
        said(e)
    })
}

/// The open conversation of the agent, when there is one.
fn current(db: &Connection, agent: &str) -> Result<Option<i64>, String> {
    db.query_row("select id from conversations where agent = ?1 and closed_at is null", [agent], |r| r.get(0)).optional().map_err(said)
}

fn begin(db: &Connection, agent: &str, closed_at: Option<&str>) -> Result<i64, String> {
    db.execute("insert into conversations (agent, closed_at) values (?1, ?2)", (agent, closed_at)).map_err(said)?;
    Ok(db.last_insert_rowid())
}

fn add(db: &Connection, conversation: i64, body: &str) -> Result<(), String> {
    db.execute("insert into messages (conversation, body) values (?1, ?2)", (conversation, body)).map(|_| ()).map_err(said)
}

// A message that cannot be read is left out, not the conversation.
fn messages(db: &Connection, conversation: i64) -> Result<Vec<Message>, String> {
    let mut found = db.prepare("select body from messages where conversation = ?1 order by id").map_err(said)?;
    let rows = found.query_map([conversation], |r| r.get::<_, String>(0)).map_err(said)?;
    let bodies: Vec<String> = rows.collect::<Result<_, _>>().map_err(said)?;
    Ok(bodies.iter().filter_map(|b| serde_json::from_str(b).ok()).collect())
}

/// The messages of the open conversation.
pub fn load(home: &Path, agent: &str) -> Result<Vec<Message>, String> {
    let db = db::open(home)?;
    match current(&db, agent)? {
        Some(id) => messages(&db, id),
        None => Ok(Vec::new()),
    }
}

/// Adds a message to the conversation.
pub fn append(home: &Path, agent: &str, message: &Message) -> Result<(), String> {
    let body = serde_json::to_string(message).map_err(|e| format!("session: {e}"))?;
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        let id = match current(tx, agent)? {
            Some(id) => id,
            None => begin(tx, agent, None)?,
        };
        add(tx, id, &body)
    })
}

// What goes on from the conversation: nothing is left of it.
fn forget(db: &Connection, agent: &str) -> Result<(), String> {
    for table in ["state", "queue", "carry", "carry_careful"] {
        db.execute(&format!("delete from {table} where agent = ?1"), [agent]).map_err(said)?;
    }
    Ok(())
}

/// Puts the open conversation away.
pub fn clear(home: &Path, agent: &str) -> Result<(), String> {
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        if let Some(id) = current(tx, agent)? {
            tx.execute("update conversations set closed_at = ?1 where id = ?2", (chrono::Local::now().to_rfc3339(), id)).map_err(said)?;
        }
        forget(tx, agent)
    })
}

/// The summary the open conversation of the agent started from.
/// `careful`: the conversation it sums up held what came from who must ask.
/// Both are written, or neither.
pub fn save_carry(home: &Path, agent: &str, text: &str, careful: bool) -> Result<(), String> {
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        tx.execute("insert or replace into carry (agent, text) values (?1, ?2)", [agent, text]).map_err(said)?;
        if careful {
            tx.execute("insert or ignore into carry_careful (agent) values (?1)", [agent]).map_err(said)?;
        }
        Ok(())
    })
}

/// Whether the agent keeps asking because of the summary it started from;
/// yes when that cannot be read.
pub fn carry_careful(home: &Path, agent: &str) -> bool {
    let found = db::open(home).and_then(|db| db.query_row("select count(*) from carry_careful where agent = ?1", [agent], |r| r.get::<_, i64>(0)).map_err(said));
    found.map_or(true, |n| n > 0)
}

pub fn carry(home: &Path, agent: &str) -> Result<Option<String>, String> {
    db::open(home)?.query_row("select text from carry where agent = ?1", [agent], |r| r.get(0)).optional().map_err(said)
}

/// The conversations put away, oldest first, each with when.
pub fn past(home: &Path, agent: &str) -> Result<Vec<(String, Vec<Message>)>, String> {
    closed(home, agent, "")
}

/// Those of `past` that are the agent's own to search.
pub fn own_past(home: &Path, agent: &str) -> Result<Vec<(String, Vec<Message>)>, String> {
    closed(home, agent, " and id not in (select conversation from left_behind)")
}

fn closed(home: &Path, agent: &str, which: &str) -> Result<Vec<(String, Vec<Message>)>, String> {
    let db = db::open(home)?;
    let query = format!("select id, closed_at from conversations where agent = ?1 and closed_at is not null{which} order by id");
    let mut found = db.prepare(&query).map_err(said)?;
    let rows = found.query_map([agent], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?))).map_err(said)?;
    let all: Vec<(i64, String)> = rows.collect::<Result<_, _>>().map_err(said)?;
    all.into_iter().map(|(id, at)| Ok((at, messages(&db, id)?))).collect()
}

/// Where the agent's conversations are kept: the direct one, and one for
/// each group it worked in ("#group/agent").
fn keys(db: &Connection, agent: &str) -> Result<Vec<String>, String> {
    let mut found = db
        .prepare(
            "select key from (select agent as key from conversations union select agent from state union select agent from queue
             union select agent from careful) where (key like '#%' or key like '~%' or key like '!%') and substr(key, instr(key, '/') + 1) = ?1",
        )
        .map_err(said)?;
    let rows = found.query_map([agent], |r| r.get(0)).map_err(said)?;
    let mut keys = rows.collect::<Result<Vec<String>, _>>().map_err(said)?;
    keys.push(agent.to_string());
    Ok(keys)
}

/// The conversations the members had in a group.
pub fn erase_room(db: &Connection, name: &str) -> Result<(), String> {
    let mut found = db
        .prepare("select key from (select agent as key from conversations union select agent from state union select agent from queue union select agent from careful) where substr(key, 1, length(?1) + 2) = '#' || ?1 || '/'")
        .map_err(said)?;
    let keys = found.query_map([name], |r| r.get::<_, String>(0)).map_err(said)?.collect::<Result<Vec<_>, _>>().map_err(said)?;
    keys.iter().try_for_each(|key| erase(db, key))
}

/// What the agent was asked and waits on, when its history is kept.
pub fn settle_down(home: &Path, agent: &str) -> Result<(), String> {
    for key in keys(&db::open(home)?, agent)? {
        set_state(home, &key, "question", None)?;
        drop_queue(home, &key)?;
    }
    Ok(())
}

/// Takes out one conversation, everything kept of it.
pub fn erase(db: &Connection, key: &str) -> Result<(), String> {
    db.execute("delete from messages where conversation in (select id from conversations where agent = ?1)", [key]).map_err(said)?;
    db.execute("delete from conversations where agent = ?1", [key]).map_err(said)?;
    forget(db, key)
}

/// Takes everything of the agent out, the files of Go too.
pub fn purge(home: &Path, agent: &str) -> Result<(), String> {
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        for key in keys(tx, agent)? {
            erase(tx, &key)?;
        }
        tx.execute("delete from channel_read where member = ?1", [agent]).map_err(said)?;
        Ok(())
    })?;
    crate::files::erase(home, agent);
    for ext in FILES {
        match fs::remove_file(file(home, agent, ext)) {
            Err(e) if e.kind() != ErrorKind::NotFound => return Err(format!("session: {e}")),
            _ => {}
        }
    }
    Ok(())
}

/// The conversation goes with the agent to its new path. What a deleted
/// agent left there is put away, not mixed with it.
pub fn moved(db: &Connection, from: &str, to: &str) -> Result<(), String> {
    let put_away = |key: &str| {
        db.execute("update conversations set closed_at = ?1 where agent = ?2 and closed_at is null", (chrono::Local::now().to_rfc3339(), key))
            .map_err(said)?;
        forget(db, key)
    };
    for key in keys(db, to)? {
        put_away(&key)?;
    }
    // The user still reads them; the history of the one that comes does not.
    db.execute("insert or ignore into left_behind select id from conversations where agent = ?1", [to]).map_err(said)?;
    for key in keys(db, from)? {
        let new = match key.split_once('/') {
            Some((side, _)) if key.starts_with(['#', '~', '!']) => format!("{side}/{to}"),
            _ => to.to_string(),
        };
        for table in ["conversations", "state", "queue", "allowed", "careful", "carry", "carry_careful", "spend", "code_turns"] {
            db.execute(&format!("update {table} set agent = ?1 where agent = ?2"), [&new, &key]).map_err(said)?;
        }
    }
    db.execute("update or replace channel_read set member = ?1 where member = ?2", [to, from]).map_err(said)?;
    Ok(())
}

/// Whether what the agent is doing came from who must ask. Kept: closing the
/// app does not set it free.
pub fn careful(home: &Path, agent: &str) -> bool {
    let found = db::open(home).and_then(|db| {
        db.query_row("select count(*) from careful where agent = ?1", [agent], |r| r.get::<_, i64>(0)).map_err(said)
    });
    // What cannot be read asks.
    found.map_or(true, |n| n > 0)
}

pub fn set_careful(home: &Path, agent: &str, careful: bool) -> Result<(), String> {
    let query = if careful { "insert or ignore into careful values (?1)" } else { "delete from careful where agent = ?1" };
    db::open(home)?.execute(query, [agent]).map(|_| ()).map_err(said)
}

/// The Claude Code session that goes on with the conversation.
#[derive(Debug, Serialize, Deserialize, Default, PartialEq, Clone)]
#[serde(default)]
pub struct Marker {
    pub backend: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub claude_session_id: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub account: String,
    /// When the session was last written to.
    pub at: i64,
    /// The tools it was started with, the ones of the apps aside.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tools: Vec<String>,
    /// The lists in its instructions, and those last told to it.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub listed: Option<crate::listed::Lists>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub told: Option<crate::listed::Lists>,
}

pub fn marker(home: &Path, agent: &str) -> Marker {
    state(home, agent, "marker").and_then(|d| serde_json::from_str(&d).ok()).unwrap_or_default()
}

pub fn save_marker(home: &Path, agent: &str, marker: &Marker) -> Result<(), String> {
    let data = serde_json::to_string(marker).map_err(|e| e.to_string())?;
    set_state(home, agent, "marker", Some(&data))
}

/// The next turn writes the lists of the instructions anew.
pub fn thaw(home: &Path, agent: &str) -> Result<(), String> {
    let mut kept = marker(home, agent);
    if kept.listed.take().is_none() {
        return Ok(());
    }
    save_marker(home, agent, &kept)
}

/// `column` of the agent's row: "marker" or "question".
pub fn state(home: &Path, agent: &str, column: &str) -> Option<String> {
    let db = db::open(home).ok()?;
    db.query_row(&format!("select {column} from state where agent = ?1"), [agent], |r| r.get(0)).optional().ok()??
}

fn write_state(db: &Connection, agent: &str, column: &str, value: Option<&str>) -> Result<(), String> {
    let query = format!("insert into state (agent, {column}) values (?1, ?2) on conflict (agent) do update set {column} = ?2");
    db.execute(&query, (agent, value)).map(|_| ()).map_err(said)
}

pub fn set_state(home: &Path, agent: &str, column: &str, value: Option<&str>) -> Result<(), String> {
    write_state(&db::open(home)?, agent, column, value)
}

/// The agents that wait for an answer.
pub fn waiting_answer(home: &Path) -> HashSet<String> {
    let Ok(db) = db::open(home) else { return HashSet::new() };
    let Ok(mut found) = db.prepare("select agent from state where question is not null") else { return HashSet::new() };
    let Ok(rows) = found.query_map([], |r| r.get(0)) else { return HashSet::new() };
    rows.flatten().collect()
}

/// A message sent and not yet part of the conversation.
pub fn enqueue(home: &Path, agent: &str, text: &str) -> Result<(), String> {
    db::open(home)?.execute("insert into queue (agent, text) values (?1, ?2)", [agent, text]).map(|_| ()).map_err(said)
}

/// It got into the conversation.
pub fn dequeue(home: &Path, agent: &str, text: &str) -> Result<(), String> {
    let query = "delete from queue where id = (select id from queue where agent = ?1 and text = ?2 order by id limit 1)";
    db::open(home)?.execute(query, [agent, text]).map(|_| ()).map_err(said)
}

pub fn drop_queue(home: &Path, agent: &str) -> Result<(), String> {
    db::open(home)?.execute("delete from queue where agent = ?1", [agent]).map(|_| ()).map_err(said)
}

pub fn queued(home: &Path, agent: &str) -> Vec<String> {
    let Ok(db) = db::open(home) else { return Vec::new() };
    let Ok(mut found) = db.prepare("select text from queue where agent = ?1 order by id") else { return Vec::new() };
    let Ok(rows) = found.query_map([agent], |r| r.get(0)) else { return Vec::new() };
    rows.flatten().collect()
}

const FILES: [&str; 5] = [".jsonl", ".antigas.log", ".claude.json", ".pergunta.json", ".resumo.txt"];
const MARK: &str = "arquivo";

fn agents_with_files(dir: &Path, under: &str, out: &mut BTreeSet<String>) {
    for e in fs::read_dir(dir).into_iter().flatten().flatten() {
        let Ok(name) = e.file_name().into_string() else { continue };
        if e.file_type().is_ok_and(|t| t.is_dir()) {
            agents_with_files(&e.path(), &format!("{under}{name}/"), out);
        } else if let Some(agent) = FILES.iter().find_map(|ext| name.strip_suffix(ext)) {
            let path = format!("{under}{agent}");
            if agents::valid_path(&path) {
                out.insert(path);
            }
        }
    }
}

// Each line that is a message, as it was written: nothing of it is lost.
fn lines(file: &Path) -> Result<Vec<(Message, String)>, String> {
    let data = match fs::read(file) {
        Ok(data) => data,
        Err(e) if e.kind() == ErrorKind::NotFound => return Ok(Vec::new()),
        Err(e) => return Err(format!("session: {}: {e}", file.display())),
    };
    let text = |line: &[u8]| {
        let line = std::str::from_utf8(line.trim_ascii()).ok()?;
        Some((serde_json::from_str::<Message>(line).ok()?, line.to_string()))
    };
    Ok(data.split(|b| *b == b'\n').filter_map(text).collect())
}

/// Reads the conversations of Go.
pub fn import(db: &Connection, home: &Path) -> Result<(), String> {
    let mut found = BTreeSet::new();
    agents_with_files(&home.join("sessions"), "", &mut found);
    for agent in found {
        let mut past = None;
        for (message, body) in lines(&file(home, &agent, ".antigas.log"))? {
            if message.role == MARK {
                past = Some(begin(db, &agent, Some(&message.at))?);
            } else if let Some(id) = past {
                add(db, id, &body)?;
            }
        }
        let open = lines(&file(home, &agent, ".jsonl"))?;
        if !open.is_empty() {
            let id = begin(db, &agent, None)?;
            for (_, body) in open {
                add(db, id, &body)?;
            }
        }
        for (column, ext) in [("marker", ".claude.json"), ("question", ".pergunta.json")] {
            if let Ok(data) = fs::read_to_string(file(home, &agent, ext)) {
                write_state(db, &agent, column, Some(&data))?;
            }
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn home(name: &str) -> std::path::PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-session-home-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        dir
    }

    fn put(home: &Path, agent: &str, ext: &str, text: &str) {
        let path = super::file(home, agent, ext);
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(path, text).unwrap();
    }

    const LINE: &str = r#"{"Role":"user","Blocks":[{"Text":"oi","ToolUse":null,"ToolResult":null}]}"#;

    #[test]
    fn linha_cortada_ou_ilegivel_nao_leva_a_conversa() {
        let home = home("cortada");
        put(&home, "ana", ".jsonl", &format!("{LINE}\n{{quebrada\n{LINE}\n{}", &LINE[..20]));
        assert_eq!(load(&home, "ana").unwrap().len(), 2);
    }

    #[test]
    fn limpar_guarda_a_conversa_nas_anteriores() {
        let home = home("limpar");
        append(&home, "ana", &Message { role: "user".into(), ..Default::default() }).unwrap();
        save_marker(&home, "ana", &Marker { backend: "claude-code".into(), claude_session_id: "s".into(), account: "claude".into(), ..Default::default() }).unwrap();
        assert_eq!(marker(&home, "ana").claude_session_id, "s");
        clear(&home, "ana").unwrap();
        clear(&home, "ana").unwrap(); // nothing left: nothing more is kept
        assert!(load(&home, "ana").unwrap().is_empty());
        assert_eq!(marker(&home, "ana"), Marker::default());
        let past = past(&home, "ana").unwrap();
        assert_eq!((past.len(), past[0].1.len()), (1, 1));
    }

    #[cfg(unix)]
    #[test]
    fn o_banco_e_so_do_dono() {
        use std::os::unix::fs::PermissionsExt;
        let home = home("modos");
        append(&home, "esp/ana", &Message::default()).unwrap();
        let mode = |p: std::path::PathBuf| std::fs::metadata(p).unwrap().permissions().mode() & 0o777;
        assert_eq!(mode(home.clone()), 0o700);
        assert_eq!(mode(home.join(crate::db::FILE)), 0o600);
    }
}
