//! Making and changing agents and spaces, with the rules of Go.
use std::path::Path;

use rusqlite::{Connection, OptionalExtension};
use serde_json::{json, Map, Value};

use crate::files;
use crate::agents::{self, Saved, BUILTIN};
use crate::db::{self, said};
use crate::model::{EFFORTS, TEXTS};
use crate::{boards, marks, memory, rooms, tasks, threads, workflows};
use crate::{accounts, session};

/// Why a request was refused, and the fields of the form it is about.
#[derive(Debug, Default)]
pub struct Refusal {
    pub message: String,
    pub fields: Vec<(&'static str, String)>,
}

impl From<String> for Refusal {
    fn from(message: String) -> Refusal {
        Refusal { message, fields: Vec::new() }
    }
}

fn refused(fields: Vec<(&'static str, String)>) -> Refusal {
    let message = fields.iter().map(|(_, m)| m.as_str()).collect::<Vec<_>>().join("; ");
    Refusal { message, fields }
}

/// The keys that are not text, and whether false, zero or empty says
/// something (only then is it kept).
const OTHERS: &[(&str, &str, bool)] = &[
    ("mcp", "mcp", false),
    ("falaComAgentes", "fala_com_agentes", true),
    ("confereTermino", "confere_termino", true),
    ("maxChamadas", "max_chamadas", false),
    ("gerenciaAgentes", "gerencia_agentes", false),
    ("apagaAgentesSemUsuario", "apaga_agentes_sem_usuario", false),
    ("gerenciaSemUsuario", "gerencia_sem_usuario", false),
];

/// `saved` with what the app sent; what it did not send stays.
fn merge(mut saved: Saved, sent: &Value) -> Saved {
    for (app, file) in TEXTS {
        match sent.get(*app).map(|v| v.as_str().unwrap_or_default()) {
            Some("") => drop(saved.remove(*file)),
            Some(text) => drop(saved.insert((*file).into(), text.into())),
            None => {}
        }
    }
    for (app, file, meaningful) in OTHERS {
        let Some(value) = sent.get(*app) else { continue };
        let empty = value.is_null()
            || !meaningful && (value == &json!(false) || value == &json!(0) || value.as_array().is_some_and(Vec::is_empty));
        if empty {
            saved.remove(*file);
        } else {
            saved.insert((*file).into(), value.clone());
        }
    }
    // The tools are not set by agent: what an old file kept is dropped.
    saved.remove("tools");
    saved
}

fn text<'a>(saved: &'a Saved, key: &str) -> &'a str {
    saved.get(key).and_then(Value::as_str).unwrap_or_default()
}

fn join(space: &str, name: &str) -> String {
    if space.is_empty() {
        name.into()
    } else {
        format!("{space}/{name}")
    }
}

fn exists(db: &Connection, table: &str, path: &str) -> Result<bool, String> {
    let found: Option<i64> = db.query_row(&format!("select 1 from {table} where path = ?1"), [path], |r| r.get(0)).optional().map_err(said)?;
    Ok(found.is_some())
}

/// What is wrong with `def` as the agent `name` of `space`, which was at
/// `was`.
fn check(home: &Path, db: &Connection, def: &Saved, space: &str, name: &str, was: Option<&str>) -> Result<(), Refusal> {
    let mut wrong = Vec::new();
    let path = join(space, name);
    if !agents::valid_name(name) {
        wrong.push(("name", "use letras minúsculas, números e hífen, até 40 caracteres".into()));
    } else if !(space.is_empty() || agents::valid_path(space) && exists(db, "spaces", space)?) {
        wrong.push(("space", format!("o espaço {space:?} não existe")));
    } else if was != Some(path.as_str()) && (path == BUILTIN || exists(db, "agents", &path)?) {
        wrong.push(("name", format!("já existe o agente {path}")));
    }
    let responsibility = text(def, "responsabilidade");
    if responsibility.contains(['\r', '\n']) {
        wrong.push(("responsabilidade", "não pode ter quebra de linha".into()));
    } else if responsibility.chars().count() > 120 {
        wrong.push(("responsabilidade", "passa de 120 caracteres".into()));
    }
    let (backend, provider, model) = (text(def, "backend"), text(def, "provider"), text(def, "model"));
    let plain = |c: char| c.is_ascii_alphanumeric() || "._:[]-".contains(c);
    if !["", "api", "claude-code", "codex", "muse", "gemini"].contains(&backend) {
        wrong.push(("model", format!("tipo de conta desconhecido: {backend:?}")));
    } else if model.len() > 64 || !model.chars().all(plain) {
        wrong.push(("model", format!("modelo inválido: {model:?}")));
    } else if !provider.is_empty() && accounts::of_agent(&accounts::load(home), backend, provider).is_none() {
        wrong.push(("provider", format!("a conta {provider:?} não existe")));
    }
    let gender = text(def, "voz_genero");
    if !["", "f", "m"].contains(&gender) {
        wrong.push(("vozGenero", format!("gênero de voz desconhecido: {gender:?}")));
    }
    let effort = text(def, "effort");
    if !effort.is_empty() && !EFFORTS.contains(&effort) {
        wrong.push(("effort", format!("esforço desconhecido: {effort:?}")));
    }
    if text(def, "instructions").trim().is_empty() {
        wrong.push(("instructions", "informe as instruções do agente".into()));
    } else if let Err(why) = agents::restrictions(text(def, "instructions")) {
        wrong.push(("instructions", why));
    }
    if wrong.is_empty() {
        Ok(())
    } else {
        Err(refused(wrong))
    }
}

fn fixed(path: &str) -> Result<(), Refusal> {
    if path == BUILTIN {
        return Err(format!("a agente {BUILTIN} é fixa: não pode ser alterada, duplicada nem apagada").into());
    }
    Ok(())
}

pub fn create_space(home: &Path, params: &Value) -> Result<(), Refusal> {
    let path = params["name"].as_str().unwrap_or_default();
    let name = |why: String| Err(refused(vec![("name", why)]));
    if !agents::valid_path(path) || path.split('/').count() > 4 {
        return name("use letras minúsculas, números e hífen, até 40 caracteres".into());
    }
    let mut db = db::open(home)?;
    let done = db::transaction(&mut db, |tx| {
        let (parent, _) = agents::split(path);
        if !parent.is_empty() && !exists(tx, "spaces", parent)? {
            return Ok(Some(format!("o espaço {parent:?} não existe")));
        }
        if exists(tx, "spaces", path)? {
            return Ok(Some(format!("o espaço {path:?} já existe")));
        }
        let mut saved = Map::new();
        for (given, kept) in SPACE_TEXTS {
            match params[*given].as_str() {
                Some(text) if !text.is_empty() => drop(saved.insert((*kept).into(), text.into())),
                _ => {}
            }
        }
        tx.execute("insert into spaces values (?1, ?2)", [path, &Value::Object(saved).to_string()]).map_err(said)?;
        Ok(None)
    })?;
    done.map_or(Ok(()), name)
}

pub fn create(home: &Path, params: &Value) -> Result<(), Refusal> {
    let sent = &params["agent"];
    let name = sent["name"].as_str().unwrap_or_default();
    let space = sent["space"].as_str().unwrap_or_default();
    let mut def = merge(Map::new(), sent);
    def.insert("name".into(), name.into());
    let mut db = db::open(home)?;
    check(home, &db, &def, space, name, None)?;
    db::transaction(&mut db, |tx| agents::save(tx, &join(space, name), &def))?;
    Ok(())
}

/// Of the fixed agent only the user's permission changes.
fn permit_builtin(home: &Path, sent: &Value) -> Result<String, Refusal> {
    let only = sent.as_object().filter(|s| s.len() == 1).and_then(|s| s.get("permissoes"));
    match only.and_then(Value::as_str) {
        Some(value @ ("" | "liberado")) => db::put(&db::open(home)?, agents::BUILTIN_PERMISSION, value)?,
        _ => fixed(BUILTIN)?,
    }
    Ok(BUILTIN.into())
}

/// agent.update: returns where the agent is now.
pub fn update(home: &Path, params: &Value) -> Result<String, Refusal> {
    let path = params["path"].as_str().unwrap_or_default();
    let sent = &params["agent"];
    if path == BUILTIN {
        return permit_builtin(home, sent);
    }
    let _held = agents::writing();
    let mut db = db::open(home)?;
    let current = agents::saved(&db, path)?;
    let (old_space, old_name) = agents::split(path);
    let name = sent["name"].as_str().filter(|n| !n.is_empty()).unwrap_or(old_name);
    let space = sent["space"].as_str().unwrap_or(old_space);
    let mut def = merge(current.clone(), sent);
    def.insert("name".into(), name.into());
    // The voices kept are of the gender it had; one chosen now stays.
    if text(&def, "voz_genero") != text(&current, "voz_genero") {
        for key in ["voz", "voz_local"] {
            if def.get(key) == current.get(key) {
                def.remove(key);
            }
        }
    }
    check(home, &db, &def, space, name, Some(path))?;
    let new = join(space, name);
    db::transaction(&mut db, |tx| {
        if new != path {
            move_agent(tx, path, &new)?;
        }
        agents::save(tx, &new, &def)
    })?;
    // Files are outside the database: they follow once it has moved.
    if new != path {
        files::moved(home, path, &new)?;
    }
    Ok(new)
}

/// What is kept of the agent goes to `new`; its definition is saved after.
fn move_agent(db: &Connection, path: &str, new: &str) -> Result<(), String> {
    db.execute("delete from agents where path = ?1", [path]).map_err(said)?;
    session::moved(db, path, new)?;
    threads::moved(db, path, new)?;
    marks::moved(db, path, new)?;
    tasks::moved(db, path, new)?;
    memory::moved(db, path, new)?;
    boards::moved(db, path, new)?;
    workflows::moved(db, path, new)?;
    rooms::moved(db, path, new)
}

const SPACE_TEXTS: &[(&str, &str)] = &[("description", "description"), ("context", "contexto"), ("workdir", "workdir")];

/// The paths of `table` that are `space` or are inside it.
fn under(db: &Connection, table: &str, space: &str) -> Result<Vec<String>, String> {
    let mut found = db.prepare(&format!("select path from {table} where path = ?1 or substr(path, 1, length(?1) + 1) = ?1 || '/'")).map_err(said)?;
    let rows = found.query_map([space], |r| r.get(0)).map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

/// Changes what a space says; `new_path` renames or moves it with what is in it.
pub fn update_space(home: &Path, params: &Value) -> Result<(), Refusal> {
    let path = params["path"].as_str().unwrap_or_default();
    let new = params["new_path"].as_str().filter(|p| !p.is_empty()).unwrap_or(path);
    let mut db = db::open(home)?;
    let mut saved = agents::space(&db, path)?.ok_or_else(|| format!("o espaço {path:?} não existe"))?;
    for (given, kept) in SPACE_TEXTS {
        match params[*given].as_str() {
            Some("") => drop(saved.remove(*kept)),
            Some(text) => drop(saved.insert((*kept).into(), text.into())),
            None => {}
        }
    }
    let mut moved = Vec::new();
    let why = db::transaction(&mut db, |tx| {
        if new != path {
            let spaces = under(tx, "spaces", path)?;
            let at = |old: &str| format!("{new}{}", &old[path.len()..]);
            let (parent, _) = agents::split(new);
            if !agents::valid_path(new) || spaces.iter().any(|s| at(s).split('/').count() > 4) {
                return Ok(Some(format!("caminho inválido: {new:?} (até 4 níveis)")));
            }
            if new.starts_with(&format!("{path}/")) {
                return Ok(Some("um espaço não vai para dentro dele mesmo".into()));
            }
            if !parent.is_empty() && !exists(tx, "spaces", parent)? {
                return Ok(Some(format!("o espaço {parent:?} não existe")));
            }
            if exists(tx, "spaces", new)? {
                return Ok(Some(format!("o espaço {new:?} já existe")));
            }
            // A loose agent with the name of the space is not in it.
            for old in under(tx, "agents", path)?.into_iter().filter(|old| old != path) {
                if at(&old) == BUILTIN || exists(tx, "agents", &at(&old))? {
                    return Err(format!("já existe o agente {}", at(&old)));
                }
                let def = agents::saved(tx, &old)?;
                move_agent(tx, &old, &at(&old))?;
                agents::save(tx, &at(&old), &def)?;
                moved.push((old.clone(), at(&old)));
            }
            for old in &spaces {
                tx.execute("update spaces set path = ?1 where path = ?2", [&at(old), old]).map_err(said)?;
            }
        }
        tx.execute("insert or replace into spaces values (?1, ?2)", [new, &Value::Object(saved.clone()).to_string()]).map_err(said)?;
        Ok(None)
    })?;
    if let Some(why) = why {
        return Err(why.into());
    }
    for (old, new) in moved {
        files::moved(home, &old, &new)?;
    }
    Ok(())
}

/// What the form of a space shows.
pub fn space(home: &Path, path: &str) -> Result<Value, Refusal> {
    let saved = agents::space(&db::open(home)?, path)?.ok_or_else(|| format!("o espaço {path:?} não existe"))?;
    let mut out = json!({ "path": path });
    for (given, kept) in SPACE_TEXTS {
        out[*given] = text(&saved, kept).into();
    }
    Ok(out)
}

/// Only an empty one goes.
pub fn delete_space(home: &Path, path: &str) -> Result<(), Refusal> {
    let db = db::open(home)?;
    if under(&db, "agents", path)?.iter().any(|a| a != path) || under(&db, "spaces", path)?.len() > 1 {
        return Err(format!("o espaço {path:?} não está vazio: mova ou exclua o que há dentro").into());
    }
    db.execute("delete from spaces where path = ?1", [path]).map_err(said)?;
    Ok(())
}

/// agent.duplicate: returns the path of the copy.
pub fn duplicate(home: &Path, path: &str) -> Result<String, Refusal> {
    fixed(path)?;
    let mut db = db::open(home)?;
    let copy = db::transaction(&mut db, |tx| {
        let mut def = agents::saved(tx, path)?;
        let (space, name) = agents::split(path);
        let mut n = 1;
        loop {
            let tail = if n == 1 { "-copia".to_string() } else { format!("-copia-{n}") };
            // The name keeps to its 40 characters.
            let new = format!("{}{tail}", &name[..name.len().min(40 - tail.len())]);
            if !exists(tx, "agents", &join(space, &new))? {
                def.insert("name".into(), new.clone().into());
                let copy = join(space, &new);
                agents::save(tx, &copy, &def)?;
                return Ok(copy);
            }
            n += 1;
        }
    })?;
    Ok(copy)
}

/// agent.delete: the conversation stays unless `history` asks for it too.
pub fn delete(home: &Path, path: &str, history: bool) -> Result<(), Refusal> {
    fixed(path)?;
    let db = db::open(home)?;
    if db.execute("delete from agents where path = ?1", [path]).map_err(said)? == 0 {
        return Err(format!("agente desconhecido: {path}").into());
    }
    for table in ["allowed", "careful"] {
        db.execute(&format!("delete from {table} where agent = ?1"), [path]).map_err(said)?;
    }
    memory::drop_of(&db, path)?;
    boards::drop_of(&db, path)?;
    rooms::left(&db, path)?;
    marks::forget_agent(&db, path)?;
    drop(db);
    threads::drop_of(home, path)?;
    if history {
        marks::drop_of(&db::open(home)?, path)?;
        session::purge(home, path)?;
    } else {
        // A kept history never brings the question back to a new agent.
        session::settle_down(home, path)?;
    }
    Ok(())
}
