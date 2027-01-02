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
            let lower = head.to_lowercase();
            // A key that takes a while to be checked.
            if lower.contains("xi-api-key: boa-lenta") {
                std::thread::sleep(std::time::Duration::from_secs(1));
            }
            let by_login = lower.contains("authorization: bearer ouro");
            let public = head.starts_with("GET /v1/voices") && !lower.contains("xi-api-key") && !lower.contains("authorization:");
            let (status, said) = if head.starts_with("POST /v1/text-to-speech/sumida/") {
                ("404 Not Found", r#"{"detail":{"type":"not_found","code":"voice_not_found"}}"#.to_string())
            } else if head.starts_with("GET /v1/voices") && lower.contains("xi-api-key: boa-genero") {
                let voice = |id: &str, gender: &str| json!({"voice_id": id, "name": id, "labels": {"gender": gender}});
                ("200 OK", json!({"voices": [voice("geral", "neutral"), voice("fem1", "female"), voice("fem2", "female"), voice("mas1", "male")]}).to_string())
            } else if head.starts_with("POST /token") {
                // What renews the login: "podre" renews to what is refused.
                let token = if body.contains("renova-podre") { "lata" } else { "ouro" };
                ("200 OK", format!(r#"{{"access_token":"{token}","expires_in":3600}}"#))
            } else if public {
                ("200 OK", r#"{"voices":[{"voice_id":"padrao","name":"Sara"}]}"#.to_string())
            } else if !lower.contains("xi-api-key: boa") && !by_login {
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
    assert!(!said(&heard(&mut app, "audio")).is_empty());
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

/// A login of the ElevenLabs app, as one ended in the browser leaves it.
fn logged(root: &std::path::Path, url: &str, token: &str, refresh: &str, expires: i64) {
    let record = json!({"url": format!("{url}/mcp"), "client_id": "c", "token_endpoint": format!("{url}/token"), "resource": format!("{url}/mcp"), "access_token": token, "refresh_token": refresh, "expires_at": expires});
    let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
    db.execute("insert or replace into apps values ('elevenlabs', ?1)", [record.to_string()]).unwrap();
}

#[test]
fn com_o_login_da_elevenlabs_a_ligacao_fala_sem_chave() {
    let (url, asked) = eleven();
    let root = team("ligacao-login");
    let mut app = App::open_speaking(&root, &url);
    let heard_by = |asked: &Arc<Mutex<Vec<String>>>| asked.lock().unwrap().iter().filter(|r| r.starts_with("POST /v1/text-to-speech/")).cloned().collect::<Vec<_>>();
    assert_eq!(app.ok("call.status", json!({}))["login"], false);

    // Over: it is renewed before the first sentence.
    logged(&root, &url, "velho", "renova", 1);
    let status = app.ok("call.status", json!({}));
    assert_eq!((&status["login"], &status["key"]), (&json!(true), &json!(false)));
    assert_eq!(app.ok("call.voices", json!({})), json!({"voices": [{"id": "padrao", "name": "Sara"}]}));
    assert_eq!(app.ok("call.check", json!({"path": "esp/ana"}))["ready"], true);
    app.ok("call.start", json!({"path": "esp/ana"}));
    assert!(heard(&mut app, "audio").last().unwrap()["error"].is_null());
    // None chosen, the default one speaks.
    assert!(heard_by(&asked)[0].starts_with("POST /v1/text-to-speech/EXAVITQu4vr4xnSDxMaL/"), "{:?}", heard_by(&asked));
    app.ok("call.end", json!({}));

    // A login that no longer speaks leaves the key to do it.
    logged(&root, &url, "lata", "renova-podre", 4102444800);
    assert_eq!(app.ok("call.key", json!({"key": "boa"}))["voices"], json!([{"id": "v1", "name": "Ana"}]));
    app.ok("call.start", json!({"path": "esp/ana"}));
    let first = heard(&mut app, "audio");
    assert!(first.last().unwrap()["error"].is_null(), "{first:?}");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

/// Rings someone and hangs up: the voice asked of the service, and what was told.
fn rung(app: &mut App, asked: &Arc<Mutex<Vec<String>>>, path: &str) -> (String, serde_json::Value) {
    app.ok("call.start", json!({"path": path}));
    let told = heard(app, "audio").pop().unwrap();
    app.ok("call.end", json!({}));
    (last_voice(asked), told)
}

fn last_voice(asked: &Arc<Mutex<Vec<String>>>) -> String {
    let asked = asked.lock().unwrap();
    let request = asked.iter().rfind(|r| r.starts_with("POST /v1/text-to-speech/")).unwrap();
    request.split('/').nth(3).unwrap().into()
}

#[test]
fn voz_01_cada_ligacao_sai_com_a_voz_de_quem_atende() {
    let (url, asked) = eleven();
    let root = team("ligacao-vozes");
    let mut app = App::open_speaking(&root, &url);
    app.ok("call.key", json!({"key": "boa-genero"}));
    for (path, gender) in [("esp/ana", "f"), ("esp/bia", "f"), ("esp/caio", "m")] {
        app.ok("agent.update", json!({"path": path, "agent": {"vozGenero": gender}}));
    }
    // Female, then each the least used of the gender; none said, the general one.
    for (path, voice) in [("veronica", "fem1"), ("esp/ana", "fem2"), ("esp/bia", "fem1"), ("esp/caio", "mas1"), ("esp/dora", "geral"), ("esp/ana", "fem2")] {
        let (spoke, told) = rung(&mut app, &asked, path);
        assert_eq!((spoke.as_str(), &told["who"], &told["path"]), (voice, &json!(path), &json!(path)), "{path}");
        assert!(told.get("notice").is_none(), "{told}");
    }
    assert_eq!(app.ok("agent.get", json!({"path": "esp/ana"}))["voz"], "fem2");
    assert_eq!(app.ok("call.status", json!({}))["veronicaVoice"], "fem1");

    // Chosen by the user, that one is used.
    app.ok("agent.update", json!({"path": "esp/dora", "agent": {"voz": "mas1"}}));
    assert_eq!(rung(&mut app, &asked, "esp/dora").0, "mas1");
    app.ok("call.choose", json!({"field": "veronicaVoice", "value": "fem2"}));
    assert_eq!(rung(&mut app, &asked, "veronica").0, "fem2");
    // The sample of an agent is in its voice; a voice asked for comes first.
    assert!(app.ok("call.sample", json!({"path": "esp/caio"}))["audio"].is_string());
    assert_eq!(last_voice(&asked), "mas1");
    app.ok("call.sample", json!({"path": "esp/caio", "voice": "fem1"}));
    assert_eq!(last_voice(&asked), "fem1");

    // One that is gone: the general voice, and why.
    app.ok("agent.update", json!({"path": "esp/dora", "agent": {"voz": "sumida"}}));
    let (spoke, told) = rung(&mut app, &asked, "esp/dora");
    assert_eq!(spoke, "geral");
    assert_eq!(told["notice"], "a voz escolhida não existe mais na ElevenLabs: a ligação usa a voz de Configurações, Voz");
    assert!(told["audio"].is_string() && told.get("error").is_none(), "{told}");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

/// A group of the team, led by `lead`, on a call with ElevenLabs.
fn grouped(name: &str, lead: &str) -> (std::path::PathBuf, App, Arc<Mutex<Vec<String>>>) {
    let (url, asked) = eleven();
    let root = team(name);
    let mut app = App::open_speaking(&root, &url);
    app.ok("call.key", json!({"key": "boa-genero"}));
    for (path, voice) in [("esp/ana", "fem1"), ("esp/bia", "fem2"), ("esp/dora", "mas1")] {
        app.ok("agent.update", json!({"path": path, "agent": {"voz": voice}}));
    }
    app.ok("channel.create", json!({"channel": {"name": "time", "members": ["esp/ana", "esp/bia", "esp/caio", "esp/dora"], "lead": lead}}));
    (root, app, asked)
}

fn spoken(asked: &Arc<Mutex<Vec<String>>>) -> usize {
    asked.lock().unwrap().iter().filter(|r| r.starts_with("POST /v1/text-to-speech/")).count()
}

/// What is told of the call until `ready` says it is enough.
fn told_until(app: &mut App, ready: impl Fn(&[serde_json::Value]) -> bool) -> Vec<serde_json::Value> {
    let mut all = Vec::new();
    while !ready(&all) {
        let m = app.hear();
        if m["type"] == "call" {
            all.push(m);
        }
    }
    all
}

/// Until the group is done and `sounds` sentences after that were heard too.
fn round(app: &mut App, sounds: usize) -> Vec<serde_json::Value> {
    told_until(app, |all| all.iter().any(|m| m["done"] == true) && all.iter().filter(|m| m["audio"].is_string()).count() >= sounds)
}

/// Who was heard and what, in order.
fn heard_of(all: &[serde_json::Value]) -> Vec<(String, String)> {
    all.iter().filter(|m| m["audio"].is_string()).map(|m| (m["who"].as_str().unwrap().into(), m["text"].as_str().unwrap().into())).collect()
}

fn of(all: &[serde_json::Value], who: &str) -> String {
    heard_of(all).into_iter().filter(|(w, _)| w == who).map(|(_, text)| text).collect::<Vec<_>>().join(" ")
}

#[test]
fn grupo_01_a_fala_vai_ao_grupo_e_cada_um_responde_com_a_sua_voz() {
    let (root, mut app, asked) = grouped("ligacao-grupo", "esp/ana");
    app.ok("call.start", json!({"room": "time"}));
    let hello = heard(&mut app, "audio").pop().unwrap();
    assert_eq!((&hello["room"], &hello["who"]), (&json!("time"), &json!("esp/ana")));
    assert!(hello.get("path").is_none(), "{hello}");
    // One call at a time, of any kind.
    assert_eq!(app.error("call.start", json!({"path": "esp/caio"}))["message"], "já há uma ligação aberta");
    assert_eq!(app.error("call.start", json!({"room": "time"}))["message"], "já há uma ligação aberta");

    // Named, that one answers, in its voice, and is told to talk short.
    app.ok("call.say", json!({"room": "time", "text": "Bia, tudo certo"}));
    let all = round(&mut app, 1);
    assert_eq!(heard_of(&all), [("esp/bia".to_string(), "bia fez: Bia, tudo certo".to_string())]);
    assert_eq!(last_voice(&asked), "fem2");
    let states: Vec<_> = all.iter().filter(|m| m["working"].is_boolean()).map(|m| (m["who"].clone(), m["working"].clone())).collect();
    assert_eq!(states, [(json!("esp/bia"), json!(true)), (json!("esp/bia"), json!(false))]);
    assert!(all.iter().all(|m| m["room"] == "time"), "{all:?}");
    let received = std::fs::read_to_string(root.join("bin/recebidas.jsonl")).unwrap();
    let turn = received.lines().map(|l| serde_json::from_str::<serde_json::Value>(l).unwrap()).find_map(|l| l["text"].as_str().filter(|t| t.starts_with("[sala time")).map(String::from)).unwrap();
    assert!(turn.contains("[Ligação de voz: a sua resposta a esta mensagem será falada em voz alta. Responda curto"), "{turn}");
    // What was said is a message of the group, without the note.
    app.ok("channel.open", json!({"name": "time"}));
    let messages = app.seen["channel"]["messages"].as_array().unwrap().clone();
    assert_eq!((&messages[0]["kind"], &messages[0]["text"]), (&json!("user"), &json!("Bia, tudo certo")));

    // Nobody named, and the lead picks nobody: the lead answers.
    app.ok("call.say", json!({"room": "time", "text": "como vai o projeto"}));
    let all = round(&mut app, 1);
    assert_eq!(heard_of(&all), [("esp/ana".to_string(), "ana fez: como vai o projeto".to_string())]);
    assert_eq!(last_voice(&asked), "fem1");

    // Two named: each is heard whole, one after the other.
    app.ok("call.say", json!({"room": "time", "text": "ana e bia. Opinem"}));
    let all = told_until(&mut app, |all| all.iter().any(|m| m["done"] == true) && heard_of(all).iter().any(|h| h.1.ends_with("Opinem") && h.0 == "esp/ana") && heard_of(all).iter().any(|h| h.1.ends_with("Opinem") && h.0 == "esp/bia"));
    let mut order: Vec<String> = heard_of(&all).into_iter().map(|(who, _)| who).collect();
    assert_eq!(order.len(), 4, "{all:?}");
    order.dedup();
    assert_eq!(order.len(), 2, "sem intercalar: {all:?}");
    assert_eq!(of(&all, "esp/ana"), "ana fez: ana e bia. Opinem");
    assert_eq!(of(&all, "esp/bia"), "bia fez: ana e bia. Opinem");

    // Written in the group during the call, it is not spoken.
    let before = spoken(&asked);
    app.ok("channel.post", json!({"name": "time", "text": "@bia escrito"}));
    app.until("a resposta escrita", |app| app.seen["channel"].to_string().contains("bia fez: escrito"));
    std::thread::sleep(std::time::Duration::from_millis(500));
    assert_eq!(spoken(&asked), before);

    // The group gone, so is the call.
    app.ok("channel.delete", json!({"name": "time"}));
    // Told before the request is answered.
    let ended = app.seen["call"].clone();
    assert_eq!((&ended["room"], &ended["ended"]), (&json!("time"), &json!("o grupo foi apagado")));
    assert_eq!(app.error("call.say", json!({"room": "time", "text": "oi"}))["message"], "não há ligação");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_permissao_pausa_e_diz_qual_membro_espera() {
    let (root, mut app, _) = grouped("ligacao-grupo-permissao", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    app.ok("call.start", json!({"room": "time"}));
    app.ok("call.say", json!({"room": "time", "text": "rode echo dora"}));
    let waiting = heard(&mut app, "waiting").pop().unwrap();
    assert_eq!((&waiting["waiting"], &waiting["who"], &waiting["room"]), (&json!(true), &json!("esp/dora"), &json!("time")));
    assert_eq!(app.error("call.say", json!({"room": "time", "text": "pode"}))["message"], "o agente espera uma resposta na tela");
    app.until("o pedido", |app| app.seen["channel"]["permits"][0]["id"].is_string());
    let permit = app.seen["channel"]["permits"][0].clone();
    app.ok("permit", json!({"path": permit["path"], "id": permit["id"], "answer": "allow"}));
    let all = told_until(&mut app, |all| all.iter().any(|m| m["done"] == true) && !of(all, "esp/dora").is_empty());
    assert!(all.iter().any(|m| m["waiting"] == false && m["who"] == "esp/dora"), "{all:?}");
    assert_eq!(of(&all, "esp/dora"), "dora rodou");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_quem_falha_ou_esta_sem_limite_da_o_motivo_e_a_ligacao_segue() {
    let (root, mut app, _) = grouped("ligacao-grupo-falha", "esp/ana");
    app.ok("call.start", json!({"room": "time"}));
    let notices = |all: &[serde_json::Value]| all.iter().filter_map(|m| m["notice"].as_str().map(String::from)).collect::<Vec<_>>();

    app.ok("call.say", json!({"room": "time", "text": "quebre"}));
    let all = told_until(&mut app, |all| all.iter().any(|m| m["done"] == true));
    assert!(notices(&all).iter().any(|n| n.starts_with("esp/ana não concluiu")), "{all:?}");

    app.ok("call.say", json!({"room": "time", "text": "esgote"}));
    let all = told_until(&mut app, |all| all.iter().any(|m| m["done"] == true));
    assert!(notices(&all).iter().any(|n| n.starts_with("esp/ana") && n.contains("limite de uso")), "{all:?}");

    app.ok("call.say", json!({"room": "time", "text": "bia, e você"}));
    let all = round(&mut app, 1);
    assert_eq!(of(&all, "esp/bia"), "bia fez: bia, e você");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_falar_por_cima_descarta_as_falas_sem_parar_os_agentes() {
    let (root, mut app, asked) = grouped("ligacao-grupo-corte", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    app.ok("call.start", json!({"room": "time"}));
    heard(&mut app, "audio");
    app.ok("call.say", json!({"room": "time", "text": "rode sleep 2 && echo bia"}));
    told_until(&mut app, |all| all.iter().any(|m| m["who"] == "esp/bia" && m["working"] == true));
    assert!(app.ok("call.hush", json!({}))["turn"].as_u64().unwrap() > 0);
    let before = spoken(&asked);
    // The member goes on, and its answer is in the group.
    app.until("a resposta", |app| app.seen["channel"].to_string().contains("bia rodou"));
    std::thread::sleep(std::time::Duration::from_millis(500));
    assert_eq!(spoken(&asked), before);
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_sem_lider_a_ligacao_explica_e_o_agente_apagado_a_encerra() {
    let (root, mut app, _) = grouped("ligacao-grupo-sem-lider", "");
    app.ok("call.start", json!({"room": "time"}));
    app.ok("call.say", json!({"room": "time", "text": "bom dia"}));
    let all = told_until(&mut app, |all| all.iter().any(|m| m["done"] == true));
    assert!(all.iter().any(|m| m["notice"].as_str().is_some_and(|n| n.contains("não tem um líder"))), "{all:?}");
    app.ok("call.end", json!({}));

    app.ok("call.start", json!({"path": "esp/caio"}));
    app.ok("agent.delete", json!({"path": "esp/caio"}));
    let ended = app.seen["call"].clone();
    assert_eq!((&ended["path"], &ended["ended"]), (&json!("esp/caio"), &json!("o agente foi apagado ou mudou de lugar")));
    assert_eq!(app.error("call.say", json!({"path": "esp/caio", "text": "oi"}))["message"], "não há ligação");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn na_ligacao_com_um_agente_o_que_se_diz_nao_responde_ao_que_espera_na_tela() {
    let (url, _) = eleven();
    let root = team("ligacao-recusa");
    let mut app = App::open_speaking(&root, &url);
    app.ok("call.key", json!({"key": "boa"}));
    let refused = "o agente espera uma resposta na tela";

    // A permission: dora asks before acting.
    app.ok("open", json!({"path": "esp/dora"}));
    app.ok("call.start", json!({"path": "esp/dora"}));
    app.ok("call.say", json!({"path": "esp/dora", "text": "usos: [[\"shell\", {\"command\": \"echo oi\"}]]"}));
    app.until("o pedido", |app| app.seen["conversation"]["permit"]["id"].is_string());
    assert_eq!(app.error("call.say", json!({"path": "esp/dora", "text": "pode"}))["message"], refused);
    // It still waits: nothing said approved it.
    let id = app.seen["conversation"]["permit"]["id"].clone();
    app.ok("permit", json!({"path": "esp/dora", "id": id, "answer": "deny"}));
    app.ok("call.end", json!({}));

    // A question.
    app.ok("call.start", json!({"path": "esp/ana"}));
    app.ok("call.say", json!({"path": "esp/ana", "text": "pergunta"}));
    heard(&mut app, "waiting");
    assert_eq!(app.error("call.say", json!({"path": "esp/ana", "text": "um"}))["message"], refused);
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

/// The call messages until waiting ends: whether a turn of the call follows.
fn follows(app: &mut App) -> serde_json::Value {
    told_until(app, |all| all.iter().any(|m| m["waiting"] == false)).pop().unwrap()["working"].clone()
}

#[test]
fn permissao_de_mensagem_escrita_nao_deixa_a_ligacao_esperando_resposta() {
    let (root, mut app, _) = grouped("ligacao-escrita", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    app.ok("call.start", json!({"room": "time"}));
    // Written in the group: no answer of it is heard, so none is waited for.
    app.ok("channel.post", json!({"name": "time", "text": "@dora rode echo dora"}));
    heard(&mut app, "waiting");
    app.until("o pedido", |app| app.seen["channel"]["permits"][0]["id"].is_string());
    let permit = app.seen["channel"]["permits"][0].clone();
    app.ok("permit", json!({"path": permit["path"], "id": permit["id"], "answer": "allow"}));
    assert_eq!(follows(&mut app), false);
    app.ok("call.end", json!({}));

    // With one agent, the same; and a question answered on the screen is part
    // of the call.
    app.ok("open", json!({"path": "esp/dora"}));
    app.ok("call.start", json!({"path": "esp/dora"}));
    app.ok("send", json!({"path": "esp/dora", "text": "usos: [[\"shell\", {\"command\": \"echo oi\"}]]"}));
    app.until("o pedido", |app| app.seen["conversation"]["permit"]["id"].is_string());
    let id = app.seen["conversation"]["permit"]["id"].clone();
    app.ok("permit", json!({"path": "esp/dora", "id": id, "answer": "allow"}));
    assert_eq!(follows(&mut app), false);
    app.ok("call.end", json!({}));
    app.ok("call.start", json!({"path": "esp/ana"}));
    app.ok("call.say", json!({"path": "esp/ana", "text": "pergunta"}));
    heard(&mut app, "waiting");
    app.ok("answer", json!({"path": "esp/ana", "answers": [{"selected": ["um"], "text": ""}]}));
    assert_eq!(follows(&mut app), true);
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn ligacao_a_saudacao_muda_a_cada_chamada() {
    let (root, mut app, _asked) = grouped("ligacao-saudacao", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    let mut greeting = || {
        app.ok("call.start", json!({"room": "time"}));
        let text = said(&heard(&mut app, "audio"));
        app.ok("call.end", json!({}));
        app.seen.remove("call");
        text
    };
    let all: Vec<String> = (0..4).map(|_| greeting()).collect();
    assert!(all.windows(2).all(|two| two[0] != two[1]), "{all:?}");
    let _ = std::fs::remove_dir_all(root);
}

/// Whether any sentence of the fake, besides the greeting, was asked to be spoken.
fn asked_to_say(asked: &Arc<Mutex<Vec<String>>>, words: &str) -> bool {
    asked.lock().unwrap().iter().any(|r| r.starts_with("POST /v1/text-to-speech/") && r.contains(words))
}

#[test]
fn grupo_01_interromper_descarta_a_fala_que_esperava_a_vez() {
    let (root, mut app, asked) = grouped("ligacao-grupo-fila", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    app.ok("call.start", json!({"room": "time"}));
    app.ok("call.say", json!({"room": "time", "text": "segure, ana e bia"}));
    told_until(&mut app, |all| of(all, "esp/ana").contains("ana segura."));
    // Bia has answered and waits for its turn, ana still speaking.
    app.until("a resposta de bia", |app| app.seen["channel"].to_string().contains("bia respondeu."));
    assert!(!asked_to_say(&asked, "bia respondeu."));
    app.ok("call.hush", json!({}));
    app.until("o fim de ana", |app| app.seen["channel"].to_string().contains("ana soltou."));
    std::thread::sleep(std::time::Duration::from_millis(500));
    assert!(!asked_to_say(&asked, "bia respondeu."));
    assert!(!asked_to_say(&asked, "ana soltou."));
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_o_turno_cortado_antes_de_comecar_nao_e_falado() {
    let (root, mut app, asked) = grouped("ligacao-grupo-antes", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    app.ok("call.start", json!({"room": "time"}));
    heard(&mut app, "audio");
    app.both(("call.say", json!({"room": "time", "text": "bia, e agora"})), ("call.hush", json!({})));
    app.until("a resposta", |app| app.seen["channel"].to_string().contains("bia fez: bia, e agora"));
    std::thread::sleep(std::time::Duration::from_millis(500));
    assert!(!asked_to_say(&asked, "bia fez"));
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_quem_espera_o_limite_voltar_da_o_motivo_e_passa_a_vez() {
    let (root, mut app, _) = grouped("ligacao-grupo-limite", "esp/ana");
    app.ok("call.start", json!({"room": "time"}));
    app.ok("call.say", json!({"room": "time", "text": "segure com limite, ana e bia devagar"}));
    let working = |all: &[serde_json::Value], who: &str| all.iter().any(|m| m["who"] == who && m["working"] == false);
    // Ana spoke and waits, alive; bia is heard meanwhile.
    let all = told_until(&mut app, |all| of(all, "esp/bia").contains("bia respondeu."));
    assert!(!working(&all, "esp/ana"), "{all:?}");
    let told = all.iter().filter_map(|m| m["notice"].as_str()).find(|n| n.contains("limite de uso")).unwrap_or_default();
    assert!(told.starts_with("esp/ana: o limite de uso da conta acabou: o turno espera até"), "{all:?}");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn voz_01_o_que_se_escolhe_enquanto_a_chave_e_conferida_fica() {
    let (url, _) = eleven();
    let root = team("ligacao-junto");
    let mut app = App::open_speaking(&root, &url);
    app.both(("call.key", json!({"key": "boa-lenta"})), ("call.choose", json!({"field": "veronicaVoice", "value": "escolhida"})));
    let status = app.ok("call.status", json!({}));
    assert_eq!((&status["key"], &status["veronicaVoice"]), (&json!(true), &json!("escolhida")));
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_01_quem_espera_permissao_nao_deixa_os_outros_mudos() {
    let (root, mut app, _) = grouped("ligacao-grupo-pedido", "esp/ana");
    app.ok("channel.open", json!({"name": "time"}));
    app.ok("call.start", json!({"room": "time"}));
    // Dora speaks, then asks to run a command, and nobody answers it.
    app.ok("call.say", json!({"room": "time", "text": "segure com pedido, dora e bia devagar"}));
    let all = told_until(&mut app, |all| of(all, "esp/bia").contains("bia respondeu."));
    assert_eq!(of(&all, "esp/dora"), "dora segura.");
    assert!(all.iter().any(|m| m["waiting"] == true && m["who"] == "esp/dora"), "{all:?}");
    // Bia is heard while it still writes, not only once whole.
    assert!(!all.iter().any(|m| m["who"] == "esp/bia" && m["working"] == false), "{all:?}");
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

/// What the members said of a "segure", in the order heard, until there are `many`.
fn in_order(app: &mut App, many: usize) -> Vec<String> {
    let said = |all: &[serde_json::Value]| heard_of(all).into_iter().map(|(_, text)| text).collect::<Vec<_>>();
    said(&told_until(app, |all| said(all).len() >= many))
}

#[test]
fn grupo_04_ferramentas_nao_intercalam_as_respostas() {
    let (root, mut app, _) = grouped("ligacao-grupo-ordem", "esp/ana");
    app.ok("call.start", json!({"room": "time"}));
    heard(&mut app, "audio");
    app.ok("call.say", json!({"room": "time", "text": "segure com ferramenta, ana e bia"}));
    assert_eq!(in_order(&mut app, 4), ["ana segura.", "ana soltou.", "bia respondeu.", "bia voltou."]);
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}

#[test]
fn grupo_04_a_resposta_completa_passa_durante_a_ferramenta() {
    let (root, mut app, _) = grouped("ligacao-grupo-passa", "esp/ana");
    app.ok("call.start", json!({"room": "time"}));
    heard(&mut app, "audio");
    app.ok("call.say", json!({"room": "time", "text": "segure com ferramenta, ana e caio"}));
    assert_eq!(in_order(&mut app, 3), ["ana segura.", "caio respondeu.", "ana soltou."]);
    drop(app);
    let _ = std::fs::remove_dir_all(root);
}
