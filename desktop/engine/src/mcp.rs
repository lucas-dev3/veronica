//! The MCP server claude calls to run the tools:
//! loopback only, with a token of its own.
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;

use serde_json::{json, Value};

/// Runs one call: the name, the input, and what it says (Err for a failure).
pub type Call = Box<dyn FnMut(&str, &Value) -> Result<String, String> + Send>;

const MAX_BODY: u64 = 4 << 20;

/// It listens until it is dropped.
pub struct Server {
    http: Arc<tiny_http::Server>,
    host: String,
    token: String,
    listed: Arc<AtomicBool>,
}

struct Inside {
    host: String,
    auth: String,
    tools: Vec<(String, String, Value)>,
    listed: Arc<AtomicBool>,
    /// One call at a time.
    call: Mutex<Call>,
}

impl Server {
    /// Whether the program asked for the list of tools.
    pub fn listed(&self) -> bool {
        self.listed.load(Ordering::SeqCst)
    }

    /// Offers `tools` (name, description, input schema).
    pub fn start(tools: Vec<(String, String, Value)>, call: Call) -> Result<Server, String> {
        let said = |e: String| format!("servidor MCP local: {e}");
        let mut raw = [0; 32];
        getrandom::fill(&mut raw).map_err(|e| said(e.to_string()))?;
        let token: String = raw.iter().map(|b| format!("{b:02x}")).collect();
        let http = Arc::new(tiny_http::Server::http("127.0.0.1:0").map_err(|e| said(e.to_string()))?);
        let host = http.server_addr().to_ip().ok_or_else(|| said("sem endereço".into()))?.to_string();
        let listed: Arc<AtomicBool> = Default::default();
        let inside = Arc::new(Inside { host: host.clone(), auth: format!("Bearer {token}"), tools, listed: listed.clone(), call: Mutex::new(call) });
        let listening = http.clone();
        thread::spawn(move || {
            for request in listening.incoming_requests() {
                let inside = inside.clone();
                thread::spawn(move || serve(&inside, request));
            }
        });
        Ok(Server { http, host, token, listed })
    }

    pub fn url(&self) -> String {
        format!("http://{}/mcp", self.host)
    }

    pub fn authorization(&self) -> String {
        format!("Bearer {}", self.token)
    }

    /// The value for claude's --mcp-config.
    pub fn config(&self) -> String {
        json!({"mcpServers": {"veronica": {"timeout": crate::claude::PATIENCE_MS, "type": "http", "url": format!("http://{}/mcp", self.host), "headers": {"Authorization": format!("Bearer {}", self.token)}}}}).to_string()
    }
}

impl Drop for Server {
    fn drop(&mut self) {
        self.http.unblock();
    }
}

fn serve(inside: &Inside, mut request: tiny_http::Request) {
    let header = |r: &tiny_http::Request, name: &'static str| {
        r.headers().iter().find(|h| h.field.equiv(name)).map(|h| h.value.as_str().to_string()).unwrap_or_default()
    };
    let status = |r: tiny_http::Request, code: u16| {
        let _ = r.respond(tiny_http::Response::empty(code));
    };
    if header(&request, "Host") != inside.host {
        return status(request, 403); // DNS rebinding
    }
    if header(&request, "Authorization") != inside.auth {
        return status(request, 401);
    }
    if request.url() != "/mcp" {
        return status(request, 404);
    }
    if *request.method() != tiny_http::Method::Post {
        return status(request, 405);
    }
    let mut body = Vec::new();
    if std::io::Read::read_to_end(&mut std::io::Read::take(request.as_reader(), MAX_BODY + 1), &mut body).is_err() || body.len() as u64 > MAX_BODY {
        return status(request, 413);
    }
    let Ok(message) = serde_json::from_slice::<Value>(&body) else { return status(request, 400) };
    let id = message.get("id").cloned().unwrap_or(Value::Null);
    if id.is_null() {
        return status(request, 202); // a notification
    }
    let params = &message["params"];
    let result = match message["method"].as_str().unwrap_or_default() {
        "initialize" => Some(json!({
            "protocolVersion": params["protocolVersion"].as_str().unwrap_or("2025-11-25"),
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "veronica", "version": "1"},
        })),
        "ping" => Some(json!({})),
        "tools/list" => {
            inside.listed.store(true, Ordering::SeqCst);
            Some(json!({"tools": inside.tools.iter().map(|(name, description, schema)| {
            json!({"name": name, "description": description, "inputSchema": schema, "annotations": {"title": name}})
        }).collect::<Vec<_>>()}))
        }
        "tools/call" => {
            let name = params["name"].as_str().unwrap_or_default();
            let input = if params["arguments"].is_object() { params["arguments"].clone() } else { json!({}) };
            let said = if inside.tools.iter().any(|t| t.0 == name) {
                (inside.call.lock().unwrap_or_else(|e| e.into_inner()))(name, &input)
            } else {
                Err(format!("ferramenta desconhecida: {name}"))
            };
            let (mut text, failed) = match said {
                Ok(text) => (text, false),
                Err(text) => (text, true),
            };
            if text.trim().is_empty() {
                text = "(vazio)".into();
            }
            Some(json!({"content": [{"type": "text", "text": text}], "isError": failed}))
        }
        _ => None,
    };
    let answer = match result {
        Some(result) => json!({"jsonrpc": "2.0", "id": id, "result": result}),
        None => json!({"jsonrpc": "2.0", "id": id, "error": {"code": -32601, "message": "method not found"}}),
    };
    let json_type = tiny_http::Header::from_bytes("Content-Type", "application/json").expect("um cabeçalho fixo");
    let _ = request.respond(tiny_http::Response::from_string(answer.to_string()).with_header(json_type));
}

#[cfg(test)]
mod tests {
    use super::*;

    fn server() -> Server {
        let tools = vec![("eco".to_string(), "repete".to_string(), json!({"type": "object"}))];
        Server::start(tools, Box::new(|name, input| match input["t"].as_str() {
            Some(t) => Ok(format!("{name}: {t}")),
            None => Err("falta t".into()),
        }))
        .unwrap()
    }

    fn post(server: &Server, token: Option<&str>, body: Value) -> (u16, Value) {
        let config: Value = serde_json::from_str(&server.config()).unwrap();
        let entry = &config["mcpServers"]["veronica"];
        let url = entry["url"].as_str().unwrap();
        let auth = token.map_or_else(|| entry["headers"]["Authorization"].as_str().unwrap().to_string(), str::to_string);
        let agent: ureq::Agent = ureq::Agent::config_builder().http_status_as_error(false).build().into();
        let mut r = agent.post(url).header("Authorization", auth).send(body.to_string()).unwrap();
        let status = r.status().as_u16();
        (status, serde_json::from_str(&r.body_mut().read_to_string().unwrap()).unwrap_or(Value::Null))
    }

    fn rpc(server: &Server, method: &str, params: Value) -> Value {
        post(server, None, json!({"jsonrpc": "2.0", "id": 1, "method": method, "params": params})).1
    }

    #[test]
    fn apresenta_lista_e_roda_as_ferramentas() {
        let s = server();
        assert_eq!(rpc(&s, "initialize", json!({"protocolVersion": "x"}))["result"]["serverInfo"]["name"], "veronica");
        assert_eq!(rpc(&s, "tools/list", Value::Null)["result"]["tools"][0]["name"], "eco");
        let ok = rpc(&s, "tools/call", json!({"name": "eco", "arguments": {"t": "oi"}}));
        assert_eq!(ok["result"], json!({"content": [{"type": "text", "text": "eco: oi"}], "isError": false}));
        assert_eq!(rpc(&s, "tools/call", json!({"name": "eco"}))["result"]["isError"], true);
        assert_eq!(rpc(&s, "tools/call", json!({"name": "outra"}))["result"]["isError"], true);
        assert_eq!(rpc(&s, "nada", Value::Null)["error"]["code"], -32601);
        assert_eq!(post(&s, None, json!({"jsonrpc": "2.0", "method": "notifications/initialized"})).0, 202);
    }

    #[test]
    fn sem_o_token_nao_ha_resposta() {
        let s = server();
        assert_eq!(post(&s, Some("Bearer errado"), json!({"id": 1, "method": "ping"})).0, 401);
    }
}
