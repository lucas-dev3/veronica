//! The conversations that were put away.
use std::path::Path;

use serde_json::{json, Value};

use crate::entries::entries;
use crate::session;

const MAX_PREVIEW: usize = 160;

/// The list, the newest first.
pub fn list(home: &Path, agent: &str) -> Result<Value, String> {
    let list: Vec<Value> = session::past(home, agent)?
        .into_iter()
        .rev()
        .map(|(at, messages)| {
            let mut count = 0;
            let mut preview = String::new();
            for e in entries(&messages) {
                if e["kind"] != "user" && e["kind"] != "text" {
                    continue;
                }
                count += 1;
                if preview.is_empty() && e["kind"] == "user" {
                    preview = e["text"].as_str().unwrap_or_default().split_whitespace().collect::<Vec<_>>().join(" ");
                    if let Some((cut, _)) = preview.char_indices().nth(MAX_PREVIEW) {
                        preview.truncate(cut);
                        preview.push('…');
                    }
                }
            }
            json!({"id": at, "at": at, "messages": count, "preview": preview})
        })
        .collect();
    Ok(list.into())
}

pub fn read(home: &Path, agent: &str, id: &str) -> Result<Value, String> {
    let found = session::past(home, agent)?.into_iter().find(|(at, _)| at == id);
    let (_, messages) = found.ok_or("essa conversa não está mais guardada")?;
    Ok(entries(&messages).into())
}
