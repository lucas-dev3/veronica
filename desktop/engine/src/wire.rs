//! The messages the app reads.
use serde_json::{Map, Value};

use crate::accounts::{self, Account};
use crate::agents::{Definition, Loaded, BUILTIN};

/// An object without the fields that are empty.
pub fn object(fields: impl IntoIterator<Item = (&'static str, Value)>) -> Value {
    let empty = |v: &Value| v.is_null() || v.as_str() == Some("") || v.as_bool() == Some(false);
    Value::Object(fields.into_iter().filter(|(_, v)| !empty(v)).map(|(k, v)| (k.to_string(), v)).collect::<Map<_, _>>())
}

/// The name of the account the agent runs on.
fn account_label(d: &Definition, all: &[Account]) -> String {
    let backend = if d.backend.is_empty() { "api" } else { &d.backend };
    let account = accounts::of_agent(all, &d.backend, &d.provider);
    match account {
        Some(a) => a.label.clone(),
        None => {
            let id = match (d.provider.as_str(), backend) {
                ("", "claude-code") => "claude",
                ("", "api") => "api",
                (id, _) => id,
            };
            format!("{id} (conta desconhecida)")
        }
    }
}

/// What an agent is doing now.
#[derive(Default)]
pub struct Running<'a> {
    pub state: &'a str,
    pub task: &'a str,
    pub last: &'a str,
    pub last_at: &'a str,
}

pub fn agents<'a>(loaded: &Loaded, all: &[Account], channels: Vec<Value>, running: impl Fn(&str) -> Running<'a>) -> Value {
    let list: Vec<Value> = loaded
        .agents
        .iter()
        .map(|d| {
            let now = running(&d.path);
            object([
                ("path", d.path.clone().into()),
                ("name", d.name.clone().into()),
                ("space", d.space.clone().into()),
                ("state", now.state.into()),
                ("task", now.task.into()),
                ("last", now.last.into()),
                ("lastAt", now.last_at.into()),
                ("responsabilidade", d.responsabilidade.clone().into()),
                ("description", d.description.clone().into()),
                ("account", account_label(d, all).into()),
                ("model", d.model.clone().into()),
                ("avatar", d.avatar.clone().into()),
                ("avatarCor", d.avatar_cor.clone().into()),
                ("fixed", (d.path == BUILTIN).into()),
                // Acts without asking.
                ("liberado", (d.permissoes == "liberado").into()),
            ])
        })
        .collect();
    let spaces: Vec<Value> = loaded
        .spaces
        .iter()
        .map(|s| object([("path", s.path.clone().into()), ("description", s.description.clone().into())]))
        .collect();
    serde_json::json!({"type": "agents", "agents": list, "spaces": spaces, "problems": loaded.problems, "channels": channels})
}
