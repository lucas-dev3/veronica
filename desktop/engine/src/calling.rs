//! The call of the app with an agent: what is said goes as a message, and the
//! answer to it is spoken as it is written.
use super::*;

use base64::{engine::general_purpose::STANDARD, Engine as _};

use crate::agents::BUILTIN;
use crate::call::{self, Sentences, Sound, Speaker};
use crate::mouth::{self, Mouth};
use crate::voice::Voice;

pub(super) struct Call {
    path: String,
    speaker: Speaker,
    sentences: Sentences,
    /// The turn that runs answers what was said in the call.
    answering: bool,
    /// The agent waits for an answer on the screen.
    waiting: bool,
}

impl Call {
    fn say(&self, sentences: Vec<String>) {
        sentences.into_iter().for_each(|s| self.speaker.say(&self.path, s));
    }
}

/// Who speaks with which voice, in one call or one sample. Used on the thread
/// that speaks: choosing a voice may ask the service.
struct Casting {
    home: PathBuf,
    voice: Voice,
    config: call::Config,
    mouth: Mouth,
    /// The voice of each one that spoke; empty, the one of the settings.
    cast: HashMap<String, String>,
}

impl Casting {
    fn new(home: PathBuf, voice: &Voice, config: call::Config) -> Casting {
        Casting { home, voice: voice.clone(), config, mouth: Mouth::new(voice.clone()), cast: HashMap::new() }
    }

    fn speak(&mut self, who: &str, text: &str) -> Result<Sound, String> {
        let mut notice = None;
        if !self.cast.contains_key(who) {
            let (id, why) = self.own(who);
            notice = why;
            self.cast.insert(who.into(), id);
        }
        let id = self.cast[who].clone();
        match self.with(&id, text) {
            Err(why) if why == call::NO_VOICE && !id.is_empty() => {
                self.cast.insert(who.into(), String::new());
                Ok((self.with("", text)?, Some(gone(&why))))
            }
            done => Ok((done?, notice)),
        }
    }

    fn with(&mut self, id: &str, text: &str) -> Result<Vec<u8>, String> {
        let mut config = self.config.clone();
        if config.local() {
            let id = if id.is_empty() { &config.local_voice } else { id };
            return self.mouth.speak(id, text);
        }
        if !id.is_empty() {
            config.voice = id.into();
        }
        call::speak(&self.home, &self.voice.eleven, &config, text)
    }

    /// The voice of an agent: the one it has, or one of its gender, which it
    /// keeps from now on. Veronica's is female. Empty, the one of the
    /// settings, and why when the one it had is gone.
    fn own(&mut self, who: &str) -> (String, Option<String>) {
        let local = self.config.local();
        let all = agents::load(&self.home, &accounts::load(&self.home)).agents;
        let kept = |a: &agents::Definition| if local { a.voz_local.clone() } else { a.voz.clone() };
        let veronica = if local { &self.config.veronica_local } else { &self.config.veronica_voice };
        let (gender, chosen) = match all.iter().find(|a| a.path == who) {
            _ if who == BUILTIN => ("f".to_string(), veronica.clone()),
            Some(agent) => (agent.voz_genero.clone(), kept(agent)),
            None => return Default::default(),
        };
        if !chosen.is_empty() {
            if local && !mouth::VOICES.iter().any(|(name, _)| *name == chosen) {
                return (String::new(), Some(gone("a voz escolhida não existe mais no Kokoro")));
            }
            return (chosen, None);
        }
        if gender.is_empty() {
            return Default::default();
        }
        let voices = match local {
            true => call::local_voices(),
            false => {
                // A login cannot list the account's: those everyone has.
                let auth = if self.config.key.is_empty() { call::Auth::Public } else { call::Auth::Key(&self.config.key) };
                call::voices(&self.voice.eleven, auth).unwrap_or_default()
            }
        };
        let mut used: Vec<String> = all.iter().filter(|a| a.path != who && a.path != BUILTIN).map(kept).collect();
        used.push(veronica.clone());
        let Some(id) = call::pick(&gender, &voices, &used) else { return Default::default() };
        // Not kept, it is only picked again.
        let _ = self.keep(who, &id);
        (id, None)
    }

    fn keep(&mut self, who: &str, id: &str) -> Result<(), String> {
        let local = self.config.local();
        if who == BUILTIN {
            let mut config = call::config(&self.home);
            if local {
                (config.veronica_local, self.config.veronica_local) = (id.into(), id.into());
            } else {
                (config.veronica_voice, self.config.veronica_voice) = (id.into(), id.into());
            }
            return call::save(&self.home, &config);
        }
        let db = crate::db::open(&self.home)?;
        let mut saved = agents::saved(&db, who)?;
        saved.insert(if local { "voz_local" } else { "voz" }.into(), id.into());
        agents::save(&db, who, &saved)
    }
}

fn gone(why: &str) -> String {
    format!("{why}: a ligação usa a voz de Configurações, Voz")
}

impl Server {
    pub(super) fn on_call(&mut self, method: &str, params: &Value) -> Result<Option<Value>, String> {
        let text = |k: &str| params[k].as_str().unwrap_or_default();
        match method {
            "call.status" => {
                let config = call::config(&self.home);
                let speaker = if config.local() { "kokoro" } else { "eleven" };
                let ears = if config.hears_here() { "local" } else { config.ears.as_str() };
                let login = apps::elevenlabs_logged(&self.home);
                let chosen = if login && config.voice.is_empty() { call::DEFAULT_VOICE } else { config.voice.as_str() };
                Ok(Some(json!({
                    "speaker": speaker, "ears": ears, "login": login,
                    "key": !config.key.is_empty(), "openaiKey": !config.openai_key.is_empty(),
                    "voice": chosen, "localVoice": config.local_voice,
                    "veronicaVoice": config.veronica_voice, "veronicaLocalVoice": config.veronica_local,
                    "installed": mouth::installed(&self.tools.voice), "size": mouth::size(),
                    "installing": self.jobs.contains_key("call install"), "error": self.unheard,
                })))
            }
            "call.choose" => {
                let mut config = call::config(&self.home);
                let value = text("value").to_string();
                match text("field") {
                    "speaker" => config.speaker = value,
                    "ears" => config.ears = value,
                    "voice" => config.voice = value,
                    "localVoice" => config.local_voice = value,
                    "veronicaVoice" => config.veronica_voice = value,
                    "veronicaLocalVoice" => config.veronica_local = value,
                    other => return Err(format!("não há o que escolher em {other}")),
                }
                call::save(&self.home, &config).map(|()| None)
            }
            // What hears here is loaded while it rings.
            "call.prepare" => {
                if !call::config(&self.home).hears_here() {
                    return Ok(Some(json!({"ok": true})));
                }
                self.tools.voice.prepare();
                let ok = self.tools.voice.status()["models"].as_array().is_some_and(|m| m.iter().any(|m| m["downloaded"] == true));
                Ok(Some(json!({ "ok": ok })))
            }
            "call.remove" => mouth::remove(&self.tools.voice).map(|()| None),
            "call.cancel" => {
                if let Some((control, _)) = self.jobs.get("call install") {
                    control.stop();
                }
                Ok(None)
            }
            "call.start" => {
                let path = text("path").to_string();
                self.known(&path)?;
                let config = call::config(&self.home);
                if !self.can_speak(&config) {
                    return Err("escolha a voz em Configurações, Voz".into());
                }
                let (back, of) = (self.back.clone(), path.clone());
                let mut casting = Casting::new(self.home.clone(), &self.tools.voice, config);
                let speaker = Speaker::start(move |who, text| casting.speak(who, text), move |mut said| {
                    said["type"] = "call".into();
                    said["path"] = of.clone().into();
                    let _ = back.send(Event::Say(said));
                });
                speaker.say(&path, call::cue("hello").unwrap_or_default().into());
                self.call = Some(Call { path, speaker, sentences: Default::default(), answering: false, waiting: false });
                Ok(None)
            }
            "call.say" => {
                let path = self.call.as_ref().ok_or("não há ligação")?.path.clone();
                let said = text("text").trim().to_string();
                if said.is_empty() {
                    return Err("a mensagem está vazia".into());
                }
                let chat = self.chat(&path);
                // Nothing said answers, approves or throws away what waits.
                if chat.permit.is_some() || chat.question.is_some() {
                    return Err("o agente espera uma resposta na tela".into());
                }
                chat.voiced.lock().unwrap_or_else(|e| e.into_inner()).push(said.clone());
                self.talk("send", &json!({"path": path, "text": said}))
            }
            "call.cue" => {
                if let (Some(on), Some(cue)) = (&self.call, call::cue(text("cue"))) {
                    on.speaker.say(&on.path, cue.into());
                }
                Ok(None)
            }
            // The person speaks over: what was to be said of this answer is not.
            "call.hush" => {
                let Some(on) = &mut self.call else { return Ok(None) };
                on.answering = false;
                on.sentences = Default::default();
                Ok(Some(json!({"turn": on.speaker.hush()})))
            }
            "call.end" => {
                if let Some(on) = self.call.take() {
                    on.speaker.hush();
                }
                Ok(None)
            }
            _ => Err(format!("método desconhecido: {method}")),
        }
    }

    fn can_speak(&self, config: &call::Config) -> bool {
        match config.local() {
            true => mouth::installed(&self.tools.voice),
            false => apps::elevenlabs_logged(&self.home) || (!config.key.is_empty() && !config.voice.is_empty()),
        }
    }

    /// How the call is set up, with the voices there are to choose.
    pub(super) fn report_call(&mut self, answer: std::sync::mpsc::Sender<Result<String, String>>) {
        let status = self.on_call("call.status", &Value::Null);
        let (config, url) = (call::config(&self.home), self.tools.voice.eleven.clone());
        let login = apps::elevenlabs_logged(&self.home);
        thread::spawn(move || {
            let _ = answer.send(status.map(|status| {
                let mut status = status.unwrap_or_default();
                let auth = match (config.key.is_empty(), login) {
                    (false, _) => Some(call::Auth::Key(&config.key)),
                    (true, true) => Some(call::Auth::Public),
                    (true, false) => None,
                };
                if let Some(auth) = auth {
                    match call::voices(&url, auth) {
                        Ok(voices) => status["voices"] = json!(voices),
                        Err(why) => status["voicesError"] = why.into(),
                    }
                }
                status.to_string()
            }));
        });
    }

    /// What may go to the network or take long, on a thread of its own.
    pub(super) fn start_call(&mut self, id: u64, method: &str, params: &Value) -> Result<(), String> {
        let text = |k: &str| params[k].as_str().unwrap_or_default().to_string();
        let mut config = call::config(&self.home);
        let ready = self.can_speak(&config);
        let (voice, home, back) = (self.tools.voice.clone(), self.home.clone(), self.back.clone());
        let agent_host = voice.probe.then(|| self.host_of(&text("path"))).flatten();
        let (key, service, chosen, data, path) = (text("key"), text("service"), text("voice"), text("data"), text("path"));
        let method = method.to_string();
        // One download at a time; the rest, any number.
        let job = if method == "call.install" { "call install".into() } else { format!("call {id}") };
        if self.jobs.contains_key(&job) {
            return Err("isso já está em andamento".into());
        }
        let (control, done) = (Control::default(), job.clone());
        let held = control.clone();
        let thread = thread::spawn(move || {
            let result = match method.as_str() {
                "call.check" => {
                    let speaks = config.local() || call::reaches(&voice.eleven);
                    let hears = match config.ears.as_str() {
                        "openai" => call::reaches(&voice.openai),
                        "eleven" => call::reaches(&voice.eleven),
                        _ => true,
                    };
                    let online = speaks && hears && agent_host.is_none_or(call::reaches);
                    Ok(Some(json!({"online": online, "ready": ready})))
                }
                // Kept only when the service takes it; empty, it is forgotten.
                "call.key" => {
                    let key = key.trim().to_string();
                    let openai = service == "openai";
                    let checked = match (key.is_empty(), openai) {
                        (true, _) => Ok(Vec::new()),
                        (false, true) => call::accepts(&voice.openai, &key).map(|()| Vec::new()),
                        (false, false) => call::voices(&voice.eleven, call::Auth::Key(&key)),
                    };
                    checked.and_then(|voices| {
                        if openai {
                            config.openai_key = key;
                        } else {
                            config.key = key;
                            if config.voice.is_empty() {
                                config.voice = voices.first().and_then(|v| v["id"].as_str()).unwrap_or_default().into();
                            }
                        }
                        call::save(&home, &config)?;
                        Ok(Some(json!({ "voices": voices })))
                    })
                }
                "call.voices" => {
                    // A login cannot list the account's: those everyone has.
                    let auth = if config.key.is_empty() && apps::elevenlabs_logged(&home) { call::Auth::Public } else { call::Auth::Key(&config.key) };
                    call::voices(&voice.eleven, auth).map(|voices| Some(json!({ "voices": voices })))
                }
                "call.sample" => {
                    // A voice asked for, else the one of the agent asked for,
                    // else the one of the settings.
                    let who = if chosen.is_empty() { path.as_str() } else { "" };
                    if !chosen.is_empty() {
                        match config.local() {
                            true => config.local_voice = chosen,
                            false => config.voice = chosen,
                        }
                    }
                    Casting::new(home.clone(), &voice, config).speak(who, "Oi! É assim que eu vou soar na nossa ligação.").map(|(audio, notice)| {
                        let mut said = json!({"audio": STANDARD.encode(audio)});
                        if let Some(notice) = notice {
                            said["notice"] = notice.into();
                        }
                        Some(said)
                    })
                }
                "call.hear" => {
                    let said = match config.ears.as_str() {
                        "openai" => call::hear(&voice.openai, &config, &data),
                        "eleven" => call::hear(&voice.eleven, &config, &data),
                        _ => voice.transcribe(&data, &held),
                    };
                    said.map(|text| Some(json!({ "text": text })))
                }
                "call.install" => mouth::install(&voice, &held, |percent| {
                    let _ = back.send(Event::Say(json!({"type": "voice", "model": "kokoro", "percent": percent})));
                })
                .map(|()| None),
                _ => Err(format!("método desconhecido: {method}")),
            };
            let _ = back.send(Event::Done { id, job: done, result });
        });
        self.jobs.insert(job, (control, thread));
        Ok(())
    }

    fn host_of(&self, path: &str) -> Option<&'static str> {
        let all = accounts::load(&self.home);
        let agent = agents::load(&self.home, &all).agents.into_iter().find(|a| a.path == path)?;
        call::host(&accounts::of_agent(&all, &agent.backend, &agent.provider)?.kind)
    }

    pub(super) fn hear_call(&mut self, path: &str, report: &Report) {
        let Some(on) = self.call.as_mut().filter(|c| c.path == path) else { return };
        match report {
            Report::Spoken => {
                on.answering = true;
                on.sentences = Default::default();
            }
            Report::Text(piece) if on.answering => {
                let ready = on.sentences.feed(piece);
                on.say(ready);
            }
            // A text ends where a tool is called or its message is complete.
            Report::Tool(Some(_)) => {
                let rest = on.sentences.finish();
                on.say(rest);
            }
            Report::Message(m) if m.role == "assistant" => {
                let rest = on.sentences.finish();
                on.say(rest);
            }
            Report::End(..) => {
                let rest = on.sentences.finish();
                on.say(rest);
                if std::mem::take(&mut on.answering) {
                    let done = json!({"type": "call", "path": path, "done": true});
                    self.write(&done);
                }
            }
            _ => {}
        }
    }

    /// What is answered on the screen during the call is part of it.
    pub(super) fn answered_in_call(&mut self, path: &str, text: &str) {
        if self.call.as_ref().is_some_and(|c| c.path == path) {
            self.chat(path).voiced.lock().unwrap_or_else(|e| e.into_inner()).push(text.into());
        }
    }

    /// Tells the call when the agent starts or stops waiting on the screen.
    pub(super) fn call_watch(&mut self) {
        let Some(on) = &mut self.call else { return };
        let chat = self.chats.get(&on.path);
        let waiting = chat.is_some_and(|c| c.permit.is_some() || c.question.is_some());
        // Dismissed, nothing goes on and there is nothing to wait for.
        let working = chat.is_some_and(Live::working);
        if waiting == on.waiting {
            return;
        }
        on.waiting = waiting;
        let said = json!({"type": "call", "path": on.path, "waiting": waiting, "working": working});
        self.write(&said);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn voz_01_no_kokoro_o_genero_escolhe_e_a_voz_que_sumiu_cai_na_geral() {
        let home = std::env::temp_dir().join(format!("veronica-casting-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&home);
        for (name, sent) in [("ana", json!({"vozGenero": "m"})), ("bia", json!({"vozGenero": "m"})), ("caio", json!({"vozLocal": "pf_antiga"})), ("dora", json!({}))] {
            let mut agent = sent;
            (agent["name"], agent["instructions"]) = (name.into(), "i".into());
            crate::edit::create(&home, &json!({ "agent": agent })).unwrap();
        }
        let config = call::Config { speaker: "kokoro".into(), ..Default::default() };
        let mut casting = Casting::new(home.clone(), &Voice::default(), config);
        assert_eq!(casting.own("ana"), ("pm_alex".into(), None));
        // Kept: the next of the gender gets the other one.
        assert_eq!(casting.own("bia"), ("pm_santa".into(), None));
        assert_eq!(casting.own("ana"), ("pm_alex".into(), None));
        assert_eq!(casting.own(BUILTIN), ("pf_dora".into(), None));
        assert_eq!(call::config(&home).veronica_local, "pf_dora");
        assert_eq!(casting.own("caio"), (String::new(), Some("a voz escolhida não existe mais no Kokoro: a ligação usa a voz de Configurações, Voz".into())));
        assert_eq!(casting.own("dora"), (String::new(), None));
        let _ = std::fs::remove_dir_all(home);
    }
}
