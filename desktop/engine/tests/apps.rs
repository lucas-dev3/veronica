//! The methods of the apps, spoken as the app does, with a service of our own.
use std::fs;
use std::path::PathBuf;
use std::sync::mpsc::{self, Receiver};
use std::thread;
use std::time::Duration;

use serde_json::{json, Value};
use veronica_engine::{Engine, Tools};

#[allow(dead_code)]
#[path = "../src/apps_fake.rs"]
mod fake;

use fake::{reply, Fake, Heard};

/// The three MCP servers and the one that authorizes them, in one.
fn service() -> Fake {
    Fake::start(|heard: &Heard, base: &str| {
        let path = heard.path.as_str();
        if let Some(app) = path.strip_prefix("/.well-known/oauth-protected-resource") {
            return reply(200, json!({"resource": format!("{base}{app}"), "authorization_servers": [base]}).to_string());
        }
        if let Some(app) = path.strip_suffix("/mcp").and_then(|p| p.strip_prefix('/')) {
            let metadata = format!("{base}/.well-known/oauth-protected-resource/{app}/mcp");
            return reply(401, "").with("WWW-Authenticate", format!("Bearer resource_metadata=\"{metadata}\""));
        }
        match path {
            "/.well-known/oauth-authorization-server" => reply(200, json!({"issuer": base, "authorization_endpoint": format!("{base}/authorize"),
                "token_endpoint": format!("{base}/token"), "registration_endpoint": format!("{base}/register"), "code_challenge_methods_supported": ["S256"]}).to_string()),
            "/register" => reply(201, json!({"client_id": "cliente"}).to_string()),
            "/token" => reply(200, json!({"access_token": "acesso-secreto", "expires_in": 3600}).to_string()),
            _ => reply(404, ""),
        }
    })
}

struct App {
    engine: Option<Engine>,
    lines: Receiver<String>,
    root: PathBuf,
    id: u64,
    /// What came and was not waited for.
    heard: Vec<Value>,
    _service: Fake,
}

impl App {
    fn start(name: &str) -> App {
        let root = std::env::temp_dir().join(format!("veronica-apps-methods-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&root);
        fs::create_dir_all(&root).unwrap();
        let service = service();
        let tools = Tools {
            claude: "nao".into(),
            codex: "nao".into(),
            muse: "nao".into(),
            adapter: "nao".into(),
            gemini: "nao".into(),
            installers: Default::default(),
            verifiers: Default::default(),
            marks: root.clone(),
            pace: 1,
            github: Default::default(),
            apps: Some(service.url.clone()),
            releases: None,
            voice: Default::default(),
        };
        let (say, lines) = mpsc::channel();
        let engine = Engine::start_with(root.join("home"), "t".into(), tools, move |l| {
            let _ = say.send(l);
        });
        App { engine: Some(engine), lines, root, id: 0, heard: Vec::new(), _service: service }
    }

    fn send(&mut self, method: &str, params: Value) -> u64 {
        self.id += 1;
        self.engine.as_ref().unwrap().send(json!({"id": self.id, "method": method, "params": params}).to_string());
        self.id
    }

    fn until(&mut self, wanted: impl Fn(&Value) -> bool) -> Value {
        if let Some(at) = self.heard.iter().position(&wanted) {
            return self.heard.remove(at);
        }
        loop {
            let line = self.lines.recv_timeout(Duration::from_secs(30)).expect("the engine said nothing");
            let m: Value = serde_json::from_str(&line).unwrap();
            if wanted(&m) {
                return m;
            }
            self.heard.push(m);
        }
    }

    fn answer(&mut self, id: u64) -> Value {
        self.until(|m| m["type"] == "response" && m["id"] == id)
    }

    fn ok(&mut self, method: &str, params: Value) -> Value {
        let id = self.send(method, params);
        let m = self.answer(id);
        assert!(m.get("error").is_none(), "{method}: {m}");
        m["result"].clone()
    }

    /// Asks for the login; the request and the address to open.
    fn connect(&mut self, app: &str) -> (u64, String) {
        let id = self.send("app.connect", json!({"id": app}));
        let shown = self.until(|m| m["type"] == "app" || (m["type"] == "response" && m["id"] == id));
        assert_eq!(shown["id"], app);
        (id, shown["url"].as_str().unwrap().into())
    }

    /// The state of Atlassian, Notion and Linear, the first three of the catalog.
    fn states(&mut self) -> Vec<String> {
        let apps = self.ok("app.list", json!({}));
        assert!(!apps.to_string().contains("acesso-secreto"));
        apps.as_array().unwrap().iter().take(3).map(|a| a["state"].as_str().unwrap().into()).collect()
    }
}

impl Drop for App {
    fn drop(&mut self) {
        self.engine.take().unwrap().close();
        let _ = fs::remove_dir_all(&self.root);
    }
}

fn parameter(address: &str, name: &str) -> String {
    let found = address.split(['?', '&']).find_map(|p| p.strip_prefix(&format!("{name}="))).unwrap();
    found.replace("%3A", ":").replace("%2F", "/")
}

/// Plays the browser coming back with a code.
fn authorize(address: &str) {
    let url = format!("{}?code=um&state={}", parameter(address, "redirect_uri"), parameter(address, "state"));
    thread::spawn(move || ureq::get(&url).call().map(|_| ()));
}

const OFF: [&str; 3] = ["disconnected"; 3];

#[test]
fn o_login_emite_o_endereco_termina_conectado_e_desconectar_apaga() {
    let mut app = App::start("conecta");
    assert_eq!(app.states(), OFF);
    let (request, address) = app.connect("linear");
    authorize(&address);
    let done = app.answer(request);
    assert!(done.get("error").is_none(), "{done}");
    assert_eq!(app.states(), ["disconnected", "disconnected", "connected"]);
    app.ok("app.disconnect", json!({"id": "linear"}));
    assert_eq!(app.states(), OFF);
}

#[test]
fn cancelar_termina_o_login_sem_gravar() {
    let mut app = App::start("cancela");
    let (request, _) = app.connect("notion");
    app.ok("app.cancel", json!({"id": "notion"}));
    assert_eq!(app.answer(request)["error"]["message"], "login cancelado");
    assert_eq!(app.states(), OFF);
    // With nothing waiting it is nothing to do.
    app.ok("app.cancel", json!({"id": "notion"}));
}

#[test]
fn um_novo_pedido_cancela_o_anterior_do_mesmo_app_e_so_dele() {
    let mut app = App::start("de-novo");
    let (first, _) = app.connect("linear");
    let (other, other_address) = app.connect("atlassian");
    let (second, address) = app.connect("linear");
    assert_eq!(app.answer(first)["error"]["message"], "login cancelado");
    authorize(&address);
    assert!(app.answer(second).get("error").is_none());
    authorize(&other_address);
    assert!(app.answer(other).get("error").is_none());
    assert_eq!(app.states(), ["connected", "disconnected", "connected"]);
}

#[test]
fn desconectar_com_o_login_em_andamento_o_encerra() {
    let mut app = App::start("sai");
    let (request, _) = app.connect("linear");
    app.ok("app.disconnect", json!({"id": "linear"}));
    assert_eq!(app.answer(request)["error"]["message"], "login cancelado");
    assert_eq!(app.states(), OFF);
}

#[test]
fn um_app_fora_do_catalogo_e_recusado() {
    let mut app = App::start("outro");
    for method in ["app.connect", "app.cancel", "app.disconnect"] {
        let id = app.send(method, json!({"id": "figma"}));
        assert_eq!(app.answer(id)["error"]["message"], "o app \"figma\" não existe", "{method}");
    }
}

#[test]
fn outra_conta_entra_com_nome_sem_mexer_na_primeira_e_pode_ser_renomeada() {
    let mut app = App::start("contas");
    let (request, address) = app.connect("linear");
    authorize(&address);
    app.answer(request);
    assert_eq!(app.ok("app.account", json!({"id": "linear", "name": "Pessoal"})), json!({"id": "linear_2"}));
    let listed = |app: &mut App, id: &str| app.ok("app.list", json!({})).as_array().unwrap().iter().find(|a| a["id"] == id).cloned();
    assert_eq!(listed(&mut app, "linear_2"), None);
    let (request, address) = app.connect("linear_2");
    authorize(&address);
    assert!(app.answer(request).get("error").is_none());
    let account = json!({"id": "linear_2", "name": "Linear", "of": "linear", "account": "Pessoal", "state": "connected", "reason": ""});
    assert_eq!(listed(&mut app, "linear_2"), Some(account));
    app.ok("app.rename", json!({"id": "linear_2", "name": "Casa"}));
    assert_eq!(listed(&mut app, "linear_2").unwrap()["account"], "Casa");
    assert_eq!(listed(&mut app, "linear_2").unwrap()["state"], "connected");
    assert_eq!(app.states(), ["disconnected", "disconnected", "connected"]);
    app.ok("app.disconnect", json!({"id": "linear_2"}));
    assert_eq!(listed(&mut app, "linear_2"), None);
    assert_eq!(app.states(), ["disconnected", "disconnected", "connected"]);
}

/// Two logins asked with the same name: the second is refused, keeps no token
/// and says the same when it is tried again.
#[test]
fn a_conta_recusada_nao_guarda_login_e_pode_ser_tentada_de_novo() {
    let mut app = App::start("conta-recusada");
    app.ok("app.account", json!({"id": "linear", "name": "Pessoal"}));
    app.ok("app.account", json!({"id": "linear", "name": "pessoal"}));
    let mut log_in = |app: &mut App, id: &str| {
        let (request, address) = app.connect(id);
        authorize(&address);
        app.answer(request)
    };
    assert!(log_in(&mut app, "linear_2").get("error").is_none());
    let why = "já existe uma conta \"pessoal\" neste app";
    assert_eq!(log_in(&mut app, "linear_3")["error"]["message"], why);
    let db = rusqlite::Connection::open(app.root.join("home/veronica.db")).unwrap();
    let kept: i64 = db.query_row("select count(*) from apps where id = 'linear_3'", [], |r| r.get(0)).unwrap();
    assert_eq!(kept, 0);
    assert_eq!(log_in(&mut app, "linear_3")["error"]["message"], why);
}

#[test]
fn a_conta_de_um_formulario_vem_com_os_campos_em_branco() {
    let mut app = App::start("contas-formulario");
    let added = app.ok("app.account", json!({"id": "github", "name": "Pessoal"}));
    assert_eq!(added["id"], "github_2");
    let fields: Vec<(&str, &str, bool)> = added["fields"].as_array().unwrap().iter().map(|f| (f["key"].as_str().unwrap(), f["value"].as_str().unwrap(), f["kept"].as_bool().unwrap())).collect();
    assert_eq!(fields, [("token", "", false), ("write", "", false)]);
    let id = app.send("app.account", json!({"id": "gh", "name": "x"}));
    assert_eq!(app.answer(id)["error"]["message"], "este app tem uma conta só");
    let id = app.send("app.account", json!({"id": "linear", "name": ""}));
    assert_eq!(app.answer(id)["error"]["message"], "dê um nome à conta");
}
