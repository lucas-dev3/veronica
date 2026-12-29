//! The provider accounts, kept in the database.
use std::collections::BTreeMap;
use std::fs;
use std::io::ErrorKind;
use std::path::Path;

use rusqlite::Connection;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::agents;
use crate::db::{self, said};

/// Offered for every Claude account, before the account's own models.
const KNOWN: &[&str] = &["claude-fable-5-2", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"];
const ALIASES: &[&str] = &["opus", "sonnet", "haiku"];

#[derive(Serialize, Deserialize, Default, Clone)]
#[serde(default)]
pub struct Account {
    pub id: String,
    pub kind: String,
    pub label: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub home: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub models: Vec<String>,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub default: bool,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub disabled: Vec<String>,
    /// Tokens a week the user says the account has; 0 is none. Only for the
    /// providers that do not say their own limit.
    #[serde(skip_serializing_if = "is_zero")]
    pub limit: u64,
    /// What the app does not change (the catalog), kept as it is.
    #[serde(flatten)]
    rest: BTreeMap<String, serde_yaml_ng::Value>,
}

fn is_zero(n: &u64) -> bool {
    *n == 0
}

#[derive(Serialize, Deserialize, Default)]
#[serde(default)]
struct File {
    accounts: Vec<Account>,
}

const UNREADABLE: &str = "o providers.yaml não pôde ser lido e não será alterado";

/// Reads the list of Go. False when it is there and cannot be read.
pub fn import(db: &Connection, home: &Path) -> Result<bool, String> {
    let file: File = match fs::read_to_string(home.join("providers.yaml")) {
        Ok(data) if data.trim().is_empty() => File::default(),
        Ok(data) => match serde_yaml_ng::from_str(&data) {
            Ok(file) => file,
            Err(_) => return Ok(false),
        },
        Err(e) if e.kind() == ErrorKind::NotFound => File::default(),
        Err(_) => return Ok(false),
    };
    write_all(db, &file.accounts)?;
    Ok(true)
}

fn write_all(db: &Connection, all: &[Account]) -> Result<(), String> {
    db.execute("delete from accounts", []).map_err(said)?;
    for (position, a) in all.iter().enumerate() {
        let text = serde_json::to_string(a).map_err(|e| e.to_string())?;
        db.execute("insert into accounts values (?1, ?2, ?3)", (position as i64, &a.id, &text)).map_err(said)?;
    }
    Ok(())
}

fn read_all(db: &Connection) -> Result<Vec<Account>, String> {
    if db::value(db, "accounts")?.is_none() {
        return Err(UNREADABLE.into());
    }
    let mut found = db.prepare("select definition from accounts order by position").map_err(said)?;
    let rows = found.query_map([], |r| r.get::<_, String>(0)).map_err(said)?;
    rows.map(|r| serde_json::from_str(&r.map_err(said)?).map_err(|e| format!("conta ilegível: {e}"))).collect()
}

fn read(home: &Path) -> Result<Vec<Account>, String> {
    read_all(&db::open(home)?)
}

/// The folders that hold, or held, a login; an error when they cannot all be
/// known.
pub fn folders(home: &Path) -> Result<Vec<(String, String)>, String> {
    let mut found: Vec<(String, String)> = read(home)?.into_iter().map(|a| (a.kind, a.home)).collect();
    let db = db::open(home)?;
    let mut kept = db.prepare("select path from folders").map_err(said)?;
    let rows = kept.query_map([], |r| r.get::<_, String>(0)).map_err(said)?;
    for path in rows {
        found.push((String::new(), path.map_err(said)?));
    }
    found.retain(|(_, home)| !home.is_empty());
    Ok(found)
}

pub fn load(home: &Path) -> Vec<Account> {
    read(home).unwrap_or_default()
}

fn change(home: &Path, edit: impl FnOnce(&mut Vec<Account>) -> Result<(), String>) -> Result<(), String> {
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        let mut all = read_all(tx)?;
        edit(&mut all)?;
        write_all(tx, &all)
    })
}

/// Replaces a file whole: a crash leaves the old one.
pub fn write(file: &Path, data: &str) -> Result<(), String> {
    crate::session::replace(file, data.as_bytes())
}

/// The one the user marked, else the first of the kind.
pub fn default_of<'a>(all: &'a [Account], kind: &str) -> Option<&'a Account> {
    let mut of = all.iter().filter(|a| a.kind == kind);
    let first = of.next()?;
    Some(std::iter::once(first).chain(of).find(|a| a.default).unwrap_or(first))
}

/// The model of a codex account that says nothing: the program's own choice.
pub const DEFAULT_MODEL: &str = "padrao";

/// Keeps the models a program said it has, for the lists to show.
pub fn learn(home: &Path, id: &str, found: &[(String, String)]) {
    if found.is_empty() {
        return;
    }
    let catalog: Vec<BTreeMap<&str, &str>> = found.iter().map(|(id, name)| BTreeMap::from([("id", id.as_str()), ("name", name.as_str())])).collect();
    let Ok(catalog) = serde_yaml_ng::to_value(catalog) else { return };
    let _ = change(home, |all| {
        if let Some(account) = all.iter_mut().find(|a| a.id == id) {
            account.rest.insert("catalog".into(), catalog);
        }
        Ok(())
    });
}

/// (id, name, enabled) of each model the account offers.
pub fn models(account: &Account) -> Vec<(String, String, bool)> {
    let mut out: Vec<(String, String)> = Vec::new();
    let mut add = |id: String, name: String| {
        if !out.iter().any(|(have, _)| *have == id) {
            out.push((id, name));
        }
    };
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct Found {
        id: String,
        name: String,
    }
    let catalog: Vec<Found> = account.rest.get("catalog").and_then(|v| serde_yaml_ng::from_value(v.clone()).ok()).unwrap_or_default();
    if ["codex", "muse", "gemini"].contains(&account.kind.as_str()) {
        let name = match account.kind.as_str() {
            "muse" => "padrão do Muse",
            "gemini" => "padrão do Gemini",
            _ => "padrão do Codex",
        };
        add(DEFAULT_MODEL.into(), name.into());
    }
    let claude = account.kind == "claude-code";
    if claude || account.kind == "api" {
        for id in KNOWN {
            // An api account lists only what its key serves, when it is known.
            if claude || catalog.is_empty() || catalog.iter().any(|c| c.id == *id) {
                let name = catalog.iter().find(|c| c.id == *id).map(|c| c.name.clone()).unwrap_or_default();
                add((*id).into(), name);
            }
        }
    }
    if claude {
        ALIASES.iter().for_each(|a| add((*a).into(), format!("alias: {a}")));
    }
    catalog.into_iter().for_each(|c| add(c.id, c.name));
    account.models.iter().for_each(|m| add(m.clone(), String::new()));
    out.into_iter().map(|(id, name)| (id.clone(), name, !account.disabled.contains(&id))).collect()
}

/// The account the agent runs on, when there is one.
pub fn of_agent<'a>(all: &'a [Account], backend: &str, provider: &str) -> Option<&'a Account> {
    let backend = if backend.is_empty() { "api" } else { backend };
    if provider.is_empty() {
        default_of(all, backend)
    } else {
        all.iter().find(|a| a.id == provider && a.kind == backend)
    }
}

/// account.list
pub fn list(home: &Path) -> Value {
    let all = load(home);
    let loaded = agents::load(home, &all);
    all.iter()
        .map(|a| {
            let using: Vec<&str> = loaded
                .agents
                .iter()
                .filter(|d| of_agent(&all, &d.backend, &d.provider).is_some_and(|of| of.id == a.id))
                .map(|d| d.path.as_str())
                .collect();
            let models: Vec<Value> = models(a).into_iter().map(|(id, name, enabled)| json!({"id": id, "name": name, "enabled": enabled})).collect();
            json!({
                "id": a.id, "kind": a.kind, "label": a.label,
                "default": default_of(&all, &a.kind).is_some_and(|d| d.id == a.id),
                "agents": using, "models": models, "limit": a.limit,
            })
        })
        .collect::<Vec<_>>()
        .into()
}

fn label_of(label: &str) -> Result<String, String> {
    let label = label.trim();
    if label.is_empty() || label.chars().count() > 80 || label.chars().any(char::is_control) {
        return Err("o nome precisa ter de 1 a 80 caracteres".into());
    }
    Ok(label.into())
}

fn find<'a>(all: &'a mut [Account], id: &str) -> Result<&'a mut Account, String> {
    all.iter_mut().find(|a| a.id == id).ok_or_else(|| format!("conta {id:?} não encontrada"))
}

pub fn get(home: &Path, id: &str) -> Result<Account, String> {
    find(&mut load(home), id).map(|a| a.clone())
}

/// A new account, with a folder of its own for its login.
pub fn add(home: &Path, id: &str, kind: &str, label: &str) -> Result<(), String> {
    if !agents::valid_name(id) {
        return Err("id inválido (use letras minúsculas, números e hífen)".into());
    }
    if !crate::providers::KINDS.contains(&kind) {
        return Err("tipo de conta desconhecido".into());
    }
    let label = label_of(label)?;
    let folder = home.join("accounts").join(id);
    change(home, |all| {
        if all.iter().any(|a| a.id == id) {
            return Err(format!("a conta {id:?} já existe"));
        }
        // Muse does not document more than one account.
        if kind == "muse" && all.iter().any(|a| a.kind == "muse") {
            return Err("por enquanto, só uma conta do Muse".into());
        }
        prepare(&folder, kind)?;
        all.push(Account {
            id: id.into(),
            kind: kind.into(),
            label,
            home: folder.to_string_lossy().into_owned(),
            ..Default::default()
        });
        Ok(())
    })
}

/// Where the key of a Gemini account is kept, in its folder, which no tool of
/// an agent reaches.
pub const KEY_FILE: &str = "chave";

/// Keeps the key an account is used with.
pub fn set_key(home: &Path, id: &str, key: &str) -> Result<(), String> {
    let key = key.trim();
    if key.is_empty() || key.len() > 512 || !key.chars().all(|c| c.is_ascii_graphic()) {
        return Err("chave inválida: cole só a chave, sem espaços".into());
    }
    let all = load(home);
    let account = all.iter().find(|a| a.id == id && a.kind == "gemini" && !a.home.is_empty()).ok_or("só uma conta do Gemini guarda chave aqui")?;
    let folder = Path::new(&account.home);
    prepare(folder, &account.kind)?;
    write(&folder.join(KEY_FILE), key)
}

/// The folder of an account, ready for its program.
pub fn prepare(folder: &Path, kind: &str) -> Result<(), String> {
    fs::create_dir_all(folder).map_err(|e| format!("não deu para criar {}: {e}", folder.display()))?;
    let settings = folder.join("config.toml");
    if kind == "codex" && !settings.exists() {
        // In the folder, not in the system's keyring: one login per account.
        write(&settings, "cli_auth_credentials_store = \"file\"\n")?;
    }
    Ok(())
}

/// Takes the account out of the list; its folder, with the login, stays.
/// The agents that named it go to the default account of its kind.
pub fn remove(home: &Path, id: &str) -> Result<Value, String> {
    // Nothing is touched when the list cannot be rewritten.
    let mut all = read(home)?;
    let folder = find(&mut all, id)?.home.clone();
    let loaded = agents::load(home, &all);
    for agent in loaded.agents.iter().filter(|d| d.path != agents::BUILTIN && d.provider == id) {
        agents::forget_provider(&db::open(home)?, &agent.path)?;
    }
    // Its login stays where it was: still out of the reach of the tools.
    if !folder.is_empty() {
        db::open(home)?.execute("insert or ignore into folders values (?1)", [&folder]).map_err(said)?;
    }
    change(home, |all| {
        all.retain(|a| a.id != id);
        Ok(())
    })?;
    let warning = if folder.is_empty() { String::new() } else { format!("O login continua guardado em {folder}.") };
    Ok(json!({ "warning": warning }))
}

pub fn rename(home: &Path, id: &str, label: &str) -> Result<(), String> {
    let label = label_of(label)?;
    change(home, |all| {
        find(all, id)?.label = label;
        Ok(())
    })
}

/// account.limit
pub fn set_limit(home: &Path, id: &str, tokens: u64) -> Result<(), String> {
    change(home, |all| {
        let account = find(all, id)?;
        if account.kind == "claude-code" {
            return Err("o Claude informa o próprio limite".into());
        }
        account.limit = tokens;
        Ok(())
    })
}

pub fn set_default(home: &Path, id: &str) -> Result<(), String> {
    change(home, |all| {
        let kind = find(all, id)?.kind.clone();
        all.iter_mut().filter(|a| a.kind == kind).for_each(|a| a.default = a.id == id);
        Ok(())
    })
}

pub fn set_models(home: &Path, id: &str, enabled: &BTreeMap<String, bool>) -> Result<(), String> {
    change(home, |all| {
        let account = find(all, id)?;
        let listed = models(account);
        if enabled.keys().any(|m| !listed.iter().any(|(id, _, _)| id == m)) {
            return Err("modelo desconhecido nesta conta".into());
        }
        for (model, on) in enabled {
            account.disabled.retain(|d| d != model);
            if !on {
                account.disabled.push(model.clone());
            }
        }
        Ok(())
    })
}
