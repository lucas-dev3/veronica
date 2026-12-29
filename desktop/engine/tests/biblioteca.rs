//! The library, written and read as the app does.
mod common;

use common::{put, scratch, App};
use serde_json::json;

#[test]
fn o_que_o_app_grava_continua_la_depois_de_reabrir() {
    let root = scratch("biblioteca");
    let mut app = App::open(&root);
    assert_eq!(app.ok("library.list", json!({})), json!({"libraries": []}));
    let listed = app.ok("library.create", json!({"name": "Produto"}));
    assert_eq!((&listed["libraries"][0]["name"], &listed["libraries"][0]["linked"], &listed["libraries"][0]["available"]), (&json!("Produto"), &json!(false), &json!(true)));
    app.ok("library.folder", json!({"name": "Produto", "path": "api"}));
    let saved = app.ok("library.save", json!({"name": "Produto", "path": "api/rotas.md", "text": "# Rotas"}));
    drop(app);
    let mut app = App::open(&root);
    assert_eq!(app.ok("library.tree", json!({"name": "Produto"})), json!({"folders": ["api"], "documents": ["api/rotas.md"], "omitted": 0}));
    assert_eq!(app.ok("library.read", json!({"name": "Produto", "path": "api/rotas.md"})), json!({"text": "# Rotas", "version": saved["version"]}));
    let next = app.ok("library.save", json!({"name": "Produto", "path": "api/rotas.md", "text": "novo", "version": saved["version"]}));
    assert_ne!(next["version"], saved["version"]);
    app.ok("library.rename", json!({"name": "Produto", "from": "api/rotas.md", "to": "rotas.md"}));
    app.ok("library.delete", json!({"name": "Produto", "path": "api"}));
    assert_eq!(app.ok("library.tree", json!({"name": "Produto"})), json!({"folders": [], "documents": ["rotas.md"], "omitted": 0}));
    assert_eq!(app.ok("library.remove", json!({"name": "Produto"})), json!({"libraries": []}));
}

#[test]
fn cada_comando_diz_o_que_nao_deu() {
    let root = scratch("biblioteca-erros");
    put(&root, "docs/a.md", "a");
    let mut app = App::open(&root);
    let docs = root.join("docs").display().to_string();
    app.ok("library.create", json!({"name": "Docs", "folder": docs}));
    let said = |app: &mut App, method: &str, params| app.error(method, params)["message"].as_str().unwrap().to_string();
    for (method, params, why) in [
        ("library.create", json!({"name": "docs"}), "já existe"),
        ("library.remove", json!({"name": "Nada"}), "não existe"),
        ("library.tree", json!({"name": "Nada"}), "não existe"),
        ("library.read", json!({"name": "Docs", "path": "b.md"}), "não existe"),
        ("library.save", json!({"name": "Docs", "path": "a.md", "text": "x"}), "já existe"),
        ("library.save", json!({"name": "Docs", "path": "a.md", "text": "x", "version": "velha"}), "mudou"),
        ("library.save", json!({"name": "Docs", "path": "b.md"}), "texto"),
        ("library.folder", json!({"name": "Docs", "path": "../fora"}), "caminho"),
        ("library.rename", json!({"name": "Docs", "from": "nada.md", "to": "b.md"}), "não existe"),
        ("library.delete", json!({"name": "Docs", "path": "nada.md"}), "não existe"),
        ("library.outra", json!({}), "desconhecido"),
    ] {
        let message = said(&mut app, method, params);
        assert!(message.contains(why), "{method}: {message}");
    }
    assert_eq!(std::fs::read_to_string(root.join("docs/a.md")).unwrap(), "a");
}
