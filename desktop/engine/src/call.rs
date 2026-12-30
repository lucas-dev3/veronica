//! A call with an agent: what it writes is cut into sentences, cleaned of what
//! is not said aloud, and spoken by ElevenLabs or by Kokoro, on this machine,
//! one sentence after the other. What is said to it may be heard by a service.
use std::fs;
use std::io::Write;
use std::path::Path;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::mpsc::{self, Sender};
use std::sync::Arc;
use std::thread;
use std::time::Duration;

use base64::{engine::general_purpose::STANDARD, Engine as _};
use serde_json::{json, Value};

use crate::session;

pub const ELEVEN: &str = "https://api.elevenlabs.io";
pub const OPENAI: &str = "https://api.openai.com";
const MODEL: &str = "eleven_flash_v2_5";

/// What goes with a message said in a call; it is not saved nor shown.
pub const NOTE: &str = "\n\n[Ligação de voz: a sua resposta a esta mensagem será falada em voz alta. Responda curto, em português falado, sem listas, tabelas nem blocos de código.]";

/// What the app may ask to be said besides the answers.
pub fn cue(name: &str) -> Option<&'static str> {
    match name {
        "hello" => Some("Alô?"),
        "wait" => Some("Hum, deixa eu ver."),
        "screen" => Some("Preciso de uma resposta sua na tela."),
        "bye" => Some("Até mais."),
        _ => None,
    }
}

/// The keys and what was chosen, in veronica's folder, that no agent reads.
#[derive(Default, Clone, serde::Serialize, serde::Deserialize)]
#[serde(default)]
pub struct Config {
    /// Of ElevenLabs.
    pub key: String,
    /// The voice of ElevenLabs.
    pub voice: String,
    pub openai_key: String,
    /// Who speaks: "eleven" (also when empty) or "kokoro".
    pub speaker: String,
    /// The voice of Kokoro.
    pub local_voice: String,
    /// Who hears: "local" (also when empty), "openai" or "eleven".
    pub ears: String,
}

impl Config {
    pub fn local(&self) -> bool {
        self.speaker == "kokoro"
    }

    pub fn hears_here(&self) -> bool {
        !matches!(self.ears.as_str(), "openai" | "eleven")
    }
}

pub fn config(home: &Path) -> Config {
    fs::read(home.join("ligacao.json")).ok().and_then(|bytes| serde_json::from_slice(&bytes).ok()).unwrap_or_default()
}

pub fn save(home: &Path, config: &Config) -> Result<(), String> {
    session::make_dir(home).map_err(|e| e.to_string())?;
    let bytes = serde_json::to_vec(config).map_err(|e| e.to_string())?;
    let at = home.join("ligacao.json");
    session::private().write(true).create(true).truncate(true).open(at).and_then(|mut f| f.write_all(&bytes)).map_err(|e| e.to_string())
}

fn agent() -> ureq::Agent {
    ureq::Agent::config_builder().http_status_as_error(false).timeout_connect(Some(Duration::from_secs(8))).timeout_global(Some(Duration::from_secs(30))).build().into()
}

/// Whether the service answers at all, whatever it answers.
pub fn reaches(url: &str) -> bool {
    agent().get(url).call().is_ok()
}

fn refused(status: u16, body: &str) -> String {
    let why = serde_json::from_str::<Value>(body).ok().and_then(|v| v["detail"]["status"].as_str().map(String::from)).unwrap_or_default();
    match (status, why.as_str()) {
        (_, "quota_exceeded") => "o crédito da ElevenLabs acabou".into(),
        (401 | 403, _) => "a ElevenLabs recusou a chave".into(),
        _ => format!("a ElevenLabs respondeu com o erro {status}"),
    }
}

/// Whether OpenAI takes the key.
pub fn accepts(url: &str, key: &str) -> Result<(), String> {
    let response = agent().get(&format!("{url}/v1/models")).header("authorization", &format!("Bearer {key}")).call().map_err(|_| "não deu para falar com a OpenAI")?;
    match response.status().as_u16() {
        200 => Ok(()),
        401 | 403 => Err("a OpenAI recusou a chave".into()),
        status => Err(format!("a OpenAI respondeu com o erro {status}")),
    }
}

/// The voices of the account, as `{id, name}`.
pub fn voices(url: &str, key: &str) -> Result<Vec<Value>, String> {
    let mut response = agent().get(&format!("{url}/v1/voices")).header("xi-api-key", key).call().map_err(|_| "não deu para falar com a ElevenLabs")?;
    let status = response.status().as_u16();
    let body = response.body_mut().read_to_string().map_err(|e| e.to_string())?;
    if status != 200 {
        return Err(refused(status, &body));
    }
    let listed: Value = serde_json::from_str(&body).map_err(|_| "a ElevenLabs respondeu algo ilegível")?;
    Ok(listed["voices"].as_array().into_iter().flatten().map(|v| json!({"id": v["voice_id"], "name": v["name"]})).collect())
}

/// An MP3 of the text.
pub fn speak(url: &str, config: &Config, text: &str) -> Result<Vec<u8>, String> {
    // It goes in the address: only what an identifier has.
    if config.voice.is_empty() || !config.voice.chars().all(|c| c.is_ascii_alphanumeric()) {
        return Err("escolha uma voz em Configurações, Voz".into());
    }
    let address = format!("{url}/v1/text-to-speech/{}/stream?output_format=mp3_44100_64", config.voice);
    let body = json!({"text": text, "model_id": MODEL, "language_code": "pt"});
    let mut response = agent().post(&address).header("xi-api-key", &config.key).header("content-type", "application/json").send(body.to_string()).map_err(|_| "não deu para falar com a ElevenLabs")?;
    let status = response.status().as_u16();
    if status != 200 {
        return Err(refused(status, &response.body_mut().read_to_string().unwrap_or_default()));
    }
    response.body_mut().read_to_vec().map_err(|e| e.to_string())
}

/// A WAV, in base64, as a service that hears takes it: a form with the file.
pub fn hear(url: &str, config: &Config, data: &str) -> Result<String, String> {
    let wav = STANDARD.decode(data).map_err(|_| "o áudio tem de ser um WAV")?;
    let openai = config.ears == "openai";
    let (name, key) = if openai { ("OpenAI", &config.openai_key) } else { ("ElevenLabs", &config.key) };
    if key.is_empty() {
        return Err(format!("guarde a chave da {name} em Configurações, Voz"));
    }
    let fields: [(&str, &str); 2] = if openai { [("model", "gpt-transcribe"), ("languages[]", "pt")] } else { [("model_id", "scribe_v2"), ("language_code", "pt")] };
    const EDGE: &str = "veronica-5b1f0c9e7a2d4e83";
    let mut body = Vec::new();
    for (field, value) in fields {
        body.extend(format!("--{EDGE}\r\nContent-Disposition: form-data; name=\"{field}\"\r\n\r\n{value}\r\n").into_bytes());
    }
    body.extend(format!("--{EDGE}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"fala.wav\"\r\nContent-Type: audio/wav\r\n\r\n").into_bytes());
    body.extend(wav);
    body.extend(format!("\r\n--{EDGE}--\r\n").into_bytes());
    let request = agent().post(&format!("{url}{}", if openai { "/v1/audio/transcriptions" } else { "/v1/speech-to-text" }));
    let request = if openai { request.header("authorization", &format!("Bearer {key}")) } else { request.header("xi-api-key", key) };
    let mut response = request.header("content-type", &format!("multipart/form-data; boundary={EDGE}")).send(&body[..]).map_err(|_| format!("não deu para falar com a {name}"))?;
    let status = response.status().as_u16();
    let said = response.body_mut().read_to_string().map_err(|e| e.to_string())?;
    if status != 200 {
        return Err(match status {
            401 | 403 => format!("a {name} recusou a chave"),
            _ => format!("a {name} respondeu com o erro {status}"),
        });
    }
    let said: Value = serde_json::from_str(&said).map_err(|_| format!("a {name} respondeu algo ilegível"))?;
    Ok(said["text"].as_str().unwrap_or_default().trim().to_string())
}

/// The sentences of an answer as it is written.
#[derive(Default)]
pub struct Sentences {
    pending: String,
    code: bool,
    table: bool,
}

impl Sentences {
    pub fn feed(&mut self, piece: &str) -> Vec<String> {
        self.pending.push_str(piece);
        let mut said = Vec::new();
        while let Some(end) = self.cut() {
            let segment: String = self.pending.drain(..end).collect();
            self.say(&segment, &mut said);
        }
        said
    }

    /// The end of a text: what is left is said.
    pub fn finish(&mut self) -> Vec<String> {
        let rest = std::mem::take(&mut self.pending);
        let mut said = Vec::new();
        self.say(&rest, &mut said);
        (self.code, self.table) = (false, false);
        said
    }

    /// Where the first segment ends: a line, or a sentence of a line of prose.
    fn cut(&self) -> Option<usize> {
        let line = self.pending.find('\n').map(|at| at + 1);
        let start = self.pending.trim_start_matches([' ', '\t']);
        if self.code || start.starts_with('`') || start.starts_with('|') {
            return line;
        }
        let mut chars = self.pending.char_indices().peekable();
        while let Some((at, c)) = chars.next() {
            if c == '\n' {
                break;
            }
            if matches!(c, '.' | '!' | '?' | '…') && chars.peek().is_some_and(|(_, next)| next.is_whitespace()) {
                return Some(at + c.len_utf8());
            }
        }
        line
    }

    fn say(&mut self, segment: &str, said: &mut Vec<String>) {
        let line = segment.trim();
        if line.starts_with("```") {
            self.code = !self.code;
            if self.code {
                said.push("O código está na tela.".into());
            }
            return;
        }
        if self.code || line.is_empty() {
            return;
        }
        if line.starts_with('|') {
            if !std::mem::replace(&mut self.table, true) {
                said.push("A tabela está na tela.".into());
            }
            return;
        }
        self.table = false;
        let text = plain(line);
        if text.chars().any(char::is_alphabetic) {
            said.push(text);
        }
    }
}

/// A line without its marks: a link is its text, an address is its site.
fn plain(line: &str) -> String {
    let mut text = line.trim_start_matches(['#', '>', ' ']);
    text = text.strip_prefix("- ").or_else(|| text.strip_prefix("* ")).unwrap_or(text);
    let mut unlinked = String::new();
    while let Some((before, after)) = text.split_once("](") {
        let Some((_, rest)) = after.split_once(')') else { break };
        match before.rsplit_once('[') {
            Some((head, label)) => {
                unlinked.push_str(head.strip_suffix('!').unwrap_or(head));
                unlinked.push_str(label);
            }
            None => unlinked.push_str(before),
        }
        text = rest;
    }
    unlinked.push_str(text);
    let words: Vec<String> = unlinked
        .split_whitespace()
        .map(|word| match word.split_once("://") {
            Some((_, rest)) => {
                let site = rest.split(['/', '?', '#', ')']).next().unwrap_or_default().trim_end_matches(['.', ',']);
                let end = if word.ends_with('.') { "." } else { "" };
                format!("{}{end}", site.trim_start_matches("www."))
            }
            None => word.replace(['*', '`', '~'], "").replace("__", ""),
        })
        .filter(|w| !w.is_empty())
        .collect();
    words.join(" ")
}

/// Speaks on a thread of its own, in the order asked. `told` hears each sound.
pub struct Speaker {
    ask: Sender<(u64, String)>,
    /// Moves on when the person speaks over: what waited is not said.
    turn: Arc<AtomicU64>,
}

impl Speaker {
    pub fn start(mut make: impl FnMut(&str) -> Result<Vec<u8>, String> + Send + 'static, told: impl Fn(Value) + Send + 'static) -> Speaker {
        let (ask, asked) = mpsc::channel::<(u64, String)>();
        let turn: Arc<AtomicU64> = Default::default();
        let now = turn.clone();
        thread::spawn(move || {
            // Refused once, it would be refused again: the call goes on in text.
            let mut broken = false;
            for (turn, text) in asked {
                if broken || turn != now.load(Ordering::SeqCst) {
                    continue;
                }
                match make(&text) {
                    Ok(audio) if turn == now.load(Ordering::SeqCst) => told(json!({"turn": turn, "text": text, "audio": STANDARD.encode(audio)})),
                    Ok(_) => {}
                    Err(why) => {
                        broken = true;
                        told(json!({ "error": why }));
                    }
                }
            }
        });
        Speaker { ask, turn }
    }

    pub fn say(&self, text: String) {
        let _ = self.ask.send((self.turn.load(Ordering::SeqCst), text));
    }

    /// Lets go of what waits; says from which turn what is heard counts.
    pub fn hush(&self) -> u64 {
        self.turn.fetch_add(1, Ordering::SeqCst) + 1
    }
}

/// Where the service of the agent's account answers; none for one not known.
pub fn host(kind: &str) -> Option<&'static str> {
    match kind {
        "claude-code" => Some("https://api.anthropic.com"),
        "codex" => Some("https://chatgpt.com"),
        "gemini" => Some("https://generativelanguage.googleapis.com"),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn all(pieces: &[&str]) -> Vec<String> {
        let mut s = Sentences::default();
        let mut said: Vec<String> = pieces.iter().flat_map(|p| s.feed(p)).collect();
        said.extend(s.finish());
        said
    }

    #[test]
    fn uma_frase_sai_assim_que_termina() {
        let mut s = Sentences::default();
        assert!(s.feed("Vou olhar").is_empty());
        assert_eq!(s.feed(" agora. São 3.5 "), ["Vou olhar agora."]);
        assert_eq!(s.finish(), ["São 3.5"]);
    }

    #[test]
    fn marcacao_codigo_tabela_e_endereco_nao_sao_soletrados() {
        assert_eq!(all(&["## Resumo\n- **Feito**: veja [o guia](https://a.com/x).\n"]), ["Resumo", "Feito: veja o guia."]);
        assert_eq!(all(&["Rode:\n``", "`sh\nls. -a\n```\nPronto."]), ["Rode:", "O código está na tela.", "Pronto."]);
        assert_eq!(all(&["| a | b. c |\n|---|---|\n| 1 | 2 |\nFim."]), ["A tabela está na tela.", "Fim."]);
        assert_eq!(all(&["Está em https://www.exemplo.com/pagina?x=1."]), ["Está em exemplo.com."]);
    }
}
