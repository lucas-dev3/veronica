//! The data goes to veronica.db, read once from the files of Go.
mod common;
use std::fs;

use common::{put, scratch, App};
use serde_json::json;

fn line(role: &str, text: &str) -> String {
    format!("{{\"Role\":\"{role}\",\"Blocks\":[{{\"Text\":\"{text}\",\"ToolUse\":null,\"ToolResult\":null}}],\"at\":\"2026-12-20T09:00:00-03:00\"}}\n")
}

#[test]
fn os_arquivos_sao_lidos_uma_vez_e_ficam_como_estavam() {
    let root = scratch("uma-vez");
    let ana = "name: ana\ninstructions: oi\n";
    put(&root, "home/agents/ana.yaml", ana);
    put(&root, "home/sessions/ana.jsonl", &line("user", "antiga"));
    let mut app = App::open(&root);
    assert_eq!(app.paths(), ["ana", "veronica"]);
    assert_eq!(app.talk("ana"), ["user: antiga"]);
    drop(app);
    assert!(root.join("home/veronica.db").is_file());
    assert_eq!(fs::read_to_string(root.join("home/agents/ana.yaml")).unwrap(), ana);

    put(&root, "home/agents/bia.yaml", "name: bia\n");
    put(&root, "home/sessions/ana.jsonl", &line("user", "outra"));
    fs::remove_file(root.join("home/agents/ana.yaml")).unwrap();
    let mut app = App::open(&root);
    assert_eq!(app.paths(), ["ana", "veronica"]);
    assert_eq!(app.talk("ana"), ["user: antiga"]);
}

#[test]
fn o_ilegivel_aparece_e_entra_quando_for_corrigido() {
    let root = scratch("ilegivel");
    put(&root, "home/agents/ana.yaml", "name: outro\n");
    put(&root, "home/providers.yaml", ": quebrado [");
    let mut app = App::open(&root);
    assert_eq!(app.paths(), ["veronica"]);
    assert!(app.problems().contains("ana.yaml"), "{}", app.problems());
    assert!(app.error("account.add", json!({"id": "c", "kind": "claude-code", "label": "c"}))["message"].as_str().unwrap().contains("providers.yaml"));
    put(&root, "home/agents/ana.yaml", "name: ana\n");
    put(&root, "home/providers.yaml", "accounts:\n- id: velha\n  kind: claude-code\n  label: Velha\n");
    app.ok("list", json!({}));
    assert_eq!(app.paths(), ["ana", "veronica"]);
    assert_eq!(app.ok("account.list", json!({}))[0]["id"], "velha");
}

#[test]
fn as_anteriores_e_a_pergunta_vem_dos_arquivos() {
    let root = scratch("anteriores");
    put(&root, "home/agents/esp/_space.yaml", "description: d\n");
    put(&root, "home/agents/esp/ana.yaml", "name: ana\n");
    let mark = "{\"Role\":\"arquivo\",\"Blocks\":[],\"at\":\"2026-12-19T09:00:00-03:00\"}\n";
    put(&root, "home/sessions/esp/ana.antigas.log", &format!("{mark}{}", line("user", "velha")));
    put(&root, "home/sessions/esp/ana.pergunta.json", r#"{"questions":[{"question":"Qual?","options":[{"label":"um"},{"label":"dois"}]}],"at":""}"#);
    let mut app = App::open(&root);
    app.ok("open", json!({"path": "esp/ana"}));
    assert_eq!(app.seen["conversation"]["state"], "esperando você");
    let past = app.ok("archive.list", json!({"path": "esp/ana"}));
    assert_eq!(past[0]["preview"], "velha");
    let lines = app.ok("archive.read", json!({"path": "esp/ana", "id": past[0]["id"]}));
    assert_eq!(lines[0]["text"], "velha");
    app.ok("stop", json!({"path": "esp/ana"}));
    app.ok("conversation.clear", json!({"path": "esp/ana"}));
    drop(app);
    let mut app = App::open(&root);
    app.ok("open", json!({"path": "esp/ana"}));
    assert_eq!(app.seen["conversation"]["state"], "parado");
}

#[test]
fn a_mensagem_que_ficou_na_fila_aparece() {
    let root = scratch("fila");
    put(&root, "home/agents/ana.yaml", "name: ana\n");
    drop(App::open(&root));
    let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
    db.execute("insert into queue (agent, text) values ('ana', 'ficou')", []).unwrap();
    drop(db);
    let mut app = App::open(&root);
    assert_eq!(app.talk("ana"), ["user: ficou"]);
}

#[test]
fn o_banco_na_versao_13_ganha_a_tabela_dos_apps_sem_perder_dados() {
    let root = scratch("versao-11");
    put(&root, "home/agents/ana.yaml", "name: ana\n");
    put(&root, "home/sessions/ana.jsonl", &line("user", "antiga"));
    drop(App::open(&root));
    let file = root.join("home/veronica.db");
    let db = rusqlite::Connection::open(&file).unwrap();
    db.execute_batch("drop table if exists apps; insert or replace into meta values ('schema', '13')").unwrap();
    drop(db);

    let mut app = App::open(&root);
    assert_eq!(app.talk("ana"), ["user: antiga"]);
    drop(app);
    let db = rusqlite::Connection::open(&file).unwrap();
    db.execute("insert into apps (id, record) values ('linear', '{}')", []).unwrap();
    let record: String = db.query_row("select record from apps where id = 'linear'", [], |r| r.get(0)).unwrap();
    assert_eq!(record, "{}");
    let version: String = db.query_row("select value from meta where key = 'schema'", [], |r| r.get(0)).unwrap();
    assert_eq!(version, "25");
}

#[test]
fn o_banco_na_versao_15_ganha_as_tabelas_do_consumo() {
    let root = scratch("versao-15");
    put(&root, "home/agents/ana.yaml", "name: ana\n");
    drop(App::open(&root));
    let file = root.join("home/veronica.db");
    let db = rusqlite::Connection::open(&file).unwrap();
    db.execute_batch("drop table spend; drop table limits; insert or replace into meta values ('schema', '15')").unwrap();
    drop(db);
    drop(App::open(&root));
    let db = rusqlite::Connection::open(&file).unwrap();
    let found: i64 = db.query_row("select count(*) from sqlite_master where name in ('spend', 'limits', 'apps')", [], |r| r.get(0)).unwrap();
    assert_eq!(found, 3);
}

#[test]
fn o_banco_na_versao_22_ganha_as_tabelas_dos_workflows_sem_perder_as_contas_dos_apps() {
    let root = scratch("versao-22");
    put(&root, "home/agents/ana.yaml", "name: ana\n");
    drop(App::open(&root));
    let file = root.join("home/veronica.db");
    let db = rusqlite::Connection::open(&file).unwrap();
    db.execute_batch(
        "drop table workflows; drop table workflow_runs; drop table workflow_steps;
         insert into app_accounts values ('a', 'linear', 'Pessoal', 0); insert or replace into meta values ('schema', '22')",
    )
    .unwrap();
    drop(db);
    drop(App::open(&root));
    let db = rusqlite::Connection::open(&file).unwrap();
    let found: i64 = db.query_row("select count(*) from sqlite_master where name in ('workflows', 'workflow_runs', 'workflow_steps', 'workflow_runs_due')", [], |r| r.get(0)).unwrap();
    assert_eq!(found, 4);
    let kept: i64 = db.query_row("select count(*) from app_accounts where id = 'a'", [], |r| r.get(0)).unwrap();
    assert_eq!(kept, 1);
}
