//! The call of the app with an agent or a group: what is said goes as a
//! message, and the answers to it are spoken as they are written, one of those
//! who answer at a time.
use super::*;

use base64::{engine::general_purpose::STANDARD, Engine as _};

use crate::agents::BUILTIN;
use crate::call::{self, Sentences, Sound, Speaker};
use crate::floor::Floor;
use std::collections::HashSet;
use crate::mouth::{self, Mouth};
use crate::voice::Voice;

/// What one of the call is writing.
#[derive(Default)]
struct Answer {
    sentences: Sentences,
    /// The turn that runs answers what was said in the call.
    answering: bool,
}

pub(super) struct Call {
    /// The agent called, or the group.
    target: String,
    group: bool,
    speaker: Speaker,
    floor: Floor,
    /// Of each agent that answers, by its path.
    answers: HashMap<String, Answer>,
    /// Of a group: the messages said in the call, by id; the turns that come
    /// of them are spoken.
    asked: HashSet<String>,
    /// Members with such a turn given and not begun.
    due: HashSet<String>,
    /// The lead of the group.
    lead: String,
    /// Who waits for an answer on the screen.
    waiting: Option<String>,
    /// Something said to the group is still being answered.
    pending: bool,
    /// The last message of the group looked at.
    seen: u64,
}

impl Call {
    /// A message of the call, about who was called.
    fn event(&self, mut said: Value) -> Value {
        said["type"] = "call".into();
        said[if self.group { "room" } else { "path" }] = self.target.clone().into();
        said
    }

    /// The agent of the call that the conversation `key` is of.
    fn member(&self, key: &str) -> Option<String> {
        match self.group {
            true => rooms::split(key).filter(|(room, _)| *room == self.target).map(|(_, member)| member.into()),
            false => (key == self.target).then(|| key.into()),
        }
    }

    fn say(&mut self, who: &str, sentences: Vec<String>) {
        for sentence in sentences {
            for (who, sentence) in self.floor.feed(who, sentence) {
                self.speaker.say(&who, sentence);
            }
        }
    }

    /// What is left of what `who` wrote.
    fn flush(&mut self, who: &str) {
        let rest = self.answers.entry(who.into()).or_default().sentences.finish();
        self.say(who, rest);
    }

    fn free(&mut self, who: &str) {
        for (who, sentence) in self.floor.end(who) {
            self.speaker.say(&who, sentence);
        }
    }

    /// Spoken over: nothing of what was being answered is said any more.
    fn cede(&mut self, who: &str) {
        for (who, sentence) in self.floor.cede(who) {
            self.speaker.say(&who, sentence);
        }
    }

    fn hush(&mut self) -> u64 {
        self.answers.clear();
        self.asked.clear();
        self.due.clear();
        self.floor.clear();
        self.pending = false;
        self.speaker.hush()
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
        (self.keep(who, &gender, &id).unwrap_or(id), None)
    }

    /// Keeps the voice picked, unless the user chose one meanwhile, and gives
    /// the one to use.
    fn keep(&mut self, who: &str, gender: &str, id: &str) -> Result<String, String> {
        let local = self.config.local();
        if who != BUILTIN {
            return agents::keep_voice(&self.home, who, if local { "voz_local" } else { "voz" }, gender, id);
        }
        let config = call::change(&self.home, |config| {
            let voice = if local { &mut config.veronica_local } else { &mut config.veronica_voice };
            if voice.is_empty() {
                *voice = id.into();
            }
        })?;
        (self.config.veronica_local, self.config.veronica_voice) = (config.veronica_local, config.veronica_voice);
        Ok(if local { self.config.veronica_local.clone() } else { self.config.veronica_voice.clone() })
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
                let field: fn(&mut call::Config) -> &mut String = match text("field") {
                    "speaker" => |c| &mut c.speaker,
                    "ears" => |c| &mut c.ears,
                    "voice" => |c| &mut c.voice,
                    "localVoice" => |c| &mut c.local_voice,
                    "veronicaVoice" => |c| &mut c.veronica_voice,
                    "veronicaLocalVoice" => |c| &mut c.veronica_local,
                    other => return Err(format!("não há o que escolher em {other}")),
                };
                let value = text("value").to_string();
                call::change(&self.home, |config| *field(config) = value).map(|_| None)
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
                if self.call.is_some() {
                    return Err("já há uma ligação aberta".into());
                }
                let (group, mut target) = (!text("room").is_empty(), text("room").to_string());
                let (mut lead, mut greets) = (String::new(), String::new());
                if group {
                    let def = self.rooms.get(&self.home, &target)?;
                    lead = def["lead"].as_str().unwrap_or_default().into();
                    greets = if lead.is_empty() { def["members"][0].as_str().unwrap_or_default().into() } else { lead.clone() };
                } else {
                    target = text("path").into();
                    self.known(&target)?;
                    greets.clone_from(&target);
                }
                let config = call::config(&self.home);
                if !self.can_speak(&config) {
                    return Err("escolha a voz em Configurações, Voz".into());
                }
                let seen = if group { self.rooms.notices(&self.home, &target, 0).1 } else { 0 };
                let (back, of, about) = (self.back.clone(), target.clone(), if group { "room" } else { "path" });
                let mut casting = Casting::new(self.home.clone(), &self.tools.voice, config);
                let speaker = Speaker::start(move |who, text| casting.speak(who, text), move |mut said| {
                    said["type"] = "call".into();
                    said[about] = of.clone().into();
                    let _ = back.send(Event::Say(said));
                });
                speaker.say(&greets, call::cue("hello").unwrap_or_default().into());
                self.call = Some(Call { target, group, speaker, floor: Default::default(), answers: Default::default(), asked: Default::default(), due: Default::default(), lead, waiting: None, pending: false, seen });
                Ok(None)
            }
            "call.say" => {
                let on = self.call.as_ref().ok_or("não há ligação")?;
                let (path, group) = (on.target.clone(), on.group);
                let said = text("text").trim().to_string();
                if said.is_empty() {
                    return Err("a mensagem está vazia".into());
                }
                if group {
                    return self.say_to_group(&path, &said).map(|()| None);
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
                    // Of a group, who waits says it, else the lead.
                    let who = on.waiting.as_ref().unwrap_or(if on.group { &on.lead } else { &on.target });
                    on.speaker.say(who, cue.into());
                }
                Ok(None)
            }
            // The person speaks over: what was to be said of this answer is not.
            "call.hush" => {
                let Some(on) = &mut self.call else { return Ok(None) };
                Ok(Some(json!({"turn": on.hush()})))
            }
            "call.end" => {
                if let Some(mut on) = self.call.take() {
                    on.hush();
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
                    // Read again: the check took a while.
                    checked.and_then(|voices| {
                        call::change(&home, |config| {
                            if openai {
                                config.openai_key = key;
                            } else {
                                config.key = key;
                                if config.voice.is_empty() {
                                    config.voice = voices.first().and_then(|v| v["id"].as_str()).unwrap_or_default().into();
                                }
                            }
                        })?;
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

    /// What was said in a call of a group is posted there: the members it
    /// names answer, else whom the lead picks.
    fn say_to_group(&mut self, room: &str, said: &str) -> Result<(), String> {
        // Nothing said answers, approves or throws away what waits.
        if self.chats.iter().any(|(key, c)| c.permit.is_some() && rooms::split(key).is_some_and(|(of, _)| of == room)) {
            return Err("o agente espera uma resposta na tela".into());
        }
        let def = self.rooms.get(&self.home, room)?;
        let members: Vec<String> = serde_json::from_value(def["members"].clone()).map_err(|e| e.to_string())?;
        let (id, actions) = self.rooms.post_to(&self.home, room, said, rooms::named(&members, said))?;
        if let Some(on) = &mut self.call {
            on.asked.insert(id);
            on.pending = true;
        }
        self.run_rooms(Ok(actions));
        Ok(())
    }

    /// A turn of a group that is about to be given: one that comes of what was
    /// said in the call goes as said in it.
    pub(super) fn voice_turn(&mut self, key: &str, origin: &str, input: &str) {
        let Some(on) = self.call.as_mut().filter(|c| c.group && c.asked.contains(origin)) else { return };
        let Some(member) = on.member(key) else { return };
        on.due.insert(member);
        self.chat(key).voiced.lock().unwrap_or_else(|e| e.into_inner()).push(input.into());
    }

    pub(super) fn hear_call(&mut self, key: &str, report: &Report) {
        let Some(on) = &mut self.call else { return };
        let Some(who) = on.member(key) else { return };
        let mut tell = None;
        match report {
            // One of a group that was spoken over before it began says nothing.
            Report::Spoken if !on.group || on.due.remove(&who) => {
                on.answers.insert(who.clone(), Answer { answering: true, ..Default::default() });
                tell = on.group.then(|| json!({"who": who, "working": true}));
            }
            Report::Text(piece) => {
                if let Some(answer) = on.answers.get_mut(&who).filter(|a| a.answering) {
                    let ready = answer.sentences.feed(piece);
                    on.say(&who, ready);
                }
            }
            // A text ends where a tool is called or its message is complete.
            // While it runs, only the answers already complete are heard.
            Report::Tool(Some(_)) => {
                on.flush(&who);
                for (who, sentence) in on.floor.tool(&who) {
                    on.speaker.say(&who, sentence);
                }
            }
            Report::Tool(None) => on.floor.resume(&who),
            Report::Message(m) if m.role == "assistant" => on.flush(&who),
            // Waiting for the limit of its account, the others are heard.
            Report::Note(_, text) if on.group && text.contains("limite de uso") && on.answers.get(&who).is_some_and(|a| a.answering) => {
                tell = Some(json!({"who": who, "notice": format!("{who}: {text}")}));
                on.cede(&who);
            }
            Report::End(..) => {
                on.flush(&who);
                on.free(&who);
                if on.answers.remove(&who).is_some_and(|a| a.answering) {
                    tell = Some(if on.group { json!({"who": who, "working": false}) } else { json!({"who": who, "done": true}) });
                }
            }
            _ => {}
        }
        if let Some(said) = tell.map(|said| on.event(said)) {
            self.write(&said);
        }
    }

    /// What is answered on the screen during the call is part of it.
    pub(super) fn answered_in_call(&mut self, path: &str, text: &str) {
        let Some(on) = self.call.as_mut().filter(|c| !c.group && c.target == path) else { return };
        // The turn it starts is of the call before it begins.
        on.answers.entry(path.into()).or_default().answering = true;
        self.chat(path).voiced.lock().unwrap_or_else(|e| e.into_inner()).push(text.into());
    }

    /// Tells the call when someone starts or stops waiting on the screen, and,
    /// of a group, why one did not answer and when all is answered.
    pub(super) fn call_watch(&mut self) {
        let Some(on) = &mut self.call else { return };
        let mut told = Vec::new();
        // A question of a member of a group is not answered on the screen: it
        // fails the task, and the group says so.
        let waits = |key: &str| self.chats.get(key).is_some_and(|c| c.permit.is_some() || !on.group && c.question.is_some());
        let mut asking: Vec<String> = self.chats.keys().filter(|k| waits(k)).filter_map(|k| on.member(k)).collect();
        asking.sort();
        // While one waits for the user, the others are heard.
        asking.iter().for_each(|who| on.cede(who));
        let waiting = asking.into_iter().next();
        if waiting != on.waiting {
            // Whether an answer of the call is to come: dismissed, or asked by
            // what was written, there is nothing to wait for.
            let working = match on.group {
                true => on.pending,
                false => self.chats.get(&on.target).is_some_and(Live::working) && on.answers.get(&on.target).is_some_and(|a| a.answering),
            };
            let who = waiting.clone().or_else(|| on.waiting.take());
            told.push(on.event(json!({"waiting": waiting.is_some(), "working": working, "who": who})));
            on.waiting = waiting;
        }
        if on.group {
            let (notices, seen) = self.rooms.notices(&self.home, &on.target, on.seen);
            on.seen = seen;
            told.extend(notices.into_iter().map(|notice| on.event(json!({ "notice": notice }))));
            if on.pending && !self.rooms.busy(&on.target) && !on.answers.values().any(|a| a.answering) {
                on.pending = false;
                told.push(on.event(json!({"done": true})));
            }
        }
        told.iter().for_each(|said| self.write(said));
    }

    /// The call ends by itself when who was called is no more.
    pub(super) fn call_gone(&mut self) {
        let Some(on) = &self.call else { return };
        let why = match on.group {
            true => self.rooms.get(&self.home, &on.target).is_err().then_some("o grupo foi apagado"),
            false => self.known(&on.target).is_err().then_some("o agente foi apagado ou mudou de lugar"),
        };
        let Some(why) = why else { return };
        if let Some(mut on) = self.call.take() {
            on.hush();
            self.write(&on.event(json!({ "ended": why })));
        }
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

    #[test]
    fn voz_01_a_voz_escolhida_pela_ligacao_nao_passa_por_cima_da_que_o_usuario_escolheu() {
        let home = std::env::temp_dir().join(format!("veronica-casting-junto-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&home);
        for name in ["ana", "bia"] {
            crate::edit::create(&home, &json!({"agent": {"name": name, "instructions": "i", "vozGenero": "m"}})).unwrap();
        }
        let config = call::Config { speaker: "kokoro".into(), ..Default::default() };
        call::save(&home, &config).unwrap();
        let mut casting = Casting::new(home.clone(), &Voice::default(), config);
        // Chosen by the user after the call read what there was.
        crate::edit::update(&home, &json!({"path": "ana", "agent": {"vozLocal": "pm_santa"}})).unwrap();
        crate::edit::update(&home, &json!({"path": "bia", "agent": {"vozGenero": "f"}})).unwrap();
        call::save(&home, &call::Config { veronica_local: "pm_alex".into(), ears: "openai".into(), speaker: "kokoro".into(), ..Default::default() }).unwrap();
        casting.keep("ana", "m", "pm_alex").unwrap();
        casting.keep("bia", "m", "pm_alex").unwrap();
        casting.keep(BUILTIN, "f", "pf_dora").unwrap();
        let kept = |name: &str| crate::model::get(&home, name).unwrap()["vozLocal"].clone();
        assert_eq!(kept("ana"), "pm_santa");
        // Its gender changed: the voice picked for the other is not kept.
        assert_eq!(kept("bia"), "");
        let config = call::config(&home);
        assert_eq!((config.veronica_local.as_str(), config.ears.as_str()), ("pm_alex", "openai"));
        let _ = std::fs::remove_dir_all(home);
    }
}
