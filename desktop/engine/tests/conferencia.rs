//! The finish check, seen from what claude was started with.
#![cfg(unix)]
mod common;

use std::fs;

use common::{team, App};
use serde_json::{json, Value};

#[test]
fn a_conferencia_de_termino_usa_o_haiku_e_nao_o_modelo_do_agente() {
    let root = team("conferencia-barata");
    let file = root.join("home/agents/esp/ana.yaml");
    let agent = fs::read_to_string(&file).unwrap() + "model: claude-opus-5-6\n";
    fs::write(file, agent).unwrap();
    let mut app = App::open_fake(&root);
    app.ok("send", json!({"path": "esp/ana", "text": "três itens"}));

    let log = root.join("bin/conferencias.jsonl");
    app.until("conferência", |_| fs::read_to_string(&log).is_ok_and(|l| l.ends_with('\n')));
    let asked: Value = serde_json::from_str(fs::read_to_string(&log).unwrap().lines().next().unwrap()).unwrap();
    let args: Vec<&str> = asked["args"].as_array().unwrap().iter().filter_map(Value::as_str).collect();
    let model = args.iter().position(|a| *a == "--model").map(|i| args[i + 1]);
    assert_eq!(model, Some("haiku"), "{args:?}");
}
