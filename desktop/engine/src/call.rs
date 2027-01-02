//! A call with an agent: what it writes is cut into sentences, cleaned of what
//! is not said aloud, and spoken by ElevenLabs or by Kokoro, on this machine,
//! one sentence after the other. What is said to it may be heard by a service.
use std::fs;
use std::io::Write;
use std::path::Path;
use std::sync::atomic::{AtomicU64, AtomicUsize, Ordering};
use std::sync::mpsc::{self, Sender};
use std::sync::{Arc, LazyLock, Mutex};
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use base64::{engine::general_purpose::STANDARD, Engine as _};
use serde_json::{json, Value};

use crate::{apps, session};

pub const ELEVEN: &str = "https://api.elevenlabs.io";
pub const OPENAI: &str = "https://api.openai.com";
const MODEL: &str = "eleven_flash_v2_5";
/// Told when the voice asked for is not of the service.
pub const NO_VOICE: &str = "a voz escolhida não existe mais na ElevenLabs";

/// What goes with a message said in a call; it is not saved nor shown.
pub const NOTE: &str = "\n\n[Ligação de voz: a sua resposta a esta mensagem será falada em voz alta. Responda curto, em português falado, sem listas, tabelas nem blocos de código.]";

const GREETINGS: [&str; 6] = ["Alô?", "Oi, pode falar.", "Opa, tudo bem?", "Oi, estou ouvindo.", "E aí, no que posso ajudar?", "Pronto, pode dizer."];

/// How the call is answered: never twice in a row the same.
pub fn greeting() -> &'static str {
    // Starts by the clock, so that opening the app does not bring back the first.
    static NEXT: LazyLock<AtomicUsize> = LazyLock::new(|| AtomicUsize::new(SystemTime::now().duration_since(UNIX_EPOCH).map_or(0, |d| d.as_secs() as usize)));
    GREETINGS[NEXT.fetch_add(1, Ordering::Relaxed) % GREETINGS.len()]
}

/// What the app may ask to be said besides the answers.
pub fn cue(name: &str) -> Option<&'static str> {
    match name {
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
    /// The voice of Veronica, who has no definition to keep it: of ElevenLabs
    /// and of Kokoro.
    pub veronica_voice: String,
    pub veronica_local: String,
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

/// Reads what is kept, changes it and writes it back, one at a time: the
/// screen, the check of a key and the voice of a call write it.
pub fn change(home: &Path, edit: impl FnOnce(&mut Config)) -> Result<Config, String> {
    static CHANGING: Mutex<()> = Mutex::new(());
    let _held = CHANGING.lock().unwrap_or_else(|e| e.into_inner());
    let mut kept = config(home);
    edit(&mut kept);
    save(home, &kept).map(|()| kept)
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
    let detail = serde_json::from_str::<Value>(body).map(|v| v["detail"].clone()).unwrap_or_default();
    if [&detail["status"], &detail["code"]].iter().any(|said| *said == "voice_not_found") {
        return NO_VOICE.into();
    }
    match (status, detail["status"].as_str().unwrap_or_default()) {
        (_, "quota_exceeded") => "o crédito da ElevenLabs acabou".into(),
        (_, "missing_permissions") => "a chave não tem permissão: na ElevenLabs, edite a chave e libere Voices (Read) e Text to Speech".into(),
        (_, "invalid_api_key") => "a ElevenLabs não reconhece essa chave: cole a chave inteira, que começa com sk_, e não o nome nem o ID dela".into(),
        (401 | 403, _) => match detail["message"].as_str() {
            Some(why) => format!("a ElevenLabs recusou a chave: {why}"),
            None => "a ElevenLabs recusou a chave".into(),
        },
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

/// How a request to ElevenLabs says who asks.
#[derive(Clone, Copy)]
pub enum Auth<'a> {
    Key(&'a str),
    /// Of the login of the app of ElevenLabs.
    Login(&'a str),
    /// Nobody: enough for the voices everyone has.
    Public,
}

/// The voice that speaks when none was chosen and there is a login: one of
/// those everyone has.
pub const DEFAULT_VOICE: &str = "EXAVITQu4vr4xnSDxMaL";

/// The voices as `{id, name}`, and `gender`, "f" or "m", of those labelled.
fn listed(said: &Value) -> Vec<Value> {
    said["voices"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|v| {
            let mut voice = json!({"id": v["voice_id"], "name": v["name"]});
            match v["labels"]["gender"].as_str() {
                Some("female") => voice["gender"] = "f".into(),
                Some("male") => voice["gender"] = "m".into(),
                _ => {}
            }
            voice
        })
        .collect()
}

/// The voices of Kokoro: the second letter of the name is the gender.
pub fn local_voices() -> Vec<Value> {
    crate::mouth::VOICES.iter().map(|(name, _)| json!({"id": name, "gender": &name[1..2]})).collect()
}

/// The voice of the gender that the fewest of `used` have; of those equal, the
/// first of the list. None when no voice is of the gender.
pub fn pick(gender: &str, voices: &[Value], used: &[String]) -> Option<String> {
    let of_it = voices.iter().filter(|v| v["gender"] == gender).filter_map(|v| v["id"].as_str());
    of_it.min_by_key(|id| used.iter().filter(|u| u == id).count()).map(String::from)
}

pub fn voices(url: &str, auth: Auth) -> Result<Vec<Value>, String> {
    let request = agent().get(&format!("{url}/v1/voices"));
    let request = match auth {
        Auth::Key(key) => request.header("xi-api-key", key),
        Auth::Login(token) => request.header("authorization", &format!("Bearer {token}")),
        Auth::Public => request,
    };
    let mut response = request.call().map_err(|_| "não deu para falar com a ElevenLabs")?;
    let status = response.status().as_u16();
    let body = response.body_mut().read_to_string().map_err(|e| e.to_string())?;
    if status != 200 {
        return Err(refused(status, &body));
    }
    let said: Value = serde_json::from_str(&body).map_err(|_| "a ElevenLabs respondeu algo ilegível")?;
    Ok(listed(&said))
}

/// An MP3 of the text; the status of a refusal comes with what it says.
fn said_by(url: &str, auth: Auth, voice: &str, text: &str) -> Result<Vec<u8>, (u16, String)> {
    // It goes in the address: only what an identifier has.
    if voice.is_empty() || !voice.chars().all(|c| c.is_ascii_alphanumeric()) {
        return Err((0, "escolha uma voz em Configurações, Voz".into()));
    }
    let address = format!("{url}/v1/text-to-speech/{voice}/stream?output_format=mp3_44100_64");
    let request = agent().post(&address).header("content-type", "application/json");
    let request = match auth {
        Auth::Key(key) => request.header("xi-api-key", key),
        Auth::Login(token) => request.header("authorization", &format!("Bearer {token}")),
        Auth::Public => request,
    };
    let body = json!({"text": text, "model_id": MODEL, "language_code": "pt"});
    let mut response = request.send(body.to_string()).map_err(|_| (0, "não deu para falar com a ElevenLabs".to_string()))?;
    let status = response.status().as_u16();
    if status != 200 {
        return Err((status, refused(status, &response.body_mut().read_to_string().unwrap_or_default())));
    }
    response.body_mut().read_to_vec().map_err(|e| (0, e.to_string()))
}

/// Speaks with the login, renewed once if refused; with the key when there is
/// no login or it does not speak.
pub fn speak(home: &Path, url: &str, config: &Config, text: &str) -> Result<Vec<u8>, String> {
    let voice = if config.voice.is_empty() { DEFAULT_VOICE } else { &config.voice };
    let by_key = || said_by(url, Auth::Key(&config.key), &config.voice, text).map_err(|e| e.1);
    let Some(token) = apps::elevenlabs_token(home, None) else { return by_key() };
    let done = token.and_then(|token| match said_by(url, Auth::Login(&token), voice, text) {
        Err((401, _)) => {
            let renewed = apps::elevenlabs_token(home, Some(&token)).unwrap_or_else(|| Err("o login da ElevenLabs saiu".into()))?;
            said_by(url, Auth::Login(&renewed), voice, text).map_err(|e| e.1)
        }
        done => done.map_err(|e| e.1),
    });
    match done {
        Err(_) if !config.key.is_empty() && !config.voice.is_empty() => by_key(),
        done => done,
    }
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

/// A sound, and why it is not of the voice it should be, when it is not.
pub type Sound = (Vec<u8>, Option<String>);

/// Speaks on a thread of its own, in the order asked. `told` hears each sound.
pub struct Speaker {
    ask: Sender<(u64, String, String)>,
    /// Moves on when the person speaks over: what waited is not said.
    turn: Arc<AtomicU64>,
}

impl Speaker {
    /// `make` is given who says each sentence, and the sentence.
    pub fn start(mut make: impl FnMut(&str, &str) -> Result<Sound, String> + Send + 'static, told: impl Fn(Value) + Send + 'static) -> Speaker {
        let (ask, asked) = mpsc::channel::<(u64, String, String)>();
        let turn: Arc<AtomicU64> = Default::default();
        let now = turn.clone();
        thread::spawn(move || {
            // Refused once, it would be refused again: the call goes on in text.
            let mut broken = false;
            for (turn, who, text) in asked {
                if broken || turn != now.load(Ordering::SeqCst) {
                    continue;
                }
                match make(&who, &text) {
                    Ok((audio, notice)) => {
                        let mut said = if turn == now.load(Ordering::SeqCst) { json!({"turn": turn, "text": text, "audio": STANDARD.encode(audio)}) } else { json!({}) };
                        if let Some(notice) = notice {
                            said["notice"] = notice.into();
                        }
                        if said != json!({}) {
                            said["who"] = who.into();
                            told(said);
                        }
                    }
                    Err(why) => {
                        broken = true;
                        told(json!({ "error": why }));
                    }
                }
            }
        });
        Speaker { ask, turn }
    }

    pub fn say(&self, who: &str, text: String) {
        let _ = self.ask.send((self.turn.load(Ordering::SeqCst), who.into(), text));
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
    fn a_recusa_da_elevenlabs_diz_o_motivo() {
        let body = |status: &str| format!(r#"{{"detail":{{"status":"{status}","message":"m"}}}}"#);
        assert!(refused(401, &body("missing_permissions")).contains("Voices (Read) e Text to Speech"));
        assert!(refused(401, &body("invalid_api_key")).contains("sk_"));
        assert_eq!(refused(401, &body("quota_exceeded")), "o crédito da ElevenLabs acabou");
        // A reason not known is told as it came.
        assert_eq!(refused(403, &body("outro")), "a ElevenLabs recusou a chave: m");
        assert_eq!(refused(401, "{}"), "a ElevenLabs recusou a chave");
    }

    #[test]
    fn voz_01_a_lista_traz_o_genero_de_quem_tem_rotulo() {
        let said = json!({"voices": [
            {"voice_id": "a", "name": "Ana", "labels": {"gender": "female"}},
            {"voice_id": "b", "name": "Beto", "labels": {"gender": "male"}},
            {"voice_id": "c", "name": "Cris", "labels": {"gender": "neutral"}},
            {"voice_id": "d", "name": "Davi"},
        ]});
        assert_eq!(json!(listed(&said)), json!([{"id": "a", "name": "Ana", "gender": "f"}, {"id": "b", "name": "Beto", "gender": "m"}, {"id": "c", "name": "Cris"}, {"id": "d", "name": "Davi"}]));
        assert_eq!(json!(local_voices()), json!([{"id": "pf_dora", "gender": "f"}, {"id": "pm_alex", "gender": "m"}, {"id": "pm_santa", "gender": "m"}]));
    }

    #[test]
    fn voz_01_escolhe_a_voz_do_genero_menos_usada_e_repete_quando_acabam() {
        let voices = local_voices();
        let used = |names: &[&str]| names.iter().map(|n| n.to_string()).collect::<Vec<_>>();
        let of = |gender: &str, taken: &[&str]| pick(gender, &voices, &used(taken));
        // Equal, the first of the list, always the same.
        assert_eq!(of("m", &[]).as_deref(), Some("pm_alex"));
        assert_eq!(of("m", &["pm_alex"]).as_deref(), Some("pm_santa"));
        assert_eq!(of("m", &["pm_alex", "pm_santa"]).as_deref(), Some("pm_alex"));
        assert_eq!(of("m", &["pm_alex", "pm_alex", "pm_santa"]).as_deref(), Some("pm_santa"));
        assert_eq!(of("f", &["pf_dora", "pf_dora"]).as_deref(), Some("pf_dora"));
        // No gender said, or none of it: nothing is picked.
        assert_eq!(of("", &[]), None);
        assert_eq!(pick("f", &[json!({"id": "x"})], &[]), None);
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
