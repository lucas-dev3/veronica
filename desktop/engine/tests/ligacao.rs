//! A call, as the app makes it: a fake claude writes, a fake ElevenLabs speaks.
#![cfg(unix)]
mod common;

use std::io::{Read, Write};
use std::sync::{Arc, Mutex};

use common::*;
use serde_json::json;

/// Answers each request with what was asked, so a test reads what was spoken.
fn eleven() -> (String, Arc<Mutex<Vec<String>>>) {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!("http://{}", listener.local_addr().unwrap());
    let asked: Arc<Mutex<Vec<String>>> = Default::default();
    let seen = asked.clone();
    std::thread::spawn(move || {
        for peer in listener.incoming() {
            let mut peer = peer.unwrap();
            let mut request = Vec::new();
            let mut block = [0; 4096];
            let (head, body) = loop {
                let n = peer.read(&mut block).unwrap();
                request.extend_from_slice(&block[..n]);
                let text = String::from_utf8_lossy(&request).into_owned();
                if let Some((head, body)) = text.split_once("\r\n\r\n") {
                    let size = head.lines().find_map(|l| l.to_lowercase().strip_prefix("content-length:").and_then(|n| n.trim().parse::<usize>().ok())).unwrap_or(0);
                    if body.len() >= size || n == 0 {
                        break (head.to_string(), body.to_string());
                    }
                }
            };
            seen.lock().unwrap().push(format!("{}\n{body}", head.lines().next().unwrap()));
            let (status, said) = if !head.to_lowercase().contains("xi-api-key: boa") {
                ("401 Unauthorized", "{}".to_string())
            } else if head.starts_with("GET /v1/voices") {
                ("200 OK", r#"{"voices":[{"voice_id":"v1","name":"Ana"}]}"#.to_string())
            } else if head.starts_with("POST /v1/speech-to-text") {
                ("200 OK", r#"{"text":" ouvi isto "}"#.to_string())
            } else {
                ("200 OK", "som".to_string())
            };
            let _ = write!(peer, "HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{said}", said.len());
        }
    });
    (url, asked)
}

/// The messages of the call until one of them is `last`.
fn heard(app: &mut App, last: &str) -> Vec<serde_json::Value> {
    let mut all = Vec::new();
    loop {
        let m = app.hear();
        if m["type"] == "call" {
            let end = !m[last].is_null();
            all.push(m);
            if end {
                return all;
            }
        }
    }
}

fn said(all: &[serde_json::Value]) -> String {
    all.iter().filter_map(|m| m["text"].as_str()).collect::<Vec<_>>().join(" ")
}

#[test]
fn o_que_se_diz_na_ligacao_e_respondido_em_voz_e_o_escrito_nao() {
    let (url, asked) = eleven();
    let root = team("ligacao");
    let mut app = App::open_speaking(&root, &url);
    let path = "esp/ana";

    assert_eq!(app.error("call.start", json!({"path": path}))["message"], "escolha a voz em Configurações, Voz");
    assert_eq!(app.error("call.key", json!({"key": "ruim"}))["message"], "a ElevenLabs recusou a chave");
    let status = app.ok("call.status", json!({}));
    assert_eq!((&status["speaker"], &status["ears"], &status["key"], &status["installed"]), (&json!("eleven"), &json!("local"), &json!(false), &json!(false)));
    assert_eq!(app.ok("call.key", json!({"key": "boa"}))["voices"], json!([{"id": "v1", "name": "Ana"}]));
    let status = app.ok("call.status", json!({}));
    assert_eq!((&status["key"], &status["voice"]), (&json!(true), &json!("v1")));

    // The local voice has to be there before a call with it.
    app.ok("call.choose", json!({"field": "speaker", "value": "kokoro"}));
    assert_eq!(app.error("call.start", json!({"path": path}))["message"], "escolha a voz em Configurações, Voz");
    app.ok("call.choose", json!({"field": "speaker", "value": "eleven"}));

    // Heard by a service: the audio goes to it, in a form with the file.
    app.ok("call.choose", json!({"field": "ears", "value": "eleven"}));
    assert_eq!(app.ok("call.prepare", json!({})), json!({"ok": true}));
    assert_eq!(app.ok("call.hear", json!({"data": "UklGRg=="})), json!({"text": "ouvi isto"}));
    let form = asked.lock().unwrap().last().unwrap().clone();
    assert!(form.starts_with("POST /v1/speech-to-text") && form.contains("scribe_v2") && form.contains("filename=\"fala.wav\""), "{form}");
    app.ok("call.choose", json!({"field": "ears", "value": "local"}));
    assert_eq!(app.ok("call.check", json!({"path": path})), json!({"online": true, "ready": true}));

    app.ok("call.start", json!({"path": path}));
    assert_eq!(said(&heard(&mut app, "audio")), "Alô?");
    app.ok("call.say", json!({"path": path, "text": "medidor"}));
    let answer = heard(&mut app, "done");
    assert!(!said(&answer).is_empty(), "{answer:?}");
    // The note went to the agent, and is not part of the conversation.
    assert!(app.talk(path).contains(&"user: medidor".to_string()), "{:?}", app.talk(path));
    let received = std::fs::read_to_string(root.join("bin/recebidas.jsonl")).unwrap();
    assert!(received.contains("de voz: a sua resposta"), "{received}");

    let spoken = asked.lock().unwrap().len();
    app.ok("send", json!({"path": path, "text": "ofereça"}));
    app.until("o turno escrito", |app| app.seen["conversation"].to_string().contains("Posso continuar"));
    // A sentence of it, spoken, would have been asked for by now.
    std::thread::sleep(std::time::Duration::from_millis(500));
    assert_eq!(asked.lock().unwrap().len(), spoken, "o turno escrito não é falado");

    // What the agent asks is answered on the screen, and the rest is spoken.
    app.ok("call.say", json!({"path": path, "text": "pergunta"}));
    let asked_on_screen = heard(&mut app, "waiting");
    assert_eq!(asked_on_screen.last().unwrap()["waiting"], true);
    assert_eq!(app.error("call.say", json!({"path": path, "text": "sim"}))["message"], "o agente espera uma resposta na tela");
    app.ok("answer", json!({"path": path, "answers": [{"selected": ["um"], "text": ""}]}));
    let rest = heard(&mut app, "done");
    assert!(said(&rest).contains("segui"), "{rest:?}");
    app.ok("call.end", json!({}));
    assert_eq!(app.error("call.say", json!({"path": path, "text": "oi"}))["message"], "não há ligação");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}
