//! The agents and spaces, kept in the database.
use std::fs;
use std::path::Path;

use rusqlite::{Connection, OptionalExtension};
use serde::Deserialize;
use serde_json::{Map, Value};

use crate::accounts::{self, Account};
use crate::db::{self, said};

/// The agent that comes with veronica; it has no file.
pub const BUILTIN: &str = "veronica";
const BUILTIN_MODEL: &str = "claude-sonnet-5-5";
const MAX_DEPTH: usize = 4;

#[derive(Deserialize, Default, Clone)]
#[serde(default)]
pub struct Definition {
    pub name: String,
    pub description: String,
    pub model: String,
    pub backend: String,
    pub provider: String,
    pub responsabilidade: String,
    pub avatar: String,
    pub avatar_cor: String,
    pub instructions: String,
    pub effort: String,
    pub workdir: String,
    pub fala_com_agentes: Option<bool>,
    /// "liberado" acts without asking; anything else asks.
    pub permissoes: String,
    #[serde(deserialize_with = "list")]
    pub tools: Vec<String>,
    /// The apps of the store it may use, by id. One that is not of the catalog
    /// is kept and ignored.
    #[serde(deserialize_with = "list")]
    pub mcp: Vec<String>,
    /// None is yes.
    pub confere_termino: Option<bool>,
    #[serde(skip)]
    pub path: String,
    #[serde(skip)]
    pub space: String,
}

fn list<'de, D: serde::Deserializer<'de>>(d: D) -> Result<Vec<String>, D::Error> {
    Ok(Option::deserialize(d)?.unwrap_or_default())
}

pub struct Space {
    pub path: String,
    pub description: String,
}

pub struct Loaded {
    pub agents: Vec<Definition>,
    pub spaces: Vec<Space>,
    pub problems: Vec<String>,
}

pub fn valid_name(name: &str) -> bool {
    let b = name.as_bytes();
    (1..=40).contains(&b.len())
        && b.iter().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'-')
        && b[0] != b'-'
}

/// Whether path is an agent path: it names files, so nothing else gets in.
pub fn valid_path(path: &str) -> bool {
    let parts: Vec<&str> = path.split('/').collect();
    parts.len() <= MAX_DEPTH + 1 && parts.iter().all(|p| valid_name(p))
}

// Links are never followed.
fn is_file(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok_and(|m| m.is_file())
}

/// A definition as it is kept: every key of the file, used by the app or not.
pub type Saved = Map<String, Value>;

/// The definition of an agent kept as `saved`, when it can be one.
fn agent(path: &str, saved: &str) -> Result<Definition, String> {
    let mut d: Definition = serde_json::from_str(saved).map_err(|e| e.to_string())?;
    let (space, name) = split(path);
    (d.path, d.space, d.name) = (path.into(), space.into(), name.into());
    Ok(d)
}

pub fn split(path: &str) -> (&str, &str) {
    path.rsplit_once('/').unwrap_or(("", path))
}

fn yaml(file: &Path) -> Result<Value, String> {
    let data = fs::read_to_string(file).map_err(|e| e.to_string())?;
    serde_yaml_ng::from_str(&data).map_err(|e| e.to_string())
}

/// Reads one file into the database; `file` is its path under home.
fn import_file(db: &Connection, home: &Path, file: &str) -> Result<(), String> {
    let full = home.join(file);
    let Some(path) = file.strip_prefix("agents/").and_then(|f| f.strip_suffix(".yaml")) else { return Ok(()) };
    if let Some(space) = path.strip_suffix("/_space") {
        let value = yaml(&full)?;
        let value = if value.is_null() { Value::Object(Map::new()) } else { value };
        if !value.is_object() {
            return Err(format!("parse {}: não é um espaço", full.display()));
        }
        db.execute("insert or ignore into spaces values (?1, ?2)", [space, &value.to_string()]).map_err(said)?;
        return Ok(());
    }
    if path == BUILTIN {
        return Err(format!(
            "{BUILTIN}.yaml: o nome {BUILTIN} é da agente fixa da Veronica; este arquivo não é carregado. Renomeie o arquivo e o campo name para usar esse agente"
        ));
    }
    if !is_file(&full) {
        return Err(format!("{}: não é um arquivo comum", full.display()));
    }
    let fail = |why: String| format!("parse {}: {why}", full.display());
    let value = yaml(&full).map_err(&fail)?;
    let found = serde_json::from_value::<Definition>(value.clone()).map_err(|e| fail(e.to_string()))?.name;
    let name = split(path).1;
    if found != name {
        return Err(format!(
            "{}: o campo name é {found:?}, mas o arquivo é do agente {name:?}; corrija para name: {name}",
            full.display()
        ));
    }
    db.execute("insert or ignore into agents values (?1, ?2)", [path, &value.to_string()]).map_err(said)?;
    Ok(())
}

// The files of agents and spaces, by their path under home.
fn files(dir: &Path, under: &str, depth: usize, out: &mut Vec<String>) {
    let Ok(entries) = fs::read_dir(dir) else { return };
    let mut entries: Vec<_> = entries.flatten().collect();
    entries.sort_by_key(|e| e.file_name());
    for e in entries {
        let Ok(file_name) = e.file_name().into_string() else { continue };
        let Ok(kind) = e.file_type() else { continue };
        if kind.is_dir() {
            if !valid_name(&file_name) || depth >= MAX_DEPTH || !is_file(&e.path().join("_space.yaml")) {
                continue;
            }
            let under = format!("{under}/{file_name}");
            out.push(format!("{under}/_space.yaml"));
            files(&e.path(), &under, depth + 1, out);
        } else if file_name.strip_suffix(".yaml").is_some_and(valid_name) {
            out.push(format!("{under}/{file_name}"));
        }
    }
}

pub fn import(db: &Connection, home: &Path) -> Result<(), String> {
    let mut found = Vec::new();
    files(&home.join("agents"), "agents", 0, &mut found);
    for file in found {
        if import_file(db, home, &file).is_err() {
            db.execute("insert or ignore into pending values (?1)", [&file]).map_err(said)?;
        }
    }
    Ok(())
}

/// Tries again what could not be read; returns why it still cannot.
fn retry(db: &Connection, home: &Path) -> Result<Vec<String>, String> {
    let pending: Vec<String> = column(db, "select file from pending order by rowid")?;
    let mut problems = Vec::new();
    for file in pending {
        let gone = !home.join(&file).exists() && fs::symlink_metadata(home.join(&file)).is_err();
        match if gone { Ok(()) } else { import_file(db, home, &file) } {
            Ok(()) => {
                db.execute("delete from pending where file = ?1", [&file]).map_err(said)?;
            }
            // Go says nothing of a space it cannot read.
            Err(why) if !file.ends_with("/_space.yaml") => problems.push(why),
            Err(_) => {}
        }
    }
    Ok(problems)
}

fn column(db: &Connection, query: &str) -> Result<Vec<String>, String> {
    let mut found = db.prepare(query).map_err(said)?;
    let rows = found.query_map([], |r| r.get(0)).map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

fn pairs(db: &Connection, query: &str) -> Result<Vec<(String, String)>, String> {
    let mut found = db.prepare(query).map_err(said)?;
    let rows = found.query_map([], |r| Ok((r.get(0)?, r.get(1)?))).map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

/// The definition of an agent as kept, with every key.
pub fn saved(db: &Connection, path: &str) -> Result<Saved, String> {
    let text: Option<String> = db.query_row("select definition from agents where path = ?1", [path], |r| r.get(0)).optional().map_err(said)?;
    let text = text.ok_or_else(|| format!("agente desconhecido: {path}"))?;
    serde_json::from_str(&text).map_err(|e| format!("agente {path}: {e}"))
}

pub fn save(db: &Connection, path: &str, saved: &Saved) -> Result<(), String> {
    db.execute("insert or replace into agents values (?1, ?2)", [path, &Value::Object(saved.clone()).to_string()]).map(|_| ()).map_err(said)
}

/// What a space says: its definition as kept.
pub fn space(db: &Connection, path: &str) -> Result<Option<Saved>, String> {
    let text: Option<String> = db.query_row("select definition from spaces where path = ?1", [path], |r| r.get(0)).optional().map_err(said)?;
    text.map(|t| serde_json::from_str(&t).map_err(|e| format!("espaço {path}: {e}"))).transpose()
}

/// The fixed agent, on the account the user chose or the default one.
// The catalog of models comes with the providers (part 2).
fn builtin(db: Option<&Connection>, all: &[Account]) -> Definition {
    let mut d = Definition {
        name: BUILTIN.into(),
        path: BUILTIN.into(),
        description: "chefe de gabinete: orquestra os agentes e cuida da equipe".into(),
        responsabilidade: "orquestrar os agentes; criar e ajustar agentes, espaços e canais".into(),
        ..Default::default()
    };
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct Chosen {
        provider: String,
        model: String,
    }
    let saved: Chosen = db
        .and_then(|db| db::value(db, "builtin_model").ok().flatten())
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_default();
    let chosen = all
        .iter()
        .find(|a| a.id == saved.provider && !saved.model.is_empty())
        .map(|a| (a, saved.model.clone()));
    let default = || {
        ["claude-code", "api"].iter().find_map(|k| accounts::default_of(all, k)).map(|a| (a, BUILTIN_MODEL.to_string()))
    };
    if let Some((account, model)) = chosen.or_else(default) {
        d.provider = account.id.clone();
        d.backend = account.kind.clone();
        d.model = model;
    }
    d
}

/// The agent stops naming an account; the rest stays.
pub fn forget_provider(db: &Connection, path: &str) -> Result<(), String> {
    let mut kept = saved(db, path)?;
    kept.remove("provider");
    save(db, path, &kept)
}

fn read(db: &Connection, home: &Path, out: &mut Loaded) -> Result<(), String> {
    out.problems = retry(db, home)?;
    for (path, text) in pairs(db, "select path, definition from agents order by path")? {
        match agent(&path, &text) {
            Ok(d) => out.agents.push(d),
            Err(why) => out.problems.push(format!("agente {path}: {why}")),
        }
    }
    for (path, text) in pairs(db, "select path, definition from spaces order by path")? {
        let said: Value = serde_json::from_str(&text).unwrap_or_default();
        out.spaces.push(Space { path, description: said["description"].as_str().unwrap_or_default().into() });
    }
    Ok(())
}

pub fn load(home: &Path, all: &[Account]) -> Loaded {
    let mut out = Loaded { agents: Vec::new(), spaces: Vec::new(), problems: Vec::new() };
    let db = db::open(home);
    match &db {
        Ok(db) => {
            if let Err(why) = read(db, home, &mut out) {
                out.problems.push(why);
            }
        }
        Err(why) => out.problems.push(why.clone()),
    }
    out.agents.push(builtin(db.as_ref().ok(), all));
    out.agents.sort_by(|a, b| a.path.cmp(&b.path));
    out.spaces.sort_by(|a, b| a.path.cmp(&b.path));
    out
}
