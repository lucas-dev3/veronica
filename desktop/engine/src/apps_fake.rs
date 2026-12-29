//! A local server that answers what each test says, and keeps what it heard.
use std::sync::{Arc, Mutex};
use std::thread;

#[derive(Clone, Debug)]
pub struct Heard {
    pub method: String,
    pub path: String,
    pub headers: Vec<(String, String)>,
    pub body: String,
}

impl Heard {
    pub fn header(&self, name: &str) -> &str {
        self.headers.iter().find(|h| h.0.eq_ignore_ascii_case(name)).map(|h| h.1.as_str()).unwrap_or_default()
    }

    pub fn json(&self) -> serde_json::Value {
        serde_json::from_str(&self.body).unwrap_or_default()
    }
}

pub struct Reply {
    pub status: u16,
    pub headers: Vec<(String, String)>,
    pub body: String,
}

pub fn reply(status: u16, body: impl Into<String>) -> Reply {
    Reply { status, headers: Vec::new(), body: body.into() }
}

impl Reply {
    pub fn with(mut self, name: &str, value: impl Into<String>) -> Reply {
        self.headers.push((name.into(), value.into()));
        self
    }
}

pub struct Fake {
    /// "http://127.0.0.1:port"
    pub url: String,
    heard: Arc<Mutex<Vec<Heard>>>,
    http: Arc<tiny_http::Server>,
}

impl Fake {
    pub fn start(answer: impl Fn(&Heard, &str) -> Reply + Send + Sync + 'static) -> Fake {
        let http = Arc::new(tiny_http::Server::http("127.0.0.1:0").unwrap());
        let url = format!("http://{}", http.server_addr().to_ip().unwrap());
        let heard: Arc<Mutex<Vec<Heard>>> = Default::default();
        let (listening, kept, base, answer) = (http.clone(), heard.clone(), url.clone(), Arc::new(answer));
        thread::spawn(move || {
            for mut request in listening.incoming_requests() {
                let (kept, base, answer) = (kept.clone(), base.clone(), answer.clone());
                thread::spawn(move || {
                    let mut body = String::new();
                    let _ = request.as_reader().read_to_string(&mut body);
                    let headers = request.headers().iter().map(|h| (h.field.to_string(), h.value.to_string())).collect();
                    let one = Heard { method: request.method().to_string(), path: request.url().to_string(), headers, body };
                    kept.lock().unwrap().push(one.clone());
                    let reply = answer(&one, &base);
                    let mut response = tiny_http::Response::from_string(reply.body).with_status_code(reply.status);
                    for (name, value) in reply.headers {
                        response.add_header(tiny_http::Header::from_bytes(name, value).unwrap());
                    }
                    let _ = request.respond(response);
                });
            }
        });
        Fake { url, heard, http }
    }

    pub fn heard(&self) -> Vec<Heard> {
        self.heard.lock().unwrap().clone()
    }
}

impl Drop for Fake {
    fn drop(&mut self) {
        self.http.unblock();
    }
}
