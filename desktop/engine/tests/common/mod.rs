//! The engine spoken to as the app does.
#![allow(dead_code)]
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::mpsc::{self, Receiver};
use std::time::Duration;

use serde_json::{json, Value};
use veronica_engine::{Engine, Tools};

pub struct App {
    engine: Option<Engine>,
    lines: Receiver<String>,
    pub root: PathBuf,
    id: u64,
    /// The last message of each type.
    pub seen: serde_json::Map<String, Value>,
}

pub fn scratch(name: &str) -> PathBuf {
    let root = std::env::temp_dir().join(format!("veronica-app-{}-{name}", std::process::id()));
    let _ = fs::remove_dir_all(&root);
    fs::create_dir_all(root.join("home")).unwrap();
    root
}

pub fn put(root: &Path, file: &str, content: &str) {
    let file = root.join(file);
    fs::create_dir_all(file.parent().unwrap()).unwrap();
    fs::write(file, content).unwrap();
}

/// Agents on a fake claude: ana, bia and caio run free; dora asks before
/// acting. All in the space esp.
pub fn team(name: &str) -> PathBuf {
    let root = scratch(name);
    for dir in ["bin", "conta", "work"] {
        fs::create_dir_all(root.join(dir)).unwrap();
    }
    fs::copy(concat!(env!("CARGO_MANIFEST_DIR"), "/tests/fake/claude.py"), root.join("bin/claude")).unwrap();
    let at = |p: &str| root.join(p).display().to_string();
    put(&root, "home/providers.yaml", &format!("accounts:\n- id: claude\n  kind: claude-code\n  label: Claude\n  home: {}\n", at("conta")));
    put(&root, "home/agents/esp/_space.yaml", &format!("contexto: Somos um time.\nworkdir: {}\n", at("work")));
    for (name, free) in [("ana", true), ("bia", true), ("caio", true), ("dora", false)] {
        let free = if free { "permissoes: liberado\n" } else { "" };
        put(&root, &format!("home/agents/esp/{name}.yaml"), &format!("name: {name}\ninstructions: Sou {name}.\nbackend: claude-code\nprovider: claude\ntools: [shell]\n{free}"));
    }
    root
}

impl App {
    pub fn open(root: &Path) -> App {
        App::start(root, |home, out| Engine::start(home, "t".into(), out))
    }

    /// With the fake programs of `team`.
    pub fn open_fake(root: &Path) -> App {
        App::open_speaking(root, "")
    }

    /// The same, with ElevenLabs answering at `eleven`.
    pub fn open_speaking(root: &Path, eleven: &str) -> App {
        let bin = |p: &str| root.join("bin").join(p);
        let tools = Tools {
            claude: bin("claude"),
            codex: bin("codex"),
            muse: bin("muse"),
            adapter: bin("codex-acp"),
            gemini: bin("gemini"),
            installers: Default::default(),
            verifiers: Default::default(),
            marks: root.join("marcas"),
            pace: 1000,
            github: Default::default(),
            apps: None,
            releases: None,
            voice: {
                let mut voice = veronica_engine::voice::Voice::default();
                voice.eleven = eleven.into();
                voice
            },
        };
        App::start(root, |home, out| Engine::start_with(home, "t".into(), tools, out))
    }

    fn start(root: &Path, engine: impl FnOnce(PathBuf, Box<dyn FnMut(String) + Send>) -> Engine) -> App {
        let (say, lines) = mpsc::channel();
        let engine = engine(
            root.join("home"),
            Box::new(move |l| {
                let _ = say.send(l);
            }),
        );
        let mut app = App { engine: Some(engine), lines, root: root.to_path_buf(), id: 0, seen: Default::default() };
        while !app.seen.contains_key("marks") {
            app.hear();
        }
        app
    }

    pub fn hear(&mut self) -> Value {
        let line = self.lines.recv_timeout(Duration::from_secs(10)).expect("the engine said nothing");
        let m: Value = serde_json::from_str(&line).unwrap();
        self.seen.insert(m["type"].as_str().unwrap().into(), m.clone());
        m
    }

    /// Hears until what was said so far makes `ready` true.
    pub fn until(&mut self, what: &str, ready: impl Fn(&App) -> bool) {
        let limit = std::time::Instant::now() + Duration::from_secs(20);
        while !ready(self) {
            assert!(std::time::Instant::now() < limit, "no {what}: {:?}", self.seen.get("workflowRun"));
            self.hear();
        }
    }

    /// Two requests one right after the other, the second before the engine
    /// has heard what comes of the first; both answered.
    pub fn both(&mut self, first: (&str, Value), second: (&str, Value)) {
        let mut waiting = Vec::new();
        for (method, params) in [first, second] {
            self.id += 1;
            waiting.push(self.id);
            self.engine.as_ref().unwrap().send(json!({"id": self.id, "method": method, "params": params}).to_string());
        }
        while !waiting.is_empty() {
            let m = self.hear();
            if m["type"] == "response" {
                assert!(m.get("error").is_none(), "{m}");
                waiting.retain(|id| m["id"] != *id);
            }
        }
    }

    /// The response to a request.
    pub fn call(&mut self, method: &str, params: Value) -> Value {
        self.id += 1;
        self.engine.as_ref().unwrap().send(json!({"id": self.id, "method": method, "params": params}).to_string());
        loop {
            let m = self.hear();
            if m["type"] == "response" && m["id"] == self.id {
                return m;
            }
        }
    }

    pub fn ok(&mut self, method: &str, params: Value) -> Value {
        let r = self.call(method, params);
        assert!(r.get("error").is_none(), "{method}: {r}");
        r["result"].clone()
    }

    pub fn error(&mut self, method: &str, params: Value) -> Value {
        let r = self.call(method, params);
        assert!(r.get("error").is_some(), "{method}: {r}");
        r["error"].clone()
    }

    pub fn paths(&self) -> Vec<String> {
        self.seen["agents"]["agents"].as_array().unwrap().iter().map(|a| a["path"].as_str().unwrap().into()).collect()
    }

    pub fn problems(&self) -> String {
        self.seen["agents"]["problems"].to_string()
    }

    /// "kind: text" of the conversation of an agent, as opened.
    pub fn talk(&mut self, path: &str) -> Vec<String> {
        self.ok("open", json!({"path": path}));
        let c = &self.seen["conversation"];
        let all = c["history"].as_array().into_iter().flatten().chain(c["lines"].as_array().into_iter().flatten());
        all.map(|l| format!("{}: {}", l["kind"].as_str().unwrap(), l["text"].as_str().unwrap_or_default())).collect()
    }
}

impl Drop for App {
    fn drop(&mut self) {
        self.engine.take().unwrap().close();
    }
}
