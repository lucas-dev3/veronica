//! What claude writes, read into messages.
use std::collections::HashMap;

use serde_json::value::to_raw_value;
use serde_json::Value;

use crate::session::{Block, Message, ToolResult, ToolUse};

pub const PREFIX: &str = "mcp__veronica__";

/// Whether the event is traffic of a sub-agent of claude, not of the
/// conversation.
pub fn sub_agent(event: &Value) -> bool {
    !event["parent_tool_use_id"].is_null()
}

/// Puts the messages of one turn together. A message of the assistant ends at
/// its stop or when another starts; the results of its tools go together,
/// in the order of the calls, once all arrived.
#[derive(Default)]
pub struct Assembler {
    current: Option<(String, Message)>,
    /// Calls of the last message still without all their results.
    pending: Vec<String>,
    results: HashMap<String, ToolResult>,
    /// What the user said meanwhile: it goes after the results.
    after: Vec<String>,
}

fn said(role: &str, block: Block) -> Message {
    Message { role: role.into(), blocks: Some(vec![block]), ..Default::default() }
}

/// The text of a tool result: a string or blocks of text.
fn result_text(content: &Value) -> String {
    match content.as_str() {
        Some(text) => text.into(),
        None => content.as_array().into_iter().flatten().filter_map(|b| b["text"].as_str()).collect::<Vec<_>>().join("\n"),
    }
}

impl Assembler {
    /// Takes one event; `out` gets the messages that are now complete.
    pub fn feed(&mut self, event: &Value, out: &mut Vec<Message>) {
        if sub_agent(event) {
            return;
        }
        match event["type"].as_str().unwrap_or_default() {
            "stream_event" => {
                let inner = &event["event"];
                let other = |id: &str| self.current.as_ref().is_some_and(|c| c.0 != id);
                match inner["type"].as_str().unwrap_or_default() {
                    "message_start" if other(inner["message"]["id"].as_str().unwrap_or_default()) => self.close(out),
                    "message_stop" => self.close(out),
                    "message_delta" => {
                        if let (Some(current), Some(why)) = (self.current.as_mut(), inner["delta"]["stop_reason"].as_str()) {
                            current.1.stop_reason = why.into();
                        }
                    }
                    _ => {}
                }
            }
            "assistant" => {
                let id = event["message"]["id"].as_str().unwrap_or_default();
                if self.current.as_ref().is_some_and(|c| c.0 != id) {
                    self.close(out);
                }
                let current = self.current.get_or_insert_with(|| (id.into(), Message { role: "assistant".into(), blocks: Some(Vec::new()), ..Default::default() }));
                let blocks = current.1.blocks.get_or_insert_with(Vec::new);
                for b in event["message"]["content"].as_array().into_iter().flatten() {
                    let text = |k: &str| b[k].as_str().unwrap_or_default().to_string();
                    match b["type"].as_str() {
                        Some("text") if !text("text").trim().is_empty() => blocks.push(Block { text: text("text"), ..Default::default() }),
                        Some("tool_use") => {
                            let name = text("name");
                            let name = name.strip_prefix(PREFIX).unwrap_or(&name).to_string();
                            let input = if b["input"].is_object() { b["input"].clone() } else { serde_json::json!({}) };
                            blocks.push(Block { tool_use: Some(ToolUse { id: text("id"), name, input: to_raw_value(&input).ok() }), ..Default::default() });
                        }
                        _ => {}
                    }
                }
            }
            "user" => {
                for b in event["message"]["content"].as_array().into_iter().flatten() {
                    let id = b["tool_use_id"].as_str().unwrap_or_default();
                    if b["type"] != "tool_result" || id.is_empty() {
                        continue;
                    }
                    let mut content = result_text(&b["content"]);
                    if content.trim().is_empty() {
                        content = "(vazio)".into();
                    }
                    self.results.insert(id.into(), ToolResult { tool_use_id: id.into(), content, is_error: b["is_error"] == true });
                }
                self.answered(false, out);
            }
            _ => {}
        }
    }

    /// A message of the user that claude read in the middle of the turn.
    pub fn note(&mut self, text: &str, out: &mut Vec<Message>) {
        self.close(out);
        if self.pending.is_empty() {
            out.push(said("user", Block { text: text.into(), ..Default::default() }));
        } else {
            self.after.push(text.into());
        }
    }

    /// What is left at the end; a call without result was cancelled.
    pub fn finish(&mut self, out: &mut Vec<Message>) {
        self.close(out);
        self.answered(true, out);
        self.results.clear();
    }

    fn close(&mut self, out: &mut Vec<Message>) {
        let Some((_, message)) = self.current.take() else { return };
        let calls: Vec<String> = message.blocks.iter().flatten().filter_map(|b| b.tool_use.as_ref().map(|u| u.id.clone())).collect();
        if message.blocks.as_ref().is_none_or(Vec::is_empty) {
            return;
        }
        self.answered(true, out);
        out.push(message);
        self.pending = calls;
        self.answered(false, out);
    }

    fn answered(&mut self, force: bool, out: &mut Vec<Message>) {
        if self.pending.is_empty() || (!force && !self.pending.iter().all(|id| self.results.contains_key(id))) {
            return;
        }
        let blocks = self
            .pending
            .drain(..)
            .map(|id| {
                let result = self.results.remove(&id).unwrap_or(ToolResult { tool_use_id: id, content: "cancelled".into(), is_error: true });
                Block { tool_result: Some(result), ..Default::default() }
            })
            .collect();
        out.push(Message { role: "user".into(), blocks: Some(blocks), ..Default::default() });
        out.extend(self.after.drain(..).map(|text| said("user", Block { text, ..Default::default() })));
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn call(id: &str, tool: &str) -> Value {
        json!({"type": "assistant", "message": {"id": id, "content": [{"type": "tool_use", "id": tool, "name": "mcp__veronica__shell", "input": {}}]}})
    }

    #[test]
    fn os_resultados_vem_depois_da_chamada_e_o_que_faltou_e_cancelado() {
        let (mut a, mut out) = (Assembler::default(), Vec::new());
        a.feed(&call("m1", "t1"), &mut out);
        assert!(out.is_empty(), "the message may still grow");
        a.note("e isto", &mut out);
        assert_eq!(out.len(), 1);
        a.finish(&mut out);
        let result = out[1].blocks.as_ref().unwrap()[0].tool_result.as_ref().unwrap();
        assert_eq!((result.content.as_str(), result.is_error), ("cancelled", true));
        assert_eq!(out[2].blocks.as_ref().unwrap()[0].text, "e isto");
        assert_eq!(out[0].blocks.as_ref().unwrap()[0].tool_use.as_ref().unwrap().name, "shell");
    }

    #[test]
    fn o_subagente_nao_entra_na_conversa() {
        let (mut a, mut out) = (Assembler::default(), Vec::new());
        let mut event = call("m1", "t1");
        event["parent_tool_use_id"] = "x".into();
        a.feed(&event, &mut out);
        a.finish(&mut out);
        assert!(out.is_empty());
    }
}
