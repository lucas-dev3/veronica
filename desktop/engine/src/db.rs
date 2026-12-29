//! Where the data is kept: veronica.db, filled once from the files of Go,
//! which are left as they were.
use std::fs;
use std::path::Path;
use std::time::Duration;

use rusqlite::{Connection, OptionalExtension, Transaction, TransactionBehavior};

use crate::{accounts, agents, marks, rooms, session, tasks, threads};
use crate::{ask, memory};

pub const FILE: &str = "veronica.db";

// 14 is the usage record, 15 the apps; 16 gives both to a database that saw
// only one of them; 17 is the comments of the cards, 18 their attachments,
// 19 the model and the price of what was spent, 21 the libraries, 22 the
// accounts of the apps, 23 the workflows, 24 the turns that changed code, 25
// what the agents did with each message.
const VERSION: &str = "25";

const SCHEMA: &str = "
create table if not exists meta (key text primary key, value text not null);
create table if not exists pending (file text primary key);
create table if not exists agents (path text primary key, definition text not null);
create table if not exists spaces (path text primary key, definition text not null);
create table if not exists accounts (position integer primary key, id text not null, definition text not null);
create table if not exists conversations (id integer primary key autoincrement, agent text not null, closed_at text);
create table if not exists messages (id integer primary key autoincrement, conversation integer not null, body text not null);
create index if not exists messages_of on messages (conversation);
create table if not exists state (agent text primary key, question text, marker text);
create table if not exists queue (id integer primary key autoincrement, agent text not null, text text not null);
create table if not exists allowed (agent text not null, kind text not null, value text not null, primary key (agent, kind, value));
create table if not exists careful (agent text primary key);
create table if not exists folders (path text primary key);
create table if not exists threads (id text primary key, agent text not null, root text not null, context text not null, careful integer not null);
create table if not exists thread_messages (thread text not null, body text not null);
create table if not exists tasks (id text primary key, agent text not null, title text not null, state text not null, outcome text not null, error text not null, careful integer not null, created text not null, updated text not null);
create table if not exists task_entries (task text not null, body text not null);
create table if not exists reports (agent text not null, task text not null, body text not null, careful integer not null, held integer not null);
create table if not exists stopped (agent text primary key);
create table if not exists carry (agent text primary key, text text not null);
create table if not exists carry_careful (agent text primary key);
create table if not exists spend (id integer primary key autoincrement, at integer not null, agent text not null, account text not null, input integer not null, output integer not null);
create table if not exists limits (account text not null, window text not null, used real not null, resets integer not null, seen integer not null, primary key (account, window));
create table if not exists jobs (id text primary key, agent text not null, command text not null, started text not null, minutes integer not null, careful integer not null, interrupted integer not null);
create table if not exists memories (agent text not null, number integer not null, text text not null, essential integer not null, careful integer not null, at text not null, primary key (agent, number));
create table if not exists left_behind (conversation integer primary key);
create table if not exists memory_pending (agent text primary key, file text not null);
create table if not exists memory_next (agent text primary key, number integer not null);
create table if not exists marks (conv text not null, id text not null, body text not null, primary key (conv, id));
create table if not exists answers (conv text not null, at text not null, agent text not null, state text not null, primary key (conv, at, agent));
create table if not exists channels (name text primary key, definition text not null);
create table if not exists channel_messages (channel text not null, body text not null);
create table if not exists channel_read (channel text not null, member text not null, seq integer not null, primary key (channel, member));
create table if not exists boards (id text primary key, name text not null, created text not null);
create table if not exists statuses (id text primary key, board text not null, name text not null, done integer not null, position integer not null);
create table if not exists cards (id text primary key, board text not null, status text not null, position integer not null, title text not null, description text not null, priority integer not null, due text not null, tags text not null, assignee text not null, careful integer not null, created_by text not null, created text not null, updated_by text not null, updated text not null);
create index if not exists cards_of on cards (board, status, position);
create table if not exists apps (id text primary key, record text not null);
create table if not exists servers (id text primary key, record text not null);
create table if not exists app_accounts (id text primary key, app text not null, name text not null, state integer not null);
create table if not exists comments (id text primary key, card text not null, author text not null, text text not null, careful integer not null, created text not null, edited text not null);
create index if not exists comments_of on comments (card);
create table if not exists attachments (id text primary key, card text not null, name text not null, size integer not null, author text not null, careful integer not null, created text not null);
create index if not exists attachments_of on attachments (card);
create table if not exists libraries (name text primary key, folder text not null, linked integer not null);
create table if not exists workflows (id text primary key, name text not null, graph text not null, revision integer not null, paused integer not null, next_due text, failures integer not null, halted text not null, created text not null, updated text not null);
create table if not exists workflow_runs (id text primary key, workflow text not null, number integer not null, source text not null, scheduled text, graph text not null, state text not null, error text not null, started text not null, ended text);
create unique index if not exists workflow_runs_due on workflow_runs (workflow, scheduled) where scheduled is not null;
create table if not exists workflow_steps (run text not null, node text not null, agent text not null, state text not null, input text not null, output text not null, error text not null, careful integer not null, updated text not null, primary key (run, node));
create table if not exists code_turns (id text primary key, agent text not null, at text not null, repo text not null, before text not null, after text not null, files integer not null);
";

pub fn said(e: rusqlite::Error) -> String {
    format!("banco de dados: {e}")
}

/// Each call opens its own: the engine and the conversations are threads.
pub fn open(home: &Path) -> Result<Connection, String> {
    let file = home.join(FILE);
    if !file.exists() {
        session::make_dir(home).map_err(|e| format!("não deu para criar {}: {e}", home.display()))?;
        // Its owner's alone, before anything is in it.
        session::private().write(true).create(true).truncate(false).open(&file).map_err(|e| format!("não deu para criar {}: {e}", file.display()))?;
    }
    let mut db = Connection::open(&file).map_err(said)?;
    db.busy_timeout(Duration::from_secs(5)).map_err(said)?;
    // Every statement keeps what is there: a new version only adds.
    let before = schema(&db)?;
    if before.as_deref() != Some(VERSION) {
        db.query_row("pragma journal_mode = wal", [], |_| Ok(())).map_err(said)?;
        db.execute_batch(SCHEMA).map_err(said)?;
        // A summary kept before its caution was: whether it asks is unknown.
        if before.as_deref() == Some("12") {
            db.execute_batch("insert or ignore into carry_careful select agent from carry where exists (select 1 from sqlite_master where name = 'carry')").map_err(said)?;
        }
        price_spend(&mut db)?;
        put(&db, "schema", VERSION)?;
    }
    import(home, &mut db)?;
    Ok(db)
}

/// The columns `spend` gained. `create table if not exists` does not add them.
fn price_spend(db: &mut Connection) -> Result<(), String> {
    transaction(db, |tx| {
        for (column, kind) in [("model", "text not null default ''"), ("cache", "integer not null default 0"), ("cost", "real")] {
            let there: i64 = tx.query_row("select count(*) from pragma_table_info('spend') where name = ?1", [column], |r| r.get(0)).map_err(said)?;
            if there == 0 {
                tx.execute_batch(&format!("alter table spend add column {column} {kind}")).map_err(said)?;
            }
        }
        Ok(())
    })
}

fn schema(db: &Connection) -> Result<Option<String>, String> {
    // Before the schema there is no table to ask.
    let table: i64 = db.query_row("select count(*) from sqlite_master where name = 'meta'", [], |r| r.get(0)).map_err(said)?;
    if table == 0 {
        return Ok(None);
    }
    value(db, "schema")
}

pub fn value(db: &Connection, key: &str) -> Result<Option<String>, String> {
    db.query_row("select value from meta where key = ?1", [key], |r| r.get(0)).optional().map_err(said)
}

pub fn put(db: &Connection, key: &str, value: &str) -> Result<(), String> {
    db.execute("insert or replace into meta values (?1, ?2)", [key, value]).map(|_| ()).map_err(said)
}

/// Runs `edit` whole or not at all, one writer at a time.
pub fn transaction<T>(db: &mut Connection, edit: impl FnOnce(&Transaction) -> Result<T, String>) -> Result<T, String> {
    let tx = db.transaction_with_behavior(TransactionBehavior::Immediate).map_err(said)?;
    let done = edit(&tx)?;
    tx.commit().map_err(said)?;
    Ok(done)
}

fn once(db: &mut Connection, key: &str, read: impl FnOnce(&Transaction) -> Result<bool, String>) -> Result<(), String> {
    if value(db, key)?.is_some() {
        return Ok(());
    }
    transaction(db, |tx| {
        // Another thread may have done it while this one waited.
        if value(tx, key)?.is_none() && read(tx)? {
            put(tx, key, "1")?;
        }
        Ok(())
    })
}

// Before messages kept their caution it cannot be known: the turns that bring
// what others wrote are taken as careful, to the next message of the user
// that does not answer a question of the agent.
fn mark_careful(db: &Connection) -> Result<(), String> {
    let mut found = db.prepare("select id, conversation, body from messages order by conversation, id").map_err(said)?;
    let rows = found.query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, i64>(1)?, r.get::<_, String>(2)?))).map_err(said)?;
    let (mut conversation, mut careful, mut asked, mut marked) = (0, false, false, Vec::new());
    for row in rows {
        let (id, of, body) = row.map_err(said)?;
        if of != conversation {
            (conversation, careful, asked) = (of, false, false);
        }
        let message: serde_json::Value = serde_json::from_str(&body).unwrap_or_default();
        let blocks = message["Blocks"].as_array().map(Vec::as_slice).unwrap_or_default();
        let text = blocks.iter().filter(|b| b["ToolResult"].is_null()).find_map(|b| b["Text"].as_str().filter(|t| !t.is_empty()));
        if let Some(text) = text.filter(|_| message["Role"] == "user") {
            let others = ["[mensagem do agente ", "[respostas ao pedido ", "[aviso da Veronica"].iter().any(|h| text.starts_with(h));
            careful = others || (careful && asked);
            asked = false;
        }
        asked |= blocks.iter().any(|b| b["ToolUse"]["Name"] == ask::TOOL);
        if careful {
            marked.push(id);
        }
    }
    for id in marked {
        db.execute("update messages set body = json_set(body, '$.careful', json('true')) where id = ?1 and json_valid(body)", [id]).map_err(said)?;
    }
    Ok(())
}

fn import(home: &Path, db: &mut Connection) -> Result<(), String> {
    once(db, "agents", |tx| agents::import(tx, home).map(|()| true))?;
    once(db, "conversations", |tx| session::import(tx, home).map(|()| true))?;
    // An unreadable list is tried again, and nothing is put in its place.
    once(db, "accounts", |tx| accounts::import(tx, home))?;
    once(db, "channels", |tx| rooms::import(tx, home).map(|()| true))?;
    once(db, "threads", |tx| threads::import(tx, home).map(|()| true))?;
    once(db, "tasks", |tx| tasks::import(tx, home).map(|()| true))?;
    once(db, "memories", |tx| memory::import(tx, home).map(|()| true))?;
    once(db, "careful-answers", |tx| mark_careful(tx).map(|()| true))?;
    once(db, "marks", |tx| marks::import(tx, home))?;
    once(db, "builtin", |tx| {
        if let Ok(data) = fs::read_to_string(home.join("veronica-model.yaml")) {
            if let Ok(saved) = serde_yaml_ng::from_str::<serde_json::Value>(&data) {
                put(tx, "builtin_model", &saved.to_string())?;
            }
        }
        Ok(true)
    })
}
