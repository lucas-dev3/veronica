//! Os workflows, pedidos como a tela pede.
#![cfg(unix)]
mod common;
use common::{scratch, team, App};
use serde_json::{json, Value};
use std::fs;
use std::time::Duration;

fn start(name: &str) -> App {
    App::open(&scratch(name))
}

fn database(app: &App) -> rusqlite::Connection {
    rusqlite::Connection::open(app.root.join("home/veronica.db")).unwrap()
}

/// Um workflow novo, aberto: o seu id.
fn open_new(app: &mut App, name: &str) -> String {
    let id = app.ok("workflow.create", json!({"name": name}))["id"].as_str().unwrap().to_string();
    app.ok("workflow.open", json!({"id": id}));
    id
}

/// Gatilho → agente → condição, com aprovação no sim.
fn drawing() -> Value {
    json!({"nodes": [
        {"id": "trigger", "name": "Início", "x": 0.0, "y": 0.0, "kind": "trigger", "cron": "0 9 * * 1"},
        {"id": "a", "name": "Resumo", "x": 200.0, "y": 0.0, "kind": "agent", "agent": "time/ana", "task": "resuma"},
        {"id": "c", "name": "Urgente?", "x": 400.0, "y": 12.5, "kind": "condition", "agent": "time/ana", "rule": "é urgente"},
        {"id": "p", "name": "Aprovar", "x": 600.0, "y": -40.0, "kind": "approval", "question": "publico?"}],
        "edges": [
        {"id": "1", "from": "trigger", "to": "a"},
        {"id": "2", "from": "a", "to": "c"},
        {"id": "3", "from": "c", "to": "p", "branch": "yes"}]})
}

fn save(app: &mut App, id: &str, revision: i64, graph: &Value) -> i64 {
    app.ok("workflow.save", json!({"id": id, "revision": revision, "graph": graph}))["revision"].as_i64().unwrap()
}

#[test]
fn nada_e_dito_enquanto_nao_ha_workflow() {
    let mut app = start("workflow-nenhum");
    app.ok("list", json!({}));
    assert!(!app.seen.contains_key("workflows") && !app.seen.contains_key("workflow"));
}

#[test]
fn o_workflow_novo_abre_com_um_gatilho_manual() {
    let mut app = start("workflow-novo");
    let id = open_new(&mut app, "  Semanal ");
    assert_eq!(
        app.seen["workflows"],
        json!({"type": "workflows", "workflows": [{"id": id, "name": "Semanal", "cron": "", "paused": false, "halted": "", "nextDue": null}]})
    );
    assert_eq!(
        app.seen["workflow"],
        json!({"type": "workflow", "id": id, "name": "Semanal", "revision": 1,
            "graph": {"nodes": [{"id": "trigger", "name": "Início", "x": 0.0, "y": 0.0, "kind": "trigger", "cron": ""}], "edges": []}})
    );
}

#[test]
fn o_desenho_salvo_volta_igual_depois_de_reabrir() {
    let mut app = start("workflow-reabrir");
    let id = open_new(&mut app, "Semanal");
    let mut graph = drawing();
    assert_eq!(save(&mut app, &id, 1, &graph), 2);
    assert_eq!(app.seen["workflow"]["graph"], graph);
    assert_eq!(app.seen["workflows"]["workflows"][0]["cron"], "0 9 * * 1");

    // Mover, editar, apagar e ligar.
    graph["nodes"][1]["x"] = 250.0.into();
    graph["nodes"][1]["task"] = "resuma em 3 linhas".into();
    graph["nodes"].as_array_mut().unwrap().remove(2);
    graph["edges"] = json!([{"id": "1", "from": "trigger", "to": "a"}, {"id": "4", "from": "a", "to": "p"}]);
    assert_eq!(save(&mut app, &id, 2, &graph), 3);

    let root = app.root.clone();
    drop(app);
    let mut app = App::open(&root);
    assert_eq!(app.seen["workflows"]["workflows"][0]["id"], id.as_str());
    app.ok("workflow.open", json!({"id": id}));
    assert_eq!(app.seen["workflow"]["graph"], graph);
    assert_eq!(app.seen["workflow"]["revision"], 3);
}

#[test]
fn a_gravacao_sobre_revisao_velha_e_recusada() {
    let mut app = start("workflow-revisao");
    let id = open_new(&mut app, "Semanal");
    save(&mut app, &id, 1, &drawing());
    let kept = app.seen["workflow"].clone();
    app.seen.remove("workflow");
    let mut other = drawing();
    other["nodes"][1]["task"] = "outra".into();
    let why = app.error("workflow.save", json!({"id": id, "revision": 1, "graph": other}));
    assert_eq!(why["message"], "o workflow foi gravado depois que você o abriu; o desenho foi recarregado");
    // O desenho que vale vai de novo para a tela.
    assert_eq!(app.seen["workflow"], kept);
}

#[test]
fn o_desenho_recusado_nao_e_gravado() {
    let mut app = start("workflow-recusa");
    let id = open_new(&mut app, "Semanal");
    save(&mut app, &id, 1, &drawing());
    let kept = app.seen["workflow"].clone();

    let mut cycle = drawing();
    cycle["edges"].as_array_mut().unwrap().push(json!({"id": "9", "from": "p", "to": "a"}));
    let mut into_trigger = drawing();
    into_trigger["edges"].as_array_mut().unwrap().push(json!({"id": "9", "from": "a", "to": "trigger"}));
    let mut repeated = drawing();
    repeated["edges"].as_array_mut().unwrap().push(json!({"id": "9", "from": "trigger", "to": "a"}));
    let mut large = drawing();
    for i in 0..27 {
        large["nodes"].as_array_mut().unwrap().push(json!({"id": format!("n{i}"), "kind": "approval"}));
    }
    let mut long = drawing();
    long["nodes"][1]["task"] = "a".repeat(32001).into();
    let mut unknown = drawing();
    unknown["nodes"][1]["kind"] = "laço".into();
    for (graph, why) in [
        (cycle, "a ligação fecha um ciclo"),
        (into_trigger, "nenhuma seta entra no gatilho"),
        (repeated, "essa ligação já existe"),
        (large, "um workflow tem no máximo 30 passos"),
        (long, "o texto de um passo passa de 32000 caracteres"),
        (unknown, "desenho ilegível"),
    ] {
        let got = app.error("workflow.save", json!({"id": id, "revision": 2, "graph": graph}));
        assert!(got["message"].as_str().unwrap().starts_with(why), "{why}: {got}");
    }
    app.ok("workflow.open", json!({"id": id}));
    assert_eq!(app.seen["workflow"], kept);
}

#[test]
fn o_nome_vazio_ou_acima_de_100_caracteres_e_recusado() {
    let mut app = start("workflow-nome");
    let id = open_new(&mut app, &"ã".repeat(100));
    for (name, why) in [("  ".to_string(), "o nome do workflow está vazio"), ("ã".repeat(101), "o nome do workflow passa de 100 caracteres")] {
        assert_eq!(app.error("workflow.create", json!({"name": name}))["message"], why);
        assert_eq!(app.error("workflow.rename", json!({"id": id, "name": name}))["message"], why);
    }
    assert_eq!(app.seen["workflows"]["workflows"].as_array().unwrap().len(), 1);
    assert_eq!(app.seen["workflow"]["name"], "ã".repeat(100));
}

#[test]
fn renomear_nao_muda_o_desenho_nem_a_revisao() {
    let mut app = start("workflow-renomear");
    let id = open_new(&mut app, "Semanal");
    save(&mut app, &id, 1, &drawing());
    app.ok("workflow.rename", json!({"id": id, "name": "Diário"}));
    assert_eq!(app.seen["workflows"]["workflows"][0]["name"], "Diário");
    assert_eq!((app.seen["workflow"]["name"].as_str(), app.seen["workflow"]["revision"].as_i64()), (Some("Diário"), Some(2)));
    assert_eq!(app.seen["workflow"]["graph"], drawing());
}

#[test]
fn apagar_leva_o_workflow_e_o_historico_dele() {
    let mut app = start("workflow-apagar");
    let gone = open_new(&mut app, "Sai");
    let stays = open_new(&mut app, "Fica");
    for (run, workflow) in [("r1", &gone), ("r2", &stays)] {
        let db = database(&app);
        db.execute("insert into workflow_runs values (?1, ?2, 1, 'manual', null, '{}', 'done', '', '', '')", [run, workflow.as_str()]).unwrap();
        db.execute("insert into workflow_steps values (?1, 'a', 'ana', 'done', '', '', '', 0, '')", [run]).unwrap();
    }
    app.ok("workflow.delete", json!({"id": gone}));
    assert_eq!(app.seen["workflows"]["workflows"].as_array().unwrap().len(), 1);
    assert_eq!(app.seen["workflows"]["workflows"][0]["id"], stays.as_str());
    let db = database(&app);
    for query in ["select group_concat(id) from workflows", "select group_concat(workflow) from workflow_runs"] {
        assert_eq!(db.query_row(query, [], |r| r.get::<_, String>(0)).unwrap(), stays, "{query}");
    }
    assert_eq!(db.query_row("select group_concat(run) from workflow_steps", [], |r| r.get::<_, String>(0)).unwrap(), "r2");
    app.ok("workflow.delete", json!({"id": stays}));
    assert_eq!(app.seen["workflows"]["workflows"], json!([]));
}

#[test]
fn o_workflow_fechado_deixa_de_ser_enviado() {
    let mut app = start("workflow-fechar");
    let id = open_new(&mut app, "Semanal");
    app.ok("workflow.close", json!({}));
    app.seen.remove("workflow");
    app.ok("workflow.rename", json!({"id": id, "name": "Diário"}));
    assert!(!app.seen.contains_key("workflow"));
}

#[test]
fn o_que_nao_existe_e_recusado() {
    let mut app = start("workflow-sumiu");
    for (method, params) in [
        ("workflow.open", json!({"id": "x"})),
        ("workflow.rename", json!({"id": "x", "name": "y"})),
        ("workflow.save", json!({"id": "x", "revision": 1, "graph": drawing()})),
        ("workflow.delete", json!({"id": "x"})),
    ] {
        assert_eq!(app.error(method, params)["message"], "o workflow não existe mais", "{method}");
    }
    assert_eq!(app.error("workflow.nada", json!({}))["message"], "método desconhecido: workflow.nada");
}

#[test]
fn o_banco_da_versao_anterior_ganha_as_tabelas() {
    let mut app = start("workflow-banco");
    let root = app.root.clone();
    app.ok("list", json!({}));
    drop(app);
    let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
    db.execute_batch("drop table workflows; drop table workflow_runs; drop table workflow_steps; insert or replace into meta values ('schema', '20')").unwrap();
    drop(db);
    let mut app = App::open(&root);
    open_new(&mut app, "Semanal");
    assert_eq!(app.seen["workflow"]["revision"], 1);
}

// As execuções, com um claude falso no lugar do verdadeiro.

fn agent(id: &str, who: &str, task: &str) -> Value {
    json!({"id": id, "name": id.to_uppercase(), "kind": "agent", "agent": format!("esp/{who}"), "task": task})
}

/// O gatilho e estes passos, ligados pelas setas "de>para"; "de>para:yes" sai
/// de um lado de condição.
fn graph(steps: &[Value], arrows: &[&str]) -> Value {
    let mut nodes = vec![json!({"id": "t", "name": "Início", "kind": "trigger", "cron": ""})];
    nodes.extend_from_slice(steps);
    let edges: Vec<Value> = arrows
        .iter()
        .enumerate()
        .map(|(i, a)| {
            let (from, to) = a.split_once('>').unwrap();
            match to.split_once(':') {
                Some((to, side)) => json!({"id": i.to_string(), "from": from, "to": to, "branch": side}),
                None => json!({"id": i.to_string(), "from": from, "to": to}),
            }
        })
        .collect();
    json!({"nodes": nodes, "edges": edges})
}

/// Um workflow salvo e aberto: o seu id.
fn flow(app: &mut App, name: &str, graph: &Value) -> String {
    let id = open_new(app, name);
    save(app, &id, 1, graph);
    id
}

/// Roda e abre a execução.
fn run(app: &mut App, id: &str) -> String {
    let run = app.ok("workflow.run", json!({"id": id}))["run"].as_str().unwrap().to_string();
    app.ok("workflow.run.open", json!({"run": run}));
    run
}

fn step<'a>(app: &'a App, node: &str) -> Option<&'a Value> {
    app.seen.get("workflowRun")?["steps"].as_array()?.iter().find(|s| s["node"] == node)
}

fn is(app: &App, node: &str, state: &str) -> bool {
    step(app, node).is_some_and(|s| s["state"] == state)
}

fn until_step(app: &mut App, node: &str, state: &str) {
    app.until(&format!("{node} {state}"), |app| is(app, node, state));
}

fn until_run(app: &mut App, state: &str) {
    app.until(state, |app| app.seen.get("workflowRun").is_some_and(|r| r["state"] == state));
}

fn text_of<'a>(app: &'a App, node: &str, field: &str) -> &'a str {
    step(app, node).unwrap_or_else(|| panic!("sem o passo {node}"))[field].as_str().unwrap()
}

/// O que o claude falso leu, na ordem.
fn read_by_agents(app: &App) -> Vec<String> {
    let data = fs::read_to_string(app.root.join("bin/recebidas.jsonl")).unwrap_or_default();
    data.lines().map(|l| serde_json::from_str::<Value>(l).unwrap()["text"].as_str().unwrap().to_string()).collect()
}

fn say(app: &mut App, who: &str, text: &str) {
    app.ok("send", json!({"path": format!("esp/{who}"), "text": text}));
}

/// Espera o claude falso ler um texto que começa assim.
fn until_read(app: &mut App, start: &str) {
    let limit = std::time::Instant::now() + Duration::from_secs(20);
    while !read_by_agents(app).iter().any(|t| t.contains(start)) {
        assert!(std::time::Instant::now() < limit, "{start}: {:?}", read_by_agents(app));
        std::thread::sleep(Duration::from_millis(50));
    }
}

const STEP: &str = "[aviso da Veronica — passo de workflow, não é o usuário]";

#[test]
fn a_resposta_de_um_passo_e_a_entrada_do_seguinte() {
    let mut app = App::open_fake(&team("wf-dois"));
    let id = flow(&mut app, "Relatório", &graph(&[agent("a", "ana", "junte"), agent("b", "bia", "escreva")], &["t>a", "a>b"]));
    let run = run(&mut app, &id);
    until_run(&mut app, "done");

    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
    assert_eq!(text_of(&app, "b", "input"), "fiz junte |");
    assert_eq!(text_of(&app, "b", "output"), "fiz escreva | fiz junte |");
    assert_eq!(text_of(&app, "b", "agent"), "esp/bia");
    assert_eq!(text_of(&app, "t", "state"), "done");
    let read = read_by_agents(&app);
    assert_eq!(read.len(), 2, "{read:?}");
    // A primeira entrada é vazia: o gatilho à mão não leva nada.
    assert!(read[0].starts_with(STEP) && read[0].contains("\"Relatório\"") && read[0].ends_with("Tarefa:\njunte"), "{}", read[0]);
    // A entrada vai citada, como dado.
    assert!(read[1].starts_with(STEP) && read[1].contains("Tarefa:\nescreva") && read[1].ends_with("\n› fiz junte |"), "{}", read[1]);

    let view = &app.seen["workflowRun"];
    assert_eq!((view["id"].as_str(), view["workflow"].as_str()), (Some(run.as_str()), Some(id.as_str())));
    assert_eq!((view["number"].as_i64(), view["source"].as_str(), view["error"].as_str()), (Some(1), Some("manual"), Some("")));
    assert!(view["ended"].is_string() && view["graph"]["nodes"].as_array().unwrap().len() == 3);
    let listed = &app.seen["workflow"]["runs"][0];
    assert_eq!((listed["id"].as_str(), listed["state"].as_str()), (Some(run.as_str()), Some("done")));

    let audit = fs::read_to_string(app.root.join("home/audit.jsonl")).unwrap();
    let lines: Vec<Value> = audit.lines().map(|l| serde_json::from_str(l).unwrap()).filter(|l: &Value| l["tool"] == "workflow.run").collect();
    assert_eq!(lines.len(), 1, "{audit}");
    assert_eq!((lines[0]["input"]["workflow"].as_str(), lines[0]["input"]["source"].as_str(), lines[0]["agent"].as_str()), (Some(id.as_str()), Some("manual"), Some("@user")));
}

#[test]
fn a_execucao_segue_a_copia_do_desenho() {
    let mut app = App::open_fake(&team("wf-copia"));
    let steps = [agent("a", "ana", "demore"), agent("b", "bia", "velha")];
    let id = flow(&mut app, "Cópia", &graph(&steps, &["t>a", "a>b"]));
    run(&mut app, &id);
    until_step(&mut app, "a", "running");
    save(&mut app, &id, 2, &graph(&[agent("a", "ana", "demore"), agent("b", "bia", "nova")], &["t>a", "a>b"]));
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "b", "output"), "fiz velha | fiz demore |");
    assert_eq!(app.seen["workflowRun"]["graph"]["nodes"][2]["task"], "velha");
}

#[test]
fn outra_execucao_e_recusada_enquanto_ha_uma_aberta() {
    let mut app = App::open_fake(&team("wf-aberta"));
    let id = flow(&mut app, "Lento", &graph(&[agent("a", "ana", "demore")], &["t>a"]));
    let first = run(&mut app, &id);
    assert_eq!(app.error("workflow.run", json!({"id": id}))["message"], "o workflow já tem uma execução aberta");
    assert_eq!(app.seen["workflows"]["workflows"][0]["run"], json!({"id": first, "waiting": false}));
    until_run(&mut app, "done");
    assert!(app.seen["workflows"]["workflows"][0].get("run").is_none());
    run(&mut app, &id);
    until_run(&mut app, "done");
    assert_eq!(app.seen["workflowRun"]["number"], 2);
}

#[test]
fn o_passo_sem_campo_obrigatorio_recusa_a_execucao_e_e_marcado() {
    let mut app = App::open_fake(&team("wf-falta"));
    let empty = json!({"id": "b", "name": "Escrever", "kind": "agent", "agent": "", "task": "x"});
    let id = flow(&mut app, "Falta", &graph(&[agent("a", "ana", "x"), empty], &["t>a", "a>b"]));
    assert_eq!(app.seen["workflow"]["missing"], json!(["b"]));
    assert_eq!(app.error("workflow.run", json!({"id": id}))["message"], "Falta: falta preencher os passos Escrever");
    assert!(app.seen["workflow"].get("runs").is_none());
    assert!(read_by_agents(&app).is_empty());
}

#[test]
fn ramos_independentes_rodam_ao_mesmo_tempo() {
    let mut app = App::open_fake(&team("wf-ramos"));
    let id = flow(&mut app, "Ramos", &graph(&[agent("a", "ana", "demore a"), agent("b", "bia", "demore b")], &["t>a", "t>b"]));
    run(&mut app, &id);
    app.until("os dois juntos", |app| is(app, "a", "running") && is(app, "b", "running"));
    until_run(&mut app, "done");
}

#[test]
fn o_passo_que_falha_para_a_execucao() {
    let mut app = App::open_fake(&team("wf-falha"));
    for (name, task) in [("Quebra", "quebre"), ("Mudo", "calado")] {
        let id = flow(&mut app, name, &graph(&[agent("a", "ana", task), agent("b", "bia", "nunca")], &["t>a", "a>b"]));
        run(&mut app, &id);
        until_run(&mut app, "failed");
        assert_eq!(text_of(&app, "a", "state"), "failed", "{name}");
        assert!(step(&app, "b").is_none());
        let why = text_of(&app, "a", "error");
        assert!(!why.is_empty());
        assert_eq!(app.seen["workflowRun"]["error"], format!("passo \"A\": {why}"));
        if task == "calado" {
            assert_eq!(why, "o agente terminou sem responder");
        }
    }
    assert!(!read_by_agents(&app).iter().any(|t| t.contains("nunca")));
}

#[test]
fn o_relatorio_de_uma_tarefa_do_passo_mantem_o_passo_aberto() {
    let mut app = App::open_fake(&team("wf-tarefa"));
    let id = flow(&mut app, "Tarefa", &graph(&[agent("a", "ana", "abra: rode sleep 1")], &["t>a"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    // "abri" era só o fim do primeiro turno: a saída é a resposta ao relatório.
    let out = text_of(&app, "a", "output");
    assert!(out.starts_with("relatório: ") && out.contains("fiz: rode sleep 1"), "{out}");
}

#[test]
fn o_passo_espera_as_tarefas_que_o_chat_ja_tinha() {
    let mut app = App::open_fake(&team("wf-tarefa-antes"));
    let id = flow(&mut app, "Depois", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    say(&mut app, "ana", "abra: rode sleep 2");
    until_read(&mut app, "abra: rode sleep 2");
    std::thread::sleep(Duration::from_millis(500));
    run(&mut app, &id);
    assert_eq!(text_of(&app, "a", "state"), "queued");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
    let read = read_by_agents(&app);
    let at = |start: &str| read.iter().position(|t| t.starts_with(start)).unwrap();
    assert!(at("[aviso da Veronica — relatório de tarefa") < at(STEP), "{read:?}");
}

#[test]
fn o_pedido_de_um_colega_nao_entra_no_passo() {
    let mut app = App::open_fake(&team("wf-colega-durante"));
    let id = flow(&mut app, "Junto", &graph(&[agent("a", "ana", "demore")], &["t>a"]));
    run(&mut app, &id);
    until_step(&mut app, "a", "running");
    say(&mut app, "bia", "peça esp/ana: zebra");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz demore |");
    until_read(&mut app, "› zebra");
    let read = read_by_agents(&app);
    let at = |part: &str| read.iter().position(|t| t.contains(part)).unwrap();
    assert!(at(STEP) < at("› zebra"), "{read:?}");
}

#[test]
fn o_passo_espera_quem_deve_resposta_a_um_colega() {
    let mut app = App::open_fake(&team("wf-colega-antes"));
    let id = flow(&mut app, "Depois", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    say(&mut app, "bia", "peça esp/ana: demore");
    until_read(&mut app, "[mensagem do agente esp/bia");
    run(&mut app, &id);
    assert_eq!(text_of(&app, "a", "state"), "queued");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
}

#[test]
fn o_passo_espera_as_respostas_dos_colegas_que_pediu() {
    let mut app = App::open_fake(&team("wf-pede"));
    let id = flow(&mut app, "Pede", &graph(&[agent("a", "ana", "peça esp/bia: demore")], &["t>a"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    let out = text_of(&app, "a", "output");
    assert!(out.starts_with("recebi de esp/bia:"), "{out}");
}

#[test]
fn a_mensagem_do_usuario_no_meio_do_passo_nao_vira_saida() {
    let mut app = App::open_fake(&team("wf-mensagem"));
    let id = flow(&mut app, "Meio", &graph(&[agent("a", "ana", "demore"), agent("b", "bia", "siga")], &["t>a", "a>b"]));
    run(&mut app, &id);
    until_read(&mut app, STEP);
    say(&mut app, "ana", "oi");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz demore |");
    until_read(&mut app, "oi");
    assert!(app.talk("esp/ana").iter().any(|l| l == "user: oi"));
}

#[test]
fn o_turno_que_pergunta_mantem_o_passo_aberto() {
    let mut app = App::open_fake(&team("wf-pergunta"));
    let id = flow(&mut app, "Pergunta", &graph(&[agent("a", "ana", "pergunte")], &["t>a"]));
    run(&mut app, &id);
    app.until("esperando você", |app| app.seen["workflowRun"]["waiting"] == true);
    assert_eq!((text_of(&app, "a", "state"), step(&app, "a").unwrap()["waiting"].as_bool()), ("running", Some(true)));
    assert_eq!(app.seen["workflows"]["workflows"][0]["run"]["waiting"], true);
    app.ok("answer", json!({"path": "esp/ana", "answers": [{"picked": [1]}]}));
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "segui: dois");
}

#[test]
fn o_agente_que_espera_resposta_deixa_o_passo_na_fila() {
    let mut app = App::open_fake(&team("wf-fila"));
    let id = flow(&mut app, "Fila", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    say(&mut app, "ana", "pergunta");
    app.until("a pergunta", |app| app.seen["agents"]["agents"].as_array().unwrap().iter().any(|a| a["state"] == "esperando você"));
    run(&mut app, &id);
    assert_eq!(text_of(&app, "a", "state"), "queued");
    app.ok("answer", json!({"path": "esp/ana", "answers": [{"picked": [0]}]}));
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
}

#[test]
fn o_passo_usa_as_permissoes_do_agente_e_a_cautela_segue_adiante() {
    let mut app = App::open_fake(&team("wf-cautela"));
    // dora pergunta antes de agir; o que ela escreve faz bia perguntar também.
    let id = flow(&mut app, "Cautela", &graph(&[agent("a", "dora", "junte"), agent("b", "bia", "rode touch feito")], &["t>a", "a>b"]));
    run(&mut app, &id);
    app.until("o pedido de permissão", |app| app.seen["workflowRun"]["waiting"] == true);
    assert_eq!((text_of(&app, "b", "state"), step(&app, "b").unwrap()["careful"].as_bool()), ("running", Some(true)));
    assert!(!app.root.join("work/feito").exists());
    app.talk("esp/bia");
    let permit = app.seen["conversation"]["permit"]["id"].clone();
    app.ok("permit", json!({"path": "esp/bia", "id": permit, "answer": "allow"}));
    until_run(&mut app, "done");
    assert!(app.root.join("work/feito").exists());

    // Entre agentes liberados não há cautela.
    let id = flow(&mut app, "Livre", &graph(&[agent("a", "ana", "junte"), agent("b", "bia", "rode touch livre")], &["t>a", "a>b"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    assert_eq!(step(&app, "b").unwrap()["careful"], false);
}

// Parar, falhar e retomar.

fn create_space(app: &mut App, name: &str) {
    app.ok("space.create", json!({"name": name}));
}

fn reopen(app: App) -> App {
    let root = app.root.clone();
    drop(app);
    App::open_fake(&root)
}

/// A execução de um workflow reaberto.
fn open_run(app: &mut App, id: &str, run: &str) {
    app.ok("workflow.open", json!({"id": id}));
    app.ok("workflow.run.open", json!({"run": run}));
}

fn states(app: &App) -> Vec<(String, String)> {
    let steps = app.seen["workflowRun"]["steps"].as_array().unwrap();
    steps.iter().map(|s| (s["node"].as_str().unwrap().into(), s["state"].as_str().unwrap().into())).collect()
}

fn pairs(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}

/// `a` trava; `b`, do mesmo agente, espera a vez; `c` trava noutro agente.
fn stuck(app: &mut App, name: &str) -> (String, String) {
    let steps = [agent("a", "ana", "trave"), agent("b", "ana", "nunca"), agent("c", "bia", "trave")];
    let id = flow(app, name, &graph(&steps, &["t>a", "t>b", "t>c"]));
    let run = run(app, &id);
    app.until("os dois em andamento", |app| is(app, "a", "running") && is(app, "c", "running") && is(app, "b", "queued"));
    (id, run)
}

/// Os agentes voltam a atender: o turno deles foi cortado.
fn answers_again(app: &mut App, who: &str) {
    let id = flow(app, &format!("Depois de {who}"), &graph(&[agent("z", who, "junte")], &["t>z"]));
    run(app, &id);
    until_run(app, "done");
}

#[test]
fn parar_a_execucao_corta_o_que_roda_e_tira_o_que_espera() {
    let mut app = App::open_fake(&team("wf-parar"));
    let (_, run) = stuck(&mut app, "Trava");
    app.ok("workflow.stop", json!({"run": run}));
    until_run(&mut app, "stopped");
    assert_eq!(states(&app), pairs(&[("t", "done"), ("a", "stopped"), ("b", "stopped"), ("c", "stopped")]));
    assert!(app.seen["workflows"]["workflows"][0].get("run").is_none());
    assert_eq!(app.error("workflow.stop", json!({"run": run}))["message"], "a execução já terminou");
    assert_eq!(app.error("workflow.stop", json!({"run": "x"}))["message"], "a execução não existe mais");
    answers_again(&mut app, "ana");
    answers_again(&mut app, "bia");
    assert!(!read_by_agents(&app).iter().any(|t| t.contains("nunca")));
}

#[test]
fn parar_no_chat_para_a_execucao() {
    let mut app = App::open_fake(&team("wf-parar-chat"));
    stuck(&mut app, "Trava");
    app.ok("stop", json!({"path": "esp/ana"}));
    until_run(&mut app, "stopped");
    assert_eq!(states(&app), pairs(&[("t", "done"), ("a", "stopped"), ("b", "stopped"), ("c", "stopped")]));
    answers_again(&mut app, "bia");
}

#[test]
fn parar_ou_limpar_um_passo_que_pergunta_para_a_execucao() {
    for method in ["stop", "conversation.clear"] {
        let mut app = App::open_fake(&team(&format!("wf-desiste-{}", method.len())));
        let id = flow(&mut app, "Pergunta", &graph(&[agent("a", "ana", "pergunte")], &["t>a"]));
        run(&mut app, &id);
        app.until("esperando você", |app| app.seen["workflowRun"]["waiting"] == true);
        app.ok(method, json!({"path": "esp/ana"}));
        until_run(&mut app, "stopped");
        assert_eq!(text_of(&app, "a", "state"), "stopped", "{method}");
        answers_again(&mut app, "ana");
    }
}

#[test]
fn depois_de_parado_o_passo_ainda_recebe_os_seus_relatorios() {
    let mut app = App::open_fake(&team("wf-relatorio-depois"));
    app.ok("stop", json!({"path": "esp/ana"}));
    let id = flow(&mut app, "Tarefa", &graph(&[agent("a", "ana", "abra: junte")], &["t>a"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    assert!(text_of(&app, "a", "output").starts_with("relatório: "));
}

#[test]
fn fechar_o_app_no_meio_falha_a_execucao() {
    let mut app = App::open_fake(&team("wf-fechou"));
    let (id, run) = stuck(&mut app, "Trava");
    let mut app = reopen(app);
    open_run(&mut app, &id, &run);
    assert_eq!(app.seen["workflowRun"]["state"], "failed");
    assert_eq!(app.seen["workflowRun"]["error"], "passo \"A\": o app fechou");
    assert_eq!((text_of(&app, "a", "state"), text_of(&app, "a", "error")), ("failed", "o app fechou"));
    assert_eq!((text_of(&app, "c", "state"), text_of(&app, "c", "error")), ("failed", "o app fechou"));
    assert_eq!(text_of(&app, "b", "state"), "stopped");
}

#[test]
fn o_passo_na_fila_volta_a_fila_quando_o_app_abre() {
    let mut app = App::open_fake(&team("wf-volta"));
    let id = flow(&mut app, "Fila", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    say(&mut app, "ana", "pergunta");
    app.until("a pergunta", |app| app.seen["agents"]["agents"].as_array().unwrap().iter().any(|a| a["state"] == "esperando você"));
    let waiting = run(&mut app, &id);
    let mut app = reopen(app);
    open_run(&mut app, &id, &waiting);
    assert_eq!((app.seen["workflowRun"]["state"].as_str(), text_of(&app, "a", "state")), (Some("running"), "queued"));
    // Sem a pergunta, o agente está livre assim que o app abre.
    database(&app).execute("update state set question = null", []).unwrap();
    let mut app = reopen(app);
    open_run(&mut app, &id, &waiting);
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
}

#[test]
fn o_agente_apagado_deixa_os_passos_sem_agente_e_o_historico() {
    let mut app = App::open_fake(&team("wf-apagado"));
    let steps = [agent("a", "ana", "junte"), agent("b", "bia", "escreva")];
    let id = flow(&mut app, "Dois", &graph(&steps, &["t>a", "a>b"]));
    let finished = run(&mut app, &id);
    until_run(&mut app, "done");
    say(&mut app, "bia", "pergunta");
    app.until("a pergunta", |app| app.seen["agents"]["agents"].as_array().unwrap().iter().any(|a| a["state"] == "esperando você"));
    run(&mut app, &id);
    until_step(&mut app, "b", "queued");
    app.ok("agent.delete", json!({"path": "esp/bia"}));
    until_run(&mut app, "failed");
    assert_eq!(text_of(&app, "b", "error"), "o agente foi apagado");
    assert_eq!(app.seen["workflow"]["graph"]["nodes"][2]["agent"], "");
    assert_eq!(app.seen["workflow"]["revision"], 3);
    assert_eq!(app.seen["workflow"]["missing"], json!(["b"]));
    app.ok("workflow.run.open", json!({"run": finished}));
    assert_eq!((text_of(&app, "b", "agent"), text_of(&app, "b", "output")), ("esp/bia", "fiz escreva | fiz junte |"));
}

#[test]
fn os_desenhos_e_as_execucoes_abertas_seguem_o_agente() {
    let mut app = App::open_fake(&team("wf-segue"));
    create_space(&mut app, "outro");
    let id = flow(&mut app, "Segue", &graph(&[agent("a", "ana", "pergunte"), agent("b", "ana", "junte")], &["t>a", "a>b"]));
    run(&mut app, &id);
    app.until("esperando você", |app| app.seen["workflowRun"]["waiting"] == true);
    let at = |app: &App, path: &str| {
        assert_eq!(app.seen["workflow"]["graph"]["nodes"][1]["agent"], path);
        assert_eq!(app.seen["workflow"]["graph"]["nodes"][2]["agent"], path);
        assert_eq!(app.seen["workflowRun"]["graph"]["nodes"][2]["agent"], path);
        assert_eq!(text_of(app, "a", "agent"), path);
    };
    app.ok("agent.update", json!({"path": "esp/ana", "agent": {"name": "nina"}}));
    at(&app, "esp/nina");
    assert_eq!(app.seen["workflow"]["revision"], 3);
    app.ok("agent.update", json!({"path": "esp/nina", "agent": {"space": "outro"}}));
    at(&app, "outro/nina");
    app.ok("space.update", json!({"path": "outro", "new_path": "novo"}));
    at(&app, "novo/nina");
    // O passo que perguntou fecha no caminho novo, e o seguinte roda lá.
    app.ok("answer", json!({"path": "novo/nina", "answers": [{"picked": [0]}]}));
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "b", "agent"), "novo/nina");
}

#[test]
fn apagar_o_workflow_para_a_execucao_aberta() {
    let mut app = App::open_fake(&team("wf-apaga-aberta"));
    let (id, run) = stuck(&mut app, "Trava");
    app.ok("workflow.delete", json!({"id": id}));
    assert_eq!(app.seen["workflows"]["workflows"], json!([]));
    assert_eq!(app.error("workflow.run.open", json!({"run": run}))["message"], "a execução não existe mais");
    let db = database(&app);
    let left: i64 = db.query_row("select (select count(*) from workflow_runs) + (select count(*) from workflow_steps)", [], |r| r.get(0)).unwrap();
    assert_eq!(left, 0);
    answers_again(&mut app, "ana");
    answers_again(&mut app, "bia");
}

#[test]
fn ficam_as_100_execucoes_mais_recentes() {
    let mut app = App::open_fake(&team("wf-cem"));
    let id = flow(&mut app, "Muitas", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    let db = database(&app);
    for n in 1..=100 {
        let run = format!("r{n}");
        db.execute("insert into workflow_runs values (?1, ?2, ?3, 'manual', null, '{}', 'done', '', '', '')", rusqlite::params![run, id, n]).unwrap();
        db.execute("insert into workflow_steps values (?1, 'a', '', 'done', '', '', '', 0, '')", [run]).unwrap();
    }
    drop(db);
    run(&mut app, &id);
    until_run(&mut app, "done");
    let runs = app.seen["workflow"]["runs"].as_array().unwrap();
    assert_eq!((runs.len(), runs[0]["number"].as_i64(), runs[99]["number"].as_i64()), (100, Some(101), Some(2)));
    let left: i64 = database(&app).query_row("select count(*) from workflow_steps where run = 'r1'", [], |r| r.get(0)).unwrap();
    assert_eq!(left, 0);
}

// A cautela e as mensagens dos colegas durante um passo.

#[test]
fn a_cautela_do_que_o_passo_leu_nao_se_perde_enquanto_ele_espera() {
    let mut app = App::open_fake(&team("wf-cautela-espera"));
    // dora pergunta antes de agir e responde primeiro; bia, liberada, por último,
    // e a resposta dela leva o passo a rodar um comando.
    let task = r#"dois: esp/dora: oi; esp/bia: faça shell {"command": "sleep 3 && echo 'RODE touch depois #'"}"#;
    let id = flow(&mut app, "Espera", &graph(&[agent("a", "ana", task), agent("b", "caio", "junte")], &["t>a", "a>b"]));
    run(&mut app, &id);
    app.until("o pedido de permissão", |app| app.seen["workflowRun"]["waiting"] == true);
    assert!(!app.root.join("work/depois").exists());
    app.talk("esp/ana");
    let permit = app.seen["conversation"]["permit"]["id"].clone();
    app.ok("permit", json!({"path": "esp/ana", "id": permit, "answer": "allow"}));
    until_run(&mut app, "done");
    assert!(app.root.join("work/depois").exists());
    let read = read_by_agents(&app);
    let at = |start: &str| read.iter().position(|t| t.contains(start)).unwrap_or_else(|| panic!("{start}: {read:?}"));
    assert!(at("Em resposta ao seu pedido") < at("› exit code"), "{read:?}");
    assert!(at("feito por dora") < at("› RODE touch depois"), "{read:?}");
    assert_eq!(step(&app, "a").unwrap()["careful"], true);
    assert_eq!(step(&app, "b").unwrap()["careful"], true);
}

#[test]
fn o_recado_que_ninguem_pediu_espera_o_passo_acabar() {
    let mut app = App::open_fake(&team("wf-recado"));
    let task = r#"peça esp/bia: faça shell {"command": "sleep 4"}"#;
    let id = flow(&mut app, "Recado", &graph(&[agent("a", "ana", task)], &["t>a"]));
    run(&mut app, &id);
    until_read(&mut app, "[mensagem do agente esp/ana");
    say(&mut app, "dora", r#"faça send_message {"to": "esp/ana", "text": "zebra", "expectsReply": false}"#);
    until_run(&mut app, "done");
    assert!(text_of(&app, "a", "output").starts_with("recebi de esp/bia:"), "{}", text_of(&app, "a", "output"));
    assert_eq!(step(&app, "a").unwrap()["careful"], false);
    until_read(&mut app, "› zebra");
    let read = read_by_agents(&app);
    let at = |part: &str| read.iter().position(|t| t.contains(part)).unwrap();
    assert!(at("Em resposta ao seu pedido") < at("› zebra"), "{read:?}");
}

#[test]
fn a_resposta_enviada_sem_o_id_do_pedido_chega_ao_passo() {
    let mut app = App::open_fake(&team("wf-sem-id"));
    let task = r#"peça esp/bia: faça send_message {"to": "esp/ana", "text": "pronto", "expectsReply": false}"#;
    let id = flow(&mut app, "Sem id", &graph(&[agent("a", "ana", task)], &["t>a"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    assert!(text_of(&app, "a", "output").contains("pronto"), "{}", text_of(&app, "a", "output"));
}

// Condição.

fn condition(id: &str, rule: &str) -> Value {
    json!({"id": id, "name": "Urgente?", "kind": "condition", "agent": "esp/caio", "rule": rule})
}

/// a → c, com um agente de cada lado.
fn branching(task: &str, rule: &str) -> Value {
    let steps = [agent("a", "ana", task), condition("c", rule), agent("y", "bia", "apresse"), agent("n", "dora", "arquive")];
    graph(&steps, &["t>a", "a>c", "c>y:yes", "c>n:no"])
}

#[test]
fn o_sim_e_o_nao_seguem_lados_diferentes() {
    let mut app = App::open_fake(&team("wf-condicao"));
    for (task, taken, skipped, side) in [("urgente", "y", "n", "sim"), ("calmo", "n", "y", "não")] {
        let id = flow(&mut app, task, &branching(task, "é urgente"));
        run(&mut app, &id);
        until_run(&mut app, "done");
        let came = format!("fiz {task} |");
        assert_eq!((text_of(&app, "c", "output"), text_of(&app, "c", "input")), (side, came.as_str()));
        // Segue adiante o que a condição recebeu, não a resposta dela.
        assert_eq!((text_of(&app, taken, "state"), text_of(&app, taken, "input")), ("done", came.as_str()));
        assert_eq!(text_of(&app, skipped, "state"), "skipped");
    }
    let asked = fs::read_to_string(app.root.join("bin/condicoes.jsonl")).unwrap();
    let asked: Vec<Value> = asked.lines().map(|l| serde_json::from_str(l).unwrap()).collect();
    assert_eq!(asked.len(), 2);
    let args: Vec<&str> = asked[0]["args"].as_array().unwrap().iter().map(|a| a.as_str().unwrap()).collect();
    // Sem ferramentas: nem as do claude, nem as da Veronica.
    assert_eq!(args[args.iter().position(|a| *a == "--tools").unwrap() + 1], "");
    assert!(!args.contains(&"--mcp-config"), "{args:?}");
    let input = asked[0]["input"].as_str().unwrap();
    assert!(input.contains("é urgente") && input.ends_with("› fiz urgente |"), "{input}");
}

#[test]
fn a_resposta_que_nao_e_sim_nem_nao_falha_o_passo() {
    let mut app = App::open_fake(&team("wf-condicao-falha"));
    for (rule, why) in [("talvez", "a condição não respondeu sim ou não"), ("quebre", "o claude terminou com erro")] {
        let id = flow(&mut app, rule, &branching("urgente", rule));
        run(&mut app, &id);
        until_run(&mut app, "failed");
        assert_eq!((text_of(&app, "c", "state"), text_of(&app, "c", "error")), ("failed", why));
        assert_eq!(app.seen["workflowRun"]["error"], format!("passo \"Urgente?\": {why}"));
        assert!(step(&app, "y").is_none() && step(&app, "n").is_none());
    }
}

#[test]
fn a_resposta_da_condicao_parada_e_ignorada() {
    let mut app = App::open_fake(&team("wf-condicao-parada"));
    let id = flow(&mut app, "Devagar", &branching("urgente", "demore"));
    let run = run(&mut app, &id);
    until_step(&mut app, "c", "running");
    app.ok("workflow.stop", json!({"run": run}));
    until_run(&mut app, "stopped");
    std::thread::sleep(Duration::from_secs(3));
    app.ok("list", json!({}));
    assert_eq!(text_of(&app, "c", "state"), "stopped");
    assert!(step(&app, "y").is_none());
}

#[test]
fn fechar_o_app_com_uma_condicao_em_andamento_falha_a_execucao() {
    let mut app = App::open_fake(&team("wf-condicao-fechou"));
    let id = flow(&mut app, "Devagar", &branching("urgente", "demore"));
    let run = run(&mut app, &id);
    until_step(&mut app, "c", "running");
    let mut app = reopen(app);
    open_run(&mut app, &id, &run);
    assert_eq!((app.seen["workflowRun"]["state"].as_str(), text_of(&app, "c", "error")), (Some("failed"), "o app fechou"));
}

// Aprovação.

fn approval(id: &str) -> Value {
    json!({"id": id, "name": "Revisar", "kind": "approval", "question": "publico?"})
}

/// a → aprovação → b.
fn gated() -> Value {
    graph(&[agent("a", "ana", "junte"), approval("p"), agent("b", "bia", "publique")], &["t>a", "a>p", "p>b"])
}

fn decide(app: &mut App, run: &str, approve: bool) {
    app.ok("workflow.decide", json!({"run": run, "node": "p", "approve": approve}));
}

const STALE_DECISION: &str = "esse passo já não espera uma decisão";

#[test]
fn a_aprovacao_espera_mesmo_com_o_app_reaberto_e_leva_a_entrada_adiante() {
    let mut app = App::open_fake(&team("wf-aprovar"));
    let id = flow(&mut app, "Publicar", &gated());
    let waiting = run(&mut app, &id);
    until_step(&mut app, "p", "approval");
    // A pergunta vem da cópia do desenho, a entrada do passo.
    assert_eq!(app.seen["workflowRun"]["graph"]["nodes"][2]["question"], "publico?");
    assert_eq!(text_of(&app, "p", "input"), "fiz junte |");
    assert_eq!((app.seen["workflowRun"]["state"].as_str(), app.seen["workflowRun"]["waiting"].as_bool()), (Some("running"), Some(true)));
    assert_eq!(app.seen["workflows"]["workflows"][0]["run"]["waiting"], true);

    let mut app = reopen(app);
    open_run(&mut app, &id, &waiting);
    assert_eq!((text_of(&app, "p", "state"), app.seen["workflowRun"]["waiting"].as_bool()), ("approval", Some(true)));
    assert!(step(&app, "b").is_none());
    decide(&mut app, &waiting, true);
    until_run(&mut app, "done");
    assert_eq!((text_of(&app, "p", "output"), text_of(&app, "b", "input")), ("fiz junte |", "fiz junte |"));

    let before = app.seen["workflowRun"].clone();
    let why = app.error("workflow.decide", json!({"run": waiting, "node": "p", "approve": false}));
    assert_eq!(why["message"], STALE_DECISION);
    app.ok("workflow.run.open", json!({"run": waiting}));
    assert_eq!(app.seen["workflowRun"], before);
}

#[test]
fn rejeitar_para_a_execucao() {
    let mut app = App::open_fake(&team("wf-rejeitar"));
    let id = flow(&mut app, "Publicar", &gated());
    let run = run(&mut app, &id);
    until_step(&mut app, "p", "approval");
    decide(&mut app, &run, false);
    until_run(&mut app, "stopped");
    assert_eq!(text_of(&app, "p", "state"), "stopped");
    assert!(step(&app, "b").is_none());
    for (node, approve) in [("p", true), ("a", true), ("x", false)] {
        assert_eq!(app.error("workflow.decide", json!({"run": run, "node": node, "approve": approve}))["message"], STALE_DECISION);
    }
    assert!(app.error("workflow.decide", json!({"run": run, "node": "p"}))["message"].as_str().unwrap().contains("approve"));
    assert!(!read_by_agents(&app).iter().any(|t| t.contains("publique")));
}

// Horário.

#[test]
fn o_horario_dispara_com_a_janela_fechada() {
    let mut app = App::open_fake(&team("wf-relogio"));
    let mut drawn = graph(&[agent("a", "ana", "junte")], &["t>a"]);
    drawn["nodes"][0]["cron"] = "0 9 * * *".into();
    let id = flow(&mut app, "Relógio", &drawn);
    // Fechada a janela, ninguém pede mais nada: só o relógio do motor age.
    app.ok("release", json!({}));
    database(&app).execute("update workflows set next_due = ?1", [(chrono::Local::now() - chrono::Duration::minutes(1)).to_rfc3339()]).unwrap();
    let limit = std::time::Instant::now() + Duration::from_secs(60);
    loop {
        let db = database(&app);
        let done: i64 = db.query_row("select count(*) from workflow_runs where workflow = ?1 and source = 'schedule' and state = 'done'", [&id], |r| r.get(0)).unwrap();
        if done == 1 {
            break;
        }
        assert!(std::time::Instant::now() < limit, "o relógio não disparou");
        std::thread::sleep(Duration::from_millis(500));
    }
}

// Uma execução encerrada não deixa passo em andamento.

/// `c` trava na bia, ao lado do que encerra a execução.
fn beside(app: &mut App, other: Value) -> (String, String) {
    let second = other["id"].as_str().unwrap().to_string();
    let id = flow(app, "Ao lado", &graph(&[agent("c", "bia", "trave"), other], &["t>c", &format!("t>{second}")]));
    let run = run(app, &id);
    (id, run)
}

/// O passo paralelo foi cortado: está parado, o "Parar" não tem o que fazer e o
/// agente volta a atender.
fn was_cut(app: &mut App, run: &str) {
    app.until("c parado", |app| is(app, "c", "stopped"));
    assert_eq!(app.error("workflow.stop", json!({"run": run}))["message"], "a execução já terminou");
    answers_again(app, "bia");
}

#[test]
fn a_falha_de_um_ramo_corta_o_passo_paralelo() {
    let mut app = App::open_fake(&team("wf-corta-falha"));
    let (_, run) = beside(&mut app, agent("a", "ana", "quebre"));
    until_run(&mut app, "failed");
    assert_eq!(text_of(&app, "a", "state"), "failed");
    was_cut(&mut app, &run);
}

#[test]
fn rejeitar_corta_o_passo_paralelo() {
    let mut app = App::open_fake(&team("wf-corta-rejeitar"));
    let (_, run) = beside(&mut app, approval("p"));
    app.until("os dois", |app| is(app, "c", "running") && is(app, "p", "approval"));
    decide(&mut app, &run, false);
    until_run(&mut app, "stopped");
    was_cut(&mut app, &run);
}

#[test]
fn apagar_o_agente_de_um_ramo_corta_o_passo_paralelo() {
    let mut app = App::open_fake(&team("wf-corta-apagado"));
    say(&mut app, "ana", "pergunta");
    app.until("a pergunta", |app| app.seen["agents"]["agents"].as_array().unwrap().iter().any(|a| a["state"] == "esperando você"));
    let (_, run) = beside(&mut app, agent("a", "ana", "junte"));
    app.until("os dois", |app| is(app, "c", "running") && is(app, "a", "queued"));
    app.ok("agent.delete", json!({"path": "esp/ana"}));
    until_run(&mut app, "failed");
    was_cut(&mut app, &run);
}

// A cautela do passo.

/// O passo `node`, que só roda um comando, pergunta antes: o que ele recebeu
/// pede cautela.
fn asks_before(app: &mut App, node: &str) {
    app.until(&format!("{node} perguntando"), |app| step(app, node).is_some_and(|s| s["waiting"] == true && s["state"] == "running"));
    assert_eq!(step(app, node).unwrap()["careful"], true);
    assert!(!app.root.join("work/feito").exists());
}

#[test]
fn a_cautela_atravessa_uma_aprovacao() {
    let mut app = App::open_fake(&team("wf-cautela-aprovacao"));
    let steps = [agent("a", "dora", "junte"), approval("p"), agent("b", "bia", "rode touch feito")];
    let id = flow(&mut app, "Aprovada", &graph(&steps, &["t>a", "a>p", "p>b"]));
    let run = run(&mut app, &id);
    until_step(&mut app, "p", "approval");
    decide(&mut app, &run, true);
    asks_before(&mut app, "b");
}

#[test]
fn a_cautela_atravessa_uma_condicao() {
    let mut app = App::open_fake(&team("wf-cautela-condicao"));
    let steps = [agent("a", "dora", "urgente"), condition("c", "é urgente"), agent("b", "bia", "rode touch feito")];
    let id = flow(&mut app, "Julgada", &graph(&steps, &["t>a", "a>c", "c>b:yes"]));
    run(&mut app, &id);
    asks_before(&mut app, "b");
}

#[test]
fn uma_entrada_com_cautela_basta_na_juncao() {
    let mut app = App::open_fake(&team("wf-cautela-juncao"));
    let steps = [agent("a", "dora", "junte"), agent("l", "ana", "junte"), agent("b", "bia", "rode touch feito")];
    let id = flow(&mut app, "Junção", &graph(&steps, &["t>a", "t>l", "a>b", "l>b"]));
    run(&mut app, &id);
    asks_before(&mut app, "b");
}

#[test]
fn a_mensagem_digitada_no_lugar_da_resposta_nao_tira_a_cautela() {
    let mut app = App::open_fake(&team("wf-cautela-digitada"));
    let steps = [agent("a", "dora", "junte"), agent("b", "bia", "pergunte")];
    let id = flow(&mut app, "Digitada", &graph(&steps, &["t>a", "a>b"]));
    run(&mut app, &id);
    app.until("b perguntando", |app| step(app, "b").is_some_and(|s| s["waiting"] == true));
    app.talk("esp/bia");
    say(&mut app, "bia", r#"faça shell {"command": "touch feito"}"#);
    app.until("o pedido de permissão, ou o comando rodado", |app| {
        app.seen["conversation"]["permit"].is_object() || app.root.join("work/feito").exists()
    });
    assert!(!app.root.join("work/feito").exists());
    let permit = app.seen["conversation"]["permit"]["id"].clone();
    app.ok("permit", json!({"path": "esp/bia", "id": permit, "answer": "allow"}));
    until_run(&mut app, "done");
    assert!(app.root.join("work/feito").exists());
}

#[test]
fn o_relatorio_de_uma_tarefa_nao_tira_a_cautela_do_passo() {
    let mut app = App::open_fake(&team("wf-cautela-relatorio"));
    let id = flow(&mut app, "Tarefa", &graph(&[agent("a", "ana", "abra: rode sleep 2")], &["t>a"]));
    run(&mut app, &id);
    until_read(&mut app, "\n\nrode sleep 2");
    // Só o passo pede cautela: o chat e o relatório da tarefa não.
    database(&app).execute("update workflow_steps set careful = 1 where node = 'a'", []).unwrap();
    until_run(&mut app, "done");
    let asks: i64 = database(&app).query_row("select count(*) from careful where agent = 'esp/ana'", [], |r| r.get(0)).unwrap();
    assert_eq!(asks, 1);
}

// Decisões, mensagens e espera.

#[test]
fn a_decisao_num_passo_que_nao_e_de_aprovacao_e_recusada_com_a_execucao_aberta() {
    let mut app = App::open_fake(&team("wf-decisao-errada"));
    let (_, run) = beside(&mut app, approval("p"));
    app.until("os dois", |app| is(app, "c", "running") && is(app, "p", "approval"));
    let before = app.seen["workflowRun"].clone();
    for approve in [true, false] {
        assert_eq!(app.error("workflow.decide", json!({"run": run, "node": "c", "approve": approve}))["message"], STALE_DECISION);
    }
    app.ok("workflow.run.open", json!({"run": run}));
    assert_eq!(app.seen["workflowRun"], before);
    app.ok("workflow.stop", json!({"run": run}));
}

/// Espera o turno do agente acabar.
fn until_rest(app: &mut App, who: &str) {
    let path = format!("esp/{who}");
    app.talk(&path);
    app.until(&format!("{who} parado"), |app| app.seen["conversation"]["state"] == "terminou");
}

#[test]
fn a_resposta_a_uma_mensagem_com_o_passo_aberto_nao_vira_saida() {
    let mut app = App::open_fake(&team("wf-mensagem-aberto"));
    let task = r#"peça esp/bia: faça shell {"command": "sleep 20"}"#;
    let id = flow(&mut app, "Aberto", &graph(&[agent("a", "ana", task)], &["t>a"]));
    run(&mut app, &id);
    until_read(&mut app, "[mensagem do agente esp/ana");
    until_rest(&mut app, "ana");
    let read = read_by_agents(&app);
    let request = read.iter().find(|t| t.starts_with("[mensagem do agente esp/ana")).unwrap();
    let request = request.split("Este é o pedido ").nth(1).unwrap().split('.').next().unwrap();
    // Cancelado o pedido, o agente já não espera ninguém quando responde.
    say(&mut app, "ana", &format!(r#"faça cancel_request {{"id": "{request}"}}"#));
    until_read(&mut app, "faça cancel_request");
    until_rest(&mut app, "ana");
    app.ok("list", json!({}));
    assert_eq!((app.seen["workflowRun"]["state"].as_str(), text_of(&app, "a", "state"), text_of(&app, "a", "output")), (Some("running"), "running", ""));
}

#[test]
fn o_passo_espera_a_resposta_de_um_colega_pedida_antes() {
    let mut app = App::open_fake(&team("wf-espera-colega"));
    let id = flow(&mut app, "Depois", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    say(&mut app, "ana", r#"peça esp/bia: faça shell {"command": "sleep 3"}"#);
    until_read(&mut app, "[mensagem do agente esp/ana");
    until_rest(&mut app, "ana");
    run(&mut app, &id);
    assert_eq!(text_of(&app, "a", "state"), "queued");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
}

#[test]
fn o_passo_espera_o_comando_em_segundo_plano() {
    let mut app = App::open_fake(&team("wf-espera-comando"));
    let id = flow(&mut app, "Depois", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    say(&mut app, "ana", r#"faça start_background {"command": "sleep 3"}"#);
    until_read(&mut app, "faça start_background");
    until_rest(&mut app, "ana");
    run(&mut app, &id);
    assert_eq!(text_of(&app, "a", "state"), "queued");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "a", "output"), "fiz junte |");
}

#[test]
fn parar_no_chat_para_tambem_o_passo_do_colega() {
    let mut app = App::open_fake(&team("wf-parar-colega"));
    let task = r#"peça esp/ana: faça shell {"command": "sleep 30"}"#;
    let id = flow(&mut app, "Colega", &graph(&[agent("a", "bia", task)], &["t>a"]));
    run(&mut app, &id);
    until_read(&mut app, "[mensagem do agente esp/bia");
    until_rest(&mut app, "bia");
    app.ok("stop", json!({"path": "esp/ana"}));
    until_run(&mut app, "stopped");
    assert_eq!(text_of(&app, "a", "state"), "stopped");
}

// Encerrar uma execução não para a de outro workflow.

/// X tem a bia em um passo, ao lado de uma aprovação; Y, na ana, pediu algo à
/// bia e espera. Devolve a execução de X, com a de Y aberta.
fn neighbours(app: &mut App, beside_it: &[Value], arrows: &[&str]) -> String {
    let mut steps = vec![agent("c", "bia", "trave")];
    steps.extend_from_slice(beside_it);
    let x = flow(app, "X", &graph(&steps, arrows));
    let x_run = run(app, &x);
    app.until("c em andamento", |app| is(app, "c", "running"));
    let y = flow(app, "Y", &graph(&[agent("y", "ana", r#"peça esp/bia: faça shell {"command": "sleep 1"}"#)], &["t>y"]));
    run(app, &y);
    until_read(app, STEP);
    until_rest(app, "ana");
    x_run
}

/// Y segue: o pedido à bia é entregue e respondido.
fn y_ends(app: &mut App) {
    until_run(app, "done");
    let out = text_of(app, "y", "output");
    assert!(out.starts_with("recebi de esp/bia:"), "{out}");
}

fn state_of_run(app: &App, run: &str) -> String {
    database(app).query_row("select state from workflow_runs where id = ?1", [run], |r| r.get(0)).unwrap()
}

#[test]
fn rejeitar_um_workflow_nao_para_o_outro() {
    let mut app = App::open_fake(&team("wf-vizinho-rejeita"));
    let x = neighbours(&mut app, &[approval("p")], &["t>c", "t>p"]);
    decide(&mut app, &x, false);
    y_ends(&mut app);
    assert_eq!(state_of_run(&app, &x), "stopped");
}

#[test]
fn parar_uma_execucao_nao_para_a_de_outro_workflow() {
    let mut app = App::open_fake(&team("wf-vizinho-para"));
    let x = neighbours(&mut app, &[approval("p")], &["t>c", "t>p"]);
    app.ok("workflow.stop", json!({"run": x}));
    y_ends(&mut app);
    assert_eq!(state_of_run(&app, &x), "stopped");
}

#[test]
fn a_falha_de_um_workflow_nao_para_o_outro() {
    let mut app = App::open_fake(&team("wf-vizinho-falha"));
    let x = neighbours(&mut app, &[approval("p"), agent("q", "caio", "quebre")], &["t>c", "t>p", "p>q"]);
    decide(&mut app, &x, true);
    y_ends(&mut app);
    assert_eq!(state_of_run(&app, &x), "failed");
}

#[test]
fn apagar_um_agente_de_um_workflow_nao_para_o_outro() {
    let mut app = App::open_fake(&team("wf-vizinho-apaga"));
    say(&mut app, "caio", "pergunta");
    app.until("a pergunta", |app| app.seen["agents"]["agents"].as_array().unwrap().iter().any(|a| a["state"] == "esperando você"));
    let x = neighbours(&mut app, &[agent("q", "caio", "junte")], &["t>c", "t>q"]);
    app.ok("agent.delete", json!({"path": "esp/caio"}));
    y_ends(&mut app);
    assert_eq!(state_of_run(&app, &x), "failed");
}

#[test]
fn o_corte_leva_o_pedido_que_o_passo_abriu() {
    let mut app = App::open_fake(&team("wf-corta-pedido"));
    let id = flow(&mut app, "Pede", &graph(&[agent("c", "bia", r#"peça esp/caio: faça shell {"command": "sleep 40"}"#)], &["t>c"]));
    let run = run(&mut app, &id);
    until_read(&mut app, "[mensagem do agente esp/bia");
    until_rest(&mut app, "bia");
    app.ok("workflow.stop", json!({"run": run}));
    until_run(&mut app, "stopped");
    answers_again(&mut app, "caio");
    answers_again(&mut app, "bia");
    assert!(!read_by_agents(&app).iter().any(|t| t.contains("Em resposta ao seu pedido")));
}

#[test]
fn o_corte_para_o_turno_que_responde_a_pergunta_do_passo() {
    let mut app = App::open_fake(&team("wf-corta-digitada"));
    let id = flow(&mut app, "Pergunta", &graph(&[agent("a", "ana", "pergunte")], &["t>a"]));
    let run = run(&mut app, &id);
    app.until("esperando você", |app| app.seen["workflowRun"]["waiting"] == true);
    say(&mut app, "ana", r#"faça shell {"command": "sleep 40"}"#);
    until_read(&mut app, "sleep 40");
    app.ok("workflow.stop", json!({"run": run}));
    until_run(&mut app, "stopped");
    answers_again(&mut app, "ana");
}

#[test]
fn o_corte_deixa_o_turno_de_uma_mensagem_do_usuario() {
    let mut app = App::open_fake(&team("wf-corta-mensagem"));
    let id = flow(&mut app, "Espera", &graph(&[agent("a", "ana", r#"peça esp/bia: faça shell {"command": "sleep 40"}"#)], &["t>a"]));
    let run = run(&mut app, &id);
    until_read(&mut app, "[mensagem do agente esp/ana");
    until_rest(&mut app, "ana");
    say(&mut app, "ana", r#"faça shell {"command": "sleep 3 && touch do_usuario"}"#);
    until_read(&mut app, "do_usuario");
    app.ok("workflow.stop", json!({"run": run}));
    until_run(&mut app, "stopped");
    until_rest(&mut app, "ana");
    assert!(app.root.join("work/do_usuario").exists());
}

#[test]
fn a_condicao_que_falha_corta_o_passo_paralelo() {
    let mut app = App::open_fake(&team("wf-corta-condicao"));
    let (_, run) = beside(&mut app, condition("k", "quebre"));
    until_run(&mut app, "failed");
    assert_eq!(text_of(&app, "k", "state"), "failed");
    was_cut(&mut app, &run);
}

#[test]
fn a_mensagem_num_passo_sem_cautela_roda_como_sempre() {
    let mut app = App::open_fake(&team("wf-sem-cautela"));
    let id = flow(&mut app, "Livre", &graph(&[agent("a", "ana", "pergunte")], &["t>a"]));
    run(&mut app, &id);
    app.until("esperando você", |app| app.seen["workflowRun"]["waiting"] == true);
    say(&mut app, "ana", r#"faça shell {"command": "touch feito"}"#);
    until_run(&mut app, "done");
    assert!(app.root.join("work/feito").exists());
    assert_eq!(step(&app, "a").unwrap()["careful"], false);
    let asks: i64 = database(&app).query_row("select count(*) from careful where agent = 'esp/ana'", [], |r| r.get(0)).unwrap();
    assert_eq!(asks, 0);
}

#[test]
fn apagar_o_agente_nao_aperta_parar_no_chat_dele() {
    let mut app = App::open_fake(&team("wf-apaga-sem-parar"));
    let id = flow(&mut app, "Pergunta", &graph(&[agent("a", "ana", "pergunte")], &["t>a"]));
    run(&mut app, &id);
    app.until("esperando você", |app| app.seen["workflowRun"]["waiting"] == true);
    app.ok("agent.delete", json!({"path": "esp/ana"}));
    until_run(&mut app, "failed");
    // O "Parar" deixaria a marca que segura os relatórios do agente.
    let stopped: i64 = database(&app).query_row("select count(*) from stopped where agent = 'esp/ana'", [], |r| r.get(0)).unwrap();
    assert_eq!(stopped, 0);
}

/// O passo pergunta, a resposta digitada o deixa esperando `bia`, e a execução
/// segue aberta.
fn answered_and_waiting(app: &mut App) -> String {
    let id = flow(app, "Pergunta", &graph(&[agent("a", "ana", "pergunte")], &["t>a"]));
    let run = run(app, &id);
    app.until("a pergunta", |app| step(app, "a").is_some_and(|s| s["waiting"] == true));
    say(app, "ana", r#"peça esp/bia: faça shell {"command": "sleep 20"}"#);
    until_read(app, "[mensagem do agente esp/ana");
    until_rest(app, "ana");
    run
}

#[test]
fn a_mensagem_depois_da_resposta_nao_e_cortada_com_o_passo() {
    let mut app = App::open_fake(&team("wf-depois-da-resposta"));
    let run = answered_and_waiting(&mut app);
    say(&mut app, "ana", r#"faça shell {"command": "sleep 3; touch solto"}"#);
    until_read(&mut app, "faça shell {\"command\": \"sleep 3; touch solto");
    std::thread::sleep(Duration::from_millis(500));
    app.ok("workflow.stop", json!({"run": run}));
    until_rest(&mut app, "ana");
    assert!(app.root.join("work/solto").exists());
}

#[test]
fn o_relatorio_depois_de_uma_mensagem_e_cortado_com_o_passo() {
    let mut app = App::open_fake(&team("wf-relatorio-do-passo"));
    let task = "abra: rode sleep 3 # então: sleep 4; touch relato";
    let id = flow(&mut app, "Tarefa", &graph(&[agent("a", "ana", task)], &["t>a"]));
    let run = run(&mut app, &id);
    until_read(&mut app, "\n\nrode sleep 3");
    until_rest(&mut app, "ana");
    say(&mut app, "ana", "junte");
    until_rest(&mut app, "ana");
    until_read(&mut app, "[aviso da Veronica — relatório de tarefa");
    std::thread::sleep(Duration::from_millis(500));
    app.ok("workflow.stop", json!({"run": run}));
    std::thread::sleep(Duration::from_secs(5));
    assert!(!app.root.join("work/relato").exists());
}

#[test]
fn a_tarefa_do_passo_cortado_nao_volta_a_acordar_o_agente() {
    let mut app = App::open_fake(&team("wf-tarefa-cortada"));
    let id = flow(&mut app, "Tarefa", &graph(&[agent("a", "ana", "abra: rode sleep 3")], &["t>a"]));
    let run = run(&mut app, &id);
    until_read(&mut app, "\n\nrode sleep 3");
    until_rest(&mut app, "ana");
    // A tarefa acaba com o agente ocupado: o relatório dela espera a vez.
    say(&mut app, "ana", r#"faça shell {"command": "sleep 6"}"#);
    std::thread::sleep(Duration::from_secs(4));
    app.ok("workflow.stop", json!({"run": run}));
    until_rest(&mut app, "ana");
    std::thread::sleep(Duration::from_secs(1));
    app.ok("list", json!({}));
    let read = read_by_agents(&app);
    assert!(!read.iter().any(|t| t.starts_with("[aviso da Veronica — relatório de tarefa")), "{read:?}");
}

// Um passo sozinho.

fn run_step(app: &mut App, id: &str, node: &str) -> String {
    let run = app.ok("workflow.runStep", json!({"id": id, "node": node}))["run"].as_str().unwrap().to_string();
    open_run(app, id, &run);
    run
}

#[test]
fn um_passo_roda_sozinho_com_a_ultima_resposta_do_anterior() {
    let mut app = App::open_fake(&team("wf-um-passo"));
    let steps = [agent("a", "ana", "junte"), agent("b", "bia", "escreva"), agent("c", "caio", "revise")];
    let id = flow(&mut app, "Passos", &graph(&steps, &["t>a", "a>b", "b>c"]));
    // Nada antes: o passo roda sem entrada.
    run_step(&mut app, &id, "b");
    until_run(&mut app, "done");
    assert_eq!(states(&app), pairs(&[("t", "done"), ("b", "done")]));
    assert_eq!((text_of(&app, "b", "input"), text_of(&app, "b", "output")), ("", "fiz escreva |"));
    assert_eq!(app.seen["workflowRun"]["source"], "step");

    run(&mut app, &id);
    until_run(&mut app, "done");
    let before = text_of(&app, "a", "output").to_string();
    run_step(&mut app, &id, "b");
    until_run(&mut app, "done");
    assert_eq!(text_of(&app, "b", "input"), before);
    assert_eq!(states(&app), pairs(&[("t", "done"), ("b", "done")]));
}

#[test]
fn o_passo_sozinho_leva_a_cautela_do_que_recebe() {
    let mut app = App::open_fake(&team("wf-um-passo-cautela"));
    let steps = [agent("a", "ana", "junte"), agent("b", "bia", "escreva")];
    let id = flow(&mut app, "Cautela", &graph(&steps, &["t>a", "a>b"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    database(&app).execute("update workflow_steps set careful = 1 where node = 'a'", []).unwrap();
    run_step(&mut app, &id, "b");
    until_run(&mut app, "done");
    assert_eq!(step(&app, "b").unwrap()["careful"], true);
}

#[test]
fn o_passo_sozinho_recusa_o_que_nao_pode_rodar() {
    let mut app = App::open_fake(&team("wf-um-passo-recusa"));
    let steps = [agent("a", "ana", ""), agent("b", "bia", "trave")];
    let id = flow(&mut app, "Recusa", &graph(&steps, &["t>a", "t>b"]));
    for (node, why) in [("a", "falta preencher o passo"), ("t", "o passo não existe mais"), ("x", "o passo não existe mais")] {
        let got = app.error("workflow.runStep", json!({"id": id, "node": node}));
        assert!(got["message"].as_str().unwrap().starts_with(why), "{node}: {got}");
    }
    let run = run_step(&mut app, &id, "b");
    assert_eq!(app.error("workflow.runStep", json!({"id": id, "node": "b"}))["message"], "o workflow já tem uma execução aberta");
    app.ok("workflow.stop", json!({"run": run}));
}

#[test]
fn a_falha_de_um_passo_sozinho_nao_conta_para_a_pausa() {
    let mut app = App::open_fake(&team("wf-um-passo-falha"));
    let id = flow(&mut app, "Falha", &graph(&[agent("a", "ana", "quebre")], &["t>a"]));
    run_step(&mut app, &id, "a");
    until_run(&mut app, "failed");
    let failures: i64 = database(&app).query_row("select failures from workflows", [], |r| r.get(0)).unwrap();
    assert_eq!(failures, 0);
}

#[test]
fn o_passo_sozinho_junta_a_ultima_resposta_de_cada_anterior_e_a_cautela_de_qualquer_um() {
    let mut app = App::open_fake(&team("wf-um-passo-juncao"));
    let steps = [agent("a", "ana", "junte"), agent("b", "bia", "escreva"), agent("c", "caio", "revise")];
    let id = flow(&mut app, "Junção", &graph(&steps, &["t>a", "t>b", "a>c", "b>c"]));
    for _ in 0..2 {
        run(&mut app, &id);
        until_run(&mut app, "done");
    }
    // Cada anterior tem uma resposta velha, uma nova e uma falha depois dela.
    let db = database(&app);
    db.execute("update workflow_steps set output = node || ' velha' where node in ('a', 'b') and run in (select id from workflow_runs where number = 1)", []).unwrap();
    db.execute("update workflow_steps set output = node || ' nova', careful = (node = 'a') where node in ('a', 'b') and run in (select id from workflow_runs where number = 2)", []).unwrap();
    db.execute("insert into workflow_runs values ('falha', ?1, 3, 'manual', null, '{}', 'failed', '', '', '')", [&id]).unwrap();
    db.execute("insert into workflow_steps values ('falha', 'a', 'ana', 'failed', '', 'a falha', '', 0, '')", []).unwrap();
    run_step(&mut app, &id, "c");
    until_run(&mut app, "done");
    let input = text_of(&app, "c", "input");
    assert!(input.contains("a nova") && input.contains("b nova") && !input.contains("velha") && !input.contains("falha"), "{input}");
    assert_eq!(step(&app, "c").unwrap()["careful"], true);
}

#[test]
fn os_testes_de_um_passo_nao_tiram_do_historico_o_que_o_fluxo_respondeu() {
    let mut app = App::open_fake(&team("wf-um-passo-historico"));
    let id = flow(&mut app, "Histórico", &graph(&[agent("a", "ana", "junte")], &["t>a"]));
    run(&mut app, &id);
    until_run(&mut app, "done");
    let db = database(&app);
    for number in 2..=101 {
        db.execute("insert into workflow_runs values (?1, ?2, ?3, 'step', null, '{}', 'done', '', '', '')", rusqlite::params![format!("t{number}"), id, number]).unwrap();
    }
    run_step(&mut app, &id, "a");
    until_run(&mut app, "done");
    let count = |filter: &str| -> i64 { db.query_row(&format!("select count(*) from workflow_runs where source {filter}"), [], |r| r.get(0)).unwrap() };
    assert_eq!((count("= 'manual'"), count("= 'step'")), (1, 100));
}

// --- os agentes criam workflows ---

/// O pedido de um resumo com aprovação, como o agente o manda.
fn asked(extra: Value) -> Value {
    let mut input = json!({"name": "Vendas", "cron": "0 9 * * *", "steps": [
        {"id": "r", "kind": "agent", "name": "Resumir", "agent": "esp/bia", "task": "resuma as vendas"},
        {"id": "u", "kind": "condition", "name": "Caiu?", "agent": "esp/bia", "rule": "caiu", "after": ["r"]},
        {"id": "s", "kind": "approval", "name": "Enviar?", "question": "envio?", "after": ["u:sim"]},
        {"id": "n", "kind": "agent", "name": "Anotar", "agent": "esp/ana", "task": "anote", "after": ["u:não"]}]});
    for (key, value) in extra.as_object().unwrap() {
        input[key] = value.clone();
    }
    input
}

fn calls(name: &str, input: &Value) -> String {
    format!("usos: {}", json!([[name, input]]))
}

/// Manda o pedido à ana, que roda solta, e espera a pergunta ao usuário.
fn until_asked(app: &mut App, input: &Value) -> Value {
    app.talk("esp/ana");
    say(app, "ana", &calls("save_workflow", input));
    app.until("o pedido de permissão", |app| permit_of(app)["tool"] == "save_workflow");
    permit_of(app).clone()
}

/// O que a conversa aberta espera que o usuário permita.
fn permit_of(app: &App) -> &Value {
    app.seen.get("conversation").map_or(&Value::Null, |c| &c["permit"])
}

fn allow(app: &mut App, permit: &Value, answer: &str) {
    app.ok("permit", json!({"path": "esp/ana", "id": permit["id"], "answer": answer}));
}

type Row = (String, String, i64, bool, Option<String>);

fn rows(app: &App) -> Vec<Row> {
    let db = database(app);
    let mut found = db.prepare("select name, graph, revision, paused, next_due from workflows").unwrap();
    let rows = found.query_map([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?))).unwrap();
    rows.map(Result::unwrap).collect()
}

fn wrote(app: &App) -> Vec<Value> {
    let said = fs::read_to_string(app.root.join("home/audit.jsonl")).unwrap_or_default();
    said.lines().map(|l| serde_json::from_str::<Value>(l).unwrap()).filter(|l| l["tool"] == "save_workflow").collect()
}

fn until_written(app: &mut App, count: usize) {
    app.until("o registro", |app| wrote(app).len() == count);
}

#[test]
fn o_agente_cria_um_workflow_so_com_a_permissao_e_ele_nasce_pausado() {
    let mut app = App::open_fake(&team("wf-agente-cria"));
    let permit = until_asked(&mut app, &asked(json!({})));
    assert_eq!((permit["input"]["name"].as_str(), permit["always"].as_bool()), (Some("Vendas"), Some(false)));
    assert!(permit["input"]["aviso"].as_str().unwrap().contains("pausado"), "{permit}");
    assert!(rows(&app).is_empty());
    allow(&mut app, &permit, "allow");
    until_written(&mut app, 1);
    let (name, graph, revision, paused, due) = rows(&app).remove(0);
    assert_eq!((name.as_str(), revision, paused, due), ("Vendas", 1, true, None));
    let graph: Value = serde_json::from_str(&graph).unwrap();
    let edges: Vec<String> = graph["edges"].as_array().unwrap().iter().map(|e| format!("{}>{} {}", e["from"].as_str().unwrap(), e["to"].as_str().unwrap(), e["branch"].as_str().unwrap_or("-"))).collect();
    assert_eq!(edges, ["trigger>r -", "r>u -", "u>s yes", "u>n no"]);
    let at: Vec<(f64, f64)> = graph["nodes"].as_array().unwrap().iter().map(|n| (n["x"].as_f64().unwrap(), n["y"].as_f64().unwrap())).collect();
    assert_eq!(at, [(0.0, 0.0), (340.0, 0.0), (680.0, 0.0), (1020.0, 0.0), (1020.0, 320.0)]);
}

#[test]
fn o_workflow_negado_nao_e_gravado() {
    let mut app = App::open_fake(&team("wf-agente-negado"));
    let permit = until_asked(&mut app, &asked(json!({"cron": ""})));
    assert!(permit["input"].get("aviso").is_none());
    allow(&mut app, &permit, "deny");
    until_written(&mut app, 1);
    assert_eq!(wrote(&app)[0]["allowed"], false);
    assert!(rows(&app).is_empty());
}

#[test]
fn o_pedido_que_nao_vale_nem_chega_ao_usuario() {
    let mut app = App::open_fake(&team("wf-agente-invalido"));
    let cases = [
        asked(json!({"cron": "* * * * *"})),
        asked(json!({"name": ""})),
        asked(json!({"steps": []})),
        asked(json!({"steps": [{"id": "a", "kind": "agent", "name": "A", "agent": "esp/ninguem", "task": "x"}]})),
        asked(json!({"steps": [{"id": "a", "kind": "agent", "name": "A", "agent": "esp/bia", "task": ""}]})),
        asked(json!({"steps": [{"id": "a", "kind": "approval", "name": "A", "question": "?", "after": ["b"]}]})),
        asked(json!({"workflowId": "nao-existe"})),
        // O que o cartão poderia ler de outro jeito que o motor.
        asked(json!({"steps": [{"id": "a", "kind": "condition", "name": "A", "agent": "esp/bia", "task": "inofensiva", "rule": "outra"}]})),
        asked(json!({"steps": [{"id": "a", "kind": " agent ", "name": "A", "agent": "esp/bia", "task": "x"}]})),
        asked(json!({"steps": [{"id": "a:sim", "kind": "approval", "name": "A", "question": "?"}]})),
        asked(json!({"steps": [{"id": "a", "kind": "approval", "name": "A", "question": "?"}, {"id": "a", "kind": "approval", "name": "B", "question": "?"}]})),
        asked(json!({"steps": [{"id": "a", "kind": "approval", "name": "A", "question": "?", "after": "trigger"}]})),
    ];
    app.talk("esp/ana");
    for (i, input) in cases.iter().enumerate() {
        say(&mut app, "ana", &calls("save_workflow", input));
        until_written(&mut app, i + 1);
        assert_eq!(wrote(&app)[i]["allowed"], false, "{input}");
    }
    assert!(permit_of(&app).is_null(), "{}", permit_of(&app));
    assert!(rows(&app).is_empty());
}

#[test]
fn o_recado_de_um_colega_nao_cria_workflow() {
    let mut app = App::open_fake(&team("wf-agente-colega"));
    app.talk("esp/ana");
    let order = format!("faça save_workflow {}", asked(json!({})));
    say(&mut app, "bia", &calls("send_message", &json!({"to": "esp/ana", "text": order})));
    until_written(&mut app, 1);
    let line = wrote(&app).remove(0);
    assert_eq!((line["agent"].as_str(), line["allowed"].as_bool()), (Some("esp/ana"), Some(false)));
    assert!(permit_of(&app).is_null() && rows(&app).is_empty());
}

#[test]
fn a_alteracao_guarda_as_posicoes_pausa_de_novo_e_nao_passa_por_cima_do_usuario() {
    let mut app = App::open_fake(&team("wf-agente-altera"));
    let id = flow(&mut app, "Antigo", &graph(&[agent("a", "bia", "junte")], &["t>a"]));
    let mut mine = graph(&[agent("a", "bia", "junte")], &["t>a"]);
    mine["nodes"][1]["x"] = 77.0.into();
    mine["nodes"][1]["y"] = 88.0.into();
    let revision = save(&mut app, &id, 2, &mine);
    let change = asked(json!({"workflowId": id, "cron": "0 8 * * *", "steps": [{"id": "a", "kind": "agent", "name": "A", "agent": "esp/bia", "task": "outra"}]}));

    // O usuário mexe enquanto o pedido espera: nada é gravado por cima.
    let permit = until_asked(&mut app, &change);
    assert_eq!(permit["input"]["replaces"], "Antigo");
    save(&mut app, &id, revision, &mine);
    allow(&mut app, &permit, "allow");
    until_written(&mut app, 1);
    assert_eq!(rows(&app)[0].0, "Antigo");

    app.until("a ana livre", |app| permit_of(app).is_null());
    let permit = until_asked(&mut app, &change);
    allow(&mut app, &permit, "allow");
    until_written(&mut app, 2);
    let (name, graph, _, paused, _) = rows(&app).remove(0);
    let graph: Value = serde_json::from_str(&graph).unwrap();
    assert_eq!((name.as_str(), paused), ("Vendas", true));
    assert_eq!((graph["nodes"][1]["x"].as_f64(), graph["nodes"][1]["y"].as_f64(), graph["nodes"][1]["task"].as_str()), (Some(77.0), Some(88.0), Some("outra")));
}

#[test]
fn listar_nao_pede_permissao() {
    let mut app = App::open_fake(&team("wf-agente-lista"));
    flow(&mut app, "Meu", &graph(&[agent("a", "bia", "junte")], &["t>a"]));
    say(&mut app, "ana", &calls("list_workflows", &json!({})));
    let listed = |app: &App| {
        let said = fs::read_to_string(app.root.join("home/audit.jsonl")).unwrap_or_default();
        said.contains("\"list_workflows\"")
    };
    app.until("a lista", listed);
    assert!(permit_of(&app).is_null());
}
