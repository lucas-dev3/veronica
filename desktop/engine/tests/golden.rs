//! Fixed protocol scenarios: what goes in and what must come out.
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::mpsc::{self, Receiver};
use std::time::Duration;

use serde_json::{json, Map, Value};
use veronica_engine::{home, Engine};

pub fn scratch(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("veronica-test-{}-{name}", std::process::id()));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn copy(from: &Path, to: &Path) {
    fs::create_dir_all(to).unwrap();
    for e in fs::read_dir(from).unwrap() {
        let e = e.unwrap();
        let dst = to.join(e.file_name());
        if e.file_type().unwrap().is_dir() {
            copy(&e.path(), &dst);
        } else {
            fs::copy(e.path(), dst).unwrap();
        }
    }
}

/// The temporary home reads as <home>; what a parser says of a broken file
/// is each engine's own.
fn stable(v: &mut Value, home: &str) {
    match v {
        Value::String(s) => {
            if s.contains(home) {
                *s = s.replace(home, "<home>").replace('\\', "/");
            }
            if s.starts_with("parse <home>") {
                let end = s.find(".yaml").map_or(s.len(), |i| i + 5);
                s.truncate(end);
            }
        }
        Value::Array(a) => a.iter_mut().for_each(|v| stable(v, home)),
        Value::Object(o) => o.values_mut().for_each(|v| stable(v, home)),
        _ => {}
    }
}

/// What the app keeps of the messages.
fn apply(screen: &mut Map<String, Value>, mut m: Value) {
    let kind = m["type"].as_str().unwrap().to_string();
    let old = screen.get(&kind).cloned();
    let o = m.as_object_mut().unwrap();
    let reset = o.remove("reset").is_some_and(|r| r == true);
    match kind.as_str() {
        "conversation" => {
            let mut lines = Map::new();
            if !reset {
                if let Some(old) = &old {
                    lines = old["lines"].as_object().unwrap().clone();
                    o.insert("history".into(), old["history"].clone());
                    if old["history"].is_null() {
                        o.remove("history");
                    }
                }
            }
            for l in o.get("lines").and_then(Value::as_array).cloned().unwrap_or_default() {
                lines.insert(l["index"].to_string(), l);
            }
            o.remove("activity");
            o.insert("lines".into(), Value::Object(lines));
        }
        "channel" => {
            if let (false, Some(old)) = (reset, &old) {
                let mut all = old["messages"].as_array().unwrap().clone();
                all.extend(o["messages"].as_array().unwrap().clone());
                o.insert("messages".into(), all.into());
            }
        }
        "hello" => {
            o.insert("version".into(), "<versao>".into());
        }
        _ => {}
    }
    screen.insert(kind, m);
}

fn until(lines: &Receiver<String>, screen: &mut Map<String, Value>, home: &str, kind: &str) {
    loop {
        let line = lines.recv_timeout(Duration::from_secs(5)).unwrap_or_else(|_| panic!("no {kind}"));
        let mut m: Value = serde_json::from_str(&line).expect("JSON");
        stable(&mut m, home);
        let found = m["type"] == kind;
        apply(screen, m);
        if found {
            return;
        }
    }
}

fn run(scenario: &str) {
    let dir = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/golden").join(scenario);
    let home = scratch(scenario).join("casa do João");
    copy(&dir.join("home"), &home);
    let (say, lines) = mpsc::channel();
    let engine = Engine::start(home.clone(), "teste".into(), move |l| {
        let _ = say.send(l);
    });
    let name = home.to_string_lossy().to_string();
    let expected: Vec<Value> = fs::read_to_string(dir.join("expected.jsonl"))
        .unwrap()
        .lines()
        .map(|l| {
            let mut v: Value = serde_json::from_str(l).unwrap();
            stable(&mut v, "<home>");
            v
        })
        .collect();
    let mut screen = Map::new();
    until(&lines, &mut screen, &name, "marks");
    assert_eq!(json!(screen), expected[0], "{scenario}: greeting");
    let requests = fs::read_to_string(dir.join("requests.jsonl")).unwrap();
    for (i, r) in requests.lines().enumerate() {
        engine.send(r.to_string());
        until(&lines, &mut screen, &name, "response");
        assert_eq!(json!(screen), expected[i + 1], "{scenario}: {r}");
        screen.remove("response");
    }
    engine.close();
}

#[test]
fn golden_lista() {
    run("lista");
}

#[test]
fn home_respeita_veronica_home() {
    let get = |k: &str| match k {
        "VERONICA_HOME" => Some("/v".to_string()),
        "USERPROFILE" => Some("C:\\Users\\João".to_string()),
        _ => None,
    };
    assert_eq!(home::from(get, true).unwrap(), PathBuf::from("/v"));
    let win = |k: &str| (k == "USERPROFILE").then(|| "C:\\Users\\João Silva".to_string());
    assert_eq!(home::from(win, true).unwrap(), PathBuf::from("C:\\Users\\João Silva").join(".config").join("veronica"));
    let unix = |k: &str| (k == "HOME").then(|| "/home/eu".to_string());
    assert_eq!(home::from(unix, false).unwrap(), PathBuf::from("/home/eu/.config/veronica"));
    assert!(home::from(|_| None, false).is_err());
}

#[test]
fn golden_conversa() {
    run("conversa");
}

#[test]
fn golden_anteriores() {
    run("anteriores");
}

#[test]
fn anteriores_de_4mb_responde_em_menos_de_1s() {
    let home = scratch("grande");
    fs::create_dir_all(home.join("agents")).unwrap();
    fs::create_dir_all(home.join("sessions")).unwrap();
    fs::write(home.join("agents/ana.yaml"), "name: ana\n").unwrap();
    let mark = r#"{"Role":"arquivo","Blocks":[],"at":"2026-12-20T09:00:00-03:00"}"#;
    let message = format!(r#"{{"Role":"user","Blocks":[{{"Text":"{}"}}]}}"#, "x".repeat(2000));
    let mut log = String::new();
    while log.len() < 4 << 20 {
        log.push_str(mark);
        log.push('\n');
        for _ in 0..50 {
            log.push_str(&message);
            log.push('\n');
        }
    }
    fs::write(home.join("sessions/ana.antigas.log"), log).unwrap();
    let (say, lines) = mpsc::channel();
    let engine = Engine::start(home.clone(), "teste".into(), move |l| {
        let _ = say.send(l);
    });
    let mut screen = Map::new();
    let name = home.to_string_lossy().to_string();
    until(&lines, &mut screen, &name, "marks");
    let start = std::time::Instant::now();
    engine.send(r#"{"id":1,"method":"archive.list","params":{"path":"ana"}}"#.into());
    until(&lines, &mut screen, &name, "response");
    assert!(start.elapsed() < Duration::from_secs(1), "{:?}", start.elapsed());
    assert!(screen["response"]["result"].as_array().unwrap().len() > 30);
    engine.close();
}

#[test]
fn golden_grupos() {
    run("grupos");
}

#[test]
fn marks_ilegivel_vira_vazio() {
    let home = scratch("marcas");
    fs::write(home.join("marks.json"), "{quebrado").unwrap();
    let (say, lines) = mpsc::channel();
    let engine = Engine::start(home.clone(), "teste".into(), move |l| {
        let _ = say.send(l);
    });
    let mut screen = Map::new();
    until(&lines, &mut screen, &home.to_string_lossy(), "marks");
    assert_eq!(screen["marks"]["marks"], json!({}));
    engine.close();
}
