//! Reading one definition and changing what answers for an agent.
use std::path::Path;

use serde_json::{json, Value};

use crate::accounts;
use crate::agents::{self, Saved, BUILTIN};
use crate::db;
use crate::permit;

pub const EFFORTS: &[&str] = &["low", "medium", "high", "xhigh", "max"];

/// The keys of the definition as the app spells them, and as the file does.
pub const TEXTS: &[(&str, &str)] = &[
    ("description", "description"),
    ("responsabilidade", "responsabilidade"),
    ("instructions", "instructions"),
    ("provider", "provider"),
    ("backend", "backend"),
    ("model", "model"),
    ("effort", "effort"),
    ("workdir", "workdir"),
    ("permissoes", "permissoes"),
    ("avatar", "avatar"),
    ("avatarCor", "avatar_cor"),
    ("vozGenero", "voz_genero"),
    ("voz", "voz"),
    ("vozLocal", "voz_local"),
];

/// The file of an agent of the list: the path names files.
fn known(home: &Path, path: &str) -> Result<agents::Definition, String> {
    let all = accounts::load(home);
    agents::load(home, &all)
        .agents
        .into_iter()
        .find(|a| a.path == path && agents::valid_path(path))
        .ok_or_else(|| format!("agente desconhecido: {path}"))
}

/// agent.get
pub fn get(home: &Path, path: &str) -> Result<Value, String> {
    let d = known(home, path)?;
    let saved = if path == BUILTIN { Saved::new() } else { agents::saved(&db::open(home)?, path)? };
    let mut out = json!({
        "name": d.name, "space": d.space, "mcp": null, "falaComAgentes": null, "confereTermino": null,
        "maxChamadas": 0, "gerenciaAgentes": false, "apagaAgentesSemUsuario": false, "gerenciaSemUsuario": false,
    });
    for (app, file) in TEXTS {
        out[*app] = saved.get(*file).and_then(|v| v.as_str()).unwrap_or_default().into();
    }
    for (app, file) in [
        ("mcp", "mcp"),
        ("falaComAgentes", "fala_com_agentes"),
        ("confereTermino", "confere_termino"),
        ("maxChamadas", "max_chamadas"),
        ("gerenciaAgentes", "gerencia_agentes"),
        ("apagaAgentesSemUsuario", "apaga_agentes_sem_usuario"),
        ("gerenciaSemUsuario", "gerencia_sem_usuario"),
    ] {
        if let Some(v) = saved.get(file).filter(|v| !v.is_null()) {
            out[app] = v.clone();
        }
    }
    out["liberados"] = permit::rules(home, path)?.into();
    if path == BUILTIN {
        for (key, value) in [("description", d.description), ("responsabilidade", d.responsabilidade), ("provider", d.provider), ("backend", d.backend), ("model", d.model), ("permissoes", d.permissoes)] {
            out[key] = value.into();
        }
    }
    Ok(out)
}

/// What can be chosen: the enabled models of the accounts that run agents.
fn offered(home: &Path) -> Vec<Value> {
    let all = accounts::load(home);
    all.iter()
        .filter(|a| matches!(a.kind.as_str(), "claude-code" | "codex" | "muse" | "gemini" | "api"))
        .flat_map(|a| {
            accounts::models(a).into_iter().filter(|m| m.2).map(move |(id, _, _)| {
                json!({"provider": a.id, "backend": a.kind, "model": id, "label": format!("{} · {id}", a.label)})
            })
        })
        .collect()
}

/// form
pub fn form(home: &Path) -> Value {
    json!({"models": offered(home), "efforts": EFFORTS})
}

/// model.set
pub fn set(home: &Path, params: &Value) -> Result<(), String> {
    let text = |k: &str| params[k].as_str().unwrap_or_default();
    let (path, provider, backend, model, effort) = (text("path"), text("provider"), text("backend"), text("model"), text("effort"));
    known(home, path)?;
    if !offered(home).iter().any(|m| m["provider"] == provider && m["backend"] == backend && m["model"] == model) {
        return Err("esse modelo não está disponível nas suas contas".into());
    }
    if !effort.is_empty() && !EFFORTS.contains(&effort) {
        return Err("esforço desconhecido".into());
    }
    let _held = agents::writing();
    let db = db::open(home)?;
    // The fixed agent keeps only the account and the model.
    let mut saved = if path == BUILTIN { Saved::new() } else { agents::saved(&db, path)? };
    let mut put = |key: &str, value: &str| {
        if value.is_empty() {
            saved.remove(key);
        } else {
            saved.insert(key.into(), value.into());
        }
    };
    put("provider", provider);
    put("model", model);
    if path == BUILTIN {
        return db::put(&db, "builtin_model", &Value::Object(saved).to_string());
    }
    put("backend", backend);
    put("effort", effort);
    agents::save(&db, path, &saved)
}
