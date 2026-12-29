//! The voice methods, spoken as the app does.
use std::sync::mpsc::{self, Receiver};
use std::time::Duration;

use serde_json::{json, Value};
use veronica_engine::{Engine, Tools};

fn start(name: &str) -> (Engine, Receiver<String>, std::path::PathBuf) {
    let root = std::env::temp_dir().join(format!("veronica-voice-methods-{}-{name}", std::process::id()));
    let _ = std::fs::remove_dir_all(&root);
    std::fs::create_dir_all(&root).unwrap();
    let mut tools = Tools::from_env();
    tools.voice = veronica_engine::voice::Voice::at(root.join("voz"));
    // Nothing is downloaded from the internet in a test.
    for model in &mut tools.voice.models {
        model.remote.url = "nada://sem-servidor".into();
    }
    tools.voice.program.url = "nada://sem-servidor".into();
    let (say, lines) = mpsc::channel();
    let engine = Engine::start_with(root.join("home"), "t".into(), tools, move |l| {
        let _ = say.send(l);
    });
    (engine, lines, root)
}

fn call(engine: &Engine, lines: &Receiver<String>, method: &str, params: Value) -> Value {
    engine.send(json!({"id": 7, "method": method, "params": params}).to_string());
    loop {
        let line: Value = serde_json::from_str(&lines.recv_timeout(Duration::from_secs(20)).expect("sem resposta")).unwrap();
        if line["type"] == "response" && line["id"] == 7 {
            return line;
        }
    }
}

#[test]
fn os_metodos_da_voz_respondem() {
    let (engine, lines, root) = start("metodos");
    let status = call(&engine, &lines, "voice.status", json!({}));
    let models = status["result"]["models"].as_array().unwrap();
    assert_eq!(models.len(), 4);
    assert_eq!(models[1], json!({"id": "base", "size": 147_951_465, "downloaded": false, "selected": false}));
    assert_eq!(call(&engine, &lines, "voice.prepare", json!({}))["result"], status["result"]);
    let refused = call(&engine, &lines, "voice.select", json!({"model": "base"}));
    assert_eq!(refused["error"]["message"], "baixe o modelo antes de escolher");
    assert_eq!(call(&engine, &lines, "voice.remove", json!({"model": "x"}))["error"]["message"], "modelo desconhecido");
    assert!(call(&engine, &lines, "voice.cancel", json!({"what": "install"}))["error"].is_null());
    let wav = "UklGRiQAAABXQVZF".to_string() + &"A".repeat(44);
    let none = call(&engine, &lines, "voice.transcribe", json!({ "data": wav }));
    assert!(none["error"]["message"].as_str().unwrap().contains("baixe um modelo"), "{none}");
    let failed = call(&engine, &lines, "voice.install", json!({"model": "base"}));
    assert!(failed["error"]["message"].as_str().unwrap().contains("o download falhou"), "{failed}");
    drop(engine);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn o_download_avisa_o_progresso_e_o_cancelamento_o_encerra() {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!("http://{}/programa", listener.local_addr().unwrap());
    // Sends half of it and stalls.
    std::thread::spawn(move || {
        use std::io::{Read, Write};
        let (mut peer, _) = listener.accept().unwrap();
        let _ = peer.read(&mut [0; 1024]);
        let _ = peer.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2000\r\n\r\n");
        let _ = peer.write_all(&[0; 1000]);
        std::thread::sleep(Duration::from_secs(60));
    });
    let root = std::env::temp_dir().join(format!("veronica-voice-methods-{}-progresso", std::process::id()));
    let _ = std::fs::remove_dir_all(&root);
    std::fs::create_dir_all(&root).unwrap();
    let mut tools = Tools::from_env();
    tools.voice = veronica_engine::voice::Voice::at(root.join("voz"));
    tools.voice.program.url = url;
    tools.voice.program.size = 2000;
    tools.voice.models[1].remote.size = 0;
    let (say, lines) = mpsc::channel();
    let engine = Engine::start_with(root.join("home"), "t".into(), tools, move |l| {
        let _ = say.send(l);
    });
    engine.send(json!({"id": 1, "method": "voice.install", "params": {"model": "base"}}).to_string());
    let next = || -> Value { serde_json::from_str(&lines.recv_timeout(Duration::from_secs(20)).expect("sem resposta")).unwrap() };
    let progress = std::iter::from_fn(|| Some(next())).find(|l| l["type"] == "voice").unwrap();
    assert_eq!((progress["model"].as_str(), progress["percent"].as_u64().is_some_and(|p| p <= 50)), (Some("base"), true));
    engine.send(json!({"id": 2, "method": "voice.cancel", "params": {"what": "install"}}).to_string());
    let done = std::iter::from_fn(|| Some(next())).find(|l| l["type"] == "response" && l["id"] == 1).unwrap();
    assert_eq!(done["error"]["message"], "cancelado");
    drop(engine);
    let _ = std::fs::remove_dir_all(root);
}
