//! Making and changing agents and spaces from the app.
mod common;
use common::{put, scratch, App};
use serde_json::{json, Value};

const ACCOUNT: &str = "accounts:\n- id: claude\n  kind: claude-code\n  label: Claude\n";

fn start(name: &str) -> App {
    let root = scratch(name);
    put(&root, "home/providers.yaml", ACCOUNT);
    App::open(&root)
}

fn agent(name: &str) -> Value {
    json!({"name": name, "space": "", "instructions": "Ajude.", "backend": "claude-code", "provider": "claude",
        "model": "claude-sonnet-5-5", "effort": "", "tools": ["shell"], "workdir": "", "mcp": null,
        "falaComAgentes": null, "confereTermino": null})
}

fn fields(error: &Value) -> Vec<&str> {
    error["fields"].as_array().into_iter().flatten().filter_map(|f| f["field"].as_str()).collect()
}

#[test]
fn criar_um_agente_e_um_espaco() {
    let mut app = start("criar");
    app.ok("space.create", json!({"name": "time", "description": "Meu time"}));
    let mut ana = agent("ana");
    ana["space"] = "time".into();
    app.ok("agent.create", json!({"agent": ana}));
    assert_eq!(app.paths(), ["time/ana", "veronica"]);
    assert_eq!(app.seen["agents"]["spaces"][0]["description"], "Meu time");
    let saved = app.ok("agent.get", json!({"path": "time/ana"}));
    assert_eq!((saved["instructions"].as_str(), saved["tools"][0].as_str()), (Some("Ajude."), Some("shell")));
    let root = app.root.clone();
    drop(app);
    assert_eq!(App::open(&root).paths(), ["time/ana", "veronica"]);
}

#[test]
fn o_formulario_oferece_as_ferramentas() {
    let form = start("form").ok("form", json!({}));
    assert_eq!(form["tools"], json!(["read_file", "write_file", "edit_file", "shell", "fetch_url"]));
}

#[test]
fn o_erro_diz_o_campo() {
    let mut app = start("erros");
    app.ok("agent.create", json!({"agent": agent("ana")}));
    let again = app.error("agent.create", json!({"agent": agent("ana")}));
    assert_eq!(fields(&again), ["name"]);
    let mut bad = agent("Nome Ruim");
    bad["instructions"] = "  ".into();
    bad["space"] = "nada".into();
    assert_eq!(fields(&app.error("agent.create", json!({"agent": bad}))), ["name", "instructions"]);
    let mut bad = agent("bia");
    bad["space"] = "nada".into();
    bad["responsabilidade"] = "a\nb".into();
    bad["tools"] = json!(["voar"]);
    bad["provider"] = "outra".into();
    bad["effort"] = "muito".into();
    assert_eq!(fields(&app.error("agent.create", json!({"agent": bad}))), ["space", "responsabilidade", "provider", "effort", "tools"]);
    assert_eq!(fields(&app.error("agent.create", json!({"agent": agent("veronica")}))), ["name"]);
    app.ok("space.create", json!({"name": "time", "description": ""}));
    assert_eq!(fields(&app.error("space.create", json!({"name": "time", "description": ""}))), ["name"]);
    assert_eq!(fields(&app.error("space.create", json!({"name": "a/b", "description": ""}))), ["name"]);
}

#[test]
fn salvar_mantem_o_que_o_beta_nao_usa() {
    let root = scratch("manter");
    put(&root, "home/providers.yaml", ACCOUNT);
    put(&root, "home/agents/ana.yaml", "name: ana\ninstructions: i\nbackend: claude-code\nprovider: claude\ntools: [shell, send_message]\nmcp: [jira]\nflows: [x]\ngerencia_agentes: true\n");
    let mut app = App::open(&root);
    app.ok("agent.update", json!({"path": "ana", "agent": {"description": "nova", "tools": ["shell", "send_message", "read_file"]}}));
    let got = app.ok("agent.get", json!({"path": "ana"}));
    assert_eq!((got["description"].as_str(), got["mcp"][0].as_str(), got["gerenciaAgentes"].as_bool()), (Some("nova"), Some("jira"), Some(true)));
    assert_eq!(got["tools"], json!(["shell", "send_message", "read_file"]));
    let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
    let saved: String = db.query_row("select definition from agents where path = 'ana'", [], |r| r.get(0)).unwrap();
    assert!(saved.contains("flows"), "{saved}");
}

#[test]
fn mover_leva_a_conversa() {
    let root = scratch("mover");
    put(&root, "home/providers.yaml", ACCOUNT);
    put(&root, "home/agents/ana.yaml", "name: ana\ninstructions: i\n");
    put(&root, "home/agents/time/_space.yaml", "description: t\n");
    put(&root, "home/sessions/ana.jsonl", "{\"Role\":\"user\",\"Blocks\":[{\"Text\":\"minha\"}]}\n");
    put(&root, "home/sessions/time/ana.jsonl", "{\"Role\":\"user\",\"Blocks\":[{\"Text\":\"de quem saiu\"}]}\n");
    let mut app = App::open(&root);
    let moved = app.ok("agent.update", json!({"path": "ana", "agent": {"space": "time"}}));
    assert_eq!(moved["path"], "time/ana");
    assert_eq!(app.paths(), ["time/ana", "veronica"]);
    assert_eq!(app.talk("time/ana"), ["user: minha"]);
    assert_eq!(app.ok("archive.list", json!({"path": "time/ana"}))[0]["preview"], "de quem saiu");
}

#[test]
fn duplicar_e_apagar() {
    let mut app = start("apagar");
    app.ok("agent.create", json!({"agent": agent("ana")}));
    assert_eq!(app.ok("agent.duplicate", json!({"path": "ana"}))["path"], "ana-copia");
    assert_eq!(app.ok("agent.duplicate", json!({"path": "ana"}))["path"], "ana-copia-2");
    app.ok("agent.delete", json!({"path": "ana-copia", "history": false}));
    assert_eq!(app.paths(), ["ana", "ana-copia-2", "veronica"]);
    for method in ["agent.delete", "agent.duplicate"] {
        app.error(method, json!({"path": "nada"}));
    }
    app.error("agent.delete", json!({"path": "veronica"}));
    app.error("agent.update", json!({"path": "veronica", "agent": {"description": "x"}}));
}

#[test]
fn apagar_com_historico_nao_deixa_a_conversa() {
    let root = scratch("historico");
    put(&root, "home/agents/ana.yaml", "name: ana\n");
    put(&root, "home/agents/bia.yaml", "name: bia\n");
    let said = "{\"Role\":\"user\",\"Blocks\":[{\"Text\":\"segredo\"}]}\n";
    put(&root, "home/sessions/ana.jsonl", said);
    put(&root, "home/sessions/bia.jsonl", said);
    let mut app = App::open(&root);
    app.ok("agent.delete", json!({"path": "ana", "history": true}));
    app.ok("agent.delete", json!({"path": "bia", "history": false}));
    assert!(!root.join("home/sessions/ana.jsonl").exists());
    let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
    let count = |agent: &str| db.query_row("select count(*) from conversations where agent = ?1", [agent], |r| r.get::<_, i64>(0)).unwrap();
    assert_eq!((count("ana"), count("bia")), (0, 1));
}

#[test]
fn editar_e_apagar_um_espaco_pela_tela() {
    let mut app = start("espaco-tela");
    app.ok("space.create", json!({"name": "time", "description": "Meu time"}));
    let mut ana = agent("ana");
    ana["space"] = "time".into();
    app.ok("agent.create", json!({"agent": ana}));
    app.ok("space.update", json!({"path": "time", "new_path": "loja", "description": "A loja", "context": "Vendemos pão.", "workdir": ""}));
    assert_eq!(app.paths(), ["loja/ana", "veronica"]);
    let space = app.ok("space.get", json!({"path": "loja"}));
    assert_eq!((space["description"].as_str(), space["context"].as_str()), (Some("A loja"), Some("Vendemos pão.")));
    assert!(app.error("space.delete", json!({"path": "loja"}))["message"].as_str().unwrap().contains("vazio"));
    app.ok("agent.delete", json!({"path": "loja/ana"}));
    app.ok("space.delete", json!({"path": "loja"}));
    assert_eq!(app.seen["agents"]["spaces"], json!([]));
}

#[test]
fn editar_e_apagar_um_grupo_pela_tela() {
    let mut app = start("grupo-tela");
    app.ok("agent.create", json!({"agent": agent("ana")}));
    app.ok("channel.create", json!({"channel": {"name": "obra", "members": ["ana"], "instructions": "Seja breve."}}));
    let group = app.ok("channel.get", json!({"name": "obra"}));
    assert_eq!(group["instructions"], "Seja breve.");
    app.ok("channel.update", json!({"channel": {"name": "obra", "description": "a obra", "members": ["ana"], "lead": "ana", "instructions": ""}}));
    assert_eq!(app.seen["agents"]["channels"][0]["description"], "a obra");
    assert_eq!(app.ok("channel.get", json!({"name": "obra"}))["instructions"], "");
    app.ok("channel.delete", json!({"name": "obra"}));
    assert_eq!(app.seen["agents"]["channels"], json!([]));
    assert!(app.error("channel.get", json!({"name": "obra"}))["message"].as_str().unwrap().contains("desconhecido"));
}

#[test]
fn mudar_so_a_permissao_ou_a_pasta_nao_mexe_no_resto() {
    let mut app = start("parcial");
    app.ok("agent.create", json!({"agent": agent("ana")}));
    app.ok("agent.update", json!({"path": "ana", "agent": {"permissoes": "liberado"}}));
    app.ok("agent.update", json!({"path": "ana", "agent": {"workdir": "/tmp"}}));
    let saved = app.ok("agent.get", json!({"path": "ana"}));
    assert_eq!((saved["permissoes"].as_str(), saved["workdir"].as_str(), saved["instructions"].as_str()), (Some("liberado"), Some("/tmp"), Some("Ajude.")));
    app.ok("agent.update", json!({"path": "ana", "agent": {"permissoes": ""}}));
    assert_eq!(app.ok("agent.get", json!({"path": "ana"}))["permissoes"], "");
}

#[test]
fn marcar_apps_no_agente_guarda_tambem_o_que_nao_e_do_catalogo() {
    let mut app = start("apps");
    let mut ana = agent("ana");
    ana["mcp"] = json!(["linear", "grafana"]);
    app.ok("agent.create", json!({"agent": ana}));
    app.ok("agent.update", json!({"path": "ana", "agent": {"description": "outra"}}));
    assert_eq!(app.ok("agent.get", json!({"path": "ana"}))["mcp"], json!(["linear", "grafana"]));
    app.ok("agent.update", json!({"path": "ana", "agent": {"mcp": []}}));
    assert_eq!(app.ok("agent.get", json!({"path": "ana"}))["mcp"], Value::Null);
}
