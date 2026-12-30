//! Installing and logging in, with fake programs in place of the real ones.
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::mpsc::{self, Receiver};
use std::time::{Duration, Instant};

use serde_json::{json, Value};
use veronica_engine::{Engine, Tools};

fn scratch(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("veronica-prov-{}-{name}", std::process::id()));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

/// A program that does what the script of its system says.
fn fake(path: &Path, unix: &str, windows: &str) {
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = windows;
        fs::write(path, format!("#!/bin/sh\n{unix}\n")).unwrap();
        fs::set_permissions(path, fs::Permissions::from_mode(0o755)).unwrap();
    }
    #[cfg(windows)]
    {
        let _ = unix;
        fs::write(path, format!("@echo off\r\n{}\r\n", windows.replace('\n', "\r\n"))).unwrap();
    }
}

fn program(root: &Path, name: &str) -> PathBuf {
    root.join(if cfg!(windows) { format!("bin/{name}.cmd") } else { format!("bin/{name}") })
}

struct App {
    engine: Option<Engine>,
    lines: Receiver<String>,
    home: PathBuf,
    id: u64,
    /// What came besides the responses.
    heard: Vec<Value>,
}

impl App {
    fn start(root: &Path, installer: Vec<String>) -> App {
        App::start_checked(root, installer, vec![])
    }

    /// Waits for a provider `pace` times less.
    #[cfg(unix)]
    fn paced(root: &Path, pace: u32) -> App {
        App::start_full(root, vec![], vec![], pace)
    }

    fn start_checked(root: &Path, installer: Vec<String>, verifier: Vec<String>) -> App {
        App::start_full(root, installer, verifier, 1)
    }

    fn start_full(root: &Path, installer: Vec<String>, verifier: Vec<String>, pace: u32) -> App {
        App::start_all(root, installer, verifier, pace, None)
    }

    fn start_all(root: &Path, installer: Vec<String>, verifier: Vec<String>, pace: u32, releases: Option<String>) -> App {
        let home = root.join("home");
        fs::create_dir_all(&home).unwrap();
        let tools = Tools {
            claude: program(root, "claude"),
            codex: program(root, "codex"),
            muse: program(root, "muse"),
            adapter: root.join("nao"),
            gemini: root.join("nao"),
            installers: [installer.clone(), installer.clone(), installer.clone(), installer],
            verifiers: [verifier.clone(), verifier.clone(), verifier.clone(), verifier],
            marks: root.join("marcas"),
            pace,
            github: Default::default(),
            apps: None,
            releases,
            voice: Default::default(),
        };
        let (say, lines) = mpsc::channel();
        let engine = Engine::start_with(home.clone(), "t".into(), tools, move |l| {
            let _ = say.send(l);
        });
        App { engine: Some(engine), lines, home, id: 0, heard: Vec::new() }
    }

    fn send(&mut self, method: &str, params: Value) -> u64 {
        self.id += 1;
        self.engine.as_ref().unwrap().send(json!({"id": self.id, "method": method, "params": params}).to_string());
        self.id
    }

    /// The next message that satisfies `wanted`.
    fn until(&mut self, wanted: impl Fn(&Value) -> bool) -> Value {
        loop {
            let line = self.lines.recv_timeout(Duration::from_secs(20)).expect("the engine said nothing");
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

    fn call(&mut self, method: &str, params: Value) -> Result<Value, String> {
        let id = self.send(method, params);
        let m = self.answer(id);
        match m["error"]["message"].as_str() {
            Some(e) => Err(e.into()),
            None => Ok(m["result"].clone()),
        }
    }

    fn db(&self, query: &str) {
        let db = rusqlite::Connection::open(self.home.join("veronica.db")).unwrap();
        db.execute(query, []).unwrap();
    }

    fn agent(&mut self, agent: serde_json::Value) {
        self.call("agent.create", json!({ "agent": agent })).unwrap();
    }

    fn add(&mut self, id: &str, kind: &str) {
        self.call("account.add", json!({"id": id, "kind": kind, "label": id})).unwrap();
    }
}

#[test]
fn baixar_instala_e_mostra_o_andamento() {
    let root = scratch("baixar");
    let claude = program(&root, "claude");
    let installer = root.join("instalar");
    let target = claude.to_str().unwrap();
    fs::create_dir_all(claude.parent().unwrap()).unwrap();
    let file = if cfg!(windows) { installer.with_extension("cmd") } else { installer };
    fake(
        &file,
        &format!("echo Baixando\n: > '{target}'"),
        &format!("echo Baixando\ntype nul > \"{target}\""),
    );
    let mut app = App::start(&root, vec![file.to_str().unwrap().into()]);
    let installed = |list: Value| list[0]["installed"].as_bool().unwrap();
    assert!(!installed(app.call("provider.list", json!({})).unwrap()));
    app.call("provider.install", json!({"kind": "claude-code"})).unwrap();
    assert!(app.heard.iter().any(|m| m["type"] == "provider" && m["line"] == "Baixando"), "{:?}", app.heard);
    assert!(installed(app.call("provider.list", json!({})).unwrap()));
}

#[test]
fn instalador_que_falha_diz_o_motivo() {
    let root = scratch("falha");
    let file = root.join(if cfg!(windows) { "i.cmd" } else { "i" });
    fake(&file, "echo sem rede >&2\nexit 3", "echo sem rede 1>&2\nexit /b 3");
    let mut app = App::start(&root, vec![file.to_str().unwrap().into()]);
    let why = app.call("provider.install", json!({"kind": "codex"})).unwrap_err();
    assert!(why.contains("sem rede"), "{why}");
}

#[test]
fn instalador_que_nao_entrega_o_programa_e_erro() {
    let root = scratch("vazio");
    let file = root.join(if cfg!(windows) { "i.cmd" } else { "i" });
    fake(&file, "exit 0", "exit /b 0");
    let mut app = App::start(&root, vec![file.to_str().unwrap().into()]);
    assert!(app.call("provider.install", json!({"kind": "muse"})).is_err());
}

#[test]
fn conta_nova_tem_pasta_e_modelos() {
    let root = scratch("conta");
    let mut app = App::start(&root, vec![]);
    app.add("claude", "claude-code");
    app.add("codex", "codex");
    app.add("muse", "muse");
    assert!(app.call("account.add", json!({"id": "muse-2", "kind": "muse", "label": "m"})).is_err());
    assert!(app.call("account.add", json!({"id": "claude", "kind": "claude-code", "label": "c"})).is_err());
    assert!(app.call("account.add", json!({"id": "../x", "kind": "claude-code", "label": "c"})).is_err());
    assert!(app.call("account.add", json!({"id": "x", "kind": "api", "label": "c"})).is_err());
    let list = app.call("account.list", json!({})).unwrap();
    assert_eq!(list.as_array().unwrap().len(), 3);
    assert_eq!(list[0]["default"], true);
    assert!(list[0]["models"].as_array().unwrap().iter().any(|m| m["id"] == "claude-sonnet-5-5" && m["enabled"] == true));
    assert!(app.home.join("accounts/claude").is_dir());
    let codex = fs::read_to_string(app.home.join("accounts/codex/config.toml")).unwrap();
    assert!(codex.contains("cli_auth_credentials_store = \"file\""), "{codex}");
}

#[test]
fn renomear_padrao_modelos_e_remover() {
    let root = scratch("mexer");
    let mut app = App::start(&root, vec![]);
    app.add("a", "claude-code");
    app.add("b", "claude-code");
    // What the app does not know stays with the account.
    app.db("update accounts set definition = json_set(definition, '$.models', json('[\"meu-modelo\"]')) where id = 'a'");
    app.call("account.rename", json!({"id": "a", "label": "Pessoal"})).unwrap();
    app.call("account.default", json!({"id": "b"})).unwrap();
    app.call("account.models", json!({"id": "a", "enabled": {"claude-opus-5-5": false}})).unwrap();
    assert!(app.call("account.models", json!({"id": "a", "enabled": {"nada": false}})).is_err());
    let list = app.call("account.list", json!({})).unwrap();
    assert_eq!(list[0]["label"], "Pessoal");
    assert_eq!(list[1]["default"], true);
    assert!(list[0]["models"].as_array().unwrap().iter().any(|m| m["id"] == "claude-opus-5-5" && m["enabled"] == false));
    assert!(list[0]["models"].as_array().unwrap().iter().any(|m| m["id"] == "meu-modelo"));
    let gone = app.call("account.remove", json!({"id": "b"})).unwrap();
    assert!(gone["warning"].as_str().unwrap().contains("accounts"), "{gone}");
    assert!(app.home.join("accounts/b").is_dir(), "a login is never deleted");
}

#[test]
fn remover_conta_em_uso_leva_os_agentes_para_a_principal() {
    let root = scratch("cuidado");
    let mut app = App::start(&root, vec![]);
    app.add("a", "claude-code");
    app.add("b", "claude-code");
    app.agent(json!({"name": "ana", "instructions": "i", "backend": "claude-code", "provider": "a", "workdir": "/w"}));
    app.call("account.remove", json!({"id": "a"})).unwrap();
    let got = app.call("agent.get", json!({"path": "ana"})).unwrap();
    assert_eq!((got["provider"].as_str(), got["workdir"].as_str()), (Some(""), Some("/w")));
    let list = app.call("account.list", json!({})).unwrap();
    assert_eq!(list.as_array().unwrap().len(), 1);
    assert!(list[0]["agents"].as_array().unwrap().iter().any(|p| p == "ana"), "{list}");
}

#[test]
fn arquivo_quebrado_nao_e_sobrescrito() {
    let root = scratch("quebrado");
    fs::create_dir_all(root.join("home/agents")).unwrap();
    fs::write(root.join("home/agents/ana.yaml"), "name: ana\nbackend: claude-code\nprovider: a\n").unwrap();
    fs::write(root.join("home/providers.yaml"), ": quebrado [").unwrap();
    let mut app = App::start(&root, vec![]);
    assert!(app.call("account.add", json!({"id": "c", "kind": "claude-code", "label": "c"})).is_err());
    assert!(app.call("account.remove", json!({"id": "a"})).is_err());
    assert_eq!(fs::read_to_string(app.home.join("providers.yaml")).unwrap(), ": quebrado [");
    assert_eq!(app.call("agent.get", json!({"path": "ana"})).unwrap()["provider"], "a");
}

#[test]
fn estado_de_cada_provedor() {
    let root = scratch("estado");
    // Each one only says yes for the folder of its own account.
    fake(
        &program(&root, "claude"),
        r#"case "$CLAUDE_CONFIG_DIR" in *accounts/c) echo '{"loggedIn": true, "email": "eu@x.com"}';; *) echo '{"loggedIn": false}'; exit 1;; esac"#,
        "echo %CLAUDE_CONFIG_DIR%| findstr /e \"accounts\\c\" >nul && (echo {\"loggedIn\": true, \"email\": \"eu@x.com\"}) || (echo {\"loggedIn\": false}\nexit /b 1)",
    );
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    app.add("x", "codex");
    app.add("m", "muse");
    assert_eq!(app.call("account.check", json!({"id": "x"})).unwrap()["state"], "não instalado");
    fake(&program(&root, "codex"), "echo Not logged in >&2\nexit 1", "echo Not logged in 1>&2\nexit /b 1");
    fake(&program(&root, "muse"), "exit 0", "exit /b 0");
    let status = app.call("account.check", json!({"id": "c"})).unwrap();
    assert_eq!((status["state"].as_str(), status["email"].as_str()), (Some("logada"), Some("eu@x.com")));
    assert_eq!(app.call("account.check", json!({"id": "x"})).unwrap()["state"], "sem login");
    assert_eq!(app.call("account.check", json!({"id": "m"})).unwrap()["state"], "sem login");
    let auth = app.home.join("accounts/m/muse/auth.json");
    fs::create_dir_all(auth.parent().unwrap()).unwrap();
    fs::write(auth, r#"{"providers":{"meta":{"mechanism":"oauth","access_token":"segredo"}}}"#).unwrap();
    let status = app.call("account.check", json!({"id": "m"})).unwrap();
    assert_eq!(status["state"], "logada");
    assert!(!status.to_string().contains("segredo"));
}

#[test]
fn entrar_mostra_o_link_e_aceita_o_codigo() {
    let root = scratch("entrar");
    fake(
        &program(&root, "claude"),
        r#"case "$2" in
login) printf '\033]8;;https://claude.ai/oauth?a=1\007https://claude.ai/oauth?a=1\033]8;;\007\n'; read code; [ "$code" = abc ] && : > "$CLAUDE_CONFIG_DIR/ok";;
status) [ -f "$CLAUDE_CONFIG_DIR/ok" ] && echo '{"loggedIn": true}' || echo '{"loggedIn": false}';;
esac"#,
        "if \"%2\"==\"status\" goto status\necho https://claude.ai/oauth?a=1\nset /p code=\nif \"%code%\"==\"abc\" type nul > \"%CLAUDE_CONFIG_DIR%\\ok\"\nexit /b 0\n:status\nif exist \"%CLAUDE_CONFIG_DIR%\\ok\" (echo {\"loggedIn\": true}) else (echo {\"loggedIn\": false})",
    );
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    let login = app.send("account.login", json!({"id": "c"}));
    let shown = app.until(|m| m["type"] == "login" && !m["url"].is_null());
    assert_eq!(shown["url"], "https://claude.ai/oauth?a=1");
    assert_eq!(shown["paste"], true);
    // The engine goes on answering while the login waits.
    assert!(app.call("account.list", json!({})).is_ok());
    app.call("account.code", json!({"id": "c", "code": "abc"})).unwrap();
    assert_eq!(app.answer(login)["result"]["state"], "logada");
}

#[test]
fn cancelar_e_fechar_encerram_o_login() {
    let root = scratch("cancelar");
    fake(
        &program(&root, "muse"),
        "echo '  https://auth.meta.com/oauth/device/?code=AB-CD'\nsleep 60",
        "echo   https://auth.meta.com/oauth/device/?code=AB-CD\nping -n 60 127.0.0.1 >nul",
    );
    let mut app = App::start(&root, vec![]);
    app.add("m", "muse");
    let start = Instant::now();
    let login = app.send("account.login", json!({"id": "m"}));
    let shown = app.until(|m| m["type"] == "login" && !m["url"].is_null());
    assert_eq!(shown["code"], "AB-CD");
    app.call("account.cancel", json!({"id": "m"})).unwrap();
    assert!(app.answer(login)["error"]["message"].as_str().unwrap().contains("cancelado"));
    app.send("account.login", json!({"id": "m"}));
    app.until(|m| m["type"] == "login" && !m["url"].is_null());
    app.engine.take().unwrap().close();
    assert!(start.elapsed() < Duration::from_secs(20));
}

#[test]
fn trocar_o_modelo_do_agente() {
    let root = scratch("modelo");
    let mut app = App::start(&root, vec![]);
    app.add("a", "claude-code");
    app.agent(json!({"name": "ana", "instructions": "i", "description": "d", "avatarCor": "#fff", "workdir": "/w", "mcp": ["jira"]}));
    let form = app.call("form", json!({})).unwrap();
    assert!(form["models"].as_array().unwrap().iter().any(|m| m["provider"] == "a" && m["model"] == "claude-opus-5-5"));
    let set = json!({"path": "ana", "provider": "a", "backend": "claude-code", "model": "claude-opus-5-5", "effort": "high"});
    app.call("model.set", set).unwrap();
    let got = app.call("agent.get", json!({"path": "ana"})).unwrap();
    assert_eq!((got["model"].as_str(), got["effort"].as_str(), got["provider"].as_str()), (Some("claude-opus-5-5"), Some("high"), Some("a")));
    assert_eq!((got["workdir"].as_str(), got["avatarCor"].as_str(), got["mcp"][0].as_str()), (Some("/w"), Some("#fff"), Some("jira")));
    let bad = json!({"path": "ana", "provider": "a", "backend": "claude-code", "model": "nada", "effort": ""});
    assert!(app.call("model.set", bad).is_err());
    let fixed = json!({"path": "veronica", "provider": "a", "backend": "claude-code", "model": "claude-haiku-5-5", "effort": ""});
    app.call("model.set", fixed).unwrap();
    assert_eq!(app.call("agent.get", json!({"path": "veronica"})).unwrap()["model"], "claude-haiku-5-5");
    assert!(app.call("model.set", json!({"path": "../x", "provider": "a", "backend": "claude-code", "model": "claude-haiku-5-5"})).is_err());
}

/// An account that came from the WSL has no folder here yet.
#[test]
fn entrar_numa_conta_trazida_cria_a_pasta() {
    let root = scratch("trazida");
    fake(&program(&root, "codex"), "exit 0", "exit /b 0");
    let mut app = App::start(&root, vec![]);
    let folder = app.home.join("accounts/codex");
    let yaml = format!("accounts:\n- id: codex\n  kind: codex\n  label: Codex\n  home: '{}'\n", folder.display());
    fs::write(app.home.join("providers.yaml"), yaml).unwrap();
    app.call("account.login", json!({"id": "codex"})).unwrap();
    assert!(fs::read_to_string(folder.join("config.toml")).unwrap().contains("\"file\""));
}

#[test]
fn fechar_nao_espera_uma_conferencia_parada() {
    let root = scratch("parada");
    fake(&program(&root, "claude"), "sleep 60", "ping -n 60 127.0.0.1 >nul");
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    app.send("account.check", json!({"id": "c"}));
    std::thread::sleep(Duration::from_secs(1));
    let start = Instant::now();
    app.engine.take().unwrap().close();
    assert!(start.elapsed() < Duration::from_secs(10), "{:?}", start.elapsed());
}

#[test]
fn resposta_estranha_nao_deixa_o_pedido_sem_fim() {
    let root = scratch("estranha");
    fake(&program(&root, "claude"), "echo 'error} see {docs'", "echo error} see {docs");
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    assert_eq!(app.call("account.check", json!({"id": "c"})).unwrap()["state"], "erro");
}

#[test]
fn programa_sem_assinatura_valida_nao_e_usado() {
    let root = scratch("assinatura");
    let claude = program(&root, "claude");
    fs::create_dir_all(claude.parent().unwrap()).unwrap();
    let file = root.join(if cfg!(windows) { "i.cmd" } else { "i" });
    let target = claude.to_str().unwrap();
    fake(&file, &format!(": > '{target}'"), &format!("type nul > \"{target}\""));
    let no = root.join(if cfg!(windows) { "v.cmd" } else { "v" });
    fake(&no, "exit 1", "exit /b 1");
    let mut app = App::start_checked(&root, vec![file.to_str().unwrap().into()], vec![no.to_str().unwrap().into()]);
    let why = app.call("provider.install", json!({"kind": "claude-code"})).unwrap_err();
    assert!(why.contains("assinatura"), "{why}");
    assert_eq!(app.call("provider.list", json!({})).unwrap()[0]["installed"], false);
}

/// An installer that leaves the program and then does `then`.
fn half_install(root: &Path, unix_then: &str, windows_then: &str) -> Vec<String> {
    let claude = program(root, "claude");
    fs::create_dir_all(claude.parent().unwrap()).unwrap();
    let file = root.join(if cfg!(windows) { "i.cmd" } else { "i" });
    let target = claude.to_str().unwrap();
    fake(&file, &format!(": > '{target}'\n{unix_then}"), &format!("type nul > \"{target}\"\n{windows_then}"));
    vec![file.to_str().unwrap().into()]
}

fn refuses(root: &Path) -> Vec<String> {
    let no = root.join(if cfg!(windows) { "v.cmd" } else { "v" });
    fake(&no, "exit 1", "exit /b 1");
    vec![no.to_str().unwrap().into()]
}

fn claude_installed(app: &mut App) -> bool {
    app.call("provider.list", json!({})).unwrap()[0]["installed"].as_bool().unwrap()
}

#[test]
fn instalador_que_falha_no_meio_nao_deixa_programa_sem_conferir() {
    let root = scratch("meio");
    let installer = half_install(&root, "exit 3", "exit /b 3");
    let mut app = App::start_checked(&root, installer, refuses(&root));
    assert!(app.call("provider.install", json!({"kind": "claude-code"})).is_err());
    assert!(!claude_installed(&mut app));
}

#[test]
fn conferencia_que_nao_roda_bloqueia_o_programa() {
    let root = scratch("sem-conferencia");
    let installer = half_install(&root, "", "");
    let gone = vec![root.join("nao-existe").to_str().unwrap().to_string()];
    let mut app = App::start_checked(&root, installer, gone);
    assert!(app.call("provider.install", json!({"kind": "claude-code"})).is_err());
    assert!(!claude_installed(&mut app));
}

#[test]
fn programa_nao_e_usado_enquanto_baixa() {
    let root = scratch("baixando");
    let installer = half_install(&root, "echo pronto\nsleep 3", "echo pronto\nping -n 4 127.0.0.1 >nul");
    let mut app = App::start(&root, installer);
    let install = app.send("provider.install", json!({"kind": "claude-code"}));
    app.until(|m| m["type"] == "provider");
    assert!(!claude_installed(&mut app));
    app.answer(install);
    assert!(claude_installed(&mut app));
}

#[test]
fn o_teto_informado_conta_os_tokens_da_semana() {
    let root = scratch("teto");
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    app.add("g", "codex");
    app.agent(json!({"name": "ana", "instructions": "i", "backend": "codex", "provider": "g"}));
    app.agent(json!({"name": "bia", "instructions": "i", "backend": "claude-code", "provider": "c"}));

    let none = app.call("usage.limit", json!({"path": "ana"})).unwrap();
    assert_eq!((none["account"].as_str(), none["kind"].as_str()), (Some("g"), Some("codex")), "{none}");
    assert!(none["cap"].is_null() && none["five"].is_null(), "{none}");

    app.call("account.limit", json!({"id": "g", "tokens": 1000})).unwrap();
    // What another account spent, and what is older than the week, stay out.
    app.db("insert into spend (at, agent, account, input, output) values (strftime('%s','now'), 'ana', 'g', 200, 50), (strftime('%s','now'), 'ana', 'c', 900, 0), (strftime('%s','now') - 864000, 'ana', 'g', 700, 0)");
    let seen = app.call("usage.limit", json!({"path": "ana"})).unwrap();
    assert_eq!((&seen["cap"]["limit"], &seen["cap"]["used"]), (&json!(1000), &json!(250)), "{seen}");
    assert!(seen["cap"]["resets"].as_i64().unwrap() > 0, "{seen}");
    assert_eq!(app.call("account.list", json!({})).unwrap()[1]["limit"], 1000);
    let screen = app.call("usage.get", json!({})).unwrap();
    assert_eq!((screen["limits"][1]["account"].as_str(), &screen["limits"][1]["cap"]["used"]), (Some("g"), &json!(250)), "{screen}");

    // Claude says its own limit; no ceiling is declared for it.
    assert!(app.call("account.limit", json!({"id": "c", "tokens": 1000})).is_err());
    assert_eq!(app.call("usage.limit", json!({"path": "bia"})).unwrap()["kind"], "claude-code");

    app.call("account.limit", json!({"id": "g", "tokens": 0})).unwrap();
    assert!(app.call("usage.limit", json!({"path": "ana"})).unwrap()["cap"].is_null());
}

/// A program that notes how it was started and what it was sent, and says what
/// is in the file `reply-<name>` when the line that asks for the limits comes.
#[cfg(unix)]
fn limits_fake(root: &Path, name: &str, asks: &str) {
    let script = format!(
        "#!/bin/sh\necho \"$CLAUDE_CONFIG_DIR$CODEX_HOME $*\" >> '{root}/asked-{name}'\nwhile IFS= read -r line; do\nprintf '%s\\n' \"$line\" >> '{root}/sent-{name}'\ncase \"$line\" in *{asks}*) cat '{root}/reply-{name}';; esac\ndone\n",
        root = root.display()
    );
    let file = program(root, name);
    fs::create_dir_all(file.parent().unwrap()).unwrap();
    fs::write(&file, script).unwrap();
    use std::os::unix::fs::PermissionsExt;
    fs::set_permissions(&file, fs::Permissions::from_mode(0o755)).unwrap();
}

#[cfg(unix)]
fn claude_says(root: &Path, usage: &str) {
    fs::write(root.join("reply-claude"), format!("not json\n{{\"type\":\"system\"}}\n{{\"type\":\"control_response\",\"response\":{{\"subtype\":\"success\",\"request_id\":\"u\",\"response\":{usage}}}}}\n")).unwrap();
}

#[cfg(unix)]
fn lines_of(file: PathBuf) -> usize {
    fs::read_to_string(file).unwrap_or_default().lines().count()
}

/// The next `account.usage` of the account asks the program again.
#[cfg(unix)]
fn forget_asked(app: &App) {
    app.db("delete from meta where key like 'usage_asked %'");
}

#[cfg(unix)]
fn limit_of_ana(app: &mut App) -> Value {
    app.call("usage.limit", json!({"path": "ana"})).unwrap()
}

#[cfg(unix)]
const CLAUDE_USAGE: &str = r#"{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":5,"resets_at":"2036-12-29T15:50:00+00:00"},"seven_day":{"utilization":42.5,"resets_at":"2037-01-02T12:00:00-03:00"}}}"#;

#[cfg(unix)]
#[test]
fn o_limite_do_claude_e_perguntado_sem_mandar_mensagem() {
    let root = scratch("limite-claude");
    limits_fake(&root, "claude", "get_usage");
    claude_says(&root, CLAUDE_USAGE);
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    app.agent(json!({"name": "ana", "instructions": "i", "backend": "claude-code", "provider": "c"}));

    app.call("account.usage", json!({"id": "c"})).unwrap();
    let seen = limit_of_ana(&mut app);
    assert_eq!((&seen["five"]["used"], &seen["five"]["resets"]), (&json!(0.05), &json!(2114178600)), "{seen}");
    assert_eq!((&seen["week"]["used"], &seen["week"]["resets"]), (&json!(0.425), &json!(2114521200)), "{seen}");

    let asked = fs::read_to_string(root.join("asked-claude")).unwrap();
    assert!(asked.contains("accounts/c ") && asked.contains("--input-format stream-json"), "{asked}");
    let sent: Vec<Value> = fs::read_to_string(root.join("sent-claude")).unwrap().lines().map(|l| serde_json::from_str(l).unwrap()).collect();
    assert_eq!(sent.iter().map(|m| m["type"].as_str().unwrap()).collect::<Vec<_>>(), ["control_request", "control_request"], "{sent:?}");
    assert_eq!(sent[1]["request"]["subtype"], "get_usage");

    // Not twice in a minute.
    app.call("account.usage", json!({"id": "c"})).unwrap();
    assert_eq!(lines_of(root.join("asked-claude")), 1);
    app.db("update meta set value = cast(value as integer) - 50 where key = 'usage_asked c'");
    app.call("account.usage", json!({"id": "c"})).unwrap();
    assert_eq!(lines_of(root.join("asked-claude")), 1);
    app.db("update meta set value = cast(value as integer) - 11 where key = 'usage_asked c'");
    app.call("account.usage", json!({"id": "c"})).unwrap();
    assert_eq!(lines_of(root.join("asked-claude")), 2);

    // A slot with no window, or with a time that cannot be read, is emptied.
    forget_asked(&app);
    claude_says(&root, r#"{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":9,"resets_at":"amanhã"},"seven_day":{"utilization":50,"resets_at":"2037-01-02T15:00:00+00:00"}}}"#);
    app.call("account.usage", json!({"id": "c"})).unwrap();
    let seen = limit_of_ana(&mut app);
    assert!(seen["five"].is_null(), "{seen}");
    assert_eq!(seen["week"]["used"], 0.5, "{seen}");

    forget_asked(&app);
    claude_says(&root, r#"{"rate_limits_available":false}"#);
    app.call("account.usage", json!({"id": "c"})).unwrap();
    let seen = limit_of_ana(&mut app);
    assert!(seen["five"].is_null() && seen["week"].is_null(), "{seen}");
}

#[cfg(unix)]
#[test]
fn consulta_que_falha_deixa_a_ultima_leitura() {
    let root = scratch("limite-falha");
    limits_fake(&root, "claude", "get_usage");
    claude_says(&root, CLAUDE_USAGE);
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    app.agent(json!({"name": "ana", "instructions": "i", "backend": "claude-code", "provider": "c"}));
    app.call("account.usage", json!({"id": "c"})).unwrap();

    let kept = |app: &mut App| assert_eq!(limit_of_ana(app)["five"]["used"], 0.05);
    for reply in [
        "{\"type\":\"control_response\",\"response\":{\"subtype\":\"error\",\"request_id\":\"u\",\"error\":\"Unsupported\"}}\n",
        "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"u\",\"response\":{\"surprise\":1}}}\n",
        "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"u\",\"response\":{\"rate_limits_available\":true,\"rate_limits\":{}}}}\n",
    ] {
        forget_asked(&app);
        fs::write(root.join("reply-claude"), reply).unwrap();
        app.call("account.usage", json!({"id": "c"})).unwrap();
        kept(&mut app);
    }
    forget_asked(&app);
    fake(&program(&root, "claude"), "exit 1", "exit /b 1");
    app.call("account.usage", json!({"id": "c"})).unwrap();
    kept(&mut app);
    forget_asked(&app);
    fs::remove_file(program(&root, "claude")).unwrap();
    app.call("account.usage", json!({"id": "c"})).unwrap();
    kept(&mut app);
}

#[cfg(unix)]
#[test]
fn quem_nao_informa_o_limite_nao_e_perguntado() {
    let root = scratch("limite-outros");
    limits_fake(&root, "muse", "get_usage");
    let mut app = App::start(&root, vec![]);
    app.add("m", "muse");
    app.add("g", "gemini");
    for id in ["m", "g"] {
        app.call("account.usage", json!({"id": id})).unwrap();
    }
    assert_eq!(lines_of(root.join("asked-muse")), 0);
}

#[cfg(unix)]
#[test]
fn programa_calado_e_largado_no_prazo() {
    let root = scratch("limite-calado");
    limits_fake(&root, "claude", "get_usage");
    claude_says(&root, CLAUDE_USAGE);
    // 30 s, 10 times shorter.
    let mut app = App::paced(&root, 10);
    app.add("c", "claude-code");
    app.agent(json!({"name": "ana", "instructions": "i", "backend": "claude-code", "provider": "c"}));
    app.call("account.usage", json!({"id": "c"})).unwrap();
    forget_asked(&app);
    fake(&program(&root, "claude"), "exec sleep 600", "");
    let start = std::time::Instant::now();
    app.call("account.usage", json!({"id": "c"})).unwrap();
    let took = start.elapsed();
    assert!(took >= Duration::from_secs(3) && took < Duration::from_secs(9), "{took:?}");
    assert_eq!(limit_of_ana(&mut app)["five"]["used"], 0.05);
}

#[cfg(unix)]
#[test]
fn o_limite_do_codex_vem_do_app_server() {
    let root = scratch("limite-codex");
    limits_fake(&root, "codex", "account/rateLimits/read");
    let says = |result: &str| fs::write(root.join("reply-codex"), format!("{{\"method\":\"configWarning\",\"params\":{{}}}}\n{{\"id\":0,\"result\":{{}}}}\n{{\"id\":1,{result}}}\n")).unwrap();
    // The week comes first here: a window is told apart by how long it is.
    says(r#""result":{"rateLimits":{"primary":{"usedPercent":61,"windowDurationMins":10080,"resetsAt":2114607600},"secondary":{"usedPercent":8,"windowDurationMins":300,"resetsAt":2114351400}}}"#);
    let mut app = App::start(&root, vec![]);
    app.add("g", "codex");
    app.agent(json!({"name": "ana", "instructions": "i", "backend": "codex", "provider": "g"}));

    app.call("account.usage", json!({"id": "g"})).unwrap();
    let seen = limit_of_ana(&mut app);
    assert_eq!((&seen["five"]["used"], &seen["five"]["resets"]), (&json!(0.08), &json!(2114351400)), "{seen}");
    assert_eq!((&seen["week"]["used"], &seen["week"]["resets"]), (&json!(0.61), &json!(2114607600)), "{seen}");
    // With no ceiling declared, the usage screen lists it all the same.
    let screen = app.call("usage.get", json!({})).unwrap();
    assert_eq!((screen["limits"][0]["account"].as_str(), &screen["limits"][0]["week"]["used"]), (Some("g"), &json!(0.61)), "{screen}");

    let asked = fs::read_to_string(root.join("asked-codex")).unwrap();
    assert!(asked.contains("accounts/g app-server"), "{asked}");
    let sent: Vec<Value> = fs::read_to_string(root.join("sent-codex")).unwrap().lines().map(|l| serde_json::from_str(l).unwrap()).collect();
    assert_eq!(sent.iter().map(|m| m["method"].as_str().unwrap()).collect::<Vec<_>>(), ["initialize", "initialized", "account/rateLimits/read"]);

    forget_asked(&app);
    says(r#""error":{"code":-32000,"message":"not signed in"}"#);
    app.call("account.usage", json!({"id": "g"})).unwrap();
    assert_eq!(limit_of_ana(&mut app)["week"]["used"], 0.61);

    forget_asked(&app);
    says(r#""result":{"rateLimits":{}}"#);
    app.call("account.usage", json!({"id": "g"})).unwrap();
    assert_eq!(limit_of_ana(&mut app)["week"]["used"], 0.61);

    // A window of another length belongs to no slot.
    forget_asked(&app);
    says(r#""result":{"rateLimits":{"primary":{"usedPercent":30,"windowDurationMins":43200,"resetsAt":2114607600},"secondary":null}}"#);
    app.call("account.usage", json!({"id": "g"})).unwrap();
    let seen = limit_of_ana(&mut app);
    assert!(seen["five"].is_null() && seen["week"].is_null(), "{seen}");
}

#[cfg(unix)]
#[test]
fn download_nao_conferido_nao_e_executado() {
    let root = scratch("limite-marca");
    limits_fake(&root, "claude", "get_usage");
    claude_says(&root, CLAUDE_USAGE);
    fs::create_dir_all(root.join("marcas")).unwrap();
    fs::write(root.join("marcas/claude-code.conferindo"), "").unwrap();
    let mut app = App::start(&root, vec![]);
    app.add("c", "claude-code");
    app.call("account.usage", json!({"id": "c"})).unwrap();
    assert_eq!(lines_of(root.join("asked-claude")), 0);
    // Once checked, it is asked at once: the refusal did not count as a turn.
    fs::remove_file(root.join("marcas/claude-code.conferindo")).unwrap();
    app.call("account.usage", json!({"id": "c"})).unwrap();
    assert_eq!(lines_of(root.join("asked-claude")), 1);

    limits_fake(&root, "codex", "account/rateLimits/read");
    fs::write(root.join("marcas/codex.conferindo"), "").unwrap();
    app.add("g", "codex");
    app.call("account.usage", json!({"id": "g"})).unwrap();
    assert_eq!(lines_of(root.join("asked-codex")), 0);
}

/// A site that says `version` to whoever asks, and where it is.
fn releases(version: &'static str) -> String {
    use std::io::{Read, Write};
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!("http://{}/latest", listener.local_addr().unwrap());
    std::thread::spawn(move || {
        for stream in listener.incoming().flatten() {
            let mut stream = stream;
            let _ = stream.read(&mut [0; 1024]);
            let _ = write!(stream, "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{version}", version.len());
        }
    });
    url
}

/// An app whose Claude Code is installed and says it is `version`.
fn with_claude(name: &str, version: &str, releases: Option<String>) -> App {
    let root = scratch(name);
    let claude = program(&root, "claude");
    fake(&claude, &format!("echo '{version} (Claude Code)'"), &format!("echo {version} (Claude Code)"));
    App::start_all(&root, vec!["instalar".into()], vec![], 1, releases)
}

fn claude_of(list: &Value) -> &Value {
    list.as_array().unwrap().iter().find(|p| p["kind"] == "claude-code").unwrap()
}

#[test]
fn versao_nova_do_claude_code_pode_ser_atualizada() {
    let mut app = with_claude("versao-nova", "2.0.9", Some(releases("2.1.0\n")));
    let list = app.call("provider.updates", json!({})).unwrap();
    let claude = claude_of(&list);
    assert_eq!((claude["version"].as_str(), claude["latest"].as_str(), claude["update"].as_bool()), (Some("2.0.9"), Some("2.1.0"), Some(true)), "{list}");
    // The others are not installed here, or have no place that tells the latest.
    assert!(list.as_array().unwrap().iter().filter(|p| p["kind"] != "claude-code").all(|p| p["update"] == false && p["latest"].is_null()), "{list}");
}

#[test]
fn versao_igual_ou_mais_nova_na_maquina_nao_pede_atualizar() {
    for (name, here) in [("versao-igual", "2.1.0"), ("versao-a-frente", "2.2.0"), ("versao-dezena", "2.10.0")] {
        let mut app = with_claude(name, here, Some(releases("2.1.0")));
        let list = app.call("provider.updates", json!({})).unwrap();
        assert_eq!(claude_of(&list)["update"], false, "{name}: {list}");
    }
    // 2.10.0 is newer than 2.9.0: the numbers are compared, not the text.
    let mut app = with_claude("versao-numeros", "2.9.0", Some(releases("2.10.0")));
    assert_eq!(claude_of(&app.call("provider.updates", json!({})).unwrap())["update"], true);
}

#[test]
fn sem_resposta_do_site_ou_sem_instalar_nao_oferece_atualizar() {
    // A port nobody listens on.
    let closed = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!("http://{}/latest", closed.local_addr().unwrap());
    drop(closed);
    let mut app = with_claude("sem-site", "2.0.0", Some(url));
    let list = app.call("provider.updates", json!({}));
    let claude = claude_of(list.as_ref().unwrap()).clone();
    assert_eq!((claude["update"].as_bool(), claude["latest"].is_null(), claude["version"].as_str()), (Some(false), true, Some("2.0.0")));
    // Not installed: nothing to update, nothing asked.
    let mut app = App::start(&scratch("sem-claude"), vec![]);
    let list = app.call("provider.updates", json!({})).unwrap();
    assert_eq!((claude_of(&list)["installed"].as_bool(), claude_of(&list)["update"].as_bool()), (Some(false), Some(false)));
}

/// Updating a provider that is installed.
#[cfg(unix)]
mod atualizar {
    use super::*;

    /// A Claude Code that says `version`.
    fn old(root: &Path, version: &str) -> PathBuf {
        let claude = program(root, "claude");
        fake(&claude, &format!("echo '{version} (Claude Code)'"), "");
        claude
    }

    fn installer(root: &Path, body: &str) -> Vec<String> {
        let file = root.join("i");
        fake(&file, body, "");
        vec![file.to_str().unwrap().into()]
    }

    fn version_of(claude: &Path) -> String {
        let out = std::process::Command::new(claude).arg("--version").output().unwrap();
        String::from_utf8_lossy(&out.stdout).trim().to_string()
    }

    /// The text of what the chat said while a message went through.
    fn chat_said(app: &mut App, text: &str) -> String {
        app.add("c", "claude-code");
        app.agent(json!({"name": "ana", "instructions": "i", "backend": "claude-code", "provider": "c"}));
        app.call("open", json!({"path": "ana"})).unwrap();
        let sent = app.send("send", json!({"path": "ana", "text": text}));
        app.answer(sent);
        let mut said = String::new();
        let limit = Instant::now() + Duration::from_secs(8);
        while Instant::now() < limit {
            let Ok(line) = app.lines.recv_timeout(Duration::from_millis(300)) else { break };
            said.push_str(&line);
        }
        said
    }

    #[test]
    fn durante_a_atualizacao_continua_instalado_e_o_chat_nao_e_recusado() {
        let root = scratch("atualiza-durante");
        let claude = old(&root, "2.0.0");
        let go = root.join("pode");
        let body = format!("echo Baixando\nwhile [ ! -f '{}' ]; do sleep 0.1; done\nprintf '#!/bin/sh\\necho 2.1.0 \\(Claude Code\\)\\n' > '{}'\nchmod +x '{}'", go.display(), claude.display(), claude.display());
        let mut app = App::start(&root, installer(&root, &body));
        let update = app.send("provider.install", json!({"kind": "claude-code"}));
        app.until(|m| m["type"] == "provider" && m["line"] == "Baixando");
        // Downloading the new one: the old one is still the program.
        assert!(claude_installed(&mut app));
        assert_eq!(version_of(&claude), "2.0.0 (Claude Code)");
        let said = chat_said(&mut app, "oi");
        assert!(!said.contains("baixe o Claude Code"), "{said}");
        fs::write(&go, "").unwrap();
        app.answer(update);
        assert!(claude_installed(&mut app));
        assert_eq!(version_of(&claude), "2.1.0 (Claude Code)");
    }

    #[test]
    fn atualizacao_que_falha_deixa_o_programa_antigo_instalado() {
        let root = scratch("atualiza-falha");
        let claude = old(&root, "2.0.0");
        // It breaks what is there, and then fails.
        let mut app = App::start(&root, installer(&root, &format!("echo parcial > '{}'\nexit 3", claude.display())));
        let why = app.call("provider.install", json!({"kind": "claude-code"})).unwrap_err();
        assert!(why.contains("falhou"), "{why}");
        assert!(claude_installed(&mut app));
        assert_eq!(version_of(&claude), "2.0.0 (Claude Code)");
        assert!(!claude.with_extension("anterior").exists() && !root.join("bin/claude.anterior").exists());
    }

    #[test]
    fn atualizacao_cancelada_deixa_o_programa_antigo_instalado() {
        let root = scratch("atualiza-cancela");
        let claude = old(&root, "2.0.0");
        let body = format!("echo Baixando\nrm -f '{}'\nsleep 30", claude.display());
        let mut app = App::start(&root, installer(&root, &body));
        let update = app.send("provider.install", json!({"kind": "claude-code"}));
        app.until(|m| m["type"] == "provider" && m["line"] == "Baixando");
        app.call("provider.cancel", json!({"kind": "claude-code"})).unwrap();
        assert!(app.answer(update)["error"]["message"].as_str().unwrap().contains("cancelado"));
        assert!(claude_installed(&mut app));
        assert_eq!(version_of(&claude), "2.0.0 (Claude Code)");
    }

    #[test]
    fn atualizacao_que_nao_confere_volta_ao_programa_antigo() {
        let root = scratch("atualiza-confere");
        let claude = old(&root, "2.0.0");
        let new = installer(&root, &format!("printf '#!/bin/sh\\necho 9.9.9\\n' > '{}'", claude.display()));
        let mut app = App::start_checked(&root, new, refuses(&root));
        assert!(app.call("provider.install", json!({"kind": "claude-code"})).is_err());
        assert!(claude_installed(&mut app));
        assert_eq!(version_of(&claude), "2.0.0 (Claude Code)");
        assert!(!root.join("bin/claude.nao-verificado").exists());
    }

    #[test]
    fn link_para_a_versao_antiga_volta_se_a_atualizacao_falha() {
        let root = scratch("atualiza-link");
        let (v1, v2) = (root.join("versoes/2.0.0"), root.join("versoes/2.1.0"));
        fake(&v1, "echo '2.0.0 (Claude Code)'", "");
        fake(&v2, "echo '2.1.0 (Claude Code)'", "");
        fs::create_dir_all(root.join("bin")).unwrap();
        let claude = program(&root, "claude");
        std::os::unix::fs::symlink(&v1, &claude).unwrap();
        // The installer points the link at the new one, and then fails.
        let mut app = App::start(&root, installer(&root, &format!("ln -sf '{}' '{}'\nexit 3", v2.display(), claude.display())));
        assert!(app.call("provider.install", json!({"kind": "claude-code"})).is_err());
        assert_eq!(fs::read_link(&claude).unwrap(), v1);
        assert!(claude_installed(&mut app));
        // And one that works leaves the link where the installer put it.
        let mut app = App::start(&root, installer(&root, &format!("ln -sf '{}' '{}'", v2.display(), claude.display())));
        app.call("provider.install", json!({"kind": "claude-code"})).unwrap();
        assert_eq!(fs::read_link(&claude).unwrap(), v2);
    }

    #[test]
    fn a_primeira_instalacao_continua_sem_contar_ate_terminar() {
        let root = scratch("atualiza-primeira");
        let claude = program(&root, "claude");
        let body = format!("echo Baixando\nsleep 2\nprintf '#!/bin/sh\\necho 2.0.0\\n' > '{}'\nchmod +x '{}'", claude.display(), claude.display());
        fs::create_dir_all(claude.parent().unwrap()).unwrap();
        let mut app = App::start(&root, installer(&root, &body));
        assert!(!claude_installed(&mut app));
        let first = app.send("provider.install", json!({"kind": "claude-code"}));
        app.until(|m| m["type"] == "provider");
        assert!(!claude_installed(&mut app));
        let said = chat_said(&mut app, "oi");
        assert!(said.contains("baixe o Claude Code"), "{said}");
        app.answer(first);
        assert!(claude_installed(&mut app));
    }
}
