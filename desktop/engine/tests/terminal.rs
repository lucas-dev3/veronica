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

/// The engine as the program it is, with a home of its own: what it starts and
/// what it writes can be looked at from outside.
#[cfg(target_os = "linux")]
mod programa {
    use super::*;
    use std::io::{BufRead, BufReader, Write};
    use std::path::{Path, PathBuf};
    use std::process::{Child, Command, Stdio};

    struct Running {
        child: Child,
        home: PathBuf,
        heard: mpsc::Receiver<Value>,
    }

    impl Running {
        fn start(name: &str) -> Running {
            let home = scratch(name);
            std::fs::create_dir_all(&home).unwrap();
            let mut child = Command::new(env!("CARGO_BIN_EXE_veronica-engine")).env("HOME", &home).env_remove("XDG_CONFIG_HOME").env_remove("VERONICA_HOME").env("SHELL", "/bin/sh").stdin(Stdio::piped()).stdout(Stdio::piped()).spawn().unwrap();
            let out = child.stdout.take().unwrap();
            let (tx, heard) = mpsc::channel();
            std::thread::spawn(move || {
                for l in BufReader::new(out).lines().map_while(Result::ok) {
                    if tx.send(serde_json::from_str(&l).unwrap()).is_err() {
                        break;
                    }
                }
            });
            Running { child, home, heard }
        }

        fn say(&mut self, line: Value) {
            writeln!(self.child.stdin.as_mut().unwrap(), "{line}").unwrap();
        }

        /// The first message that `wanted` takes, within ten seconds.
        fn until(&self, what: &str, mut wanted: impl FnMut(&Value) -> bool) -> Value {
            let limit = Instant::now() + Duration::from_secs(10);
            loop {
                let m = self.heard.recv_timeout(limit.saturating_duration_since(Instant::now())).unwrap_or_else(|_| panic!("não veio: {what}"));
                if wanted(&m) {
                    return m;
                }
            }
        }

        fn response(&mut self, id: u64, method: &str, params: Value) -> Value {
            self.say(json!({"id": id, "method": method, "params": params}));
            self.until(method, |m| m["type"] == "response" && m["id"] == id)
        }

        fn shells(&self) -> usize {
            let pid = self.child.id().to_string();
            let is_shell = |dir: PathBuf| {
                let stat = std::fs::read_to_string(dir.join("stat")).unwrap_or_default();
                stat.split_once(" (sh) ").is_some_and(|(_, rest)| rest.split_whitespace().nth(1) == Some(pid.as_str()))
            };
            std::fs::read_dir("/proc").unwrap().flatten().filter(|e| is_shell(e.path())).count()
        }

        /// The app going away: the input ends.
        fn close(mut self) -> PathBuf {
            drop(self.child.stdin.take());
            self.child.wait().unwrap();
            self.home
        }
    }

    /// Every file under `dir` that holds `wanted`.
    fn holding(dir: &Path, wanted: &str) -> (usize, Vec<PathBuf>) {
        let (mut read, mut found) = (0, Vec::new());
        for path in std::fs::read_dir(dir).unwrap().flatten().map(|e| e.path()) {
            if path.is_dir() {
                let inside = holding(&path, wanted);
                read += inside.0;
                found.extend(inside.1);
            } else if let Ok(bytes) = std::fs::read(&path) {
                read += 1;
                if bytes.windows(wanted.len()).any(|w| w == wanted.as_bytes()) {
                    found.push(path);
                }
            }
        }
        (read, found)
    }

    #[test]
    fn term_20_o_motor_nao_tem_shell_antes_de_um_terminal_ser_pedido() {
        let mut engine = Running::start("terminal-sem-uso");
        engine.response(1, "list", json!({}));
        assert_eq!(engine.shells(), 0);
        engine.response(2, "terminal.open", json!({}));
        assert_eq!(engine.shells(), 1);
        engine.close();
    }

    #[test]
    fn term_19_o_que_se_digita_e_o_que_sai_nao_ficam_em_arquivo() {
        let mut engine = Running::start("terminal-sem-disco");
        let id = engine.response(1, "terminal.open", json!({}))["result"]["id"].clone();
        engine.say(json!({"method": "terminal.input", "params": {"id": id, "data": "echo marca-$((6*7))-digitada\r"}}));
        let mut said = String::new();
        engine.until("a saída", |m| {
            said.push_str(m["data"].as_str().unwrap_or_default());
            said.contains("marca-42-digitada")
        });
        engine.response(2, "list", json!({}));
        engine.response(3, "terminal.close", json!({"id": id}));
        let home = engine.close();
        for wanted in ["marca-$((6*7))", "marca-42"] {
            let (read, found) = holding(&home, wanted);
            assert!(read > 0, "nada foi lido");
            assert_eq!(found, Vec::<PathBuf>::new(), "{wanted}");
        }
    }

    #[test]
    fn term_14_um_terminal_que_nao_para_de_imprimir_nao_segura_o_resto() {
        let mut engine = Running::start("terminal-enchente");
        let id = engine.response(1, "terminal.open", json!({}))["result"]["id"].clone();
        engine.say(json!({"method": "terminal.input", "params": {"id": id, "data": "yes\r"}}));
        // Every piece is acked as it comes, as the screen does: it never stops.
        let (mut bytes, mut asked) = (0, None);
        let limit = Instant::now() + Duration::from_secs(20);
        loop {
            let m = engine.heard.recv_timeout(limit.saturating_duration_since(Instant::now())).expect("a enchente parou ou a resposta não veio");
            if m["type"] == "terminal" {
                bytes += m["bytes"].as_u64().unwrap();
                engine.say(json!({"method": "terminal.ack", "params": {"id": id, "bytes": m["bytes"]}}));
            }
            if asked.is_none() && bytes > 1_000_000 {
                engine.say(json!({"id": 2, "method": "list", "params": {}}));
                asked = Some((Instant::now(), bytes));
            }
            if m["type"] == "response" && m["id"] == 2 {
                assert!(m.get("error").is_none(), "{m}");
                break;
            }
        }
        let (at, _) = asked.unwrap();
        assert!(at.elapsed() < Duration::from_secs(2), "{:?}", at.elapsed());
        engine.close();
    }

    impl Running {
        /// What the terminal says until `wanted` is in it, acked as it comes.
        fn shows(&mut self, id: &Value, wanted: &str) {
            let (mut said, limit) = (String::new(), Instant::now() + Duration::from_secs(10));
            while !said.contains(wanted) {
                let m = self.heard.recv_timeout(limit.saturating_duration_since(Instant::now())).unwrap_or_else(|_| panic!("não veio {wanted:?}; veio {said:?}"));
                if m["type"] == "terminal" {
                    said.push_str(m["data"].as_str().unwrap());
                    self.say(json!({"method": "terminal.ack", "params": {"id": id, "bytes": m["bytes"]}}));
                }
            }
        }

        fn typed(&mut self, id: &Value, line: &str) {
            self.say(json!({"method": "terminal.input", "params": {"id": id, "data": format!("{line}\r")}}));
        }
    }

    #[test]
    fn term_02_o_terminal_aberto_para_um_agente_abre_na_pasta_dele() {
        let mut engine = Running::start("terminal-agente");
        let work = scratch("terminal-obra");
        std::fs::create_dir_all(&work).unwrap();
        let work = work.canonicalize().unwrap();
        let made = engine.response(1, "agent.create", json!({"agent": {"name": "ana", "instructions": "i", "workdir": work}}));
        assert!(made.get("error").is_none(), "{made}");
        let id = engine.response(2, "terminal.open", json!({"agent": "ana"}))["result"]["id"].clone();
        engine.typed(&id, "printf 'A%sB\\n' \"$(pwd)\"");
        engine.shows(&id, &format!("A{}B", work.display()));
        engine.close();
    }

    #[test]
    fn term_05_o_tamanho_pedido_e_o_novo_chegam_ao_pty() {
        let mut engine = Running::start("terminal-tamanho");
        let id = engine.response(1, "terminal.open", json!({"cols": 90, "rows": 20}))["result"]["id"].clone();
        engine.typed(&id, "stty size");
        engine.shows(&id, "20 90\r\n");
        engine.say(json!({"method": "terminal.resize", "params": {"id": id, "cols": 111, "rows": 33}}));
        engine.typed(&id, "stty size");
        engine.shows(&id, "33 111\r\n");
        engine.close();
    }

    #[test]
    fn term_12_o_pedido_de_fechar_encerra_o_shell() {
        let mut engine = Running::start("terminal-fechar");
        let id = engine.response(1, "terminal.open", json!({}))["result"]["id"].clone();
        engine.typed(&id, "echo pron\"\"to");
        engine.shows(&id, "pronto\r\n");
        assert_eq!(engine.shells(), 1);
        engine.response(2, "terminal.close", json!({"id": id}));
        let limit = Instant::now() + Duration::from_secs(5);
        while engine.shells() > 0 {
            assert!(Instant::now() < limit, "o shell ficou rodando");
            std::thread::sleep(Duration::from_millis(20));
        }
        engine.close();
    }
}
