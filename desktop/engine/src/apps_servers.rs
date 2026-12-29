//! The apps set up with a form in place of a login in the browser (Grafana,
//! Datadog, Kafka, GitHub, GitLab), and the servers of the user's own. Only the user writes
//! them: no tool of an agent reaches here.
use std::collections::BTreeMap;
use std::path::Path;
use std::sync::PoisonError;
use std::time::Duration;

use rusqlite::OptionalExtension;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::apps_accounts as accounts;
use crate::apps_stdio::Launch;
use crate::{apps, db};

/// The id of the form of a server of the user's own, before it has one.
pub const CUSTOM: &str = "custom";
const PREFIX: &str = "mcp-";

/// What is kept of one. No Debug: the keys must not reach a log.
#[derive(Clone, Default, Serialize, Deserialize)]
pub(crate) struct Server {
    pub name: String,
    pub values: BTreeMap<String, String>,
}

impl Server {
    fn get(&self, key: &str) -> &str {
        self.values.get(key).map(|v| v.trim()).unwrap_or_default()
    }

    /// A server of the user's own that enters through the browser.
    pub fn by_browser(&self) -> bool {
        self.get("kind") == "url" && self.get("auth") == "login"
    }
}

pub(crate) enum Transport {
    Http { url: String, headers: Vec<(String, String)> },
    /// The login of the browser is the access.
    Login { url: String },
    Program(Launch),
}

struct Field {
    key: &'static str,
    label: &'static str,
    hint: &'static str,
    secret: bool,
    required: bool,
    /// The first is the default.
    options: &'static [(&'static str, &'static str)],
    /// Shown only when those fields have those values.
    when: &'static [(&'static str, &'static str)],
}

const fn text(key: &'static str, label: &'static str, hint: &'static str) -> Field {
    Field { key, label, hint, secret: false, required: false, options: &[], when: &[] }
}

const fn choice(key: &'static str, label: &'static str, options: &'static [(&'static str, &'static str)]) -> Field {
    Field { key, label, hint: "", secret: false, required: false, options, when: &[] }
}

impl Field {
    const fn required(mut self) -> Field {
        self.required = true;
        self
    }

    const fn secret(mut self) -> Field {
        self.secret = true;
        self
    }

    const fn when(mut self, when: &'static [(&'static str, &'static str)]) -> Field {
        self.when = when;
        self
    }
}

/// What says where a key goes: one kept is not reused when any of these changes.
const DESTINATION: [&str; 8] = ["kind", "url", "header", "auth", "command", "brokers", "security", "site"];

const WRITE: &[(&str, &str)] = &[("no", "Só consultar"), ("yes", "Consultar e alterar (pede permissão)")];
const SITES: &[(&str, &str)] = &[
    ("datadoghq.com", "US1 (datadoghq.com)"),
    ("us3.datadoghq.com", "US3"),
    ("us5.datadoghq.com", "US5"),
    ("datadoghq.eu", "EU (datadoghq.eu)"),
    ("ap1.datadoghq.com", "AP1"),
];

static GRAFANA: [Field; 3] = [
    text("url", "Endereço do Grafana", "https://empresa.grafana.net").required(),
    text("token", "Token de conta de serviço", "Em Administração, Contas de serviço. Precisa do programa mcp-grafana ou do uv onde os agentes rodam.").secret().required(),
    choice("write", "O que os agentes podem fazer", WRITE),
];
static DATADOG: [Field; 3] = [
    choice("site", "Região", SITES),
    text("api_key", "API key", "").secret().required(),
    text("app_key", "Application key", "").secret().required(),
];
static KAFKA: [Field; 5] = [
    text("brokers", "Servidores (bootstrap)", "broker1:9092,broker2:9092. Precisa do Node 22.23.4 ou mais novo onde os agentes rodam.").required(),
    choice("security", "Acesso", &[("SASL_SSL", "Usuário e senha, com TLS"), ("SASL_PLAINTEXT", "Usuário e senha, sem TLS"), ("PLAINTEXT", "Sem autenticação nem TLS")]),
    text("key", "Usuário ou API key", "").when(&[("security", "SASL_SSL,SASL_PLAINTEXT")]),
    text("secret", "Senha ou API secret", "").secret().when(&[("security", "SASL_SSL,SASL_PLAINTEXT")]),
    choice("write", "O que os agentes podem fazer", WRITE),
];
static GITHUB: [Field; 2] = [
    text("token", "Token de acesso pessoal", "Crie em github.com/settings/tokens, com acesso aos repositórios que os agentes vão ver.").secret().required(),
    choice("write", "O que os agentes podem fazer", WRITE),
];
static GITLAB: [Field; 1] = [text("url", "Endereço do GitLab", "Vazio: https://gitlab.com")];
static META: [Field; 1] = [text("app_id", "ID do app da Meta", "Em developers.facebook.com, um app seu com o caso de uso de anúncios por MCP. Cadastre nele o retorno http://localhost:53682/callback.").required()];
const META_ADS: &str = "https://mcp.facebook.com/ads";
const GITLAB_COM: &str = "https://gitlab.com";
static OWN: [Field; 7] = [
    choice("kind", "Onde está o servidor", &[("url", "Em um endereço na internet"), ("command", "É um programa neste computador")]),
    text("url", "Endereço", "https://exemplo.com/mcp").required().when(&[("kind", "url")]),
    choice("auth", "Autenticação", &[("none", "Nenhuma"), ("token", "Token"), ("login", "Login pelo navegador")]).when(&[("kind", "url")]),
    text("header", "Cabeçalho do token", "Vazio: Authorization, com Bearer").when(&[("kind", "url"), ("auth", "token")]),
    text("token", "Token", "").secret().required().when(&[("kind", "url"), ("auth", "token")]),
    text("command", "Comando", "npx -y @exemplo/servidor-mcp").required().when(&[("kind", "command")]),
    text("env", "Variáveis, uma por linha", "CHAVE=valor").secret().when(&[("kind", "command")]),
];

/// The versions tried here: a new one of either is taken on purpose.
const MCP_GRAFANA: &str = "mcp-grafana@2.10.0";
const MCP_CONFLUENT: &str = "@confluentinc/mcp-confluent@1.6.2";

/// The apps of the catalog that are set up with a form.
pub const FORMS: [(&str, &str); 6] = [("github", "GitHub"), ("gitlab", "GitLab"), ("meta", "Meta Ads"), ("grafana", "Grafana"), ("datadog", "Datadog"), ("kafka", "Kafka")];

fn fields(id: &str) -> &'static [Field] {
    match accounts::base(id) {
        "github" => &GITHUB,
        "gitlab" => &GITLAB,
        "meta" => &META,
        "grafana" => &GRAFANA,
        "datadog" => &DATADOG,
        "kafka" => &KAFKA,
        _ => &OWN,
    }
}

pub fn is_own(id: &str) -> bool {
    id.strip_prefix(PREFIX).is_some_and(|slug| !slug.is_empty() && slug.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-'))
}

fn shown(field: &Field, values: &BTreeMap<String, String>, all: &[Field]) -> bool {
    field.when.iter().all(|(key, allowed)| {
        let default = all.iter().find(|f| f.key == *key).and_then(|f| f.options.first()).map(|o| o.0).unwrap_or_default();
        let value = values.get(*key).map(String::as_str).filter(|v| !v.is_empty()).unwrap_or(default);
        allowed.split(',').any(|a| a == value)
    })
}

/// The form of an app for the screen: never a secret, only whether it is kept.
pub fn form(id: &str, saved: Option<&Server>) -> Value {
    fields(id)
        .iter()
        .map(|f| {
            let kept = saved.map(|s| s.get(f.key)).filter(|v| !v.is_empty());
            json!({
                "key": f.key, "label": f.label, "hint": f.hint, "secret": f.secret, "required": f.required,
                "options": f.options.iter().map(|o| json!([o.0, o.1])).collect::<Vec<_>>(),
                "when": f.when.iter().map(|w| json!([w.0, w.1.split(',').collect::<Vec<_>>()])).collect::<Vec<_>>(),
                "value": if f.secret { "" } else { kept.unwrap_or_default() },
                "kept": f.secret && kept.is_some(),
            })
        })
        .collect()
}

pub(crate) fn load(home: &Path, id: &str) -> Result<Option<Server>, String> {
    let db = db::open(home)?;
    let text: Option<String> = db.query_row("select record from servers where id = ?1", [id], |r| r.get(0)).optional().map_err(db::said)?;
    text.map(|t| serde_json::from_str(&t).map_err(|_| "o cadastro deste servidor está ilegível; remova e cadastre de novo".to_string())).transpose()
}

/// The servers of the user's own, by name.
pub(crate) fn own(home: &Path) -> Result<Vec<(String, Server)>, String> {
    let db = db::open(home)?;
    let mut found = db.prepare("select id, record from servers").map_err(db::said)?;
    let rows = found.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))).map_err(db::said)?;
    let mut all: Vec<(String, Server)> = rows.filter_map(Result::ok).filter(|(id, _)| is_own(id)).map(|(id, text)| {
        // An unreadable one is still listed, to be removed.
        let server = serde_json::from_str(&text).unwrap_or_else(|_| Server { name: id.clone(), ..Server::default() });
        (id, server)
    }).collect();
    all.sort_by_key(|a| a.1.name.to_lowercase());
    Ok(all)
}

fn address(url: &str) -> Result<&str, String> {
    let url = url.trim().trim_end_matches('/');
    let local = ["http://127.0.0.1", "http://localhost"].iter().any(|p| url.strip_prefix(p).is_some_and(|r| r.is_empty() || r.starts_with([':', '/'])));
    let rest = url.strip_prefix("https://").or_else(|| url.strip_prefix("http://")).unwrap_or_default();
    let host = rest.split(['/', '?', '#']).next().unwrap_or_default();
    if host.is_empty() || host.contains('@') || url.chars().any(|c| c.is_whitespace() || c.is_control() || c == '#') {
        return Err("endereço inválido: use por exemplo https://empresa.exemplo.com".into());
    }
    // A token over plain HTTP is read on the way; the machine itself is fine.
    if url.starts_with("http://") && !local {
        return Err("use um endereço https".into());
    }
    Ok(url)
}

/// Words of a command line; quotes keep the spaces of one.
fn words(line: &str) -> Result<Vec<String>, String> {
    let (mut words, mut word, mut quote, mut open) = (Vec::new(), String::new(), None, false);
    for c in line.chars() {
        match quote {
            Some(q) if c == q => quote = None,
            Some(_) => word.push(c),
            None if c == '"' || c == '\'' => (quote, open) = (Some(c), true),
            None if c.is_whitespace() => {
                if open {
                    words.push(std::mem::take(&mut word));
                }
                open = false;
            }
            None => {
                word.push(c);
                open = true;
            }
        }
    }
    if quote.is_some() {
        return Err("há aspas sem fechar no comando".into());
    }
    if open {
        words.push(word);
    }
    Ok(words)
}

fn variables(lines: &str) -> Result<Vec<(String, String)>, String> {
    lines
        .lines()
        .filter(|l| !l.trim().is_empty())
        .map(|line| {
            let (name, value) = line.split_once('=').ok_or("cada variável é escrita como CHAVE=valor")?;
            let name = name.trim();
            if name.is_empty() || !name.chars().all(|c| c.is_ascii_alphanumeric() || c == '_') {
                return Err(format!("nome de variável inválido: {name}"));
            }
            Ok((name.to_string(), value.trim().to_string()))
        })
        .collect()
}

/// How to reach the server, and the values that must not be shown.
pub(crate) fn transport(home: &Path, id: &str, server: &Server) -> Result<(Transport, Vec<String>), String> {
    let secrets: Vec<String> = fields(id).iter().filter(|f| f.secret && f.key != "env").map(|f| server.get(f.key).to_string()).filter(|v| !v.is_empty()).collect();
    let pair = |k: &str, v: &str| (k.to_string(), v.to_string());
    let write = server.get("write") == "yes";
    let transport = match accounts::base(id) {
        "github" => {
            let mut headers = vec![("Authorization".into(), format!("Bearer {}", server.get("token")))];
            if !write {
                headers.push(pair("X-MCP-Readonly", "true"));
            }
            Transport::Http { url: "https://api.githubcopilot.com/mcp/".into(), headers }
        }
        "gitlab" => {
            let url = server.get("url");
            let url = address(if url.is_empty() { GITLAB_COM } else { url })?;
            Transport::Login { url: format!("{url}/api/v4/mcp") }
        }
        "meta" => Transport::Login { url: META_ADS.into() },
        "grafana" => {
            let url = address(server.get("url"))?;
            let (program, mut args) = if which("mcp-grafana") { ("mcp-grafana", Vec::new()) } else { ("uvx", vec![MCP_GRAFANA.to_string()]) };
            if !write {
                args.push("--disable-write".into());
            }
            Transport::Program(Launch { program: program.into(), args, env: vec![pair("GRAFANA_URL", url), pair("GRAFANA_SERVICE_ACCOUNT_TOKEN", server.get("token"))] })
        }
        "datadog" => {
            let site = SITES.iter().find(|s| s.0 == server.get("site")).unwrap_or(&SITES[0]).0;
            Transport::Http { url: format!("https://mcp.{site}/v1/mcp"), headers: vec![pair("dd-api-key", server.get("api_key")), pair("dd-application-key", server.get("app_key"))] }
        }
        "kafka" => kafka(home, id, server, write)?,
        _ if server.get("kind") == "command" => {
            let mut words = words(server.get("command"))?.into_iter();
            let program = words.next().ok_or("escreva o comando que inicia o servidor")?;
            let env = variables(server.get("env"))?;
            let secrets = env.iter().map(|v| v.1.clone()).filter(|v| v.len() >= 8).collect();
            return Ok((Transport::Program(Launch { program, args: words.collect(), env }), secrets));
        }
        _ => {
            let url = address(server.get("url"))?.to_string();
            match server.get("auth") {
                "login" => Transport::Login { url },
                "token" => {
                    let (header, token) = (server.get("header"), server.get("token"));
                    let header = if header.is_empty() { "Authorization" } else { header };
                    if !header.chars().all(|c| c.is_ascii_alphanumeric() || c == '-') {
                        return Err("nome de cabeçalho inválido".into());
                    }
                    let value = if header.eq_ignore_ascii_case("authorization") && !token.contains(' ') { format!("Bearer {token}") } else { token.to_string() };
                    Transport::Http { url, headers: vec![(header.to_string(), value)] }
                }
                _ => Transport::Http { url, headers: Vec::new() },
            }
        }
    };
    Ok((transport, secrets))
}

/// mcp-confluent reads a file; the keys go in the environment.
fn kafka(home: &Path, id: &str, server: &Server, write: bool) -> Result<Transport, String> {
    let brokers = server.get("brokers").replace(' ', "");
    if brokers.is_empty() || !brokers.chars().all(|c| c.is_ascii_alphanumeric() || ".-_:,[]".contains(c)) {
        return Err("escreva os servidores como host:porta, separados por vírgula".into());
    }
    let security = match server.get("security") {
        "SASL_PLAINTEXT" => "SASL_PLAINTEXT",
        "PLAINTEXT" => "PLAINTEXT",
        _ => "SASL_SSL",
    };
    let auth = security != "PLAINTEXT";
    if auth && (server.get("key").is_empty() || server.get("secret").is_empty()) {
        return Err("informe o usuário e a senha, ou escolha o acesso sem autenticação".into());
    }
    let mut yaml = format!("connections:\n  veronica:\n    type: direct\n    read_only: {}\n    kafka:\n      bootstrap_servers: \"{brokers}\"\n", !write);
    if auth {
        yaml.push_str("      auth:\n        type: api_key\n        key: \"${KAFKA_API_KEY}\"\n        secret: \"${KAFKA_API_SECRET}\"\n");
    }
    if security != "SASL_SSL" {
        yaml.push_str(&format!("      extra_properties:\n        security.protocol: \"{security}\"\n"));
    }
    // Each account has its own: the servers of one are not of another.
    let file = home.join(format!("{id}-mcp.yaml"));
    crate::session::replace(&file, yaml.as_bytes()).map_err(|e| format!("não deu para gravar a configuração do Kafka: {e}"))?;
    let env = if auth { vec![("KAFKA_API_KEY".into(), server.get("key").into()), ("KAFKA_API_SECRET".into(), server.get("secret").into())] } else { Vec::new() };
    let args = vec!["-y".into(), MCP_CONFLUENT.into(), "--config".into(), file.to_string_lossy().into_owned()];
    Ok(Transport::Program(Launch { program: "npx".into(), args, env }))
}

fn which(program: &str) -> bool {
    std::env::var_os("PATH").is_some_and(|path| std::env::split_paths(&path).any(|dir| dir.join(program).is_file() || dir.join(format!("{program}.exe")).is_file()))
}

/// mcp-grafana starts and lists its tools with any token: Grafana is asked.
fn check_grafana(server: &Server) -> Result<(), String> {
    let url = address(server.get("url"))?;
    let agent: ureq::Agent = ureq::Agent::config_builder().max_redirects(0).max_redirects_will_error(false).http_status_as_error(false).timeout_global(Some(Duration::from_secs(15))).build().into();
    let answer = agent.get(format!("{url}/api/search?limit=1")).header("Authorization", &format!("Bearer {}", server.get("token"))).call().map_err(|_| "não deu para falar com o Grafana neste endereço")?;
    match answer.status().as_u16() {
        200..=299 => Ok(()),
        401 | 403 => Err("o Grafana recusou o token".into()),
        status => Err(format!("o Grafana respondeu com o erro {status}")),
    }
}

fn new_id(home: &Path, name: &str) -> Result<String, String> {
    let folded: String = name.to_lowercase().chars().map(|c| match c {
        'á' | 'à' | 'â' | 'ã' => 'a', 'é' | 'ê' => 'e', 'í' => 'i', 'ó' | 'ô' | 'õ' => 'o', 'ú' => 'u', 'ç' => 'c',
        c if c.is_ascii_alphanumeric() => c,
        _ => '-',
    }).collect();
    let slug: String = folded.split('-').filter(|s| !s.is_empty()).collect::<Vec<_>>().join("-").chars().take(12).collect();
    let slug = slug.trim_end_matches('-');
    if slug.is_empty() {
        return Err("dê um nome com letras ou números".into());
    }
    if own(home)?.iter().any(|(_, s)| s.name.to_lowercase() == name.to_lowercase()) {
        return Err(format!("já existe um servidor chamado {name}"));
    }
    // The card of a permission shows the slug: it has to tell one from another.
    let taken = |other: &str| other == slug;
    if FORMS.iter().any(|f| taken(f.0)) || apps::CATALOG.iter().any(|a| taken(a.id)) || own(home)?.iter().any(|(id, _)| id[PREFIX.len()..].rsplit_once('-').is_some_and(|(used, _)| taken(used))) {
        return Err(format!("o nome {name} é parecido demais com o de outro app; escolha outro"));
    }
    Ok(format!("{PREFIX}{slug}-{}", &crate::claude::uuid()[..4]))
}

/// Checks the form, tries the server and keeps it. A secret left blank stays
/// as it was. Returns the id of the app.
pub fn save(home: &Path, id: &str, name: &str, values: BTreeMap<String, String>) -> Result<String, String> {
    let app = accounts::base(id);
    let form_app = FORMS.iter().find(|f| f.0 == app);
    if form_app.is_none() && id != CUSTOM && !is_own(id) {
        return Err(format!("o app \"{id}\" não se configura por formulário"));
    }
    if app != id {
        // Only one that was added and not taken away.
        apps::name_of(home, id)?;
    }
    let old = load(home, id)?;
    if is_own(id) && old.is_none() {
        return Err("este servidor não existe mais".into());
    }
    let name = match form_app {
        Some(app) => app.1.to_string(),
        None => name.split_whitespace().collect::<Vec<_>>().join(" ").chars().take(40).collect(),
    };
    let id = if id == CUSTOM { new_id(home, &name)? } else { id.to_string() };
    let all = fields(&id);
    let typed = |field: &Field| values.get(field.key).map(|v| v.trim().to_string()).filter(|v| !v.is_empty()).unwrap_or_else(|| field.options.first().map(|o| o.0.to_string()).unwrap_or_default());
    let visible: Vec<&Field> = all.iter().filter(|f| shown(f, &values, all)).collect();
    let moved = old.as_ref().is_some_and(|old| {
        DESTINATION.iter().any(|key| {
            let new = visible.iter().find(|f| f.key == *key).map(|f| typed(f)).unwrap_or_default();
            old.get(key) != new
        })
    });
    let mut kept = BTreeMap::new();
    for field in visible {
        let mut value = typed(field);
        if value.is_empty() && field.secret {
            if let Some(saved) = old.as_ref().map(|o| o.get(field.key)).filter(|v| !v.is_empty()) {
                if moved {
                    return Err(format!("o destino mudou: escreva de novo o campo {}", field.label));
                }
                value = saved.to_string();
            }
        }
        if field.required && value.is_empty() {
            return Err(format!("preencha: {}", field.label));
        }
        if value.len() > 8192 || value.chars().any(|c| c == '\0' || (c.is_control() && !(field.key == "env" && (c == '\n' || c == '\r')))) {
            return Err(format!("{}: texto inválido", field.label));
        }
        if !value.is_empty() {
            kept.insert(field.key.to_string(), value);
        }
    }
    if accounts::base(&id) == "meta" && !kept.get("app_id").is_some_and(|v| v.chars().all(|c| c.is_ascii_digit())) {
        return Err("o ID do app da Meta tem só números".into());
    }
    // GitLab and Meta enter through the browser, as a server of the user's own can.
    if ["gitlab", "meta"].contains(&accounts::base(&id)) {
        kept.insert("kind".into(), "url".into());
        kept.insert("auth".into(), "login".into());
    }
    let server = Server { name, values: kept };
    let (transport, secrets) = transport(home, &id, &server)?;
    if accounts::base(&id) == "grafana" {
        check_grafana(&server)?;
    }
    if !matches!(transport, Transport::Login { .. }) {
        apps::try_out(&transport, secrets)?;
    }
    keep(home, &id, old.as_ref(), &server, matches!(transport, Transport::Login { .. }))?;
    Ok(id)
}

/// Writes a form that was accepted. An added account shows from here on; one
/// that enters through the browser, only after the login.
fn keep(home: &Path, id: &str, old: Option<&Server>, server: &Server, login: bool) -> Result<(), String> {
    let text = serde_json::to_string(server).map_err(|e| e.to_string())?;
    let _held = apps::SAVING.lock().unwrap_or_else(PoisonError::into_inner);
    if !login {
        accounts::activate(home, id)?;
    }
    let db = db::open(home)?;
    db.execute("insert or replace into servers (id, record) values (?1, ?2)", [id, &text]).map_err(db::said)?;
    // A login of what was there before is of another server.
    db.execute("delete from apps where id = ?1", [id]).map_err(db::said)?;
    // What was always allowed was allowed for how it was set up before.
    if old.is_some_and(|old| old.values != server.values) {
        apps::forget_grants(&db, id)?;
    }
    apps::forget(home, id);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn values(pairs: &[(&str, &str)]) -> BTreeMap<String, String> {
        pairs.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect()
    }

    fn server(pairs: &[(&str, &str)]) -> Server {
        Server { name: "x".into(), values: values(pairs) }
    }

    fn home(name: &str) -> std::path::PathBuf {
        let home = std::env::temp_dir().join(format!("veronica-servers-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&home);
        std::fs::create_dir_all(&home).unwrap();
        home
    }

    fn launch(home: &Path, id: &str, pairs: &[(&str, &str)]) -> Launch {
        match transport(home, id, &server(pairs)).unwrap().0 {
            Transport::Program(launch) => launch,
            _ => panic!("not a program"),
        }
    }

    #[test]
    fn os_segredos_vao_no_ambiente_e_nunca_nos_argumentos() {
        let home = home("segredos");
        let grafana = launch(&home, "grafana", &[("url", "https://g.exemplo.com/"), ("token", "glsa_abc")]);
        assert!(grafana.args.contains(&"--disable-write".to_string()));
        assert!(!grafana.args.iter().any(|a| a.contains("glsa_abc")));
        assert_eq!(grafana.env, [("GRAFANA_URL".into(), "https://g.exemplo.com".into()), ("GRAFANA_SERVICE_ACCOUNT_TOKEN".into(), "glsa_abc".into())]);
        let kafka = launch(&home, "kafka", &[("brokers", "a:9092, b:9092"), ("key", "usuario"), ("secret", "senha-secreta")]);
        let yaml = std::fs::read_to_string(home.join("kafka-mcp.yaml")).unwrap();
        assert!(yaml.contains("read_only: true") && yaml.contains("a:9092,b:9092") && !yaml.contains("senha-secreta"), "{yaml}");
        assert!(!kafka.args.iter().any(|a| a.contains("senha-secreta")));
        assert_eq!(kafka.env[1], ("KAFKA_API_SECRET".into(), "senha-secreta".into()));
    }

    #[test]
    fn o_kafka_recusa_o_que_mudaria_o_arquivo() {
        let home = home("kafka");
        let bad = server(&[("brokers", "a:9092\"\n    read_only: false"), ("security", "PLAINTEXT")]);
        assert!(transport(&home, "kafka", &bad).is_err());
    }

    #[test]
    fn o_datadog_vai_por_cabecalhos_para_a_regiao_escolhida() {
        let home = home("datadog");
        let (found, secrets) = transport(&home, "datadog", &server(&[("site", "datadoghq.eu"), ("api_key", "k1"), ("app_key", "k2")])).unwrap();
        let Transport::Http { url, headers } = found else { panic!() };
        assert_eq!(url, "https://mcp.datadoghq.eu/v1/mcp");
        assert_eq!(headers, [("dd-api-key".into(), "k1".into()), ("dd-application-key".into(), "k2".into())]);
        assert_eq!(secrets, ["k1", "k2"]);
        let unknown = transport(&home, "datadog", &server(&[("site", "evil.com"), ("api_key", "k"), ("app_key", "k")])).unwrap().0;
        assert!(matches!(unknown, Transport::Http { url, .. } if url == "https://mcp.datadoghq.com/v1/mcp"));
    }

    #[test]
    fn o_github_consulta_por_padrao_e_o_token_vai_no_cabecalho() {
        let home = home("github");
        let headers = |pairs: &[(&str, &str)]| match transport(&home, "github", &server(pairs)).unwrap().0 {
            Transport::Http { url, headers } => {
                assert_eq!(url, "https://api.githubcopilot.com/mcp/");
                headers
            }
            _ => panic!("not http"),
        };
        let token = ("Authorization".to_string(), "Bearer ghp_x".to_string());
        assert_eq!(headers(&[("token", "ghp_x")]), [token.clone(), ("X-MCP-Readonly".into(), "true".into())]);
        assert_eq!(headers(&[("token", "ghp_x"), ("write", "yes")]), [token]);
    }

    #[test]
    fn o_gitlab_salvo_espera_o_login_no_navegador() {
        let home = home("gitlab");
        let url = |pairs: &[(&str, &str)]| match transport(&home, "gitlab", &server(pairs)).unwrap().0 {
            Transport::Login { url } => url,
            _ => panic!("not a login"),
        };
        assert_eq!(url(&[]), "https://gitlab.com/api/v4/mcp");
        assert_eq!(url(&[("url", "https://git.empresa.com/")]), "https://git.empresa.com/api/v4/mcp");
        save(&home, "gitlab", "", values(&[])).unwrap();
        let shown = apps::list(&home).unwrap();
        let card = shown.as_array().unwrap().iter().find(|a| a["id"] == "gitlab").unwrap();
        assert_eq!((card["state"].as_str(), card["browser"].as_bool()), (Some("disconnected"), Some(true)));
    }

    #[test]
    fn o_meta_pede_o_id_do_app_e_entra_pelo_navegador() {
        let home = home("meta");
        assert!(save(&home, "meta", "", values(&[])).unwrap_err().starts_with("preencha"));
        assert!(save(&home, "meta", "", values(&[("app_id", "abc")])).is_err());
        save(&home, "meta", "", values(&[("app_id", "123456")])).unwrap();
        let saved = load(&home, "meta").unwrap().unwrap();
        assert!(saved.by_browser());
        assert!(matches!(transport(&home, "meta", &saved).unwrap().0, Transport::Login { url } if url == "https://mcp.facebook.com/ads"));
    }

    fn account(home: &Path, app: &str, name: &str) -> String {
        accounts::reserve(home, app, name).unwrap()
    }

    fn listed(home: &Path, id: &str) -> Option<Value> {
        apps::list(home).unwrap().as_array().unwrap().iter().find(|a| a["id"] == id).cloned()
    }

    #[test]
    fn cada_conta_do_github_vai_com_o_seu_token() {
        let home = home("contas-github");
        let other = account(&home, "github", "Pessoal");
        keep(&home, "github", None, &server(&[("token", "ghp_um")]), false).unwrap();
        keep(&home, &other, None, &server(&[("token", "ghp_dois")]), false).unwrap();
        for (id, token) in [("github", "Bearer ghp_um"), ("github_2", "Bearer ghp_dois")] {
            let saved = load(&home, id).unwrap().unwrap();
            let (transport, secrets) = transport(&home, id, &saved).unwrap();
            assert!(matches!(transport, Transport::Http { headers, .. } if headers[0].1 == token), "{id}");
            assert_eq!(secrets, [&token["Bearer ".len()..]]);
        }
        let shown = listed(&home, &other).unwrap();
        assert_eq!((shown["of"].as_str(), shown["account"].as_str(), shown["state"].as_str()), (Some("github"), Some("Pessoal"), Some("connected")));
        assert_eq!(shown["form"], form("github", load(&home, &other).unwrap().as_ref()));
    }

    #[test]
    fn cada_conta_do_kafka_grava_o_seu_arquivo() {
        let home = home("contas-kafka");
        let first = launch(&home, "kafka", &[("brokers", "um:9092"), ("security", "PLAINTEXT")]);
        let second = launch(&home, "kafka_2", &[("brokers", "dois:9092"), ("security", "PLAINTEXT")]);
        assert_eq!(first.args[3], home.join("kafka-mcp.yaml").to_string_lossy());
        assert_eq!(second.args[3], home.join("kafka_2-mcp.yaml").to_string_lossy());
        assert!(std::fs::read_to_string(&first.args[3]).unwrap().contains("um:9092"));
        assert!(std::fs::read_to_string(&second.args[3]).unwrap().contains("dois:9092"));
    }

    #[test]
    fn o_formulario_que_falha_nao_cria_a_conta() {
        let home = home("contas-falha");
        let other = account(&home, "datadog", "Pessoal");
        assert!(save(&home, &other, "", values(&[])).unwrap_err().starts_with("preencha"));
        assert_eq!(listed(&home, &other), None);
        assert!(load(&home, &other).unwrap().is_none());
        assert_eq!(save(&home, "datadog_9", "", values(&[])).unwrap_err(), "o app \"datadog_9\" não existe");
        assert_eq!(save(&home, "gh_2", "", values(&[])).unwrap_err(), "o app \"gh_2\" não se configura por formulário");
    }

    #[test]
    fn a_conta_nova_do_gitlab_so_aparece_depois_do_navegador() {
        let home = home("contas-gitlab");
        let other = account(&home, "gitlab", "Empresa");
        assert_eq!(save(&home, &other, "", values(&[("url", "https://git.empresa.com")])).unwrap(), "gitlab_2");
        assert_eq!(listed(&home, &other), None);
        let saved = load(&home, &other).unwrap().unwrap();
        assert!(matches!(transport(&home, &other, &saved).unwrap().0, Transport::Login { url } if url == "https://git.empresa.com/api/v4/mcp"));
        accounts::activate(&home, &other).unwrap();
        assert_eq!(listed(&home, &other).unwrap()["browser"], true);
    }

    #[test]
    fn o_endereco_proprio_pede_https() {
        assert!(address("http://exemplo.com/mcp").is_err());
        assert!(address("http://127.0.0.1.exemplo.com").is_err());
        assert!(address("https://u:p@exemplo.com").is_err());
        assert!(address("exemplo.com").is_err());
        assert_eq!(address("http://localhost:3000/mcp").unwrap(), "http://localhost:3000/mcp");
    }

    #[test]
    fn o_comando_respeita_aspas() {
        assert_eq!(words(r#"npx -y "um dois" '' fim"#).unwrap(), ["npx", "-y", "um dois", "", "fim"]);
        assert!(words("a \"b").is_err());
    }

    /// A server of the user's own, as a program: saved, listed, used, removed.
    #[test]
    #[cfg(unix)]
    fn um_servidor_proprio_como_programa_do_comeco_ao_fim() {
        let home = home("proprio");
        let script = home.join("mcp.py");
        std::fs::write(&script, FAKE).unwrap();
        let command = format!("python3 \"{}\"", script.display());
        let form = values(&[("kind", "command"), ("command", &command), ("env", "CHAVE=segredo-do-teste")]);
        let id = save(&home, CUSTOM, "Meu Banco", form.clone()).unwrap();
        assert!(id.starts_with("mcp-meu-banco-"), "{id}");
        assert!(save(&home, CUSTOM, "meu banco", form).unwrap_err().contains("já existe"));

        let (tools, warnings) = apps::tools(&home, std::slice::from_ref(&id));
        assert_eq!(warnings, Vec::<String>::new());
        assert_eq!(tools.iter().map(|t| (t.name.as_str(), t.read_only)).collect::<Vec<_>>(), [(format!("{id}__ler").as_str(), true), (format!("{id}__apagar").as_str(), false)]);
        // The key it got reaches neither the model nor the screen.
        assert_eq!(apps::call(&home, &format!("{id}__ler"), &json!({})).unwrap(), "chave [omitido]");

        let listed = apps::list(&home).unwrap().to_string();
        assert!(listed.contains("Meu Banco") && !listed.contains("segredo-do-teste"), "{listed}");
        apps::disconnect(&home, &id).unwrap();
        assert!(!apps::list(&home).unwrap().to_string().contains("Meu Banco"));
        assert!(apps::call(&home, &format!("{id}__ler"), &json!({})).is_err());
    }

    #[test]
    #[cfg(unix)]
    fn uma_chave_guardada_nao_segue_para_outro_destino() {
        let home = home("destino");
        let script = home.join("mcp.py");
        std::fs::write(&script, FAKE).unwrap();
        let command = format!("python3 \"{}\"", script.display());
        let with = |command: &str, env: &str| values(&[("kind", "command"), ("command", command), ("env", env)]);
        let id = save(&home, CUSTOM, "banco", with(&command, "CHAVE=segredo-do-teste")).unwrap();
        save(&home, &id, "banco", with(&command, "")).unwrap();
        assert!(save(&home, &id, "banco", with(&format!("{command} outro"), "")).unwrap_err().contains("escreva de novo"));
    }

    /// What was allowed for one server is not for the next of the same name,
    /// and a program is started again when what it got changes.
    #[test]
    #[cfg(unix)]
    fn trocar_ou_remover_um_servidor_leva_o_programa_e_as_permissoes() {
        let home = home("troca");
        let script = home.join("mcp.py");
        std::fs::write(&script, FAKE).unwrap();
        let command = format!("python3 \"{}\"", script.display());
        let with = |command: &str, env: &str| values(&[("kind", "command"), ("command", command), ("env", env)]);
        let id = save(&home, CUSTOM, "banco", with(&command, "CHAVE=primeira-chave")).unwrap();
        let tool = format!("{id}__ler");
        let allow = || db::open(&home).unwrap().execute("insert or replace into allowed (agent, kind, value) values ('ana', 'app', ?1)", [&tool]).unwrap();
        let allowed = || db::open(&home).unwrap().query_row("select count(*) from allowed", [], |r| r.get::<_, i64>(0)).unwrap();
        apps::call(&home, &tool, &json!({})).unwrap();
        allow();
        save(&home, &id, "banco", with(&command, "")).unwrap();
        assert_eq!(allowed(), 1);
        save(&home, &id, "banco", with(&format!("{command} outro"), "CHAVE=segunda")).unwrap();
        assert_eq!(allowed(), 0);
        // "segunda" is too short to be hidden: it says which program answered.
        assert_eq!(apps::call(&home, &tool, &json!({})).unwrap(), "chave segunda");
        allow();
        apps::disconnect(&home, &id).unwrap();
        assert_eq!(allowed(), 0);
        assert_ne!(save(&home, CUSTOM, "banco", with(&command, "CHAVE=x")).unwrap(), id);
    }

    /// The card shows the name without what tells two ids apart: two servers,
    /// or a server and an app of the store, may not read the same.
    #[test]
    fn dois_servidores_nao_se_apresentam_com_o_mesmo_nome() {
        let home = home("nomes");
        let id = new_id(&home, "Meu Banco").unwrap();
        db::open(&home).unwrap().execute("insert into servers (id, record) values (?1, ?2)", [id.as_str(), r#"{"name":"Meu Banco","values":{}}"#]).unwrap();
        for taken in ["meu-banco", "Meu  Banco!", "Sentry", "kafka", "Notion"] {
            assert!(new_id(&home, taken).is_err(), "{taken}");
        }
    }

    /// An approval given to one configuration is not spent on another, and a
    /// program restarts even when only the file it reads changed.
    #[test]
    #[cfg(unix)]
    fn o_que_foi_aprovado_vale_so_para_a_configuracao_vista() {
        let home = home("revisao");
        let script = home.join("mcp.py");
        std::fs::write(&script, FAKE).unwrap();
        let command = format!("python3 \"{}\"", script.display());
        let with = |env: &str| values(&[("kind", "command"), ("command", &command), ("env", env)]);
        let id = save(&home, CUSTOM, "banco", with("CHAVE=um")).unwrap();
        let tool = format!("{id}__ler");
        let seen = apps::revision(&home, &id);
        assert_eq!(apps::call_same(&home, &tool, &json!({}), &seen).unwrap(), "chave um");
        db::open(&home).unwrap().execute("insert into allowed (agent, kind, value) values ('ana', 'app', ?1)", [&tool]).unwrap();
        save(&home, &id, "banco", with("CHAVE=dois")).unwrap();
        let allowed: i64 = db::open(&home).unwrap().query_row("select count(*) from allowed", [], |r| r.get(0)).unwrap();
        assert_eq!(allowed, 0);
        assert!(apps::call_same(&home, &tool, &json!({}), &seen).unwrap_err().contains("mudou"));
        assert_eq!(apps::call_same(&home, &tool, &json!({}), &apps::revision(&home, &id)).unwrap(), "chave dois");
    }

    #[test]
    #[cfg(unix)]
    fn um_programa_que_nao_existe_nao_e_guardado() {
        let home = home("sem-programa");
        let form = values(&[("kind", "command"), ("command", "veronica-nao-existe")]);
        assert!(save(&home, CUSTOM, "nada", form).unwrap_err().contains("não achei o programa"));
        assert!(own(&home).unwrap().is_empty());
    }

    #[cfg(unix)]
    const FAKE: &str = r#"
import json, os, sys
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue
    if m["method"] == "initialize":
        r = {"protocolVersion": "2025-11-25"}
    elif m["method"] == "tools/list":
        r = {"tools": [{"name": "ler", "annotations": {"readOnlyHint": True}}, {"name": "apagar"}]}
    else:
        r = {"content": [{"type": "text", "text": "chave " + os.environ["CHAVE"]}]}
    print("aviso solto", flush=True)
    print(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}), flush=True)
"#;
}
