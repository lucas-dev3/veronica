//! The kanban, spoken to as the app and the agents do.
mod common;
use common::{put, scratch, App};
use serde_json::{json, Value};

const ACCOUNT: &str = "accounts:\n- id: claude\n  kind: claude-code\n  label: Claude\n";

fn start(name: &str) -> App {
    let root = scratch(name);
    put(&root, "home/providers.yaml", ACCOUNT);
    App::open(&root)
}

fn database(app: &App) -> rusqlite::Connection {
    rusqlite::Connection::open(app.root.join("home/veronica.db")).unwrap()
}

fn create_agent(app: &mut App, space: &str, name: &str) {
    app.ok("agent.create", json!({"agent": {"name": name, "space": space, "instructions": "Ajude.", "backend": "claude-code",
        "provider": "claude", "model": "claude-sonnet-5-5", "tools": ["shell"]}}));
}

#[test]
fn o_responsavel_segue_o_agente_e_some_com_o_apagado() {
    let mut app = start("quadro-responsavel");
    app.ok("space.create", json!({"name": "time"}));
    app.ok("space.create", json!({"name": "outro"}));
    create_agent(&mut app, "time", "ana");
    create_agent(&mut app, "time", "bia");
    for (id, agent) in [("um", "time/ana"), ("dois", "time/bia")] {
        database(&app)
            .execute("insert into cards values (?1, 'q', 's', 0, ?1, '', 0, '', '[]', ?2, 0, ?2, '', ?2, '')", [id, agent])
            .unwrap();
    }
    let of = |app: &App, card: &str| -> (String, String, String) {
        database(app)
            .query_row("select assignee, created_by, updated_by from cards where id = ?1", [card], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
            .unwrap()
    };
    let all = |path: &str| (path.to_string(), path.to_string(), path.to_string());

    app.ok("agent.update", json!({"path": "time/ana", "agent": {"name": "nina"}}));
    assert_eq!(of(&app, "um"), all("time/nina"));
    app.ok("agent.update", json!({"path": "time/nina", "agent": {"space": "outro"}}));
    assert_eq!(of(&app, "um"), all("outro/nina"));
    app.ok("space.update", json!({"path": "outro", "new_path": "novo"}));
    assert_eq!(of(&app, "um"), all("novo/nina"));
    assert_eq!(of(&app, "dois"), all("time/bia"));

    app.ok("agent.delete", json!({"path": "novo/nina"}));
    // Nobody answers for it; who made it is still told.
    assert_eq!(of(&app, "um"), (String::new(), "novo/nina".into(), "novo/nina".into()));
    assert_eq!(of(&app, "dois"), all("time/bia"));
}

fn id(value: &Value) -> String {
    value["id"].as_str().unwrap_or_else(|| panic!("no id in {value}")).to_string()
}

/// A board called "Site", open: its id and the ids of its statuses.
fn open_board(app: &mut App) -> (String, Vec<String>) {
    let board = id(&app.ok("board.create", json!({"name": "Site"})));
    app.ok("board.open", json!({"id": board}));
    let statuses = app.seen["board"]["statuses"].as_array().unwrap().iter().map(id).collect();
    (board, statuses)
}

/// "status title" of the cards of the open board, in the order sent.
fn shown(app: &App) -> Vec<String> {
    let board = &app.seen["board"];
    let name = |status: &Value| board["statuses"].as_array().unwrap().iter().find(|s| s["id"] == *status).unwrap()["name"].as_str().unwrap().to_string();
    board["cards"].as_array().unwrap().iter().map(|c| format!("{} {}", name(&c["status"]), c["title"].as_str().unwrap())).collect()
}

fn names(app: &App) -> Vec<String> {
    app.seen["board"]["statuses"].as_array().unwrap().iter().map(|s| s["name"].as_str().unwrap().to_string()).collect()
}

#[test]
fn os_comandos_mandam_o_retrato_depois_de_cada_mudanca() {
    let mut app = start("quadro-comandos");
    // Nothing to say until there is a board.
    assert!(!app.seen.contains_key("boards"));
    let (board, statuses) = open_board(&mut app);
    assert_eq!(app.seen["boards"], json!({"type": "boards", "boards": [{"id": board, "name": "Site", "cards": 0}]}));
    assert_eq!((app.seen["board"]["id"].as_str(), app.seen["board"]["name"].as_str()), (Some(board.as_str()), Some("Site")));
    assert_eq!(app.seen["board"]["statuses"][2], json!({"id": statuses[2], "name": "Feito", "done": true}));
    assert_eq!(app.seen["board"]["cards"], json!([]));

    let one = id(&app.ok("card.create", json!({"status": statuses[0], "title": "um"})));
    let two = id(&app.ok("card.create", json!({"status": statuses[0], "title": "dois"})));
    assert_eq!(shown(&app), ["A fazer um", "A fazer dois"]);
    assert_eq!(app.seen["boards"]["boards"][0]["cards"], 2);

    app.ok("card.update", json!({"id": one, "description": "longa", "priority": 2, "tags": ["web"]}));
    let card = app.seen["board"]["cards"][0].clone();
    let at = card["updated"].as_str().unwrap();
    // The description goes apart, to keep what is sent small.
    assert_eq!(
        card,
        json!({"id": one, "status": statuses[0], "title": "um", "priority": 2, "due": "", "tags": ["web"], "assignee": "", "hasDescription": true, "excerpt": card["excerpt"],
            "createdBy": "@user", "created": card["created"], "updatedBy": "@user", "updated": at})
    );
    assert_eq!(app.seen["board"]["cards"][1]["hasDescription"], false);
    assert_eq!(app.ok("card.get", json!({"id": one}))["description"], "longa");

    app.ok("card.move", json!({"id": two, "status": statuses[0], "index": 0}));
    assert_eq!(shown(&app), ["A fazer dois", "A fazer um"]);
    app.ok("card.move", json!({"id": one, "status": statuses[2]}));
    assert_eq!(shown(&app), ["A fazer dois", "Feito um"]);

    app.ok("status.add", json!({"board": board, "name": "Revisão"}));
    let review = id(&app.seen["board"]["statuses"][3]);
    app.ok("status.update", json!({"id": review, "name": "Publicado", "done": true}));
    app.ok("status.move", json!({"id": review, "index": 0}));
    assert_eq!(names(&app), ["Publicado", "A fazer", "Fazendo", "Feito"]);
    app.ok("status.delete", json!({"id": statuses[0], "moveTo": review}));
    assert_eq!(names(&app), ["Publicado", "Fazendo", "Feito"]);
    assert_eq!(shown(&app), ["Publicado dois", "Feito um"]);

    app.ok("card.delete", json!({"id": two}));
    assert_eq!(shown(&app), ["Feito um"]);
    app.ok("board.rename", json!({"id": board, "name": "Loja"}));
    assert_eq!((app.seen["board"]["name"].as_str(), app.seen["boards"]["boards"][0]["name"].as_str()), (Some("Loja"), Some("Loja")));
    app.ok("board.delete", json!({"id": board}));
    assert_eq!(app.seen["boards"]["boards"], json!([]));
    assert_eq!(app.error("board.open", json!({"id": board}))["message"], "o quadro não existe mais");
}

#[test]
fn o_quadro_continua_igual_depois_de_fechar_e_abrir() {
    let mut app = start("quadro-reabrir");
    let (board, statuses) = open_board(&mut app);
    for title in ["a", "b", "c"] {
        app.ok("card.create", json!({"status": statuses[0], "title": title}));
    }
    let c = id(&app.seen["board"]["cards"][2]);
    app.ok("card.move", json!({"id": c, "status": statuses[1], "index": 0}));
    let before = app.seen["board"].clone();
    let root = app.root.clone();
    drop(app);
    let mut app = App::open(&root);
    assert_eq!(app.seen["boards"]["boards"], json!([{"id": board, "name": "Site", "cards": 3}]));
    app.ok("board.open", json!({"id": board}));
    assert_eq!(app.seen["board"], before);
    assert_eq!(shown(&app), ["A fazer a", "A fazer b", "Fazendo c"]);
}

#[test]
fn o_retrato_so_e_relido_quando_o_quadro_muda_e_para_de_ir_quando_fechado() {
    let mut app = start("quadro-revisao");
    let (board, statuses) = open_board(&mut app);
    app.ok("card.create", json!({"status": statuses[0], "title": "um"}));
    // A change that no command made is not looked for.
    database(&app).execute("update cards set title = 'por fora'", []).unwrap();
    app.seen.remove("board");
    app.ok("list", json!({}));
    assert!(!app.seen.contains_key("board"));
    app.ok("board.open", json!({"id": board}));
    assert_eq!(shown(&app), ["A fazer por fora"]);

    app.ok("board.close", json!({"id": board}));
    app.seen.remove("board");
    app.ok("card.create", json!({"status": statuses[0], "title": "dois"}));
    assert!(!app.seen.contains_key("board"));
    assert_eq!(app.seen["boards"]["boards"][0]["cards"], 2);
}

#[test]
fn a_falha_do_banco_devolve_o_erro_e_nao_muda_o_retrato() {
    let mut app = start("quadro-falha");
    let (_, statuses) = open_board(&mut app);
    let one = id(&app.ok("card.create", json!({"status": statuses[0], "title": "um"})));
    let before = app.seen["board"].clone();
    database(&app).execute_batch("create trigger fica before update on cards begin select raise(abort, 'quebrou'); end").unwrap();
    for (method, params) in [("card.update", json!({"id": one, "title": "dois"})), ("card.move", json!({"id": one, "status": statuses[1]}))] {
        let error = app.error(method, params);
        assert!(error["message"].as_str().unwrap().contains("quebrou"), "{error}");
        assert_eq!(app.seen["board"], before, "{method}");
    }
}

#[test]
fn a_recusa_manda_o_quadro_de_novo() {
    let mut app = start("quadro-recusa");
    let (_, statuses) = open_board(&mut app);
    let one = id(&app.ok("card.create", json!({"status": statuses[0], "title": "um"})));
    app.ok("card.delete", json!({"id": one}));
    for (method, params, why) in [
        ("card.update", json!({"id": one, "title": "x"}), "o cartão não existe mais"),
        ("card.move", json!({"id": one, "status": statuses[1]}), "o cartão não existe mais"),
        ("card.create", json!({"status": "apagado", "title": "x"}), "o status não existe mais"),
    ] {
        app.seen.remove("board");
        assert_eq!(app.error(method, params)["message"], why);
        assert_eq!(app.seen["board"]["cards"], json!([]), "{method}");
    }
}

#[test]
fn o_retrato_mostra_o_responsavel_com_o_nome_novo() {
    let mut app = start("quadro-renomeado");
    create_agent(&mut app, "", "ana");
    let (_, statuses) = open_board(&mut app);
    app.ok("card.create", json!({"status": statuses[0], "title": "um", "assignee": "ana"}));
    app.ok("agent.update", json!({"path": "ana", "agent": {"name": "nina"}}));
    assert_eq!(app.seen["board"]["cards"][0]["assignee"], "nina");
    app.ok("agent.delete", json!({"path": "nina"}));
    assert_eq!(app.seen["board"]["cards"][0]["assignee"], "");
}

#[test]
fn o_anexo_de_dez_megas_passa_pelo_canal_do_motor() {
    let mut app = start("quadro-anexo-grande");
    let (_, statuses) = open_board(&mut app);
    let one = id(&app.ok("card.create", json!({"status": statuses[0], "title": "um"})));
    // 10 MB of zeros, in base64.
    let data = format!("{}AA==", "AAAA".repeat((10 << 20) / 3));
    let kept = id(&app.ok("attachment.add", json!({"card": one, "name": "g.bin", "data": data})));
    assert_eq!(app.seen["board"]["cards"][0]["attachmentCount"], 1);
    assert_eq!(app.ok("card.get", json!({"id": one}))["attachments"][0]["size"], 10 << 20);
    assert_eq!(app.ok("attachment.get", json!({"id": kept}))["data"].as_str().map(str::len), Some(data.len()));
    let big = "A".repeat(5 << 20);
    assert_eq!(app.error("comment.add", json!({"card": one, "text": big}))["message"], "pedido grande demais (limite de 4 MB)");
}
