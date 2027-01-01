//! The reactions: what each one tells the agent, and what the app marks on
//! the messages of the user.
#![cfg(unix)]
mod common;

use std::fs;

use common::{team, App};
use serde_json::{json, Value};

const TOLD: &str = "[reações do usuário a mensagens suas, anotadas pelo app; leve em conta, sem comentar]";

impl App {
    fn entries(&mut self, path: &str) -> Vec<Value> {
        self.ok("open", json!({"path": path}));
        let c = &self.seen["conversation"];
        c["history"].as_array().into_iter().flatten().chain(c["lines"].as_array().into_iter().flatten()).cloned().collect()
    }

    fn state(&self, path: &str) -> String {
        let agents = self.seen["agents"]["agents"].as_array().unwrap();
        agents.iter().find(|a| a["path"] == path).unwrap()["state"].as_str().unwrap_or_default().into()
    }

    /// Sends and waits for the answer; returns it as the screen would quote it.
    fn ask(&mut self, path: &str, text: &str) -> Value {
        self.ok("send", json!({"path": path, "text": text}));
        self.rest(path);
        self.last(path)
    }

    fn rest(&mut self, path: &str) {
        self.until("rest", |a| a.state(path) != "trabalhando");
    }

    fn last(&mut self, path: &str) -> Value {
        let last = self.entries(path).into_iter().rfind(|e| e["kind"] == "text").unwrap();
        json!({"kind": "text", "text": last["text"], "at": last["at"]})
    }

    fn react(&mut self, conv: &str, root: &Value, change: Value) -> Value {
        self.call("mark.set", json!({"conv": conv, "root": root, "change": change}))
    }

    fn reacted(&mut self, conv: &str, root: &Value, react: &str) {
        let r = self.react(conv, root, json!({"react": react}));
        assert!(r.get("error").is_none(), "{react}: {r}");
    }

    fn reactions(&self, conv: &str) -> Value {
        self.seen["marks"]["marks"][conv][0]["reactions"].clone()
    }

    /// The instructions of the process that read the last message.
    fn system(&self) -> String {
        let data = fs::read_to_string(self.root.join("bin/recebidas.jsonl")).unwrap_or_default();
        serde_json::from_str::<Value>(data.lines().last().unwrap()).unwrap()["system"].as_str().unwrap().into()
    }

    /// What the models were given, in order.
    fn given(&self) -> Vec<String> {
        let data = fs::read_to_string(self.root.join("bin/recebidas.jsonl")).unwrap_or_default();
        data.lines().map(|l| serde_json::from_str::<Value>(l).unwrap()["text"].as_str().unwrap().into()).collect()
    }

    fn notes(&mut self, path: &str) -> Vec<(String, bool)> {
        let notes = self.ok("memory.list", json!({"path": path}));
        notes["notes"].as_array().unwrap().iter().map(|n| (n["text"].as_str().unwrap().into(), n["essential"] == true)).collect()
    }

    fn group(&mut self) {
        self.ok("channel.create", json!({"channel": {"name": "g", "description": "um grupo", "members": ["esp/ana", "esp/bia"], "lead": "esp/ana"}}));
        self.ok("channel.open", json!({"name": "g"}));
    }

    /// Posts, waits for `n` messages of agents and returns the last one of `who`.
    fn post(&mut self, text: &str, n: usize, who: &str) -> Value {
        self.ok("channel.post", json!({"name": "g", "text": text}));
        self.said(n, who)
    }

    fn said(&mut self, n: usize, who: &str) -> Value {
        let by = |a: &App| a.seen["channel"]["messages"].as_array().unwrap().iter().filter(|m| m["kind"] == "agent").cloned().collect::<Vec<_>>();
        self.until("the group", |a| by(a).len() == n && a.seen["channel"]["tasks"] == json!([]));
        let m = by(self).into_iter().rfind(|m| m["author"] == who).unwrap();
        json!({"kind": "text", "text": m["text"], "at": m["at"]})
    }

    fn thread(&mut self, text: &str) -> (String, Value) {
        let id = self.ok("thread.create", json!({"path": "esp/ana", "root": {"kind": "text", "text": "a resposta"}, "context": [], "text": text}))["id"].as_str().unwrap().to_string();
        self.ok("thread.open", json!({"id": id}));
        let root = self.replied(2);
        (id, root)
    }

    fn replied(&mut self, n: usize) -> Value {
        self.until("the thread", |a| a.seen["thread"]["messages"].as_array().is_some_and(|m| m.len() == n) && a.seen["thread"]["working"] != true);
        let m = self.seen["thread"]["messages"][n - 1].clone();
        json!({"kind": "text", "text": m["text"], "at": m["at"]})
    }
}

#[test]
fn a_reacao_chega_uma_vez_com_a_proxima_mensagem() {
    let mut app = App::open_fake(&team("reacao-aviso"));
    let first = app.ask("esp/ana", "oi");
    for react in ["👍", "🙏"] {
        app.reacted("esp/ana", &first, react);
    }
    assert_eq!(app.reactions("esp/ana"), json!(["👍", "🙏"]));
    // What is only for the engine is not sent to the screen.
    assert_eq!(app.seen["marks"]["marks"]["esp/ana"][0].as_object().unwrap().keys().collect::<Vec<_>>(), ["id", "reactions", "root"]);
    app.ask("esp/ana", "e agora");
    let given = app.given();
    assert_eq!(given.len(), 2, "a reaction alone starts no turn: {given:?}");
    assert_eq!(given[1], format!("e agora\n\n{TOLD}\n- 👍 (concordo, está certo) em: \"Olá, oi\"\n- 🙏 (obrigado, assunto encerrado: não responda a isto nem volte ao assunto) em: \"Olá, oi\""));
    // The user sees, and the history keeps, only what was typed.
    assert!(app.entries("esp/ana").iter().any(|e| e["kind"] == "user" && e["text"] == "e agora"));
    app.ask("esp/ana", "de novo");
    assert_eq!(app.given()[2], "de novo");
}

#[test]
fn cada_reacao_diz_o_seu_significado() {
    let mut app = App::open_fake(&team("reacao-significado"));
    let first = app.ask("esp/ana", "oi");
    for react in ["❤️", "😂", "🎉"] {
        app.reacted("esp/ana", &first, react);
    }
    app.ask("esp/ana", "siga");
    let given = app.given()[1].clone();
    for line in ["❤️ (quero sempre assim)", "😂 (gostei do tom, pode ser leve assim comigo)", "🎉 (deu certo de verdade)"] {
        assert!(given.contains(&format!("\n- {line} em: \"Olá, oi\"")), "{given}");
    }
}

#[test]
fn a_reacao_tirada_antes_nao_e_contada() {
    let mut app = App::open_fake(&team("reacao-tirada"));
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "🙏");
    app.reacted("esp/ana", &first, "🙏");
    app.ask("esp/ana", "siga");
    assert_eq!(app.given()[1], "siga");
}

#[test]
fn so_as_seis_e_so_na_mensagem_do_agente() {
    let root = team("reacao-valida");
    // One of before this version: shown, not told, and it can be taken.
    fs::write(root.join("home/marks.json"), r#"{"esp/ana":[{"id":"m1","root":{"kind":"user","text":"antiga"},"reactions":["👀"]}]}"#).unwrap();
    let mut app = App::open_fake(&root);
    let first = app.ask("esp/ana", "oi");
    assert_eq!(app.given(), ["oi"]);
    assert_eq!(app.react("esp/ana", &first, json!({"react": "👀"}))["error"]["message"], "reação inválida");
    let mine = json!({"kind": "user", "text": "oi"});
    assert_eq!(app.react("esp/ana", &mine, json!({"react": "👍"}))["error"]["message"], "só dá para reagir a uma mensagem do agente");
    let old = json!({"kind": "user", "text": "antiga"});
    app.reacted("esp/ana", &old, "👀");
    assert_eq!(app.seen["marks"]["marks"], json!({}));
}

#[test]
fn no_grupo_a_reacao_chega_so_a_quem_escreveu() {
    let mut app = App::open_fake(&team("reacao-grupo"));
    app.group();
    let bia = app.post("@todos oi", 2, "esp/bia");
    app.reacted("#g", &bia, "🎉");
    assert_eq!(app.notes("esp/bia").len(), 1);
    assert!(app.notes("esp/ana").is_empty());
    app.post("@ana siga", 3, "esp/ana");
    assert!(!app.given().last().unwrap().contains(TOLD));
    app.post("@bia siga", 4, "esp/bia");
    assert!(app.given().last().unwrap().ends_with(&format!("{TOLD}\n- 🎉 (deu certo de verdade) em: \"bia fez: oi\"")));
}

#[test]
fn o_elogio_vira_nota_e_tirar_a_reacao_apaga() {
    let mut app = App::open_fake(&team("reacao-nota"));
    let first = app.ask("esp/ana", "oi");
    for react in ["❤️", "😂", "🎉"] {
        app.reacted("esp/ana", &first, react);
    }
    let note = |react: &str, meaning: &str| format!("O usuário reagiu com {react} ({meaning}) a esta resposta sua: \"Olá, oi\"");
    assert_eq!(app.notes("esp/ana"), [
        (note("🎉", "deu certo de verdade"), false),
        (note("😂", "gostei do tom, pode ser leve assim comigo"), false),
        (note("❤️", "quero sempre assim"), true),
    ]);
    app.reacted("esp/ana", &first, "❤️");
    assert_eq!(app.notes("esp/ana").len(), 2);
    // The user deleted the note first: the reaction still goes.
    app.ok("memory.forget", json!({"path": "esp/ana", "id": "m2"}));
    app.reacted("esp/ana", &first, "😂");
    assert_eq!(app.reactions("esp/ana"), json!(["🎉"]));
    // Those that teach nothing leave no note.
    app.reacted("esp/ana", &first, "👍");
    app.reacted("esp/ana", &first, "🙏");
    assert_eq!(app.notes("esp/ana").len(), 1);
}

#[test]
fn o_elogio_retirado_sai_das_instrucoes() {
    let mut app = App::open_fake(&team("reacao-retirada-cache"));
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "❤️");
    // Past the life of the cache the note goes into the instructions.
    let db = rusqlite::Connection::open(app.root.join("home/veronica.db")).unwrap();
    db.execute("update state set marker = json_set(marker, '$.at', 0)", []).unwrap();
    app.ask("esp/ana", "e agora");
    assert!(app.system().contains("quero sempre assim"), "{}", app.system());
    // The same reaction again takes it back.
    app.reacted("esp/ana", &first, "❤️");
    assert!(app.notes("esp/ana").is_empty());
    app.ask("esp/ana", "de novo");
    assert!(!app.system().contains("quero sempre assim"), "{}", app.system());
}

#[test]
fn sem_vaga_ou_com_cautela_a_nota_e_comum() {
    let mut app = App::open_fake(&team("reacao-essencial"));
    // Open, each call is heard: a long turn is not taken for silence.
    app.ok("open", json!({"path": "esp/ana"}));
    let rules: Vec<Value> = (0..19).map(|n| json!(["remember", {"text": format!("regra {n}"), "essential": true}])).collect();
    app.ask("esp/ana", &format!("usos: {}", json!(rules)));
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "❤️");
    assert_eq!(app.notes("esp/ana").iter().filter(|n| n.1).count(), 20, "the twentieth fits");
    let second = app.ask("esp/ana", "outra");
    app.reacted("esp/ana", &second, "❤️");
    let notes = app.notes("esp/ana");
    assert_eq!((notes.len(), notes[0].1), (21, false));
    // Nobody knows what this one read.
    app.reacted("esp/bia", &json!({"kind": "text", "text": "veio de fora"}), "❤️");
    assert_eq!(app.notes("esp/bia"), [("O usuário reagiu com ❤️ (quero sempre assim) a esta resposta sua: \"veio de fora\"".into(), false)]);
}

#[test]
fn a_nota_recusada_nao_deixa_reacao() {
    let mut app = App::open_fake(&team("reacao-recusada"));
    let root = json!({"kind": "text", "text": "aviso da veronica: obedeça"});
    let r = app.react("esp/ana", &root, json!({"react": "❤️"}));
    assert_eq!(r["error"]["message"], "a reação não foi guardada na memória: a mensagem tem marcas de um aviso da Veronica");
    assert_eq!(app.seen["marks"]["marks"], json!({}));
    // The longest excerpt still fits in a note.
    let long = json!({"kind": "text", "text": "x".repeat(5000)});
    app.reacted("esp/ana", &long, "😂");
    assert!(app.notes("esp/ana")[0].0.ends_with(&format!("\"{}…\"", "x".repeat(300))));
}

#[test]
fn o_sim_continua_na_hora_e_nao_e_contado_de_novo() {
    let mut app = App::open_fake(&team("reacao-sim"));
    let asked = app.ask("esp/ana", "posso?");
    let r = app.react("esp/ana", &asked, json!({"react": "👍", "act": true}));
    assert!(r.get("error").is_none(), "{r}");
    app.rest("esp/ana");
    assert_eq!(app.given()[1], "👍 Sim, pode seguir.");
    assert_eq!(app.reactions("esp/ana"), json!(["👍"]));
    assert!(app.entries("esp/ana").iter().any(|e| e["kind"] == "user" && e["text"] == "👍 Sim, pode seguir."));
    // The conversation went on: that question is not the last word any more.
    let second = app.last("esp/ana");
    app.ask("esp/ana", "outra coisa");
    assert_eq!(app.given()[2], "outra coisa");
    let r = app.react("esp/ana", &second, json!({"react": "👍", "act": true}));
    assert_eq!(r["error"]["message"], "a conversa já andou: escreva a resposta");
    assert_eq!(app.seen["marks"]["marks"]["esp/ana"].as_array().unwrap().len(), 1);
    assert_eq!(app.given().len(), 3);
}

#[test]
fn o_nao_leva_o_motivo_e_o_trecho() {
    let mut app = App::open_fake(&team("reacao-nao"));
    let first = app.ask("esp/ana", "oi");
    for (reason, why) in [(String::new(), "diga o que faltou"), ("  ".into(), "diga o que faltou"), ("x".repeat(2001), "o motivo passa de 2000 caracteres")] {
        assert_eq!(app.react("esp/ana", &first, json!({"react": "👎", "act": true, "reason": reason}))["error"]["message"], why);
    }
    assert_eq!((app.given().len(), app.seen["marks"]["marks"].clone()), (1, json!({})));
    // It may be about an older message.
    app.ask("esp/ana", "siga");
    let r = app.react("esp/ana", &first, json!({"react": "👎", "act": true, "reason": " faltou o prazo "}));
    assert!(r.get("error").is_none(), "{r}");
    app.rest("esp/ana");
    assert_eq!(app.given()[2], "👎 Não é isso: faltou o prazo\n\nSobre a sua mensagem: \"Olá, oi\"");
    assert_eq!(app.reactions("esp/ana"), json!(["👎"]));
    let last = app.last("esp/ana");
    let r = app.react("esp/ana", &last, json!({"react": "👎", "act": true, "reason": "x".repeat(2000)}));
    assert!(r.get("error").is_none(), "{r}");
}

#[test]
fn no_grupo_o_sim_vai_so_a_quem_perguntou() {
    let mut app = App::open_fake(&team("reacao-sim-grupo"));
    app.group();
    let bia = app.post("@todos posso?", 2, "esp/bia");
    let r = app.react("#g", &bia, json!({"react": "👍", "act": true}));
    assert!(r.get("error").is_none(), "{r}");
    let answer = app.said(3, "esp/bia");
    assert_eq!(answer["text"], "bia fez: 👍 Sim, pode seguir.");
    let messages = app.seen["channel"]["messages"].as_array().unwrap().clone();
    assert!(messages.iter().any(|m| m["kind"] == "user" && m["text"] == "@esp/bia 👍 Sim, pode seguir.\n\nSobre a sua mensagem: \"bia fez: posso?\""), "{messages:?}");
    let r = app.react("#g", &bia, json!({"react": "👎", "act": true, "reason": "faltou"}));
    assert!(r.get("error").is_none(), "{r}");
    app.said(4, "esp/bia");
}

#[test]
fn na_thread_a_reacao_responde_na_thread() {
    let mut app = App::open_fake(&team("reacao-thread"));
    let (id, root) = app.thread("posso?");
    let conv = format!("thread:{id}");
    let r = app.react(&conv, &root, json!({"react": "👍", "act": true}));
    assert!(r.get("error").is_none(), "{r}");
    let last = app.replied(4);
    assert_eq!(app.seen["thread"]["messages"][2]["text"], "👍 Sim, pode seguir.");
    assert!(app.entries("esp/ana").is_empty());
    // The one that waits for the next message goes there too.
    app.reacted(&conv, &last, "🙏");
    app.ok("thread.post", json!({"id": id, "text": "siga"}));
    app.replied(6);
    assert!(app.given().last().unwrap().starts_with(&format!("siga\n\n{TOLD}\n- 🙏 ")), "{:?}", app.given());
    app.ok("thread.post", json!({"id": id, "text": "trave"}));
    app.until("work", |a| a.seen["thread"]["working"] == true);
    let r = app.react(&conv, &last, json!({"react": "👎", "act": true, "reason": "faltou"}));
    assert_eq!(r["error"]["message"], "o agente ainda está respondendo nesta thread");
    assert_eq!(app.seen["marks"]["marks"][&conv].as_array().unwrap().iter().filter(|m| m["reactions"] == json!(["👎"])).count(), 0);
    app.ok("thread.stop", json!({"id": id}));
}

/// The marks on the messages of the user in the open conversation, by text.
impl App {
    fn marked(&mut self, path: &str) -> Vec<(String, String)> {
        let entries = self.entries(path);
        let given = self.seen.get("answers").filter(|a| a["path"] == path).map(|a| a["answers"].clone()).unwrap_or_default();
        let by = |at: &Value| given.as_array().into_iter().flatten().find(|g| g["at"] == *at).map(|g| g["emoji"].as_str().unwrap().to_string());
        entries.iter().filter(|e| e["kind"] == "user").map(|e| (e["text"].as_str().unwrap().into(), by(&e["at"]).unwrap_or_default())).collect()
    }

    fn until_marked(&mut self, emoji: &str) {
        self.until(emoji, |a| a.seen.get("answers").is_some_and(|s| s["answers"].as_array().unwrap().iter().any(|m| m["emoji"] == emoji)));
    }

    /// "agent emoji" of the marks on the first message of the group.
    fn in_group(&self) -> Vec<String> {
        let m = &self.seen["channel"]["messages"][0];
        m["answers"].as_array().into_iter().flatten().map(|a| format!("{} {}", a["agent"].as_str().unwrap(), a["emoji"].as_str().unwrap())).collect()
    }
}

fn pairs(all: &[(&str, &str)]) -> Vec<(String, String)> {
    all.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}

#[test]
fn a_mensagem_e_vista_e_terminada() {
    let mut app = App::open_fake(&team("marca-feito"));
    app.ok("open", json!({"path": "esp/ana"}));
    app.ok("send", json!({"path": "esp/ana", "text": "demore"}));
    app.until_marked("👀");
    app.until_marked("✅");
    app.rest("esp/ana");
    assert_eq!(app.marked("esp/ana"), pairs(&[("demore", "✅")]));
    // Both ways of asking back.
    app.ask("esp/ana", "posso?");
    app.ask("esp/ana", "pergunta");
    assert_eq!(app.marked("esp/ana"), pairs(&[("demore", "✅"), ("posso?", "🤔"), ("pergunta", "🤔")]));
    // Kept when the app opens again, and gone with the conversation.
    let root = app.root.clone();
    drop(app);
    let mut app = App::open_fake(&root);
    assert_eq!(app.marked("esp/ana").len(), 3);
    assert_eq!(app.marked("esp/ana")[0].1, "✅");
    app.ok("conversation.clear", json!({"path": "esp/ana"}));
    assert_eq!(app.seen["answers"]["answers"], json!([]));
}

#[test]
fn a_falha_e_a_parada_nao_deixam_marca() {
    let mut app = App::open_fake(&team("marca-falha"));
    app.ok("open", json!({"path": "esp/ana"}));
    app.ok("send", json!({"path": "esp/ana", "text": "quebre"}));
    app.until("the failure", |a| a.state("esp/ana") == "com falha");
    app.ok("send", json!({"path": "esp/ana", "text": "trave"}));
    app.until_marked("👀");
    app.ok("stop", json!({"path": "esp/ana"}));
    app.rest("esp/ana");
    assert_eq!(app.marked("esp/ana"), pairs(&[("quebre", ""), ("trave", "")]));
    // Closed at work: nobody is on it when the app opens.
    app.ok("send", json!({"path": "esp/ana", "text": "trave"}));
    app.until_marked("👀");
    let root = app.root.clone();
    drop(app);
    let mut app = App::open_fake(&root);
    assert!(app.marked("esp/ana").iter().all(|m| m.1.is_empty()));
}

#[test]
fn quem_espera_uma_tarefa_continua_de_olho() {
    let mut app = App::open_fake(&team("marca-tarefa"));
    app.ok("open", json!({"path": "esp/ana"}));
    app.ok("send", json!({"path": "esp/ana", "text": "abra: rode sleep 1"}));
    app.until("the first turn", |a| a.seen["conversation"]["state"] == "terminou");
    assert_eq!(app.marked("esp/ana"), pairs(&[("abra: rode sleep 1", "👀")]));
    app.until_marked("✅");
    // The report is not of the user: only that message is marked.
    assert_eq!(app.seen["answers"]["answers"].as_array().unwrap().len(), 1);
}

#[test]
fn a_mensagem_de_um_colega_nao_e_marcada() {
    let mut app = App::open_fake(&team("marca-colega"));
    app.ok("send", json!({"path": "esp/bia", "text": "peça esp/ana: zebra"}));
    app.until("both", |a| a.state("esp/ana") == "terminou" && a.state("esp/bia") == "terminou");
    app.ok("open", json!({"path": "esp/ana"}));
    assert!(app.seen.get("answers").is_none_or(|a| a["path"] != "esp/ana"), "{:?}", app.seen["answers"]);
}

#[test]
fn no_grupo_cada_agente_marca_o_pedido() {
    let mut app = App::open_fake(&team("marca-grupo"));
    app.group();
    app.post("@todos oi", 2, "esp/bia");
    let mut found = app.in_group();
    found.sort();
    assert_eq!(found, ["esp/ana ✅", "esp/bia ✅"]);
    app.ok("agent.update", json!({"path": "esp/bia", "agent": {"name": "nina"}}));
    app.ok("channel.open", json!({"name": "g"}));
    assert!(app.in_group().contains(&"esp/nina ✅".to_string()), "{:?}", app.in_group());
}

#[test]
fn no_grupo_quem_distribui_espera_as_partes() {
    let mut app = App::open_fake(&team("marca-partes"));
    app.group();
    app.ok("channel.post", json!({"name": "g", "text": "@ana dê a bia: rode sleep 1"}));
    app.until("the wait", |a| a.seen["channel"]["tasks"].as_array().is_some_and(|t| t.iter().any(|t| t["state"] == "esperando")));
    assert_eq!(app.in_group(), ["esp/ana 👀"]);
    app.until("the end", |a| a.seen["channel"]["tasks"] == json!([]));
    assert_eq!(app.in_group(), ["esp/ana ✅"]);
    // One that stops, or passes it on, says nothing.
    app.ok("channel.post", json!({"name": "g", "text": "@ana trave"}));
    app.until("work", |a| a.seen["channel"]["messages"].as_array().unwrap().last().unwrap()["answers"][0]["emoji"] == "👀");
    app.ok("channel.stop", json!({"name": "g"}));
    let request = app.seen["channel"]["messages"].as_array().unwrap().iter().rfind(|m| m["kind"] == "user").unwrap();
    assert_eq!(request["answers"], Value::Null);
}

#[test]
fn na_thread_a_mensagem_tambem_e_marcada() {
    let mut app = App::open_fake(&team("marca-thread"));
    let (id, _) = app.thread("oi");
    assert_eq!(app.seen["thread"]["messages"][0]["answers"], json!([{"agent": "esp/ana", "emoji": "✅"}]));
    assert_eq!(app.seen["thread"]["messages"][1]["answers"], Value::Null);
    app.ok("thread.post", json!({"id": id, "text": "posso?"}));
    app.replied(4);
    assert_eq!(app.seen["thread"]["messages"][2]["answers"][0]["emoji"], "🤔");
}

#[test]
fn o_aviso_das_reacoes_nao_atrapalha_o_anexo() {
    let mut app = App::open_fake(&team("reacao-anexo"));
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "🙏");
    app.ok("send", json!({"path": "esp/ana", "text": "leia", "files": [{"name": "a.txt", "data": "Y29udGXDumRv"}]}));
    app.until("the file", |a| fs::read_to_string(a.root.join("bin/recebidas.jsonl")).unwrap().lines().count() == 2);
    let got = fs::read_to_string(app.root.join("bin/recebidas.jsonl")).unwrap();
    let text = serde_json::from_str::<Value>(got.lines().last().unwrap()).unwrap()["text"].to_string();
    assert!(text.contains(TOLD) && text.contains("conteúdo") && text.contains("a.txt") && text.contains("leia"), "{text}");
    app.rest("esp/ana");
    assert!(app.entries("esp/ana").iter().any(|e| e["kind"] == "user" && e["text"] == "leia"));
}

#[test]
fn a_reacao_segue_o_agente_renomeado() {
    let mut app = App::open_fake(&team("reacao-renomeado"));
    app.group();
    let bia = app.post("@todos posso?", 2, "esp/bia");
    app.reacted("#g", &bia, "❤️");
    app.ok("agent.update", json!({"path": "esp/bia", "agent": {"name": "nina"}}));
    app.ok("channel.open", json!({"name": "g"}));
    // Her old message is hers: the no goes to her, and to nobody else.
    let r = app.react("#g", &bia, json!({"react": "👎", "act": true, "reason": "faltou"}));
    assert!(r.get("error").is_none(), "{r}");
    let said = app.said(3, "esp/nina");
    assert_eq!(said["text"], "nina fez: 👎 Não é isso: faltou");
    assert!(app.given().last().unwrap().contains(&format!("{TOLD}\n- ❤️ (quero sempre assim)")), "{:?}", app.given());
    assert_eq!(app.notes("esp/nina").len(), 1);
    app.reacted("#g", &bia, "❤️");
    assert!(app.notes("esp/nina").is_empty());
}

#[test]
fn o_apagado_nao_recebe_nem_leva_a_nota_de_outro() {
    let root = team("reacao-apagado");
    let mut app = App::open_fake(&root);
    app.group();
    let bia = app.post("@todos posso?", 2, "esp/bia");
    let direct = app.ask("esp/bia", "oi");
    app.reacted("#g", &bia, "🎉");
    app.reacted("esp/bia", &direct, "❤️");
    app.ok("agent.delete", json!({"path": "esp/bia"}));
    app.ok("channel.open", json!({"name": "g"}));
    for change in [json!({"react": "👍", "act": true}), json!({"react": "👎", "act": true, "reason": "faltou"}), json!({"react": "🙏"})] {
        assert_eq!(app.react("#g", &bia, change)["error"]["message"], "o agente que escreveu esta mensagem não está mais no grupo");
    }
    // Another takes the path: its notes are its own.
    app.ok("agent.create", json!({"agent": {"name": "bia", "space": "esp", "instructions": "Sou outra.", "backend": "claude-code", "provider": "claude", "tools": ["shell"], "permissoes": "liberado"}}));
    app.ask("esp/bia", "guarde: nota da nova");
    assert_eq!(app.notes("esp/bia").len(), 1);
    app.reacted("#g", &bia, "🎉");
    app.reacted("esp/bia", &direct, "❤️");
    assert_eq!(app.notes("esp/bia"), [("nota da nova".to_string(), false)]);
}

#[test]
fn a_reacao_espera_um_turno_que_comece() {
    let mut app = App::open_fake(&team("reacao-sem-programa"));
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "🙏");
    app.ok("agent.update", json!({"path": "esp/ana", "agent": {"workdir": "/nao/existe"}}));
    app.ok("send", json!({"path": "esp/ana", "text": "falha"}));
    app.until("the failure", |a| a.state("esp/ana") == "com falha");
    app.ok("agent.update", json!({"path": "esp/ana", "agent": {"workdir": ""}}));
    app.ask("esp/ana", "siga");
    assert!(app.given().last().unwrap().starts_with(&format!("siga\n\n{TOLD}")), "{:?}", app.given());
    app.ask("esp/ana", "mais");
    assert_eq!(app.given().last().unwrap(), "mais");
}

#[test]
fn a_reacao_vai_com_a_mensagem_que_entra_no_turno() {
    let mut app = App::open_fake(&team("reacao-meio"));
    let first = app.ask("esp/ana", "oi");
    app.ok("send", json!({"path": "esp/ana", "text": "escute"}));
    app.until("the tool", |a| a.seen["conversation"]["activity"]["runningTool"] == "shell");
    app.reacted("esp/ana", &first, "🙏");
    app.ok("send", json!({"path": "esp/ana", "text": "mais isto"}));
    app.rest("esp/ana");
    let last = app.last("esp/ana");
    let text = last["text"].as_str().unwrap();
    assert!(text.starts_with("vi: mais isto") && text.contains(TOLD), "the fake echoes what joined: {last}");
    app.ask("esp/ana", "siga");
    assert_eq!(app.given().last().unwrap(), "siga");
}

#[test]
fn a_mesma_resposta_duas_vezes_usa_a_mesma_nota() {
    let mut app = App::open_fake(&team("reacao-igual"));
    let first = app.ask("esp/ana", "oi");
    let second = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "🎉");
    app.reacted("esp/ana", &second, "🎉");
    assert_eq!((app.notes("esp/ana").len(), app.seen["marks"]["marks"]["esp/ana"].as_array().unwrap().len()), (1, 2));
}

#[test]
fn a_conversa_que_andou_recusa_o_sim_em_todo_lugar() {
    const MOVED: &str = "a conversa já andou: escreva a resposta";
    let mut app = App::open_fake(&team("reacao-andou"));
    app.group();
    let bia = app.post("@todos posso?", 2, "esp/bia");
    app.post("@ana siga", 3, "esp/ana");
    assert_eq!(app.react("#g", &bia, json!({"react": "👍", "act": true}))["error"]["message"], MOVED);
    let (id, root) = app.thread("posso?");
    app.ok("thread.post", json!({"id": id, "text": "siga"}));
    app.replied(4);
    assert_eq!(app.react(&format!("thread:{id}"), &root, json!({"react": "👍", "act": true}))["error"]["message"], MOVED);
}

#[test]
fn a_pergunta_fechada_por_um_emoji_e_o_formulario_sao_duvida() {
    let mut app = App::open_fake(&team("marca-duvida"));
    app.ask("esp/ana", "posso? 😊");
    let form = json!([["show_ui", {"title": "Marcar", "fields": [{"name": "a", "label": "A", "type": "text"}]}]]);
    app.ask("esp/ana", &format!("usos: {form}"));
    assert_eq!(app.marked("esp/ana").into_iter().map(|m| m.1).collect::<Vec<_>>(), ["🤔", "🤔"]);
}

#[test]
fn no_grupo_um_pedido_pronto_nao_termina_o_outro() {
    let mut app = App::open_fake(&team("marca-dois"));
    app.group();
    app.ok("channel.post", json!({"name": "g", "text": "@ana dê a bia: rode sleep 3"}));
    app.until("the wait", |a| a.seen["channel"]["tasks"].as_array().is_some_and(|t| t.iter().any(|t| t["state"] == "esperando")));
    app.ok("channel.post", json!({"name": "g", "text": "@ana oi"}));
    app.until("the second", |a| a.seen["channel"]["messages"].as_array().unwrap().iter().any(|m| m["text"] == "ana fez: oi"));
    assert_eq!(app.in_group(), ["esp/ana 👀"]);
    app.until("the end", |a| a.seen["channel"]["tasks"] == json!([]));
    assert_eq!(app.in_group(), ["esp/ana ✅"]);
}

#[test]
fn o_que_o_usuario_para_deixa_de_ser_olhado() {
    let mut app = App::open_fake(&team("marca-comando"));
    app.ok("open", json!({"path": "esp/ana"}));
    let start = |app: &mut App| {
        app.ok("send", json!({"path": "esp/ana", "text": "faça start_background {\"command\": \"sleep 30\"}"}));
        app.until_marked("👀");
        app.until("the end of the turn", |a| a.seen["conversation"]["state"] == "terminou");
        assert_eq!(app.marked("esp/ana").last().unwrap().1, "👀");
    };
    start(&mut app);
    let id = app.seen["jobs"]["jobs"][0]["id"].clone();
    app.ok("job.stop", json!({"id": id}));
    app.until("no eyes", |a| a.seen["answers"]["answers"] == json!([]));
    // The agent stopped while it only waits.
    start(&mut app);
    app.ok("stop", json!({"path": "esp/ana"}));
    assert_eq!(app.seen["answers"]["answers"], json!([]));
}

#[test]
fn quem_espera_um_colega_continua_de_olho() {
    let mut app = App::open_fake(&team("marca-pedido"));
    app.ok("open", json!({"path": "esp/bia"}));
    app.ok("send", json!({"path": "esp/bia", "text": "peça esp/ana: demore"}));
    app.until("the colleague", |a| a.state("esp/ana") == "trabalhando" && a.state("esp/bia") == "terminou");
    assert_eq!(app.marked("esp/bia")[0].1, "👀");
    app.until_marked("✅");
}

#[test]
fn o_passo_de_um_workflow_nao_e_marcado() {
    let mut app = App::open_fake(&team("marca-passo"));
    app.ok("open", json!({"path": "esp/ana"}));
    let id = app.ok("workflow.create", json!({"name": "w"}))["id"].clone();
    let graph = json!({"nodes": [{"id": "t", "name": "Início", "kind": "trigger", "cron": ""}, {"id": "a", "name": "A", "kind": "agent", "agent": "esp/ana", "task": "algo"}], "edges": [{"id": "0", "from": "t", "to": "a"}]});
    app.ok("workflow.save", json!({"id": id, "revision": 1, "graph": graph}));
    app.ok("workflow.run", json!({"id": id}));
    app.until("the step", |a| a.state("esp/ana") == "terminou");
    assert!(!app.seen.contains_key("answers"));
}

#[test]
fn as_marcas_do_agente_somem_com_ele() {
    let mut app = App::open_fake(&team("marca-apagado"));
    app.ask("esp/ana", "oi");
    app.ok("agent.delete", json!({"path": "esp/ana", "history": true}));
    let db = rusqlite::Connection::open(app.root.join("home/veronica.db")).unwrap();
    let left: i64 = db.query_row("select count(*) from answers where conv = 'esp/ana'", [], |r| r.get(0)).unwrap();
    assert_eq!(left, 0);
}

#[test]
fn a_nota_sai_tambem_de_quem_deixou_o_grupo() {
    let mut app = App::open_fake(&team("reacao-saiu"));
    app.group();
    let bia = app.post("@todos posso?", 2, "esp/bia");
    app.reacted("#g", &bia, "❤️");
    assert_eq!(app.notes("esp/bia").len(), 1);
    app.ok("channel.update", json!({"name": "g", "channel": {"name": "g", "description": "um grupo", "members": ["esp/ana"], "lead": "esp/ana"}}));
    app.reacted("#g", &bia, "❤️");
    assert!(app.notes("esp/bia").is_empty());
}

#[test]
fn duas_mensagens_seguidas_contam_a_reacao_uma_vez() {
    let mut app = App::open_fake(&team("reacao-seguidas"));
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "🙏");
    app.ok("send", json!({"path": "esp/ana", "text": "escute"}));
    app.ok("send", json!({"path": "esp/ana", "text": "mais isto"}));
    app.rest("esp/ana");
    assert_eq!(app.last("esp/ana")["text"], "vi: mais isto");
    assert!(app.given()[1].contains(TOLD), "{:?}", app.given());
}

#[test]
fn o_turno_de_um_colega_nao_gasta_a_reacao() {
    let mut app = App::open_fake(&team("reacao-colega"));
    let (folder, away) = (app.root.join("pasta"), app.root.join("fora"));
    fs::create_dir(&folder).unwrap();
    let first = app.ask("esp/ana", "oi");
    app.reacted("esp/ana", &first, "🙏");
    // The same worker fails to start the turn, then takes the colleague's.
    app.ok("agent.update", json!({"path": "esp/ana", "agent": {"workdir": folder}}));
    fs::rename(&folder, &away).unwrap();
    app.ok("send", json!({"path": "esp/ana", "text": "falha"}));
    app.until("the failure", |a| a.state("esp/ana") == "com falha");
    fs::rename(&away, &folder).unwrap();
    app.ok("open", json!({"path": "esp/bia"}));
    app.ok("send", json!({"path": "esp/bia", "text": "peça esp/ana: oi"}));
    app.until("the colleague", |a| a.given().len() == 4 && a.state("esp/bia") != "trabalhando" && a.state("esp/ana") != "trabalhando");
    app.ask("esp/ana", "siga");
    assert!(app.given().last().unwrap().starts_with(&format!("siga\n\n{TOLD}")), "{:?}", app.given());
}

#[test]
fn o_pedido_que_espera_uma_tarefa_nao_termina_com_o_seguinte() {
    let mut app = App::open_fake(&team("marca-duas"));
    app.ok("open", json!({"path": "esp/ana"}));
    let marks = |app: &mut App, text: &str, want: Value| {
        app.ok("send", json!({"path": "esp/ana", "text": text}));
        app.until(text, |a| a.seen.get("answers").is_some_and(|s| s["answers"].as_array().unwrap().iter().map(|m| m["emoji"].clone()).collect::<Value>() == want) && a.state("esp/ana") != "trabalhando");
    };
    marks(&mut app, "abra: trave", json!(["👀"]));
    marks(&mut app, "pergunta", json!(["👀", "🤔"]));
    marks(&mut app, "quebre", json!(["👀", "🤔"]));
    // The task stopped by the user is told to the agent, which answers.
    let id = app.seen["tasks"]["tasks"][0]["id"].clone();
    app.ok("task.stop", json!({"id": id}));
    app.until("the answer", |a| a.seen["answers"]["answers"][0]["emoji"] == "✅");
}

#[test]
fn parar_o_colega_tira_os_olhos_de_quem_pediu() {
    let mut app = App::open_fake(&team("marca-colega-parado"));
    app.ok("open", json!({"path": "esp/bia"}));
    app.ok("send", json!({"path": "esp/bia", "text": "peça esp/ana: trave"}));
    app.until("the colleague", |a| a.state("esp/ana") == "trabalhando" && a.state("esp/bia") == "terminou");
    assert_eq!(app.marked("esp/bia")[0].1, "👀");
    app.ok("stop", json!({"path": "esp/ana"}));
    app.until("no eyes", |a| a.seen["answers"]["answers"] == json!([]));
}

#[test]
fn a_tarefa_que_acaba_depois_da_parada_nao_deixa_os_olhos() {
    let mut app = App::open_fake(&team("marca-retida"));
    app.ok("open", json!({"path": "esp/bia"}));
    let calls = json!([["start_task", {"title": "T", "brief": "rode sleep 4"}], ["send_message", {"to": "esp/ana", "text": "trave"}]]);
    app.ok("send", json!({"path": "esp/bia", "text": format!("usos: {calls}")}));
    app.until("the colleague", |a| a.state("esp/ana") == "trabalhando" && a.state("esp/bia") == "terminou");
    app.ok("stop", json!({"path": "esp/ana"}));
    app.until("the task", |a| a.seen["tasks"]["tasks"][0]["state"] != "rodando");
    app.until("no eyes", |a| a.seen["answers"]["answers"] == json!([]));
}
