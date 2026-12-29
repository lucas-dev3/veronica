//! What the user did to messages. A
//! conversation is an agent's path, "#group" or "thread:id". The agent keeps
//! what was said: only the reactions reach it, with its next message.
use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

use rusqlite::Connection;
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};

use crate::db::{self, said};
use crate::answers;
use crate::rooms;
use crate::threads::{self, Quote};

/// Where the marks of the agent's put away conversations are.
const ARCHIVED: &str = "arquivo:";
/// Characters of the message a reaction is about, as the agent reads it.
const MAX_EXCERPT: usize = 300;
/// Characters of what was missing in an answer.
const MAX_REASON: usize = 2000;
pub const YES: &str = "👍";
pub const NO: &str = "👎";
pub const ALWAYS: &str = "❤️";

/// What each reaction tells the agent; None for what is not one.
pub fn meaning(react: &str) -> Option<&'static str> {
    Some(match react {
        YES => "concordo, está certo",
        NO => "não é isso",
        ALWAYS => "quero sempre assim",
        "😂" => "gostei do tom, pode ser leve assim comigo",
        "🎉" => "deu certo de verdade",
        "🙏" => "obrigado, assunto encerrado: não responda a isto nem volte ao assunto",
        _ => return None,
    })
}

/// Whether the reaction becomes a note in the memory of the agent.
pub fn teaches(react: &str) -> bool {
    matches!(react, ALWAYS | "😂" | "🎉")
}

/// The start of a message in one line, without what could pass for a mark.
pub fn excerpt(text: &str) -> String {
    let plain: String = text.chars().map(|c| if "[]<>\"".contains(c) { ' ' } else { c }).collect();
    let line = plain.split_whitespace().collect::<Vec<_>>().join(" ");
    match line.char_indices().nth(MAX_EXCERPT) {
        Some((at, _)) => format!("{}…", &line[..at]),
        None => line,
    }
}

/// The message of the user a reaction that acts sends. In a group it names
/// who answers, and which of its messages it is about.
pub fn order(react: &str, reason: &str, said: &str, to: &str) -> Result<String, String> {
    let reason = reason.trim();
    let mut out = if to.is_empty() { String::new() } else { format!("@{to} ") };
    match react {
        YES => out += "👍 Sim, pode seguir.",
        NO if reason.is_empty() => return Err("diga o que faltou".into()),
        NO if reason.chars().count() > MAX_REASON => return Err(format!("o motivo passa de {MAX_REASON} caracteres")),
        NO => out += &format!("👎 Não é isso: {reason}"),
        _ => return Err("esta reação não envia mensagem".into()),
    }
    if react == NO || !to.is_empty() {
        out += &format!("\n\nSobre a sua mensagem: \"{}\"", excerpt(said));
    }
    Ok(out)
}

#[derive(Deserialize, Serialize, Default)]
#[serde(default, rename_all = "camelCase")]
struct Mark {
    id: String,
    /// The message as it was said.
    root: Quote,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    reactions: Vec<String>,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pinned: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    edited: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    edited_at: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    removed_at: String,
    /// The member of the group that wrote it.
    #[serde(skip_serializing_if = "String::is_empty")]
    author: String,
    /// Reactions the agent was not told of yet. Those of before they were
    /// told are not here.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    untold: Vec<String>,
    /// The note each reaction left in the memory of the agent.
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    notes: BTreeMap<String, String>,
}

/// What a reaction being added brings with it.
#[derive(Default)]
pub struct Reaction {
    pub author: String,
    pub note: Option<String>,
    /// The agent is told of it with the next message.
    pub tell: bool,
}

/// One thing done to a message: the fields set are applied.
#[derive(Deserialize, Default)]
#[serde(default)]
struct Change {
    react: String,
    pin: Option<bool>,
    edit: Option<String>,
    remove: Option<bool>,
}

fn same_moment(a: &str, b: &str) -> bool {
    let read = |t: &str| chrono::DateTime::parse_from_rfc3339(t).ok();
    read(a) == read(b)
}

fn put(db: &Connection, conv: &str, mark: &Mark) -> Result<(), String> {
    let body = serde_json::to_string(mark).map_err(|e| e.to_string())?;
    db.execute(
        "insert into marks (conv, id, body) values (?1, ?2, ?3) on conflict (conv, id) do update set body = excluded.body",
        [conv, &mark.id, &body],
    )
    .map(|_| ())
    .map_err(said)
}

fn of(db: &Connection, conv: &str) -> Result<Vec<Mark>, String> {
    let mut found = db.prepare("select body from marks where conv = ?1 order by rowid").map_err(said)?;
    let rows = found.query_map([conv], |r| r.get::<_, String>(0)).map_err(said)?;
    let all = rows.collect::<Result<Vec<_>, _>>().map_err(said)?;
    Ok(all.iter().filter_map(|b| serde_json::from_str(b).ok()).collect())
}

/// The marks of the file of Go, read once; false when it cannot be read.
pub fn import(db: &Connection, home: &Path) -> Result<bool, String> {
    let Ok(data) = fs::read(home.join("marks.json")) else { return Ok(!home.join("marks.json").exists()) };
    let Ok(all) = serde_json::from_slice::<std::collections::BTreeMap<String, Vec<Mark>>>(&data) else { return Ok(false) };
    for (conv, marks) in all {
        for mark in marks.iter().filter(|m| !m.id.is_empty()) {
            put(db, &conv, mark)?;
        }
    }
    Ok(true)
}

/// The marks by conversation.
pub fn all(home: &Path) -> Value {
    let read = || -> Result<Map<String, Value>, String> {
        let db = db::open(home)?;
        let mut found = db.prepare("select conv, body from marks order by rowid").map_err(said)?;
        let rows = found.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))).map_err(said)?;
        let mut out = Map::new();
        for row in rows {
            let (conv, body) = row.map_err(said)?;
            if let (Ok(mut mark), Value::Array(list)) = (serde_json::from_str::<Value>(&body), out.entry(conv).or_insert_with(|| json!([]))) {
                // Kept for the engine alone.
                for own in ["author", "untold", "notes"] {
                    mark.as_object_mut().and_then(|m| m.remove(own));
                }
                list.push(mark);
            }
        }
        Ok(out)
    };
    json!({"type": "marks", "marks": read().unwrap_or_default()})
}

fn sought(all: Vec<Mark>, id: &str, root: &Quote) -> Option<Mark> {
    all.into_iter().find(|m| match id {
        "" => m.root.kind == root.kind && m.root.text == root.text && same_moment(&m.root.at, &root.at),
        id => m.id == id,
    })
}

/// Whether the reaction of a mark.set is there already, with the note it left
/// and, in a group, the agent that has it.
pub fn reacted(home: &Path, params: &Value) -> Result<Option<(Option<String>, String)>, String> {
    let text = |key: &str| params[key].as_str().unwrap_or_default();
    let react = params["change"]["react"].as_str().unwrap_or_default();
    let root: Quote = serde_json::from_value(params["root"].clone()).unwrap_or_default();
    let mark = sought(of(&db::open(home)?, text("conv"))?, text("id"), &root);
    Ok(mark.filter(|m| m.reactions.iter().any(|r| r == react)).map(|m| (m.notes.get(react).cloned(), m.author)))
}

/// The marks of a conversation of an agent, and the author those of its own
/// messages have.
fn place(key: &str) -> (String, &str) {
    match (threads::split(key), rooms::split(key)) {
        (Some((id, _)), _) => (format!("thread:{id}"), ""),
        (_, Some((room, member))) => (format!("#{room}"), member),
        _ => (key.to_string(), ""),
    }
}

/// Reactions given to the agent: the mark and the emoji.
pub type Told = Vec<(String, String)>;

/// What goes to the agent with a message of the user: the reactions it was
/// not told of, but for those `given` to it already in this turn. They count as
/// told once it answers (`told`): a turn that never started told nothing.
/// `key` is its conversation.
pub fn tell(home: &Path, key: &str, given: &mut Told) -> Result<String, String> {
    let (conv, author) = place(key);
    let mut lines = String::new();
    for mark in of(&db::open(home)?, &conv)?.into_iter().filter(|m| m.author == author) {
        for react in mark.untold {
            if given.iter().any(|(id, r)| *id == mark.id && *r == react) {
                continue;
            }
            lines += &format!("\n- {react} ({}) em: \"{}\"", meaning(&react).unwrap_or_default(), excerpt(&mark.root.text));
            given.push((mark.id.clone(), react));
        }
    }
    if !lines.is_empty() {
        lines = format!("\n\n[reações do usuário a mensagens suas, anotadas pelo app; leve em conta, sem comentar]{lines}");
    }
    Ok(lines)
}

/// The agent read them: they are not told again.
pub fn told(home: &Path, key: &str, given: &Told) -> Result<(), String> {
    let (conv, _) = place(key);
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        for mut mark in of(tx, &conv)? {
            let before = mark.untold.len();
            mark.untold.retain(|r| !given.iter().any(|(id, react)| *id == mark.id && react == r));
            if mark.untold.len() != before {
                put(tx, &conv, &mark)?;
            }
        }
        Ok(())
    })
}

/// Changes the marks on what an agent wrote in the groups, and in its own
/// conversations.
fn of_agent(db: &Connection, path: &str, change: impl Fn(&mut Mark)) -> Result<(), String> {
    let mut found = db.prepare("select conv, body from marks where conv in (?1, ?2) or conv like '#%'").map_err(said)?;
    let rows = found.query_map([path, &format!("{ARCHIVED}{path}")], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))).map_err(said)?;
    for (conv, body) in rows.collect::<Result<Vec<_>, _>>().map_err(said)? {
        let Ok(mut mark) = serde_json::from_str::<Mark>(&body) else { continue };
        if !conv.starts_with('#') || mark.author == path {
            change(&mut mark);
            put(db, &conv, &mark)?;
        }
    }
    Ok(())
}

/// The agent is gone, with its notes and what it was not told: another at the
/// same path starts clean.
pub fn forget_agent(db: &Connection, path: &str) -> Result<(), String> {
    of_agent(db, path, |mark| {
        mark.notes.clear();
        mark.untold.clear();
    })
}

/// mark.set: applies `change` to the message of `conv` marked `id`, or, with
/// no id, to the one that said `root`.
pub fn set(home: &Path, params: &Value, reaction: Reaction) -> Result<(), String> {
    let text = |key: &str| params[key].as_str().unwrap_or_default();
    let (conv, id) = (text("conv"), text("id"));
    let root: Quote = serde_json::from_value(params["root"].clone()).unwrap_or_default();
    let change: Change = serde_json::from_value(params["change"].clone()).map_err(|e| format!("parâmetros ilegíveis: {e}"))?;
    if conv.is_empty() {
        return Err("conversa inválida".into());
    }
    if !matches!(root.kind.as_str(), "user" | "text") || root.text.trim().is_empty() {
        return Err("só dá para marcar uma mensagem sua ou do agente".into());
    }
    if let Some(edit) = &change.edit {
        if root.kind != "user" {
            return Err("só as suas mensagens podem ser editadas".into());
        }
        if edit.trim().is_empty() {
            return Err("a mensagem está vazia".into());
        }
    }
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        let mut mark = sought(of(tx, conv)?, id, &root).unwrap_or_else(|| Mark { id: crate::claude::uuid()[..16].into(), root: root.clone(), ..Default::default() });
        let now = chrono::Local::now().to_rfc3339();
        if !change.react.is_empty() {
            match mark.reactions.iter().position(|r| *r == change.react) {
                Some(at) => {
                    mark.reactions.remove(at);
                    mark.untold.retain(|r| *r != change.react);
                    mark.notes.remove(&change.react);
                }
                None => {
                    mark.reactions.push(change.react.clone());
                    mark.author = reaction.author;
                    if reaction.tell {
                        mark.untold.push(change.react.clone());
                    }
                    if let Some(note) = reaction.note {
                        mark.notes.insert(change.react.clone(), note);
                    }
                }
            }
        }
        if let Some(pin) = change.pin {
            mark.pinned = pin;
        }
        if let Some(edit) = &change.edit {
            (mark.edited, mark.edited_at) = if *edit == mark.root.text { Default::default() } else { (edit.clone(), now.clone()) };
        }
        match change.remove {
            Some(true) => (mark.removed_at, mark.pinned) = (now, false),
            Some(false) => mark.removed_at.clear(),
            None => {}
        }
        if mark.reactions.is_empty() && !mark.pinned && mark.edited.is_empty() && mark.removed_at.is_empty() {
            return tx.execute("delete from marks where conv = ?1 and id = ?2", [conv, &mark.id]).map(|_| ()).map_err(said);
        }
        put(tx, conv, &mark)
    })
}

/// Sets aside the marks of a conversation that started over.
pub fn archive(home: &Path, conv: &str) -> Result<(), String> {
    let db = db::open(home)?;
    answers::drop_of(&db, conv)?;
    db.execute("update or replace marks set conv = ?1 where conv = ?2", [&format!("{ARCHIVED}{conv}"), conv]).map(|_| ()).map_err(said)
}

/// Forgets the marks of a conversation whose history is gone.
pub fn drop_of(db: &Connection, conv: &str) -> Result<(), String> {
    answers::drop_of(db, conv)?;
    db.execute("delete from marks where conv in (?1, ?2)", [conv, &format!("{ARCHIVED}{conv}")]).map(|_| ()).map_err(said)
}

/// The agent was renamed: its marks follow.
pub fn moved(db: &Connection, from: &str, to: &str) -> Result<(), String> {
    drop_of(db, to)?;
    answers::moved(db, from, to)?;
    of_agent(db, from, |mark| {
        if !mark.author.is_empty() {
            mark.author = to.into();
        }
    })?;
    for (old, new) in [(from.to_string(), to.to_string()), (format!("{ARCHIVED}{from}"), format!("{ARCHIVED}{to}"))] {
        db.execute("update marks set conv = ?1 where conv = ?2", [&new, &old]).map_err(said)?;
    }
    Ok(())
}
