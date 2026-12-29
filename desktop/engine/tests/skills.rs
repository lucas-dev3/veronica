//! The skills, installed, listed and removed as the app does.
mod common;

use common::{put, scratch, App};
use serde_json::{json, Value};

fn manifest(name: &str) -> String {
    format!("---\nname: {name}\ndescription: faz {name}\n---\n\nFaça.\n")
}

fn names(listed: &Value) -> Vec<&str> {
    listed["skills"].as_array().unwrap().iter().map(|s| s["name"].as_str().unwrap()).collect()
}

#[test]
fn uma_skill_de_pasta_e_inspecionada_instalada_listada_e_removida() {
    let root = scratch("skills");
    let from = root.join("fontes/resumo");
    put(&root, "fontes/resumo/SKILL.md", &manifest("resumo"));
    let mut app = App::open(&root);
    assert_eq!(app.ok("skill.list", json!({})), json!({"skills": [], "omitted": 0}));

    let source = from.display().to_string();
    let seen = app.ok("skill.inspect", json!({"source": source}))["skill"].clone();
    assert_eq!(
        (&seen["name"], &seen["description"], &seen["files"], &seen["exists"]),
        (&json!("resumo"), &json!("faz resumo"), &json!(["SKILL.md"]), &json!(false))
    );
    assert_eq!(app.ok("skill.list", json!({}))["skills"], json!([]));
    app.ok("skill.install", json!({"token": seen["token"]}));
    assert_eq!(app.ok("skill.list", json!({}))["skills"], json!([{"name": "resumo", "description": "faz resumo", "problem": ""}]));

    // The same name again is only replaced on request.
    let again = app.ok("skill.inspect", json!({"source": source}))["skill"].clone();
    assert_eq!(again["exists"], true);
    let why = app.error("skill.install", json!({"token": again["token"]}));
    assert!(why["message"].as_str().unwrap().contains("já existe"), "{why}");
    app.ok("skill.install", json!({"token": again["token"], "replace": true}));

    app.ok("skill.remove", json!({"name": "resumo"}));
    assert_eq!(app.ok("skill.list", json!({}))["skills"], json!([]));
    assert!(!root.join("home/skills/resumo").exists());
}

#[test]
fn cada_erro_das_skills_diz_o_motivo() {
    let root = scratch("skills-erros");
    put(&root, "fontes/ruim/SKILL.md", &manifest("Ruim"));
    let mut app = App::open(&root);
    for (source, said) in [
        (root.join("fontes/ruim").display().to_string(), "name precisa"),
        (root.join("nao-ha").display().to_string(), "falta o arquivo SKILL.md"),
        ("relativa/pasta".into(), "pasta do computador ou um link"),
        ("".into(), "pasta do computador ou um link"),
        ("https://exemplo.com/skill".into(), "o link precisa ser https://github.com"),
    ] {
        let why = app.error("skill.inspect", json!({"source": source}));
        assert!(why["message"].as_str().unwrap().contains(said), "{source}: {why}");
    }
    assert!(app.error("skill.install", json!({"token": "ab"}))["message"].as_str().unwrap().contains("não existe mais"));
    assert!(app.error("skill.remove", json!({"name": "nao-ha"}))["message"].as_str().unwrap().contains("não existe"));
}

#[test]
fn a_lista_mostra_o_problema_e_quantas_ficam_fora_do_modelo() {
    let root = scratch("skills-lista");
    for i in 0..102 {
        put(&root, &format!("home/skills/s{i:03}/SKILL.md"), &manifest(&format!("s{i:03}")));
    }
    put(&root, "home/skills/vazia/x", "x");
    let mut app = App::open(&root);
    let listed = app.ok("skill.list", json!({}));
    assert_eq!((names(&listed).len(), listed["omitted"].clone()), (103, json!(2)));
    assert_eq!(listed["skills"][102], json!({"name": "vazia", "description": "", "problem": "falta o arquivo SKILL.md"}));
}
