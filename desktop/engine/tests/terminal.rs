//! The terminals as the app asks for them: by lines, with no answer to the
//! keys and the acks.
mod common;
use common::scratch;
use serde_json::{json, Value};
use std::sync::mpsc;
use std::time::{Duration, Instant};
use veronica_engine::Engine;

mod terminal {
    use super::*;

    /// What the engine says, as the app hears it.
    struct Line {
        engine: Option<Engine>,
        heard: mpsc::Receiver<String>,
    }

    impl Line {
        fn say(&self, line: Value) {
            self.engine.as_ref().unwrap().send(line.to_string());
        }

        /// Everything said in the next `wait`.
        fn quiet(&self, wait: Duration) -> Vec<Value> {
            let (mut got, until) = (Vec::new(), Instant::now() + wait);
            while let Ok(l) = self.heard.recv_timeout(until.saturating_duration_since(Instant::now())) {
                got.push(serde_json::from_str(&l).unwrap());
            }
            got
        }

        fn response(&self, id: u64) -> Value {
            let until = Instant::now() + Duration::from_secs(10);
            loop {
                let l = self.heard.recv_timeout(until.saturating_duration_since(Instant::now())).expect("sem resposta");
                let m: Value = serde_json::from_str(&l).unwrap();
                if m["type"] == "response" && m["id"] == id {
                    return m;
                }
            }
        }
    }

    #[cfg(unix)]
    #[test]
    fn term_04_abrir_responde_id_e_titulo_e_teclas_e_acks_nao_tem_resposta_nem_push() {
        let root = scratch("terminal-push");
        let (tx, heard) = mpsc::channel();
        let mut line = Line { engine: Some(Engine::start(root.join("home"), "t".into(), Box::new(move |l| drop(tx.send(l))))), heard };
        line.quiet(Duration::from_millis(500));
        line.say(json!({"id": 1, "method": "terminal.open", "params": {"cols": 100, "rows": 30}}));
        let opened = line.response(1)["result"].clone();
        let id = opened["id"].as_u64().unwrap();
        assert!(opened["title"].as_str().unwrap().contains(" · "), "{opened}");
        line.quiet(Duration::from_millis(500));
        // What a push would send: a new agent in the database.
        let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
        db.execute("insert into agents values ('nova', ?1)", [json!({"name": "nova", "instructions": "i"}).to_string()]).unwrap();
        for n in 0..20 {
            line.say(json!({"method": "terminal.input", "params": {"id": id, "data": format!("echo {n}\r")}}));
            line.say(json!({"method": "terminal.resize", "params": {"id": id, "cols": 90 + n, "rows": 30}}));
            line.say(json!({"method": "terminal.ack", "params": {"id": id, "bytes": 1}}));
        }
        // An id nobody has is ignored.
        line.say(json!({"method": "terminal.input", "params": {"id": 1, "data": "x"}}));
        // A shell may take a while to start answering; what else is said is read all the same.
        let mut got = Vec::new();
        for _ in 0..15 {
            got.extend(line.quiet(Duration::from_secs(1)));
            if got.iter().any(|m| m["type"] == "terminal") {
                break;
            }
        }
        got.extend(line.quiet(Duration::from_secs(1)));
        assert!(got.iter().any(|m| m["type"] == "terminal"), "o shell não respondeu às teclas");
        assert!(got.iter().all(|m| m["type"] == "terminal"), "além da saída do shell, o motor disse: {:?}", got.iter().filter(|m| m["type"] != "terminal").collect::<Vec<_>>());
        // Any other request does push, and the new agent shows up.
        line.say(json!({"id": 2, "method": "list", "params": {}}));
        let after = line.quiet(Duration::from_secs(1));
        assert!(after.iter().any(|m| m["type"] == "agents" && m["agents"].to_string().contains("nova")), "{after:?}");
        line.say(json!({"id": 3, "method": "terminal.close", "params": {"id": id}}));
        assert!(line.response(3).get("error").is_none());
        drop(line.engine.take().unwrap());
    }

    #[cfg(unix)]
    #[test]
    fn term_04_o_pedido_sem_o_que_abrir_o_terminal_e_o_decimo_primeiro() {
        let root = scratch("terminal-limite");
        let (tx, heard) = mpsc::channel();
        let line = Line { engine: Some(Engine::start(root.join("home"), "t".into(), Box::new(move |l| drop(tx.send(l))))), heard };
        for n in 1..=10 {
            line.say(json!({"id": n, "method": "terminal.open", "params": {}}));
            assert!(line.response(n)["result"]["id"].as_u64().is_some());
        }
        line.say(json!({"id": 11, "method": "terminal.open", "params": {}}));
        assert_eq!(line.response(11)["error"]["message"], "limite: Limite de 10 terminais abertos");
    }
}
