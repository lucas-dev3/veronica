//! What the agents did with each message of the user: 👀 while they work on
//! it, ✅ when they answered and 🤔 when they asked back. A conversation is
//! named as in `marks`, and a message by the time it was sent.
use std::path::Path;

use rusqlite::Connection;
use serde_json::{json, Value};

use crate::db::{self, said};

const SEEN: &str = "👀";
const DONE: &str = "✅";
const ASKED: &str = "🤔";

/// How the work on a message ended.
pub enum Outcome<'a> {
    /// It answered with this text.
    Answered(&'a str),
    Asked,
    /// It failed, was stopped or passed it on: nothing is said of it.
    None,
}

/// What is not written is only not shown: no turn fails over it.
fn write(home: &Path, query: &str, given: &[&str]) {
    let _ = db::open(home).and_then(|db| db.execute(query, rusqlite::params_from_iter(given)).map_err(said));
}

pub fn seen(home: &Path, conv: &str, at: &str, agent: &str) {
    write(home, "insert or replace into answers (conv, at, agent, state) values (?1, ?2, ?3, ?4)", &[conv, at, agent, SEEN]);
}

/// Whether the text ends by asking something, whatever closes the sentence.
/// The screen has the same rule (`asks`, in reactions.ts).
fn asks(text: &str) -> bool {
    text.trim_end_matches(|c: char| !c.is_alphanumeric() && c != '?' && c != '？').ends_with(['?', '？'])
}

/// What `agent` was working on in the conversation ended so: the message sent
/// at `at`, or all of them.
pub fn settle(home: &Path, conv: &str, agent: &str, at: Option<&str>, outcome: Outcome) {
    let at = at.unwrap_or("%");
    let state = match outcome {
        Outcome::Asked => ASKED,
        Outcome::Answered(text) if asks(text) => ASKED,
        Outcome::Answered(text) if !text.trim().is_empty() => DONE,
        _ => return write(home, "delete from answers where conv = ?1 and agent = ?2 and state = ?3 and at like ?4", &[conv, agent, SEEN, at]),
    };
    write(home, "update answers set state = ?4 where conv = ?1 and agent = ?2 and state = ?3 and at like ?5", &[conv, agent, SEEN, state, at]);
}

/// The app opened: nobody works on what it left open.
pub fn recover(home: &Path) -> Result<(), String> {
    db::open(home)?.execute("delete from answers where state = ?1", [SEEN]).map(|_| ()).map_err(said)
}

/// Those of the message sent at `at`, as the screen gets them.
pub fn of(all: &[(String, Value)], at: &str) -> Option<Value> {
    let found: Vec<Value> = all.iter().filter(|(when, _)| when == at).map(|(_, a)| a.clone()).collect();
    (!found.is_empty()).then(|| found.into())
}

/// Every one of the conversation, with the time of its message.
pub fn list(home: &Path, conv: &str) -> Vec<(String, Value)> {
    let read = || -> Result<Vec<(String, Value)>, String> {
        let db = db::open(home)?;
        let mut found = db.prepare("select at, agent, state from answers where conv = ?1 order by rowid").map_err(said)?;
        let rows = found.query_map([conv], |r| Ok((r.get(0)?, json!({"agent": r.get::<_, String>(1)?, "emoji": r.get::<_, String>(2)?})))).map_err(said)?;
        rows.collect::<Result<_, _>>().map_err(said)
    };
    read().unwrap_or_default()
}

pub fn drop_of(db: &Connection, conv: &str) -> Result<(), String> {
    db.execute("delete from answers where conv = ?1", [conv]).map(|_| ()).map_err(said)
}

/// The agent was renamed: its own follow, and what it did in the groups.
pub fn moved(db: &Connection, from: &str, to: &str) -> Result<(), String> {
    drop_of(db, to)?;
    for column in ["conv", "agent"] {
        db.execute(&format!("update or replace answers set {column} = ?1 where {column} = ?2"), [to, from]).map_err(said)?;
    }
    Ok(())
}
