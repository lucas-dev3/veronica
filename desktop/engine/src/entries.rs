//! The saved conversation as the user is shown it (entries in
//!
use std::collections::HashMap;

use serde_json::{json, Value};

use crate::again;
use crate::ask;
use crate::files;
use crate::session::Message;
use crate::skills_install;
use crate::team::QUOTE;
use crate::ui;
use crate::wire::object;

/// The call after which an agent's text is not for the user.
const QUIET_TOOL: &str = "no_update";
const DELIVERY: &str = "[mensagem do agente ";
const NOTICE: &str = "[aviso da Veronica";
const GROUP: &str = "[respostas ao pedido que você enviou a ";
const QUIET_NOTE: &str = "(Se nada nesta mensagem for novo para o usuário, chame no_update em vez de escrever uma resposta: o turno termina em silêncio.)";

/// The time as the app gets it: none when unknown.
pub fn when(at: &str) -> Value {
    if at.starts_with("0001-01-01") {
        Value::Null
    } else {
        at.into()
    }
}

pub fn entries<'a>(messages: impl IntoIterator<Item = &'a Message>) -> Vec<Value> {
    let mut out: Vec<Value> = Vec::new();
    let mut names = HashMap::new(); // tool use id -> name
    let mut calls = HashMap::new(); // tool use id -> its entry
    let mut quiet = false;
    for m in messages {
        let user = m.role == "user";
        let blocks = m.blocks.as_deref().unwrap_or_default();
        let texts = blocks.iter().any(|b| b.tool_result.is_none() && !b.text.is_empty());
        let delivery = user && blocks.iter().any(|b| b.tool_result.is_none() && is_delivery(&b.text));
        if user && texts {
            quiet = false;
        }
        // What veronica said to make the turn go on: the info line shown as
        // it happened stands for it.
        if user && blocks.iter().any(|b| again::is_note(&b.text)) {
            continue;
        }
        // A notice of this run: shown, never saved.
        if matches!(m.role.as_str(), "info" | "error") {
            let text = blocks.first().map_or("", |b| b.text.as_str());
            out.push(object([("kind", m.role.as_str().into()), ("text", text.into()), ("at", when(&m.at))]));
            continue;
        }
        let entry = |kind: &str, text: &str| [("kind", kind.into()), ("text", text.into()), ("at", when(&m.at))];
        for b in blocks {
            if let Some(call) = &b.tool_use {
                names.insert(call.id.as_str(), call.name.as_str());
                let input = call.input.as_ref().map_or("", |i| i.get());
                if call.name == ask::TOOL {
                    if let Some(text) = ask_text(input) {
                        out.push(object(entry("ask", &text)));
                        continue;
                    }
                }
                calls.insert(call.id.as_str(), out.len());
                out.push(object(entry("tool", input).into_iter().chain([("name", call.name.as_str().into())])));
            } else if let Some(result) = &b.tool_result {
                let name = names.get(result.tool_use_id.as_str()).copied().unwrap_or("");
                // When its call ended: with the time of the call, how long it took.
                if let Some(at) = calls.get(result.tool_use_id.as_str()) {
                    let end = when(&m.at);
                    if !end.is_null() {
                        out[*at]["end"] = end;
                    }
                }
                if result.is_error {
                    let text = match name {
                        "" => result.content.clone(),
                        _ => format!("{name}: {}", result.content),
                    };
                    out.push(object(entry("toolError", &text)));
                    continue;
                }
                if name == QUIET_TOOL {
                    quiet = true;
                }
                // Successful results are not shown, but for a skill installed
                // and the file edits. A call of the interface that went
                // through takes the place of its entry.
                if name == ui::TOOL {
                    if let Some(at) = calls.get(result.tool_use_id.as_str()) {
                        if let Some(shown) = drawn(&out[*at]) {
                            out[*at] = shown;
                        }
                    }
                }
                if name == skills_install::TOOL {
                    out.push(object(entry("info", &result.content)));
                }
                if matches!(name, "edit_file" | "write_file") && !result.content.is_empty() {
                    if let Some(at) = calls.get(result.tool_use_id.as_str()) {
                        out[*at]["result"] = result.content.as_str().into();
                    }
                }
            } else if b.text.is_empty() {
            } else if delivery && is_delivery(&b.text) {
                // What came back is for the agent to read: the user hears it
                // in its words. Only what a colleague asked or told shows.
                // The group's header names no sender: what a colleague wrote does.
                let shown = |d: &Delivered| d.reply_to.is_empty() && !(d.from.is_empty() && d.text.starts_with(GROUP));
                for d in parse_delivery(&b.text).into_iter().filter(shown) {
                    out.push(object(entry("agent", &d.text).into_iter().chain([
                        ("from", d.from.into()),
                        ("id", d.id.into()),
                        ("expects", d.expects.into()),
                        ("replyTo", d.reply_to.into()),
                        ("failed", d.failed.into()),
                    ])));
                }
            } else if user {
                let (text, files) = files::split(&b.text);
                let mut shown = object(entry("user", &text));
                if !files.is_empty() {
                    shown["files"] = json!(files);
                }
                out.push(shown);
            } else if !quiet {
                out.push(object(entry("text", &b.text)));
            }
        }
    }
    out
}

/// The questions of an ask_user call as shown; None when they could not be
/// asked, and the call is shown as any other.
fn ask_text(input: &str) -> Option<String> {
    let input = serde_json::from_str(input).ok()?;
    ask::parse(&input).ok().map(|q| ask::text(&q))
}

/// The card of a show_ui call, or what one with fields only asked for.
fn drawn(call: &Value) -> Option<Value> {
    let input = serde_json::from_str(call["text"].as_str()?).ok()?;
    let shown = ui::parse(&input).ok()?;
    let at = ("at", call["at"].clone());
    if shown.blocks.is_empty() {
        let labels: String = shown.fields.iter().map(|f| format!("\n  - {}", f.label)).collect();
        return Some(object([("kind", "ask".into()), ("text", format!("? {}{labels}", shown.title).into()), at]));
    }
    Some(object([("kind", "ui".into()), ("title", shown.title.into()), ("blocks", json!(shown.blocks)), at]))
}

/// Whether the text came from another agent, not from the user.
pub fn is_delivery(text: &str) -> bool {
    [DELIVERY, NOTICE, GROUP].iter().any(|p| text.starts_with(p))
}

#[derive(Default)]
struct Delivered {
    from: String,
    id: String,
    expects: bool,
    reply_to: String,
    failed: bool,
    text: String,
}

// The blank line before each header.
fn split_delivery(text: &str) -> Vec<&str> {
    let mut out = Vec::new();
    let mut start = 0;
    for (at, _) in text.match_indices("\n\n[") {
        if at + 2 > start && is_delivery(&text[at + 2..]) {
            out.push(&text[start..at]);
            start = at + 2;
        }
    }
    out.push(&text[start..]);
    out
}

// The first line when it names the requests the message is about.
fn cut_ref(lines: &mut Vec<&str>, prefixes: [&str; 2]) -> String {
    if lines.len() > 1 {
        for p in prefixes {
            if let Some(rest) = lines[0].strip_prefix(p) {
                lines.remove(0);
                return rest.into();
            }
        }
    }
    String::new()
}

/// Reads back the input of a delivery turn as it was saved.
fn parse_delivery(text: &str) -> Vec<Delivered> {
    // What a colleague wrote is shown without the marks of quote.
    let unquoted = |t: &str| t.split('\n').map(|l| l.strip_prefix(QUOTE).unwrap_or(l)).collect::<Vec<_>>().join("\n");
    let notice = format!("{NOTICE} sobre o agente ");
    split_delivery(text)
        .into_iter()
        .map(|part| {
            let (head, body) = part.split_once('\n').unwrap_or((part, ""));
            let mut d = Delivered::default();
            let mut lines: Vec<&str> = body.split('\n').collect();
            if let Some(rest) = head.strip_prefix(DELIVERY) {
                d.from = rest.split(" — ").next().unwrap_or(rest).into();
                if lines.len() > 1 && lines.last() == Some(&QUIET_NOTE) {
                    lines.pop();
                }
                if lines.len() > 1 && lines.last().is_some_and(|l| l.starts_with('(') && l.ends_with(')')) {
                    let note = lines.pop().unwrap_or_default();
                    d.expects = note.contains(&format!("{} espera uma resposta", d.from));
                    if d.expects {
                        if let Some((_, id)) = note.split_once("Este é o pedido ") {
                            if let Some((id, _)) = id.split_once(". ") {
                                d.id = id.into();
                            }
                        }
                    }
                }
                d.reply_to = cut_ref(&mut lines, ["Em resposta ao seu pedido ", "Em resposta aos seus pedidos "]);
                d.text = unquoted(&lines.join("\n"));
            } else if let Some(rest) = head.strip_prefix(&notice) {
                d.from = rest.split(" — ").next().unwrap_or(rest).into();
                d.failed = true;
                d.reply_to = cut_ref(&mut lines, ["Sobre o seu pedido ", "Sobre os seus pedidos "]);
                let why = format!("Resultado: {} não entregou o que você pediu: ", d.from);
                d.text = match lines.join("\n").split_once(&why) {
                    Some((_, why)) => unquoted(why.split("\nEvidência: ").next().unwrap_or(why)),
                    None => body.into(),
                };
            } else {
                d.text = unquoted(part);
            }
            d
        })
        .collect()
}
