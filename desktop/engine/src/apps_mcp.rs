//! The MCP client of the apps: Streamable HTTP of the 2025-11-25 protocol,
//! only to initialize, list the tools and call them.
use std::io::{BufRead, BufReader, Read};
use std::time::{Duration, Instant};

use serde_json::{json, Value};

const PROTOCOL: &str = "2025-11-25";
/// The biggest answer read; a result is cut much before the model sees it.
const MAX_ANSWER: u64 = 8 << 20;
const MAX_PAGES: usize = 50;

#[derive(Clone, Copy)]
pub(crate) struct Limits {
    /// To connect and to list the tools.
    pub connect: Duration,
    pub call: Duration,
}

impl Default for Limits {
    fn default() -> Limits {
        Limits { connect: Duration::from_secs(10), call: Duration::from_secs(60) }
    }
}

/// A tool as the server offers it.
#[derive(Clone, Debug)]
pub struct Tool {
    pub name: String,
    pub description: String,
    pub schema: Value,
    /// Only when the server says `readOnlyHint: true`.
    pub read_only: bool,
}

#[derive(Debug, PartialEq)]
pub(crate) enum Error {
    /// The server refused the token.
    Unauthorized,
    Failed(String),
}

impl Error {
    pub fn said(self) -> String {
        match self {
            Error::Unauthorized => "o app recusou o acesso".into(),
            Error::Failed(why) => why,
        }
    }
}

pub(crate) struct Client {
    agent: ureq::Agent,
    url: String,
    token: String,
    /// Sent with every request: the keys of who does not use a token.
    headers: Vec<(String, String)>,
    limits: Limits,
    session: Option<String>,
    version: Option<String>,
    id: u64,
}

fn failed(why: impl Into<String>) -> Error {
    Error::Failed(why.into())
}

impl Client {
    pub fn connect(url: &str, token: &str, limits: Limits) -> Result<Client, Error> {
        Client::connect_with(url, token, Vec::new(), limits)
    }

    pub fn connect_with(url: &str, token: &str, headers: Vec<(String, String)>, limits: Limits) -> Result<Client, Error> {
        // A redirect would take the token somewhere else.
        let agent = ureq::Agent::config_builder()
            .max_redirects(0)
            .max_redirects_will_error(false)
            .http_status_as_error(false)
            .timeout_connect(Some(limits.connect))
            .build()
            .into();
        let mut client = Client { agent, url: url.into(), token: token.into(), headers, limits, session: None, version: None, id: 0 };
        client.initialize().map_err(|e| client.clean_error(e))?;
        Ok(client)
    }

    fn initialize(&mut self) -> Result<(), Error> {
        (self.session, self.version) = (None, None);
        let params = json!({"protocolVersion": PROTOCOL, "capabilities": {}, "clientInfo": {"name": "veronica", "version": "1"}});
        let id = self.next();
        let message = json!({"jsonrpc": "2.0", "id": id, "method": "initialize", "params": params});
        let began = Instant::now();
        let response = self.send(&message, self.limits.connect)?;
        let status = response.status().as_u16();
        if !(200..300).contains(&status) {
            return Err(refused(status));
        }
        let session = response.headers().get("mcp-session-id").and_then(|v| v.to_str().ok()).map(str::to_string);
        let result = answer(response, id, began, self.limits.connect)?;
        self.session = session;
        self.version = Some(result["protocolVersion"].as_str().unwrap_or(PROTOCOL).to_string());
        let ready = self.send(&json!({"jsonrpc": "2.0", "method": "notifications/initialized"}), self.limits.connect)?;
        match ready.status().as_u16() {
            200..=299 => Ok(()),
            status => Err(refused(status)),
        }
    }

    fn next(&mut self) -> u64 {
        self.id += 1;
        self.id
    }

    fn send(&self, message: &Value, limit: Duration) -> Result<ureq::http::Response<ureq::Body>, Error> {
        let mut request = self.agent.post(&self.url).header("Accept", "application/json, text/event-stream").header("Content-Type", "application/json");
        if !self.token.is_empty() {
            request = request.header("Authorization", &format!("Bearer {}", self.token));
        }
        for (name, value) in &self.headers {
            request = request.header(name, value);
        }
        if let Some(session) = &self.session {
            request = request.header("MCP-Session-Id", session);
        }
        if let Some(version) = &self.version {
            request = request.header("MCP-Protocol-Version", version);
        }
        let began = Instant::now();
        // The error of ureq is not shown: it may carry what was sent.
        request.config().timeout_global(Some(limit)).build().send(message.to_string()).map_err(|_| silent(began, limit))
    }

    fn post(&mut self, method: &str, params: Value, limit: Duration) -> Result<Value, Error> {
        let mut again = true;
        loop {
            let id = self.next();
            let began = Instant::now();
            let response = self.send(&json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params}), limit)?;
            match response.status().as_u16() {
                200..=299 => return answer(response, id, began, limit),
                // The server forgot the session: a new one, once.
                404 if again && self.session.is_some() => {
                    again = false;
                    self.initialize()?;
                }
                status => return Err(refused(status)),
            }
        }
    }
}

/// A server of MCP, however it is reached.
pub(crate) trait Mcp {
    fn request(&mut self, method: &str, params: Value, limit: Duration) -> Result<Value, Error>;

    /// What must not reach the model, even if the server writes it.
    fn secrets(&self) -> Vec<String>;

    fn limits(&self) -> Limits {
        Limits::default()
    }

    fn list_tools(&mut self) -> Result<Vec<Tool>, Error> {
        let limit = self.limits().connect;
        let mut pages = || {
            let (mut tools, mut cursor) = (Vec::new(), None::<String>);
            for _ in 0..MAX_PAGES {
                let params = cursor.map_or_else(|| json!({}), |c| json!({"cursor": c}));
                let result = self.request("tools/list", params, limit)?;
                for tool in result["tools"].as_array().into_iter().flatten() {
                    let Some(name) = tool["name"].as_str() else { continue };
                    tools.push(Tool {
                        name: name.into(),
                        description: tool["description"].as_str().unwrap_or_default().into(),
                        schema: tool.get("inputSchema").cloned().unwrap_or_else(|| json!({"type": "object"})),
                        read_only: tool["annotations"]["readOnlyHint"] == true,
                    });
                }
                cursor = result["nextCursor"].as_str().map(str::to_string);
                if cursor.is_none() {
                    return Ok(tools);
                }
            }
            Err(failed("o app mandou páginas demais de ferramentas"))
        };
        pages().map_err(|e| self.clean_error(e))
    }

    /// The text the tool answered; Err also when the tool says it failed.
    fn call_tool(&mut self, name: &str, input: &Value) -> Result<String, Error> {
        let limit = self.limits().call;
        let result = self.request("tools/call", json!({"name": name, "arguments": input}), limit).map_err(|e| self.clean_error(e))?;
        let parts: Vec<&str> = result["content"].as_array().into_iter().flatten().map(|block| {
            let text = if block["type"] == "text" { &block["text"] } else { &block["resource"]["text"] };
            text.as_str().unwrap_or("[imagem omitida]")
        }).collect();
        let text = self.clean(&parts.join("\n"));
        if result["isError"] == true {
            return Err(Error::Failed(text));
        }
        Ok(text)
    }

    fn clean(&self, text: &str) -> String {
        self.secrets().iter().filter(|s| !s.is_empty()).fold(text.to_string(), |text, secret| text.replace(secret, "[omitido]"))
    }

    fn clean_error(&self, error: Error) -> Error {
        match error {
            Error::Failed(why) => Error::Failed(self.clean(&why)),
            other => other,
        }
    }
}

impl Mcp for Client {
    fn request(&mut self, method: &str, params: Value, limit: Duration) -> Result<Value, Error> {
        self.post(method, params, limit)
    }

    fn secrets(&self) -> Vec<String> {
        let mut secrets = vec![self.token.clone()];
        for (_, value) in &self.headers {
            secrets.push(value.clone());
            // The key alone, without `Bearer` or whatever comes before it.
            if let Some((_, key)) = value.split_once(' ') {
                secrets.push(key.trim().to_string());
            }
        }
        secrets
    }

    fn limits(&self) -> Limits {
        self.limits
    }
}

fn refused(status: u16) -> Error {
    match status {
        401 => Error::Unauthorized,
        status => failed(format!("o app respondeu com o erro {status}")),
    }
}

fn silent(began: Instant, limit: Duration) -> Error {
    if began.elapsed() >= limit {
        return failed(format!("o app não respondeu em {} s", limit.as_secs_f32()));
    }
    failed("não deu para falar com o app")
}

/// The result of the request `id`, sent as JSON or as a stream of events.
fn answer(mut response: ureq::http::Response<ureq::Body>, id: u64, began: Instant, limit: Duration) -> Result<Value, Error> {
    let stream = response.headers().get("content-type").and_then(|v| v.to_str().ok()).is_some_and(|t| t.starts_with("text/event-stream"));
    let mut reader = BufReader::new(response.body_mut().as_reader().take(MAX_ANSWER));
    let message = if stream {
        let mut data = String::new();
        loop {
            let mut line = String::new();
            let end = reader.read_line(&mut line).map_err(|_| silent(began, limit))? == 0;
            let line = line.trim_end_matches(['\r', '\n']);
            if let Some(more) = line.strip_prefix("data:") {
                data.push_str(more.strip_prefix(' ').unwrap_or(more));
                data.push('\n');
            } else if line.is_empty() {
                // The stream may stay open after the answer.
                if let Some(message) = serde_json::from_str::<Value>(&data).ok().filter(|m| is_answer(m, id)) {
                    break message;
                }
                data.clear();
            }
            if end {
                return Err(failed("o app encerrou sem responder"));
            }
        }
    } else {
        let mut body = Vec::new();
        reader.read_to_end(&mut body).map_err(|_| silent(began, limit))?;
        serde_json::from_slice::<Value>(&body).ok().filter(|m| is_answer(m, id)).ok_or_else(|| failed("a resposta do app não foi entendida"))?
    };
    if let Some(error) = message.get("error") {
        let why: String = error["message"].as_str().unwrap_or("sem motivo").chars().take(500).collect();
        return Err(failed(format!("o app respondeu: {why}")));
    }
    Ok(message["result"].clone())
}

fn is_answer(message: &Value, id: u64) -> bool {
    message["id"] == id && (message.get("result").is_some() || message.get("error").is_some())
}

#[cfg(test)]
mod tests {
    use std::sync::atomic::{AtomicUsize, Ordering};
    use std::sync::Arc;
    use std::thread;

    use super::*;
    use crate::apps_fake::{reply, Fake, Heard, Reply};

    fn result(heard: &Heard, result: Value) -> Reply {
        reply(200, json!({"jsonrpc": "2.0", "id": heard.json()["id"], "result": result}).to_string()).with("Content-Type", "application/json")
    }

    /// A server that answers the handshake; `rest` answers the others.
    fn server(rest: impl Fn(&Heard) -> Reply + Send + Sync + 'static) -> Fake {
        Fake::start(move |heard, _| match heard.json()["method"].as_str() {
            Some("initialize") => result(heard, json!({"protocolVersion": "2025-11-25"})),
            Some("notifications/initialized") => reply(202, ""),
            _ => rest(heard),
        })
    }

    fn client(fake: &Fake) -> Client {
        Client::connect(&fake.url, "segredo", Limits::default()).map_err(Error::said).unwrap()
    }

    fn text(t: &str) -> Value {
        json!({"content": [{"type": "text", "text": t}]})
    }

    #[test]
    fn inicia_lista_e_chama_em_json() {
        let fake = server(|h| match h.json()["method"].as_str().unwrap() {
            "tools/list" => result(h, json!({"tools": [
                {"name": "ler", "description": "Lê", "inputSchema": {"type": "object", "required": ["a"]}, "annotations": {"readOnlyHint": true}},
                {"name": "apagar", "annotations": {"readOnlyHint": false}},
                {"name": "criar"}]})),
            _ => result(h, text("feito")),
        });
        let mut client = client(&fake);
        let tools = client.list_tools().unwrap();
        let read: Vec<(&str, bool)> = tools.iter().map(|t| (t.name.as_str(), t.read_only)).collect();
        assert_eq!(read, [("ler", true), ("apagar", false), ("criar", false)]);
        assert_eq!(tools[0].description, "Lê");
        assert_eq!(tools[0].schema, json!({"type": "object", "required": ["a"]}));
        assert_eq!(client.call_tool("ler", &json!({"a": 1})).unwrap(), "feito");

        let heard = fake.heard();
        let methods: Vec<String> = heard.iter().map(|h| h.json()["method"].as_str().unwrap().into()).collect();
        assert_eq!(methods, ["initialize", "notifications/initialized", "tools/list", "tools/call"]);
        assert_eq!(heard[0].json()["params"]["protocolVersion"], "2025-11-25");
        assert_eq!(heard[0].header("MCP-Protocol-Version"), "");
        assert_eq!(heard[3].header("MCP-Protocol-Version"), "2025-11-25");
        assert_eq!(heard[3].header("Authorization"), "Bearer segredo");
        assert_eq!(heard[3].header("Accept"), "application/json, text/event-stream");
        assert_eq!(heard[3].json()["params"], json!({"name": "ler", "arguments": {"a": 1}}));
    }

    #[test]
    fn aceita_a_resposta_em_sse() {
        let fake = server(|h| {
            let id = &h.json()["id"];
            let body = format!(": oi\n\nevent: message\ndata: {{\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}}\n\nevent: message\ndata: {{\"jsonrpc\":\"2.0\",\"id\":{id},\ndata: \"result\":{{\"content\":[{{\"type\":\"text\",\"text\":\"por eventos\"}}]}}}}\n\n");
            reply(200, body).with("Content-Type", "text/event-stream")
        });
        assert_eq!(client(&fake).call_tool("ler", &json!({})).unwrap(), "por eventos");
    }

    #[test]
    fn junta_as_paginas_da_lista() {
        let fake = server(|h| match h.json()["params"]["cursor"].as_str() {
            None => result(h, json!({"tools": [{"name": "um"}], "nextCursor": "p2"})),
            Some("p2") => result(h, json!({"tools": [{"name": "dois"}]})),
            Some(_) => reply(500, ""),
        });
        let names: Vec<String> = client(&fake).list_tools().unwrap().into_iter().map(|t| t.name).collect();
        assert_eq!(names, ["um", "dois"]);
    }

    /// The session "s1" is forgotten after the handshake; "s2" is good.
    #[test]
    fn guarda_a_sessao_e_abre_outra_num_404() {
        let opened = Arc::new(AtomicUsize::new(0));
        let fake = Fake::start(move |h, _| match h.json()["method"].as_str().unwrap() {
            "initialize" => {
                let n = opened.fetch_add(1, Ordering::SeqCst) + 1;
                result(h, json!({})).with("MCP-Session-Id", format!("s{n}"))
            }
            "notifications/initialized" => reply(202, ""),
            _ if h.header("MCP-Session-Id") == "s1" => reply(404, ""),
            _ => result(h, text("na sessão nova")),
        });
        assert_eq!(client(&fake).call_tool("ler", &json!({})).unwrap(), "na sessão nova");
        let sessions: Vec<String> = fake.heard().iter().map(|h| h.header("MCP-Session-Id").to_string()).collect();
        assert_eq!(sessions, ["", "s1", "s1", "", "s2", "s2"]);
    }

    #[test]
    fn um_401_e_dito_como_acesso_recusado() {
        let fake = Fake::start(|_, _| reply(401, "token segredo inválido"));
        assert_eq!(Client::connect(&fake.url, "segredo", Limits::default()).err(), Some(Error::Unauthorized));
        let fake = server(|_| reply(401, ""));
        assert_eq!(client(&fake).call_tool("ler", &json!({})), Err(Error::Unauthorized));
    }

    #[test]
    fn passado_o_tempo_a_chamada_falha_com_o_motivo() {
        let fake = server(|h| {
            thread::sleep(Duration::from_millis(1500));
            result(h, text("tarde"))
        });
        let limits = Limits { call: Duration::from_millis(200), ..Limits::default() };
        let mut client = Client::connect(&fake.url, "segredo", limits).map_err(Error::said).unwrap();
        assert_eq!(client.call_tool("ler", &json!({})), Err(Error::Failed("o app não respondeu em 0.2 s".into())));
    }

    #[test]
    fn os_limites_sao_10_s_para_conectar_e_60_s_por_chamada() {
        let limits = Limits::default();
        assert_eq!((limits.connect.as_secs(), limits.call.as_secs()), (10, 60));
    }

    #[test]
    fn nao_segue_redirecionamento() {
        let other = Fake::start(|_, _| reply(200, ""));
        let to = other.url.clone();
        let fake = Fake::start(move |_, _| reply(307, "").with("Location", to.clone()));
        assert_eq!(Client::connect(&fake.url, "segredo", Limits::default()).err(), Some(Error::Failed("o app respondeu com o erro 307".into())));
        assert_eq!(other.heard().len(), 0);
    }

    #[test]
    fn o_que_nao_e_texto_vira_imagem_omitida() {
        let fake = server(|h| result(h, json!({"content": [
            {"type": "text", "text": "antes"},
            {"type": "image", "data": "AAAA", "mimeType": "image/png"},
            {"type": "resource", "resource": {"uri": "x://a", "text": "do recurso"}}]})));
        assert_eq!(client(&fake).call_tool("ler", &json!({})).unwrap(), "antes\n[imagem omitida]\ndo recurso");
    }

    #[test]
    fn a_falha_da_ferramenta_e_do_protocolo_viram_erro_sem_o_token() {
        let fake = server(|h| match h.json()["params"]["name"].as_str().unwrap() {
            "falha" => result(h, json!({"isError": true, "content": [{"type": "text", "text": "sem permissão para segredo"}]})),
            "recusa" => reply(200, json!({"jsonrpc": "2.0", "id": h.json()["id"], "error": {"code": -32602, "message": "argumento ruim: segredo"}}).to_string()),
            "eco" => result(h, text("seu token é segredo")),
            _ => reply(500, "segredo"),
        });
        let mut client = client(&fake);
        let failed = |why: &str| Err(Error::Failed(why.into()));
        assert_eq!(client.call_tool("falha", &json!({})), failed("sem permissão para [omitido]"));
        assert_eq!(client.call_tool("recusa", &json!({})), failed("o app respondeu: argumento ruim: [omitido]"));
        assert_eq!(client.call_tool("quebra", &json!({})), failed("o app respondeu com o erro 500"));
        assert_eq!(client.call_tool("eco", &json!({})).unwrap(), "seu token é [omitido]");
    }

    #[test]
    fn a_lista_espera_o_tempo_de_conectar_e_o_erro_dela_nao_leva_o_token() {
        let slow = server(|h| {
            thread::sleep(Duration::from_millis(1500));
            result(h, json!({"tools": []}))
        });
        let limits = Limits { connect: Duration::from_millis(300), call: Duration::from_secs(5) };
        let mut slowly = Client::connect(&slow.url, "segredo", limits).map_err(Error::said).unwrap();
        assert_eq!(slowly.list_tools().unwrap_err(), Error::Failed("o app não respondeu em 0.3 s".into()));
        let echo = server(|h| reply(200, json!({"jsonrpc": "2.0", "id": h.json()["id"], "error": {"code": 1, "message": "token segredo ruim"}}).to_string()).with("Content-Type", "application/json"));
        let why = client(&echo).list_tools().unwrap_err().said();
        assert!(why.contains("[omitido]") && !why.contains("segredo"), "{why}");
    }

    #[test]
    fn a_chave_sem_o_esquema_do_cabecalho_tambem_e_omitida() {
        let fake = server(|h| result(h, text("veio abc12345 e xyz98765")));
        let headers = vec![("Authorization".to_string(), "Bearer abc12345".to_string()), ("X-Key".to_string(), "Token xyz98765".to_string())];
        let mut client = Client::connect_with(&fake.url, "", headers, Limits::default()).map_err(Error::said).unwrap();
        assert_eq!(client.call_tool("ler", &json!({})).unwrap(), "veio [omitido] e [omitido]");
    }

    #[test]
    fn o_erro_do_inicio_da_sessao_nao_leva_o_token() {
        let echo = Fake::start(|heard, _| reply(200, json!({"jsonrpc": "2.0", "id": heard.json()["id"], "error": {"code": 1, "message": "token segredo ruim"}}).to_string()).with("Content-Type", "application/json"));
        let why = Client::connect(&echo.url, "segredo", Limits::default()).err().unwrap().said();
        assert!(why.contains("[omitido]") && !why.contains("segredo"), "{why}");
    }
}
