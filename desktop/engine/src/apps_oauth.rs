//! The login of an app in the browser: discovery, dynamic client
//! registration and authorization code with PKCE, back to 127.0.0.1
//! (MCP 2025-11-25). No message here carries a token or a code.
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Mutex, PoisonError};
use std::time::{Duration, Instant};

use base64::prelude::{Engine, BASE64_URL_SAFE_NO_PAD};
use ring::digest;
use serde_json::{json, Value};

use crate::apps::{self, Record, Stored};
use crate::skills_github::{decoded, encoded};

const CANCELLED: &str = "login cancelado";
const NOT_CONNECTED: &str = "o app não está conectado";
/// A token this close to its end is renewed before it is used.
const MARGIN: i64 = 60;
/// One for each app of the catalog: conversations renew one at a time.
/// One for each app of the catalog, and one for the servers of the user's own.
static RENEWING: [Mutex<()>; apps::CATALOG.len() + 1] = [const { Mutex::new(()) }; apps::CATALOG.len() + 1];

#[derive(Clone, Copy)]
pub(crate) struct Options<'a> {
    /// How long the user has to authorize.
    pub wait: Duration,
    /// Each request to the service.
    pub http: Duration,
    /// Takes http://127.0.0.1 as safe: the servers of the tests.
    pub loopback: bool,
    /// An app the user made at the service, which takes no one that registers
    /// by itself.
    pub client: Option<&'a str>,
    /// What is asked for, in place of everything the service offers.
    pub scope: Option<&'a str>,
}

impl Default for Options<'_> {
    fn default() -> Self {
        Options { wait: Duration::from_secs(600), http: Duration::from_secs(10), loopback: false, client: None, scope: None }
    }
}

impl Options<'_> {
    fn agent(&self) -> ureq::Agent {
        ureq::Agent::config_builder()
            .max_redirects(0)
            .max_redirects_will_error(false)
            .http_status_as_error(false)
            .timeout_global(Some(self.http))
            .build()
            .into()
    }

    fn secure(&self, url: &str) -> Result<(), String> {
        if url.starts_with("https://") || (self.loopback && url.starts_with("http://127.0.0.1:")) {
            return Ok(());
        }
        Err("o serviço usa um endereço sem HTTPS; o login foi interrompido".into())
    }
}

/// Logs in and keeps the token; nothing is kept when the login does not end.
pub(crate) fn connect(home: &Path, id: &str, url: &str, options: &Options, cancel: &AtomicBool, show: impl FnOnce(&str)) -> Result<(), String> {
    // Before the browser: what cannot be read is not written over.
    if let Stored::Unreadable = apps::load(home, id)? {
        return Err(apps::UNREADABLE.into());
    }
    let record = login(url, options, cancel, show)?;
    // Held over both, so a disconnect cannot fall between them.
    let _held = apps::SAVING.lock().unwrap_or_else(PoisonError::into_inner);
    if cancel.load(Ordering::SeqCst) {
        return Err(CANCELLED.into());
    }
    apps::save(home, id, &record)
}

/// What the service says about how to log in.
struct Found {
    resource: String,
    issuer: String,
    scope: String,
    authorization_endpoint: String,
    token_endpoint: String,
    /// Empty when the app is one the user or veronica already has.
    registration_endpoint: String,
    /// The callback must name the issuer.
    names_issuer: bool,
}

fn origin(url: &str) -> &str {
    let host = url.find("://").map_or(0, |i| i + 3);
    url[host..].find(['/', '?', '#']).map_or(url, |end| &url[..host + end])
}

/// The value of `name="…"` in a WWW-Authenticate header.
fn parameter<'a>(header: &'a str, name: &str) -> Option<&'a str> {
    let after = header.split_once(&format!("{name}=\""))?.1;
    after.split_once('"').map(|(value, _)| value)
}

/// The first of the addresses that answers a JSON object.
fn document(agent: &ureq::Agent, urls: &[String]) -> Result<Value, String> {
    for url in urls {
        let Ok(mut response) = agent.get(url).header("Accept", "application/json").call() else { continue };
        if response.status().as_u16() != 200 {
            continue;
        }
        if let Some(found) = response.body_mut().read_to_string().ok().and_then(|t| serde_json::from_str::<Value>(&t).ok()).filter(Value::is_object) {
            return Ok(found);
        }
    }
    Err("o serviço não informou como fazer o login".into())
}

fn discover(agent: &ureq::Agent, url: &str, options: &Options) -> Result<Found, String> {
    options.secure(url)?;
    let hello = json!({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-11-25", "capabilities": {}, "clientInfo": {"name": "veronica", "version": "1"}}});
    let refused = agent.post(url).header("Accept", "application/json, text/event-stream").header("Content-Type", "application/json").send(hello.to_string()).map_err(|_| "o serviço não respondeu")?;
    let header = refused.headers().get("www-authenticate").and_then(|v| v.to_str().ok()).unwrap_or_default();

    let base = origin(url);
    let path = url[base.len()..].split(['?', '#']).next().unwrap_or_default().trim_end_matches('/');
    let places = match parameter(header, "resource_metadata") {
        Some(named) => {
            options.secure(named)?;
            vec![named.to_string()]
        }
        None => vec![format!("{base}/.well-known/oauth-protected-resource{path}"), format!("{base}/.well-known/oauth-protected-resource")],
    };
    let protected = document(agent, &places)?;
    let resource = protected["resource"].as_str().unwrap_or(url);
    if origin(resource) != base {
        return Err("o serviço informou um recurso de outro endereço; o login foi interrompido".into());
    }
    let issuer = protected["authorization_servers"][0].as_str().ok_or("o serviço não informou quem autoriza o login")?;
    options.secure(issuer)?;

    let host = origin(issuer);
    let tail = issuer[host.len()..].trim_end_matches('/');
    let mut places = vec![format!("{host}/.well-known/oauth-authorization-server{tail}"), format!("{host}/.well-known/openid-configuration{tail}")];
    if !tail.is_empty() {
        places.push(format!("{host}{tail}/.well-known/openid-configuration"));
    }
    let server = document(agent, &places)?;
    if server["issuer"].as_str().map(|i| i.trim_end_matches('/')) != Some(issuer.trim_end_matches('/')) {
        return Err("o servidor de login se apresentou com outro nome; o login foi interrompido".into());
    }
    let listed = |v: &Value, item: &str| v.as_array().is_some_and(|all| all.iter().any(|x| x == item));
    if !listed(&server["code_challenge_methods_supported"], "S256") {
        return Err("o servidor de login não aceita PKCE S256; o login foi interrompido".into());
    }
    let endpoint = |name: &str| -> Result<String, String> {
        let found = server[name].as_str().ok_or("o servidor de login não informou todos os endereços")?;
        options.secure(found)?;
        Ok(found.to_string())
    };

    let mut scope = parameter(header, "scope").map(str::to_string).unwrap_or_else(|| {
        protected["scopes_supported"].as_array().into_iter().flatten().filter_map(Value::as_str).collect::<Vec<_>>().join(" ")
    });
    // Without it some services give no refresh token.
    if !scope.is_empty() && listed(&server["scopes_supported"], "offline_access") && !scope.split(' ').any(|s| s == "offline_access") {
        scope.push_str(" offline_access");
    }
    Ok(Found {
        resource: resource.to_string(),
        issuer: server["issuer"].as_str().unwrap_or_default().to_string(),
        scope,
        authorization_endpoint: endpoint("authorization_endpoint")?,
        token_endpoint: endpoint("token_endpoint")?,
        registration_endpoint: match options.client {
            Some(_) if server["registration_endpoint"].is_null() => String::new(),
            _ => endpoint("registration_endpoint")?,
        },
        names_issuer: server["authorization_response_iss_parameter_supported"] == true,
    })
}

/// The `error` of an OAuth answer, only its safe letters.
fn code_of(error: &str) -> String {
    error.chars().filter(|c| c.is_ascii_alphanumeric() || "_-.".contains(*c)).take(60).collect()
}

/// A client of our own, for this address of return.
fn register(agent: &ureq::Agent, found: &Found, redirect: &str) -> Result<(String, Option<String>), String> {
    let mut wanted = json!({"client_name": "Veronica", "redirect_uris": [redirect], "token_endpoint_auth_method": "none", "grant_types": ["authorization_code", "refresh_token"], "response_types": ["code"]});
    if !found.scope.is_empty() {
        wanted["scope"] = json!(found.scope);
    }
    let mut response = agent.post(&found.registration_endpoint).header("Content-Type", "application/json").send(wanted.to_string()).map_err(|_| "o serviço não respondeu ao cadastro da Veronica")?;
    let status = response.status().as_u16();
    let answer: Value = response.body_mut().read_to_string().ok().and_then(|t| serde_json::from_str(&t).ok()).unwrap_or_default();
    match answer["client_id"].as_str() {
        Some(id) if (200..300).contains(&status) => Ok((id.to_string(), answer["client_secret"].as_str().map(str::to_string))),
        _ => Err(format!("o serviço recusou o cadastro da Veronica (erro {status} {})", code_of(answer["error"].as_str().unwrap_or_default()))),
    }
}

/// Why the token endpoint gave no token; `status` is none when it did not answer.
pub(crate) struct NoToken {
    pub status: Option<u16>,
    pub why: String,
}

/// Asks for a token and writes what comes into `record`.
pub(crate) fn token(agent: &ureq::Agent, record: &mut Record, mut form: Vec<(&str, String)>) -> Result<(), NoToken> {
    form.push(("client_id", record.client_id.clone()));
    form.push(("resource", record.resource.clone()));
    if let Some(secret) = &record.client_secret {
        form.push(("client_secret", secret.clone()));
    }
    let silent = || NoToken { status: None, why: "o serviço não respondeu ao pedido do token".into() };
    let mut response = agent.post(&record.token_endpoint).header("Accept", "application/json").send_form(form).map_err(|_| silent())?;
    let status = response.status().as_u16();
    let answer: Value = response.body_mut().read_to_string().ok().and_then(|t| serde_json::from_str(&t).ok()).unwrap_or_default();
    let access = answer["access_token"].as_str().filter(|t| !t.is_empty() && (200..300).contains(&status));
    let Some(access) = access else {
        let why = format!("o serviço não deu o token (erro {status} {})", code_of(answer["error"].as_str().unwrap_or_default()));
        return Err(NoToken { status: Some(status), why });
    };
    record.access_token = access.to_string();
    if let Some(refresh) = answer["refresh_token"].as_str() {
        record.refresh_token = Some(refresh.to_string());
    }
    record.expires_at = answer["expires_in"].as_i64().map(|s| chrono::Utc::now().timestamp().saturating_add(s));
    record.error.clear();
    Ok(())
}

fn random() -> Result<String, String> {
    let mut raw = [0; 32];
    getrandom::fill(&mut raw).map_err(|e| format!("não deu para sortear o segredo do login: {e}"))?;
    Ok(BASE64_URL_SAFE_NO_PAD.encode(raw))
}

fn challenge(verifier: &str) -> String {
    BASE64_URL_SAFE_NO_PAD.encode(digest::digest(&digest::SHA256, verifier.as_bytes()))
}

/// The parameters of the query of an address.
fn query(url: &str) -> Vec<(String, String)> {
    let query = url.split_once('?').map_or("", |(_, q)| q);
    query.split('&').filter_map(|pair| pair.split_once('=')).map(|(k, v)| (decoded(k), decoded(&v.replace('+', " ")))).collect()
}

/// Waits for the browser to come back with the code. What does not carry our
/// `state` is not ours, and the wait goes on.
fn come_back(server: &tiny_http::Server, state: &str, found: &Found, options: &Options, cancel: &AtomicBool) -> Result<String, String> {
    let limit = Instant::now() + options.wait;
    loop {
        if cancel.load(Ordering::SeqCst) {
            return Err(CANCELLED.into());
        }
        if Instant::now() >= limit {
            return Err("o login não foi concluído a tempo".into());
        }
        let Some(request) = server.recv_timeout(Duration::from_millis(100)).map_err(|_| "o retorno do login parou de escutar")? else { continue };
        let say = |request: tiny_http::Request, code: u16, text: &str| {
            let plain = tiny_http::Header::from_bytes("Content-Type", "text/plain; charset=utf-8").expect("um cabeçalho fixo");
            let _ = request.respond(tiny_http::Response::from_string(text).with_status_code(code).with_header(plain));
        };
        let url = request.url().to_string();
        let given = query(&url);
        let value = |name: &str| given.iter().find(|p| p.0 == name).map(|p| p.1.as_str());
        if url.split('?').next() != Some("/callback") || value("state") != Some(state) {
            say(request, 400, "Pedido que não é deste login.");
            continue;
        }
        if let Some(error) = value("error") {
            say(request, 200, "O acesso não foi autorizado. Pode fechar esta aba.");
            return Err(format!("o acesso foi negado no serviço ({})", code_of(error)));
        }
        let issuer = value("iss");
        if issuer.map_or(found.names_issuer, |i| i != found.issuer) {
            say(request, 400, "O retorno não veio de quem autoriza o login.");
            return Err("o retorno veio de outro servidor de login; o login foi interrompido".into());
        }
        let Some(code) = value("code").filter(|c| !c.is_empty()).map(str::to_string) else {
            say(request, 400, "O retorno veio sem o código.");
            continue;
        };
        say(request, 200, "Autorização recebida. Pode fechar esta aba e voltar à Veronica.");
        return Ok(code);
    }
}

/// Where an app of the user's own comes back to.
const OWN_PORT: u16 = 53682;

/// `show` gets the address the user opens to authorize.
pub(crate) fn login(url: &str, options: &Options, cancel: &AtomicBool, show: impl FnOnce(&str)) -> Result<Record, String> {
    let agent = options.agent();
    let mut found = discover(&agent, url, options)?;
    if let Some(scope) = options.scope {
        found.scope = scope.to_string();
    }
    // The app of the user names the address of return beforehand: it is fixed.
    let at = ("127.0.0.1", if options.client.is_some() { OWN_PORT } else { 0 });
    // A login just cancelled may still hold the fixed port for a moment.
    let limit = Instant::now() + Duration::from_secs(3);
    let server = loop {
        match tiny_http::Server::http(at) {
            Ok(server) => break server,
            Err(e) if Instant::now() >= limit || cancel.load(Ordering::SeqCst) => return Err(format!("não deu para abrir o retorno do login: {e}")),
            Err(_) => std::thread::sleep(Duration::from_millis(100)),
        }
    };
    let port = server.server_addr().to_ip().ok_or("não deu para abrir o retorno do login")?.port();
    let host = if options.client.is_some() { "localhost" } else { "127.0.0.1" };
    let redirect = format!("http://{host}:{port}/callback");
    let (client_id, client_secret) = match options.client {
        Some(id) => (id.to_string(), None),
        None => register(&agent, &found, &redirect)?,
    };
    let (verifier, state) = (random()?, random()?);

    let challenge = challenge(&verifier);
    let mut address = found.authorization_endpoint.clone();
    let parameters = [("response_type", "code"), ("client_id", client_id.as_str()), ("redirect_uri", redirect.as_str()), ("code_challenge", challenge.as_str()), ("code_challenge_method", "S256"), ("state", state.as_str()), ("resource", found.resource.as_str()), ("scope", found.scope.as_str())];
    for (name, value) in parameters.into_iter().filter(|p| !p.1.is_empty()) {
        address.push(if address.contains('?') { '&' } else { '?' });
        address.push_str(&format!("{name}={}", encoded(value)));
    }
    if cancel.load(Ordering::SeqCst) {
        return Err(CANCELLED.into());
    }
    show(&address);
    let code = come_back(&server, &state, &found, options, cancel)?;

    let mut record = Record {
        url: url.to_string(),
        client_id,
        client_secret,
        token_endpoint: found.token_endpoint,
        resource: found.resource,
        access_token: String::new(),
        refresh_token: None,
        expires_at: None,
        error: String::new(),
    };
    let form = vec![("grant_type", "authorization_code".to_string()), ("code", code), ("redirect_uri", redirect), ("code_verifier", verifier)];
    token(&agent, &mut record, form).map_err(|e| e.why)?;
    Ok(record)
}

/// A token of the app to use now, renewed when it is over, when the last
/// renewal failed, or when the service refused it (`refused`).
pub(crate) fn access(home: &Path, id: &str, refused: Option<&str>, options: &Options) -> Result<String, String> {
    let index = apps::CATALOG.iter().position(|a| a.id == id).unwrap_or(apps::CATALOG.len());
    // Who waited here reads the token the one before has just renewed.
    let _one = RENEWING[index].lock().unwrap_or_else(PoisonError::into_inner);
    let (mut record, old) = match apps::load(home, id)? {
        Stored::Login(record, old) => (record, old),
        Stored::Nothing => return Err(NOT_CONNECTED.into()),
        Stored::Unreadable => return Err(apps::UNREADABLE.into()),
    };
    let over = record.expires_at.is_some_and(|at| at - MARGIN <= chrono::Utc::now().timestamp());
    if !over && record.error.is_empty() && refused != Some(record.access_token.as_str()) {
        return Ok(record.access_token);
    }
    let Some(refresh) = record.refresh_token.clone() else {
        apps::replace(home, id, &old, None)?;
        return Err("o acesso ao app venceu; conecte de novo".into());
    };
    let form = vec![("grant_type", "refresh_token".to_string()), ("refresh_token", refresh)];
    match token(&options.agent(), &mut record, form) {
        Ok(()) => match apps::replace(home, id, &old, Some(&record))? {
            true => Ok(record.access_token),
            false => Err(NOT_CONNECTED.into()),
        },
        // The service said no: the login is over.
        Err(NoToken { status: Some(400 | 401 | 403), .. }) => {
            apps::replace(home, id, &old, None)?;
            Err("o serviço recusou a renovação do acesso; conecte o app de novo".into())
        }
        // No answer or a failure of the service: the token stays.
        Err(NoToken { why, .. }) => {
            record.error = why.clone();
            apps::replace(home, id, &old, Some(&record))?;
            Err(why)
        }
    }
}

#[cfg(test)]
mod tests {
    use std::sync::{Arc, Mutex};
    use std::thread;

    use super::*;
    use crate::apps::tests::{home, record};
    use crate::apps_fake::{reply, Fake, Heard, Reply};

    /// What the fake service says differently.
    #[derive(Default, Clone)]
    struct Twist {
        /// Replaces a field of the metadata of the authorization server.
        server: Option<(&'static str, Value)>,
        metadata: Option<&'static str>,
        token: Option<(u16, &'static str)>,
    }

    /// An MCP server and the one that authorizes it, in one.
    fn service(twist: Twist) -> Fake {
        Fake::start(move |heard: &Heard, base: &str| -> Reply {
            match heard.path.as_str() {
                "/mcp" => {
                    let metadata = twist.metadata.map_or_else(|| format!("{base}/.well-known/oauth-protected-resource/mcp"), str::to_string);
                    reply(401, "").with("WWW-Authenticate", format!("Bearer resource_metadata=\"{metadata}\", scope=\"ler escrever\""))
                }
                "/.well-known/oauth-protected-resource/mcp" => reply(200, json!({"resource": format!("{base}/mcp"), "authorization_servers": [base]}).to_string()),
                "/.well-known/oauth-authorization-server" => {
                    let mut server = json!({"issuer": base, "authorization_endpoint": format!("{base}/authorize"), "token_endpoint": format!("{base}/token"),
                        "registration_endpoint": format!("{base}/register"), "code_challenge_methods_supported": ["S256"], "scopes_supported": ["ler", "offline_access"]});
                    if let Some((field, value)) = &twist.server {
                        server[*field] = value.clone();
                    }
                    reply(200, server.to_string())
                }
                "/register" => reply(201, json!({"client_id": "cliente-novo"}).to_string()),
                "/token" => match twist.token {
                    Some((status, body)) => reply(status, body),
                    None => reply(200, json!({"access_token": "acesso-secreto", "refresh_token": "renovacao-secreta", "expires_in": 3600, "token_type": "Bearer"}).to_string()),
                },
                _ => reply(404, ""),
            }
        })
    }

    fn options() -> Options<'static> {
        Options { wait: Duration::from_secs(10), loopback: true, ..Options::default() }
    }

    fn of(address: &str, name: &str) -> String {
        query(address).into_iter().find(|p| p.0 == name).map(|p| p.1).unwrap_or_default()
    }

    /// Plays the browser: comes back with `answer`, where {state} is the one asked.
    fn browser(address: &str, answer: &str) -> thread::JoinHandle<u16> {
        let url = format!("{}?{}", of(address, "redirect_uri"), answer.replace("{state}", &of(address, "state")));
        thread::spawn(move || {
            let agent: ureq::Agent = ureq::Agent::config_builder().http_status_as_error(false).build().into();
            agent.get(&url).call().unwrap().status().as_u16()
        })
    }

    fn stored(home: &Path) -> bool {
        !matches!(apps::load(home, "linear").unwrap(), Stored::Nothing)
    }

    /// Logs in with the browser answering `answer`; the error, when there is one.
    fn attempt(name: &str, twist: Twist, answer: &str) -> (Result<(), String>, bool) {
        let fake = service(twist);
        let home = home(name);
        let done = connect(&home, "linear", &format!("{}/mcp", fake.url), &options(), &AtomicBool::new(false), |address| {
            browser(address, answer);
        });
        (done, stored(&home))
    }

    #[test]
    fn o_login_grava_o_token_e_o_app_fica_conectado() {
        let fake = service(Twist::default());
        let home = home("login");
        let url = format!("{}/mcp", fake.url);
        let shown = Arc::new(Mutex::new(String::new()));
        connect(&home, "linear", &url, &options(), &AtomicBool::new(false), |address| {
            *shown.lock().unwrap() = address.to_string();
            browser(address, "code=o%2Bcodigo&state={state}");
        })
        .unwrap();

        let shown = shown.lock().unwrap().clone();
        assert!(shown.starts_with(&format!("{}/authorize?response_type=code&", fake.url)), "{shown}");
        assert_eq!(of(&shown, "client_id"), "cliente-novo");
        assert_eq!(of(&shown, "code_challenge_method"), "S256");
        assert_eq!(of(&shown, "resource"), url);
        assert_eq!(of(&shown, "scope"), "ler escrever offline_access");
        assert!(of(&shown, "redirect_uri").starts_with("http://127.0.0.1:"), "{shown}");

        let heard = fake.heard();
        let registered = heard.iter().find(|h| h.path == "/register").unwrap().json();
        assert_eq!(registered["redirect_uris"], json!([of(&shown, "redirect_uri")]));
        assert_eq!(registered["token_endpoint_auth_method"], "none");
        let asked = heard.iter().find(|h| h.path == "/token").unwrap();
        let form = |name: &str| of(&format!("?{}", asked.body), name);
        assert_eq!(form("grant_type"), "authorization_code");
        assert_eq!(form("code"), "o+codigo");
        assert_eq!(form("client_id"), "cliente-novo");
        assert_eq!(form("redirect_uri"), of(&shown, "redirect_uri"));
        assert_eq!(form("resource"), url);
        assert_eq!(challenge(&form("code_verifier")), of(&shown, "code_challenge"));

        let Stored::Login(kept, _) = apps::load(&home, "linear").unwrap() else { panic!("sem login") };
        assert_eq!((kept.access_token.as_str(), kept.refresh_token.as_deref()), ("acesso-secreto", Some("renovacao-secreta")));
        assert_eq!((kept.url.as_str(), kept.resource.as_str(), kept.client_id.as_str()), (url.as_str(), url.as_str(), "cliente-novo"));
        assert_eq!(kept.token_endpoint, format!("{}/token", fake.url));
        let left = kept.expires_at.unwrap() - chrono::Utc::now().timestamp();
        assert!((3590..=3600).contains(&left), "{left}");
        assert_eq!(apps::list(&home).unwrap()[2]["state"], "connected");
    }

    #[test]
    fn com_o_app_do_usuario_nao_ha_cadastro_e_o_retorno_e_fixo() {
        let fake = service(Twist::default());
        let home = home("app-proprio");
        let shown = Arc::new(Mutex::new(String::new()));
        let own = Options { client: Some("123456"), ..options() };
        connect(&home, "linear", &format!("{}/mcp", fake.url), &own, &AtomicBool::new(false), |address| {
            *shown.lock().unwrap() = address.to_string();
            // The test plays the browser, which may try ::1 for localhost.
            browser(&address.replace("localhost", "127.0.0.1"), "code=c&state={state}");
        })
        .unwrap();
        let shown = shown.lock().unwrap().clone();
        assert_eq!(of(&shown, "client_id"), "123456");
        assert_eq!(of(&shown, "redirect_uri"), "http://localhost:53682/callback");
        assert!(!fake.heard().iter().any(|h| h.path == "/register"));
    }

    /// RFC 7636, appendix B.
    #[test]
    fn o_desafio_e_o_sha256_do_verificador() {
        assert_eq!(challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"), "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM");
    }

    #[test]
    fn negado_nada_e_gravado() {
        let (done, kept) = attempt("negado", Twist::default(), "error=access_denied&state={state}");
        assert_eq!(done, Err("o acesso foi negado no serviço (access_denied)".into()));
        assert!(!kept);
    }

    #[test]
    fn um_retorno_com_o_state_errado_nao_conclui_o_login() {
        let fake = service(Twist::default());
        let home = home("state");
        let cancel = Arc::new(AtomicBool::new(false));
        let status = Arc::new(Mutex::new(0));
        let (stop, seen) = (cancel.clone(), status.clone());
        let done = connect(&home, "linear", &format!("{}/mcp", fake.url), &options(), &cancel, |address| {
            let wrong = browser(address, "code=abc&state=errado");
            thread::spawn(move || {
                *seen.lock().unwrap() = wrong.join().unwrap();
                stop.store(true, Ordering::SeqCst);
            });
        });
        assert_eq!(done, Err(CANCELLED.into()));
        assert_eq!(*status.lock().unwrap(), 400);
        assert!(!stored(&home) && fake.heard().iter().all(|h| h.path != "/token"));
    }

    #[test]
    fn um_retorno_de_outro_emissor_e_recusado() {
        let (done, kept) = attempt("emissor", Twist::default(), "code=abc&state={state}&iss=https%3A%2F%2Foutro.example");
        assert_eq!(done, Err("o retorno veio de outro servidor de login; o login foi interrompido".into()));
        assert!(!kept);
    }

    #[test]
    fn cancelado_o_login_para_sem_gravar() {
        let fake = service(Twist::default());
        let home = home("cancelado");
        let cancel = Arc::new(AtomicBool::new(false));
        let stop = cancel.clone();
        let done = connect(&home, "linear", &format!("{}/mcp", fake.url), &options(), &cancel, |_| {
            thread::spawn(move || {
                thread::sleep(Duration::from_millis(200));
                stop.store(true, Ordering::SeqCst);
            });
        });
        assert_eq!(done, Err(CANCELLED.into()));
        assert!(!stored(&home));
    }

    #[test]
    fn passado_o_prazo_de_10_minutos_nada_e_gravado() {
        assert_eq!(Options::default().wait, Duration::from_secs(600));
        let fake = service(Twist::default());
        let home = home("prazo");
        let options = Options { wait: Duration::from_millis(300), ..options() };
        let done = connect(&home, "linear", &format!("{}/mcp", fake.url), &options, &AtomicBool::new(false), |_| {});
        assert_eq!(done, Err("o login não foi concluído a tempo".into()));
        assert!(!stored(&home));
    }

    #[test]
    fn endereco_sem_https_interrompe_o_login() {
        let refused = Err("o serviço usa um endereço sem HTTPS; o login foi interrompido".to_string());
        let fake = service(Twist::default());
        let home = home("sem-https");
        let done = connect(&home, "linear", &format!("{}/mcp", fake.url), &Options::default(), &AtomicBool::new(false), |_| panic!("abriu"));
        assert_eq!(done, refused);
        assert_eq!(fake.heard().len(), 0);
        let elsewhere = "http://fora.example/x";
        let mut twists = vec![Twist { metadata: Some(elsewhere), ..Twist::default() }];
        for field in ["authorization_endpoint", "token_endpoint", "registration_endpoint"] {
            twists.push(Twist { server: Some((field, json!(elsewhere))), ..Twist::default() });
        }
        for (n, twist) in twists.into_iter().enumerate() {
            let (done, kept) = attempt(&format!("sem-https-{n}"), twist, "code=abc&state={state}");
            assert_eq!(done, refused, "{n}");
            assert!(!kept);
        }
    }

    #[test]
    fn sem_cadastro_quem_tem_identificacao_propria_entra_pedindo_so_o_que_quer() {
        let fake = service(Twist { server: Some(("registration_endpoint", Value::Null)), ..Twist::default() });
        let home = home("sem-cadastro");
        let url = format!("{}/mcp", fake.url);
        let shown = Arc::new(Mutex::new(String::new()));
        let options = Options { client: Some("https://ex.example/client.json"), scope: Some("falar ler"), ..options() };
        connect(&home, "linear", &url, &options, &AtomicBool::new(false), |address| {
            *shown.lock().unwrap() = address.to_string();
            browser(address, "code=abc&state={state}");
        })
        .unwrap();
        let shown = shown.lock().unwrap().clone();
        assert_eq!(of(&shown, "client_id"), "https://ex.example/client.json");
        assert_eq!(of(&shown, "scope"), "falar ler");
        assert_eq!(of(&shown, "redirect_uri"), "http://localhost:53682/callback");
        assert!(!fake.heard().iter().any(|h| h.path == "/register"));
    }

    #[test]
    fn sem_pkce_s256_nao_ha_login() {
        let twist = Twist { server: Some(("code_challenge_methods_supported", json!(["plain"]))), ..Twist::default() };
        let (done, kept) = attempt("sem-pkce", twist, "code=abc&state={state}");
        assert_eq!(done, Err("o servidor de login não aceita PKCE S256; o login foi interrompido".into()));
        assert!(!kept);
    }

    #[test]
    fn o_erro_da_troca_do_codigo_nao_traz_token_nem_codigo() {
        let answers = [
            (400, r#"{"error":"invalid_grant","error_description":"code o-codigo, token acesso-secreto"}"#),
            (500, "o-codigo acesso-secreto"),
            (200, r#"{"refresh_token":"renovacao-secreta"}"#),
        ];
        for (n, answer) in answers.into_iter().enumerate() {
            let (done, kept) = attempt(&format!("troca-{n}"), Twist { token: Some(answer), ..Twist::default() }, "code=o-codigo&state={state}");
            let why = done.unwrap_err();
            assert!(why.starts_with(&format!("o serviço não deu o token (erro {}", answer.0)), "{why}");
            assert!(!why.contains("o-codigo") && !why.contains("secret"), "{why}");
            assert!(!kept);
        }
    }

    #[test]
    fn com_o_registro_ilegivel_o_navegador_nao_abre() {
        let home = home("login-ilegivel");
        apps::save(&home, "notion", &record()).unwrap();
        crate::db::open(&home).unwrap().execute("insert into apps (id, record) values ('linear', 'quebrado')", []).unwrap();
        let done = connect(&home, "linear", "https://mcp.linear.app/mcp", &Options::default(), &AtomicBool::new(false), |_| panic!("abriu"));
        assert_eq!(done, Err(apps::UNREADABLE.into()));
    }

    /// A token endpoint that answers `status` and `body`, after `delay`.
    fn renewer(status: u16, body: &'static str, delay: u64) -> Fake {
        Fake::start(move |_, _| {
            thread::sleep(Duration::from_millis(delay));
            reply(status, body)
        })
    }

    const RENEWED: &str = r#"{"access_token":"acesso-2","refresh_token":"renovacao-2","expires_in":3600}"#;

    /// Linear connected, renewing at `endpoint`, with a token over since `ago`.
    fn connected(name: &str, endpoint: &str, ago: i64) -> std::path::PathBuf {
        let home = home(name);
        let kept = Record { token_endpoint: format!("{endpoint}/token"), expires_at: Some(chrono::Utc::now().timestamp() - ago), ..record() };
        apps::save(&home, "linear", &kept).unwrap();
        home
    }

    fn kept(home: &Path) -> Record {
        let Stored::Login(record, _) = apps::load(home, "linear").unwrap() else { panic!("sem login") };
        record
    }

    fn shown(home: &Path) -> (String, String) {
        let linear = apps::list(home).unwrap()[2].clone();
        (linear["state"].as_str().unwrap().into(), linear["reason"].as_str().unwrap().into())
    }

    #[test]
    fn o_token_vencido_e_renovado_e_o_novo_token_de_renovacao_gravado() {
        let fake = renewer(200, RENEWED, 0);
        let home = connected("vencido", &fake.url, 10);
        assert_eq!(access(&home, "linear", None, &options()).unwrap(), "acesso-2");
        let record = kept(&home);
        assert_eq!((record.access_token.as_str(), record.refresh_token.as_deref()), ("acesso-2", Some("renovacao-2")));
        assert!(record.expires_at.unwrap() > chrono::Utc::now().timestamp() + 3500);
        let asked = fake.heard()[0].body.clone();
        let form = |name: &str| of(&format!("?{asked}"), name);
        assert_eq!((form("grant_type"), form("refresh_token"), form("client_id"), form("resource")), ("refresh_token".into(), "renovacao-1".into(), "cliente".into(), "https://mcp.linear.app/mcp".into()));
        assert_eq!(shown(&home).0, "connected");
    }

    #[test]
    fn o_token_bom_so_e_renovado_se_o_servico_o_recusou() {
        let fake = renewer(200, r#"{"access_token":"acesso-2"}"#, 0);
        let home = connected("recusado-401", &fake.url, -3600);
        assert_eq!(access(&home, "linear", None, &options()).unwrap(), "acesso-1");
        assert_eq!(fake.heard().len(), 0);
        assert_eq!(access(&home, "linear", Some("acesso-1"), &options()).unwrap(), "acesso-2");
        // No new refresh token came: the old one stays.
        assert_eq!(kept(&home).refresh_token.as_deref(), Some("renovacao-1"));
        // Who was refused with the old token takes the new one.
        assert_eq!(access(&home, "linear", Some("acesso-1"), &options()).unwrap(), "acesso-2");
        assert_eq!(fake.heard().len(), 1);
    }

    #[test]
    fn a_renovacao_recusada_apaga_o_token() {
        let fake = renewer(400, r#"{"error":"invalid_grant"}"#, 0);
        let home = connected("renovacao-recusada", &fake.url, 10);
        let why = access(&home, "linear", None, &options()).unwrap_err();
        assert_eq!(why, "o serviço recusou a renovação do acesso; conecte o app de novo");
        assert!(!stored(&home));
        assert_eq!(shown(&home).0, "disconnected");
        assert_eq!(access(&home, "linear", None, &options()).unwrap_err(), NOT_CONNECTED);
    }

    #[test]
    fn sem_resposta_ou_com_5xx_o_token_fica_e_o_app_mostra_o_erro() {
        let broken = renewer(503, "renovacao-1", 0);
        let slow = renewer(200, RENEWED, 1500);
        let patience = Options { http: Duration::from_millis(200), ..options() };
        for (n, (fake, why)) in [(&broken, "o serviço não deu o token (erro 503 )"), (&slow, "o serviço não respondeu ao pedido do token")].into_iter().enumerate() {
            let home = connected(&format!("fora-{n}"), &fake.url, 10);
            assert_eq!(access(&home, "linear", None, &patience).unwrap_err(), why);
            let record = kept(&home);
            assert_eq!((record.access_token.as_str(), record.refresh_token.as_deref()), ("acesso-1", Some("renovacao-1")));
            assert_eq!(shown(&home), ("error".into(), why.into()));
        }
    }

    #[test]
    fn a_renovacao_que_volta_a_dar_certo_tira_o_erro() {
        let fake = renewer(200, RENEWED, 0);
        let home = connected("volta", &fake.url, -3600);
        let Stored::Login(record, old) = apps::load(&home, "linear").unwrap() else { panic!() };
        apps::replace(&home, "linear", &old, Some(&Record { error: "falhou".into(), ..record })).unwrap();
        assert_eq!(access(&home, "linear", None, &options()).unwrap(), "acesso-2");
        assert_eq!(shown(&home), ("connected".into(), String::new()));
    }

    #[test]
    fn duas_chamadas_ao_mesmo_tempo_renovam_uma_vez() {
        let fake = renewer(200, RENEWED, 300);
        let home = connected("duas", &fake.url, 10);
        let calls: Vec<_> = (0..2)
            .map(|_| {
                let home = home.clone();
                thread::spawn(move || access(&home, "linear", None, &options()).unwrap())
            })
            .collect();
        let got: Vec<String> = calls.into_iter().map(|c| c.join().unwrap()).collect();
        assert_eq!(got, ["acesso-2", "acesso-2"]);
        assert_eq!(fake.heard().len(), 1);
    }

    #[test]
    fn desconectar_durante_a_renovacao_nao_e_desfeito() {
        let fake = renewer(200, RENEWED, 500);
        let home = connected("sai-no-meio", &fake.url, 10);
        let renewing = {
            let home = home.clone();
            thread::spawn(move || access(&home, "linear", None, &options()))
        };
        while fake.heard().is_empty() {
            thread::sleep(Duration::from_millis(10));
        }
        apps::disconnect(&home, "linear").unwrap();
        assert_eq!(renewing.join().unwrap(), Err(NOT_CONNECTED.into()));
        assert!(!stored(&home));
    }

    #[test]
    fn sem_token_de_renovacao_o_vencido_pede_novo_login() {
        let home = home("sem-renovacao");
        apps::save(&home, "linear", &Record { refresh_token: None, expires_at: Some(0), ..record() }).unwrap();
        assert_eq!(access(&home, "linear", None, &options()).unwrap_err(), "o acesso ao app venceu; conecte de novo");
        assert!(!stored(&home));
    }

    #[test]
    fn a_renovacao_recusada_com_401_ou_403_tambem_desconecta() {
        for status in [401, 403] {
            let fake = renewer(status, "{}", 0);
            let home = connected(&format!("recusa-{status}"), &fake.url, 10);
            assert!(access(&home, "linear", None, &options()).unwrap_err().contains("recusou"));
            assert_eq!(shown(&home).0, "disconnected", "{status}");
        }
    }
}
