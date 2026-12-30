//! What is said to the app, turned into text on this machine: whisper.cpp and
//! the models it runs, downloaded when the user asks, over pieces of audio.
use std::fs;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::sync::{Arc, Mutex, MutexGuard};
use std::thread;
use std::time::{Duration, Instant};

use base64::{engine::general_purpose::STANDARD, Engine as _};
use ring::digest;
use serde_json::{json, Value};

use crate::ear;
use crate::process::{self, Control, End, Running, Said};
use crate::session;

/// A file to download, and what it must be.
#[derive(Clone, Default)]
pub struct Remote {
    pub url: String,
    pub sha256: String,
    pub size: u64,
}

#[derive(Clone, Default)]
pub struct Model {
    pub id: String,
    pub file: String,
    pub remote: Remote,
    /// Heard by `ear`, that keeps it loaded; the others are of whisper-cli.
    pub stays: bool,
}

/// Where the voice is kept and where it comes from.
#[derive(Clone, Default)]
pub struct Voice {
    pub dir: PathBuf,
    /// The archive of whisper.cpp; none for this system when the url is empty.
    pub program: Remote,
    pub models: Vec<Model>,
    /// What hears with the models that stay loaded; empty for this program.
    pub ear: PathBuf,
    /// Where ElevenLabs answers, that speaks in a call.
    pub eleven: String,
    pub openai: String,
    /// Whether a call asks the service of the agent's account if it answers.
    pub probe: bool,
    ready: Arc<Mutex<Ready>>,
}

/// The ear with the model in memory, between one piece and the next.
#[derive(Default)]
struct Ready {
    ear: Option<Ear>,
    /// Moves on when the model changes: an ear that is out does not come back.
    turn: u64,
    used: Option<Instant>,
    watched: bool,
}

/// It holds more than 1 GB: let go when nobody speaks.
const IDLE: Duration = Duration::from_secs(60);

struct Ear {
    model: String,
    running: Running,
    /// To the thread that writes: a pipe that is full holds nobody else.
    ask: mpsc::Sender<String>,
    asked: u64,
}

const RELEASE: &str = "https://github.com/ggml-org/whisper.cpp/releases/download/b5907";
const MODELS: &str = "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1";
const PARAKEET: &str = "https://huggingface.co/ggml-org/parakeet-GGUF/resolve/35156454d1a39de06863303dd209fd2bed6ee079";
/// Thirty seconds of 16 kHz mono, 16 bits, and the header.
const MAX_WAV: usize = 30 * 16000 * 2 + 44;
pub(crate) const TRANSCRIBE_LIMIT: Duration = Duration::from_secs(10 * 60);
const DOWNLOAD_LIMIT: Duration = Duration::from_secs(2 * 60 * 60);
const CANCELLED: &str = "cancelado";

impl Voice {
    pub fn at(dir: PathBuf) -> Voice {
        let remote = |url: String, sha256: &str, size| Remote { url, sha256: sha256.into(), size };
        let program = if cfg!(windows) {
            remote(format!("{RELEASE}/whisper-bin-x64.zip"), "ecca07b277d943e9b9f4712856a144b857271a6b333104e511e1988e80db582b", 9_168_428)
        } else if cfg!(target_os = "linux") {
            remote(format!("{RELEASE}/whisper-bin-ubuntu-x64.tar.gz"), "a6199027fe5b4239c84171d2bca4c0ff44ec86a515494d5a39b237b212d429bd", 10_413_708)
        } else {
            Remote::default()
        };
        let model = |id: &str, file: &str, sha256, size| Model { id: id.into(), file: file.into(), remote: remote(format!("{MODELS}/{file}"), sha256, size), stays: false };
        let parakeet = "ggml-parakeet-tdt-0.6b-v3-q4_k.bin";
        let models = vec![
            Model {
                id: "parakeet".into(),
                file: parakeet.into(),
                remote: remote(format!("{PARAKEET}/{parakeet}"), "8b205b8b39c6535e153de6fb11c51db46125d45c4f16ba496fe41a0fe71b885e", 415_611_879),
                stays: true,
            },
            model("base", "ggml-base.bin", "60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe", 147_951_465),
            model("small", "ggml-small-q5_1.bin", "ae85e4a935d7a567bd102fe55afc16bb595bdb618e11b2fc7591bc08120411bb", 190_085_487),
            model("turbo", "ggml-large-v3-turbo-q5_0.bin", "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2", 574_041_195),
        ];
        Voice { dir, program, models, ear: PathBuf::new(), eleven: crate::call::ELEVEN.into(), openai: crate::call::OPENAI.into(), probe: true, ready: Default::default() }
    }

    fn model(&self, id: &str) -> Result<&Model, String> {
        self.models.iter().find(|m| m.id == id).ok_or_else(|| "modelo desconhecido".into())
    }

    /// What runs the model, wherever the archive put it: a program, or the
    /// library that `ear` opens.
    fn cli(&self, model: &Model) -> Option<PathBuf> {
        use std::env::consts::{DLL_PREFIX, DLL_SUFFIX, EXE_SUFFIX};
        let name = if model.stays { format!("{DLL_PREFIX}parakeet{DLL_SUFFIX}") } else { format!("whisper-cli{EXE_SUFFIX}") };
        fs::read_dir(self.dir.join("programa")).ok()?.flatten().map(|e| e.path().join(&name)).find(|p| p.is_file())
    }

    fn downloaded(&self, model: &Model) -> bool {
        self.cli(model).is_some() && self.dir.join(&model.file).is_file()
    }

    /// The one chosen, or the first downloaded when the chosen one is gone.
    fn selected(&self) -> Option<&Model> {
        let chosen = fs::read_to_string(self.dir.join("escolhido")).unwrap_or_default();
        let ready = || self.models.iter().filter(|m| self.downloaded(m));
        ready().find(|m| m.id == chosen).or_else(|| ready().next())
    }

    pub fn status(&self) -> Value {
        let selected = self.selected().map(|m| m.id.as_str());
        let models: Vec<Value> = self
            .models
            .iter()
            .map(|m| json!({"id": m.id, "size": m.remote.size, "downloaded": self.downloaded(m), "selected": selected == Some(m.id.as_str())}))
            .collect();
        json!({ "models": models })
    }

    pub fn select(&self, id: &str) -> Result<(), String> {
        if !self.downloaded(self.model(id)?) {
            return Err("baixe o modelo antes de escolher".into());
        }
        self.rest();
        fs::write(self.dir.join("escolhido"), id).map_err(|e| e.to_string())
    }

    pub fn remove(&self, id: &str) -> Result<(), String> {
        self.rest();
        let chosen = self.dir.join("escolhido");
        // Downloaded again later, it does not take the choice back.
        if fs::read_to_string(&chosen).is_ok_and(|c| c == id) {
            let _ = fs::remove_file(chosen);
        }
        let removed = match fs::remove_file(self.dir.join(&self.model(id)?.file)) {
            Err(e) if e.kind() != std::io::ErrorKind::NotFound => Err(format!("não deu para remover o modelo: {e}")),
            _ => Ok(()),
        };
        if let Some(next) = self.selected() {
            let _ = fs::write(self.dir.join("escolhido"), &next.id);
        }
        removed
    }

    /// Downloads a model and, the first time, whisper.cpp. `progress` hears the
    /// percentage of all that has to come, each time it changes.
    pub fn install(&self, id: &str, control: &Control, mut progress: impl FnMut(u64)) -> Result<(), String> {
        let model = self.model(id)?;
        if self.program.url.is_empty() {
            return Err("a voz não tem programa para este sistema".into());
        }
        let program = self.cli(model).is_none();
        let wanted = !self.dir.join(&model.file).is_file();
        let total = if program { self.program.size } else { 0 } + if wanted { model.remote.size } else { 0 };
        let (mut came, mut last) = (0, u64::MAX);
        let mut count = |bytes: u64| {
            came += bytes;
            let percent = (came * 100 / total.max(1)).min(100);
            if percent != last {
                last = percent;
                progress(percent);
            }
        };
        self.private_dir()?;
        if program {
            self.install_program(control, &mut count)?;
        }
        if wanted {
            fetch(&model.remote, &self.dir.join(&model.file), control, &mut count)?;
        }
        // The first one to arrive is the one used.
        if let Some(model) = self.selected() {
            fs::write(self.dir.join("escolhido"), &model.id).map_err(|e| e.to_string())?;
        }
        Ok(())
    }

    /// The folder, readable by this user alone: what was said passes through it.
    fn private_dir(&self) -> Result<(), String> {
        session::make_dir(&self.dir).map_err(|e| e.to_string())?;
        #[cfg(unix)]
        fs::set_permissions(&self.dir, std::os::unix::fs::PermissionsExt::from_mode(0o700)).map_err(|e| e.to_string())?;
        Ok(())
    }

    /// What an engine that was killed left behind.
    fn sweep(&self) {
        for entry in fs::read_dir(&self.dir).into_iter().flatten().flatten() {
            if entry.file_name().to_string_lossy().starts_with("fala-") {
                let _ = fs::remove_file(entry.path());
            }
        }
    }

    fn install_program(&self, control: &Control, count: &mut impl FnMut(u64)) -> Result<(), String> {
        let archive = self.dir.join("programa.baixado");
        fetch(&self.program, &archive, control, count)?;
        let fresh = self.dir.join("programa.novo");
        let _ = fs::remove_dir_all(&fresh);
        fs::create_dir_all(&fresh).map_err(|e| e.to_string())?;
        // The tar of Windows also opens a zip; another one in the PATH may not.
        let tar = match std::env::var_os("SystemRoot") {
            Some(root) if cfg!(windows) => Path::new(&root).join(r"System32\tar.exe"),
            _ => "tar".into(),
        };
        let done = run(Command::new(tar).arg("-xf").arg(&archive).arg("-C").arg(&fresh), control, TRANSCRIBE_LIMIT);
        let _ = fs::remove_file(&archive);
        done.map_err(|e| format!("não deu para abrir o whisper.cpp: {e}"))?;
        let at = self.dir.join("programa");
        let _ = fs::remove_dir_all(&at);
        fs::rename(&fresh, &at).map_err(|e| e.to_string())
    }

    fn ready(&self) -> MutexGuard<'_, Ready> {
        self.ready.lock().unwrap_or_else(|e| e.into_inner())
    }

    /// Lets go of the model in memory.
    fn rest(&self) {
        let mut ready = self.ready();
        ready.turn += 1;
        ready.ear = None;
    }

    /// Gets the chosen model in memory, for who is about to speak.
    pub fn prepare(&self) {
        let Some(model) = self.selected().filter(|m| m.stays) else { return };
        let mut ready = self.ready();
        if !ready.ear.as_mut().is_some_and(|ear| ear.model == model.id && ear.running.alive()) {
            // What stops it is said by the transcription, that tries again.
            ready.ear = self.start_ear(model).ok();
        }
        self.keep(&mut ready);
    }

    /// Counts the time without use from now.
    fn keep(&self, ready: &mut Ready) {
        ready.used = Some(Instant::now());
        if std::mem::replace(&mut ready.watched, true) {
            return;
        }
        let ready = self.ready.clone();
        thread::spawn(move || loop {
            thread::sleep(IDLE / 10);
            let mut ready = ready.lock().unwrap_or_else(|e| e.into_inner());
            if ready.used.is_none_or(|used| used.elapsed() >= IDLE) {
                ready.ear = None;
                ready.watched = false;
                return;
            }
        });
    }

    fn start_ear(&self, model: &Model) -> Result<Ear, String> {
        let library = self.cli(model).ok_or("falta o programa da voz")?;
        let library = library.strip_prefix(&self.dir).unwrap_or(&library).to_string_lossy().into_owned();
        let program = if self.ear.as_os_str().is_empty() { std::env::current_exe().map_err(|e| e.to_string())? } else { self.ear.clone() };
        let mut running = process::start(Command::new(program).current_dir(&self.dir).args(ear::args(&library, &model.file, &threads())))?;
        let mut input = running.input().ok_or("a voz não abriu a entrada")?;
        let (ask, asked) = mpsc::channel::<String>();
        thread::spawn(move || {
            for line in asked {
                if input.write_all(line.as_bytes()).and_then(|()| input.flush()).is_err() {
                    return;
                }
            }
        });
        Ok(Ear { model: model.id.clone(), running, ask, asked: 0 })
    }

    /// By the ear. The audio does not touch the disk.
    fn hear(&self, model: &Model, data: &str, control: &Control) -> Result<String, String> {
        let (turn, ear) = {
            let mut ready = self.ready();
            (ready.turn, ready.ear.take())
        };
        let mut ear = match ear.filter(|ear| ear.model == model.id).and_then(|mut ear| ear.running.alive().then_some(ear)) {
            Some(ear) => ear,
            None => self.start_ear(model)?,
        };
        let said = ear.hear(data, control);
        // Given up, it still works: the answer that comes late is skipped.
        if said.is_ok() || control.stopped() {
            let mut ready = self.ready();
            if ready.turn == turn && ready.ear.is_none() {
                ready.ear = Some(ear);
                self.keep(&mut ready);
            }
        }
        said
    }

    /// The text said in a WAV given in base64; empty when nothing was said.
    pub fn transcribe(&self, data: &str, control: &Control) -> Result<String, String> {
        let refused = "o áudio tem de ser um WAV de até 30 segundos";
        if data.len() > MAX_WAV.div_ceil(3) * 4 {
            return Err(refused.into());
        }
        let wav = STANDARD.decode(data).map_err(|_| refused)?;
        if wav.len() > MAX_WAV || wav.len() < 44 || &wav[..4] != b"RIFF" || &wav[8..12] != b"WAVE" {
            return Err(refused.into());
        }
        let Some(model) = self.selected() else {
            return Err("baixe um modelo de voz em Configurações, Voz".into());
        };
        let failed = |e: String| if e == CANCELLED { e } else { format!("a transcrição falhou: {e}") };
        if model.stays {
            return self.hear(model, data, control).map(|said| spoken(&said)).map_err(failed);
        }
        let cli = self.cli(model).ok_or("falta o programa da voz")?;
        static MADE: AtomicU64 = AtomicU64::new(0);
        let name = format!("fala-{}-{}", std::process::id(), MADE.fetch_add(1, Ordering::Relaxed));
        let audio = Gone(self.dir.join(format!("{name}.wav")));
        let text = Gone(self.dir.join(format!("{name}.txt")));
        self.private_dir()?;
        self.sweep();
        let private = || session::private().write(true).create_new(true).clone();
        private().open(&audio.0).and_then(|mut file| file.write_all(&wav)).map_err(|e| e.to_string())?;
        // Made here, so whisper writes in a file of this user alone.
        private().open(&text.0).map_err(|e| e.to_string())?;
        let mut command = Command::new(cli);
        command.arg("-m").arg(self.dir.join(&model.file));
        command.args(["-ac", &context(wav.len()), "-t", &threads()]);
        // One guess at a time: five, its default, took longer and got no more right.
        command.args(["-bs", "1", "-bo", "1"]);
        command.args(["-l", "pt", "-nt", "-np", "-sns", "-otxt", "-of"]).arg(self.dir.join(&name));
        command.arg("-f").arg(&audio.0);
        run(&mut command, control, TRANSCRIBE_LIMIT).map_err(failed)?;
        let said = fs::read_to_string(&text.0).map_err(|_| "a transcrição não deu resultado")?;
        Ok(spoken(&said))
    }
}

impl Ear {
    fn hear(&mut self, data: &str, control: &Control) -> Result<String, String> {
        self.asked += 1;
        let start = Instant::now();
        let mut last = "a voz parou".to_string();
        // Fails when it is gone, as the lines below tell.
        let _ = self.ask.send(format!("{} {data}\n", self.asked));
        while start.elapsed() < TRANSCRIBE_LIMIT {
            if control.stopped() {
                return Err(CANCELLED.into());
            }
            match self.running.line(Duration::from_millis(50)) {
                Ok(Some((Said::Out, line))) => {
                    let mut parts = line.splitn(3, ' ');
                    if parts.next().and_then(|id| id.parse().ok()) != Some(self.asked) {
                        continue;
                    }
                    let (how, text) = (parts.next(), parts.next().unwrap_or_default().to_string());
                    return if how == Some("ok") { Ok(text) } else { Err(text) };
                }
                Ok(Some((Said::Err, line))) if !line.trim().is_empty() => last = line,
                Ok(_) => {}
                Err(()) => return Err(last),
            }
        }
        Err("demorou demais".into())
    }
}

/// Half of the processors: the other half keeps the app and the agents going.
fn threads() -> String {
    thread::available_parallelism().map_or(4, |n| (n.get() / 2).clamp(2, 8)).to_string()
}

/// How much whisper looks at, 50 to a second and some to spare. By itself it
/// takes the time of 30 seconds, however short the audio.
fn context(wav: usize) -> String {
    ((wav - 44).div_ceil(640) + 64).min(1500).to_string()
}

/// A file that does not outlive what it was made for.
struct Gone(PathBuf);

impl Drop for Gone {
    fn drop(&mut self) {
        let _ = fs::remove_file(&self.0);
    }
}

pub(crate) fn run(command: &mut Command, control: &Control, limit: Duration) -> Result<(), String> {
    let mut last = String::new();
    let end = process::run(command, control, limit, |line| {
        if !line.trim().is_empty() {
            last = line.to_string();
        }
    })?;
    ended(end, last)
}

fn ended(end: End, last: String) -> Result<(), String> {
    match end {
        End::Done(Some(0)) => Ok(()),
        End::Stopped => Err(CANCELLED.into()),
        End::TimedOut => Err("demorou demais".into()),
        End::Done(code) if last.is_empty() => Err(format!("o programa saiu com o código {}", code.map_or("desconhecido".into(), |c| c.to_string()))),
        End::Done(_) => Err(last),
    }
}

/// Downloads to a file beside `to`, and only takes its place when it is what
/// was expected.
pub(crate) fn fetch(remote: &Remote, to: &Path, control: &Control, count: &mut impl FnMut(u64)) -> Result<(), String> {
    if control.stopped() {
        return Err(CANCELLED.into());
    }
    let part = Gone(to.with_extension("parte"));
    let failed = |e: String| format!("o download falhou: {e}");
    let came = receive(remote.url.clone());
    let mut file = fs::File::create(&part.0).map_err(|e| e.to_string())?;
    let mut hash = digest::Context::new(&digest::SHA256);
    loop {
        if control.stopped() {
            return Err(CANCELLED.into());
        }
        let bytes = match came.recv_timeout(Duration::from_millis(100)) {
            Ok(Ok(bytes)) if bytes.is_empty() => break,
            Ok(Ok(bytes)) => bytes,
            Ok(Err(e)) => return Err(failed(e)),
            Err(RecvTimeoutError::Timeout) => continue,
            Err(RecvTimeoutError::Disconnected) => return Err(failed("a conexão se perdeu".into())),
        };
        hash.update(&bytes);
        file.write_all(&bytes).map_err(|e| failed(e.to_string()))?;
        count(bytes.len() as u64);
    }
    let sum: String = hash.finish().as_ref().iter().map(|b| format!("{b:02x}")).collect();
    if sum != remote.sha256 {
        return Err("o arquivo baixado não é o esperado e foi apagado".into());
    }
    drop(file);
    fs::rename(&part.0, to).map_err(|e| e.to_string())
}

/// The blocks of a download, on a thread of their own: a connection that
/// stalls does not hold the one who may give up. An empty block is the end.
fn receive(url: String) -> Receiver<Result<Vec<u8>, String>> {
    let (send, came) = mpsc::sync_channel(4);
    thread::spawn(move || {
        let agent: ureq::Agent = ureq::Agent::config_builder()
            .timeout_connect(Some(Duration::from_secs(30)))
            .timeout_recv_response(Some(Duration::from_secs(60)))
            .timeout_recv_body(Some(DOWNLOAD_LIMIT))
            .build()
            .into();
        let response = match agent.get(&url).call() {
            Ok(response) => response,
            Err(e) => return drop(send.send(Err(e.to_string()))),
        };
        let mut body = response.into_body().into_reader();
        let mut bytes = vec![0; 64 * 1024];
        loop {
            let block = body.read(&mut bytes).map(|n| bytes[..n].to_vec()).map_err(|e| e.to_string());
            let last = block.as_ref().map_or(true, Vec::is_empty);
            // Nobody listens any more: given up.
            if send.send(block).is_err() || last {
                return;
            }
        }
    });
    came
}

/// What whisper wrote, without what it puts for a sound that is not speech,
/// as [Música] or (risos).
fn spoken(said: &str) -> String {
    let mut out = String::new();
    let mut inside = 0;
    for c in said.chars() {
        match c {
            '[' | '(' => inside += 1,
            ']' | ')' if inside > 0 => inside -= 1,
            '♪' | '*' => {}
            _ if inside == 0 => out.push(c),
            _ => {}
        }
    }
    let text = out.split_whitespace().collect::<Vec<_>>().join(" ");
    // A word too short may be taken for one of another alphabet: it is not what
    // was said.
    let foreign = |c: char| c.is_alphabetic() && !matches!(c, '\0'..='\u{24f}' | '\u{1e00}'..='\u{1eff}');
    if text.chars().any(char::is_alphanumeric) && !text.chars().any(foreign) {
        text
    } else {
        String::new()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn marcas_de_som_nao_sao_fala() {
        assert_eq!(spoken(" [Música]\n (risos) ♪\n"), "");
        assert_eq!(spoken(" Liste os arquivos\n da pasta. [ruído]\n"), "Liste os arquivos da pasta.");
        assert_eq!(spoken(" ...\n"), "");
        assert_eq!(spoken("Жен Карл."), "");
        assert_eq!(spoken("Às 10h, ação à toa."), "Às 10h, ação à toa.");
    }

    #[test]
    fn o_catalogo_tem_os_modelos_com_endereco_e_soma() {
        let voice = Voice::at("x".into());
        assert_eq!(voice.models.iter().map(|m| m.id.as_str()).collect::<Vec<_>>(), ["parakeet", "base", "small", "turbo"]);
        assert!(voice.models.iter().all(|m| m.remote.sha256.len() == 64 && m.remote.url.ends_with(&m.file)));
    }
}

/// With a whisper-cli that is a script and downloads served from this machine.
#[cfg(all(test, unix))]
mod unix_tests {
    use super::*;
    use std::os::unix::fs::PermissionsExt;
    use std::sync::Arc;
    use std::thread;

    fn sum(bytes: &[u8]) -> String {
        digest::digest(&digest::SHA256, bytes).as_ref().iter().map(|b| format!("{b:02x}")).collect()
    }

    /// Serves the files by their names; what it does not have is a 404.
    fn serve(files: Vec<(&'static str, Vec<u8>)>) -> String {
        let server = Arc::new(tiny_http::Server::http("127.0.0.1:0").unwrap());
        let base = format!("http://{}", server.server_addr());
        thread::spawn(move || {
            for request in server.incoming_requests() {
                let found = files.iter().find(|(name, _)| request.url() == format!("/{name}"));
                let _ = match found {
                    Some((_, bytes)) => request.respond(tiny_http::Response::from_data(bytes.clone())),
                    None => request.respond(tiny_http::Response::empty(404)),
                };
            }
        });
        base
    }

    fn scratch(name: &str) -> PathBuf {
        let at = std::env::temp_dir().join(format!("veronica-voice-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&at);
        fs::create_dir_all(&at).unwrap();
        at
    }

    /// The archive of a whisper.cpp whose cli is the script given.
    fn archive(root: &Path, script: &str) -> Vec<u8> {
        let inside = root.join("monta/whisper-bin");
        fs::create_dir_all(&inside).unwrap();
        fs::write(inside.join("whisper-cli"), format!("#!/bin/sh\n{script}\n")).unwrap();
        fs::set_permissions(inside.join("whisper-cli"), fs::Permissions::from_mode(0o755)).unwrap();
        fs::copy(inside.join("whisper-cli"), inside.join(format!("{}parakeet{}", std::env::consts::DLL_PREFIX, std::env::consts::DLL_SUFFIX))).unwrap();
        let out = root.join("programa.tar.gz");
        assert!(Command::new("tar").arg("-czf").arg(&out).arg("-C").arg(root.join("monta")).arg("whisper-bin").status().unwrap().success());
        fs::read(out).unwrap()
    }

    /// Writes "$text" to the file asked by -of, and keeps the arguments.
    const SAYS: &str = r#"echo "$@" > "$(dirname "$0")/args"
while [ $# -gt 0 ]; do [ "$1" = -of ] && out="$2"; shift; done
echo " [Música] Liste os arquivos." > "$out.txt""#;

    fn voice(name: &str, script: &str) -> Voice {
        let root = scratch(name);
        let program = archive(&root, script);
        let (one, two) = (b"modelo um".to_vec(), b"modelo dois".to_vec());
        let base = serve(vec![("programa", program.clone()), ("um", one.clone()), ("dois", two.clone())]);
        let remote = |file: &str, bytes: &[u8]| Remote { url: format!("{base}/{file}"), sha256: sum(bytes), size: bytes.len() as u64 };
        let model = |id: &str, bytes: &[u8]| Model { id: id.into(), file: format!("{id}.bin"), remote: remote(id, bytes), stays: false };
        Voice { dir: root.join("voz"), program: remote("programa", &program), models: vec![model("um", &one), model("dois", &two)], ear: PathBuf::new(), eleven: crate::call::ELEVEN.into(), openai: crate::call::OPENAI.into(), probe: true, ready: Default::default() }
    }

    fn flags(voice: &Voice, key: &str) -> Vec<bool> {
        voice.status()["models"].as_array().unwrap().iter().map(|m| m[key].as_bool().unwrap()).collect()
    }

    fn wav(samples: usize) -> String {
        let mut bytes = b"RIFF\0\0\0\0WAVE".to_vec();
        bytes.resize(44 + samples * 2, 0);
        STANDARD.encode(bytes)
    }

    #[test]
    fn baixa_o_programa_e_o_modelo_e_escolhe_o_primeiro() {
        let voice = voice("instala", SAYS);
        assert_eq!(flags(&voice, "downloaded"), [false, false]);
        let mut seen = Vec::new();
        voice.install("dois", &Control::default(), |p| seen.push(p)).unwrap();
        assert_eq!(seen.last(), Some(&100));
        assert!(seen.windows(2).all(|w| w[0] < w[1]), "{seen:?}");
        assert_eq!(flags(&voice, "downloaded"), [false, true]);
        assert_eq!(flags(&voice, "selected"), [false, true]);
        // A second one does not take the place of the chosen.
        voice.install("um", &Control::default(), |_| {}).unwrap();
        assert_eq!(flags(&voice, "selected"), [false, true]);
    }

    #[test]
    fn escolhe_guarda_a_escolha_e_remover_passa_para_outro() {
        let voice = voice("escolhe", SAYS);
        assert!(voice.select("um").unwrap_err().contains("baixe o modelo"));
        voice.install("um", &Control::default(), |_| {}).unwrap();
        voice.install("dois", &Control::default(), |_| {}).unwrap();
        voice.select("dois").unwrap();
        // Read again from the disk, as when the app opens again.
        assert_eq!(flags(&voice.clone(), "selected"), [false, true]);
        voice.remove("dois").unwrap();
        assert!(!voice.dir.join("dois.bin").exists());
        assert_eq!(flags(&voice, "selected"), [true, false]);
        voice.remove("um").unwrap();
        assert_eq!(flags(&voice, "selected"), [false, false]);
        assert_eq!(voice.select("tres").unwrap_err(), "modelo desconhecido");
        // One removed and downloaded again does not take the choice back.
        voice.install("um", &Control::default(), |_| {}).unwrap();
        voice.install("dois", &Control::default(), |_| {}).unwrap();
        voice.remove("um").unwrap();
        voice.install("um", &Control::default(), |_| {}).unwrap();
        assert_eq!(flags(&voice, "selected"), [false, true]);
    }

    #[test]
    fn soma_diferente_falha_ou_cancelamento_nao_deixam_o_modelo() {
        let mut voice = voice("recusa", SAYS);
        voice.models[0].remote.sha256 = sum(b"outro");
        assert!(voice.install("um", &Control::default(), |_| {}).unwrap_err().contains("não é o esperado"));
        voice.models[1].remote.url.push_str("-nao");
        assert!(voice.install("dois", &Control::default(), |_| {}).unwrap_err().contains("o download falhou"));
        let stopped = Control::default();
        stopped.stop();
        assert_eq!(voice.install("um", &stopped, |_| {}).unwrap_err(), "cancelado");
        assert_eq!(flags(&voice, "downloaded"), [false, false]);
        let left: Vec<_> = fs::read_dir(&voice.dir).unwrap().flatten().map(|e| e.file_name().into_string().unwrap()).collect();
        assert_eq!(left, ["programa"]);
    }

    #[test]
    fn um_download_parado_e_cancelado_na_hora() {
        let mut voice = voice("parado", SAYS);
        voice.install("um", &Control::default(), |_| {}).unwrap();
        // Answers with the size and then says nothing.
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        voice.models[1].remote.url = format!("http://{}/x", listener.local_addr().unwrap());
        thread::spawn(move || {
            let (mut peer, _) = listener.accept().unwrap();
            let _ = peer.read(&mut [0; 1024]);
            let _ = peer.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\nabc");
            thread::sleep(Duration::from_secs(60));
        });
        let control = Control::default();
        let other = control.clone();
        thread::spawn(move || {
            thread::sleep(Duration::from_millis(500));
            other.stop();
        });
        let start = std::time::Instant::now();
        assert_eq!(voice.install("dois", &control, |_| {}).unwrap_err(), "cancelado");
        assert!(start.elapsed() < Duration::from_secs(10));
        assert_eq!(flags(&voice, "downloaded"), [true, false]);
    }

    #[test]
    fn sem_o_programa_o_progresso_conta_so_o_que_vem() {
        let voice = voice("so-programa", SAYS);
        voice.install("um", &Control::default(), |_| {}).unwrap();
        fs::remove_dir_all(voice.dir.join("programa")).unwrap();
        let mut seen = Vec::new();
        voice.install("um", &Control::default(), |p| seen.push(p)).unwrap();
        assert_eq!(seen.last(), Some(&100));
    }

    fn sounds(voice: &Voice) -> Vec<String> {
        fs::read_dir(&voice.dir).unwrap().flatten().map(|e| e.file_name().into_string().unwrap()).filter(|n| n.starts_with("fala-")).collect()
    }

    #[test]
    fn transcreve_em_portugues_com_o_modelo_escolhido_e_apaga_o_audio() {
        let voice = voice("transcreve", SAYS);
        voice.install("um", &Control::default(), |_| {}).unwrap();
        assert_eq!(voice.transcribe(&wav(100), &Control::default()).unwrap(), "Liste os arquivos.");
        let args = fs::read_to_string(voice.cli(&voice.models[0]).unwrap().with_file_name("args")).unwrap();
        assert!(args.contains("um.bin") && args.contains("-l pt"), "{args}");
        assert_eq!(sounds(&voice), Vec::<String>::new());
    }

    #[test]
    fn falha_e_cancelamento_apagam_o_audio_e_dizem_o_motivo() {
        let voice = voice("falha", "echo falta libgomp >&2; exit 3");
        voice.install("um", &Control::default(), |_| {}).unwrap();
        assert_eq!(voice.transcribe(&wav(100), &Control::default()).unwrap_err(), "a transcrição falhou: falta libgomp");
        let stopped = Control::default();
        stopped.stop();
        assert_eq!(voice.transcribe(&wav(100), &stopped).unwrap_err(), "cancelado");
        assert_eq!(sounds(&voice), Vec::<String>::new());
    }

    #[test]
    fn recusa_o_que_nao_e_um_wav_de_ate_30_segundos() {
        let voice = voice("recusa-wav", SAYS);
        voice.install("um", &Control::default(), |_| {}).unwrap();
        let refused = "o áudio tem de ser um WAV de até 30 segundos";
        assert_eq!(voice.transcribe(&wav(30 * 16000 + 1), &Control::default()).unwrap_err(), refused);
        assert_eq!(voice.transcribe(&STANDARD.encode([0; 100]), &Control::default()).unwrap_err(), refused);
        assert_eq!(voice.transcribe("%%%", &Control::default()).unwrap_err(), refused);
        assert!(voice.transcribe(&wav(30 * 16000), &Control::default()).is_ok());
    }

    #[test]
    fn o_audio_e_o_texto_sao_so_do_usuario_e_as_sobras_saem() {
        let voice = voice("privado", &format!("{SAYS}\nstat -c %a \"$out.wav\" \"$out.txt\" \"$(dirname \"$out\")\" > \"$(dirname \"$0\")/modos\""));
        voice.install("um", &Control::default(), |_| {}).unwrap();
        fs::set_permissions(&voice.dir, fs::Permissions::from_mode(0o755)).unwrap();
        fs::write(voice.dir.join("fala-1-0.wav"), "sobra").unwrap();
        voice.transcribe(&wav(100), &Control::default()).unwrap();
        assert_eq!(fs::read_to_string(voice.cli(&voice.models[0]).unwrap().with_file_name("modos")).unwrap(), "600\n600\n700\n");
        assert_eq!(sounds(&voice), Vec::<String>::new());
    }

    #[test]
    fn sem_modelo_manda_baixar() {
        let voice = voice("sem-modelo", SAYS);
        assert!(voice.transcribe(&wav(10), &Control::default()).unwrap_err().contains("baixe um modelo"));
    }

    /// Answers each line with its size; each start is a line in "partidas".
    const HEARS: &str = r#"echo "$@" >> partidas
echo carregando >&2
while read -r id data; do echo "$id ok Ouvi ${#data}."; done"#;

    fn stays(name: &str, script: &str) -> Voice {
        let mut voice = voice(name, SAYS);
        voice.models.iter_mut().for_each(|m| m.stays = true);
        voice.install("um", &Control::default(), |_| {}).unwrap();
        voice.ear = voice.dir.join("ouvido");
        fs::write(&voice.ear, format!("#!/bin/sh\n{script}\n")).unwrap();
        fs::set_permissions(&voice.ear, fs::Permissions::from_mode(0o755)).unwrap();
        voice
    }

    fn starts(voice: &Voice) -> Vec<String> {
        thread::sleep(Duration::from_millis(300));
        fs::read_to_string(voice.dir.join("partidas")).unwrap_or_default().lines().map(String::from).collect()
    }

    #[test]
    fn o_modelo_carrega_uma_vez_antes_da_fala_e_ouve_todos_os_trechos() {
        let voice = stays("fica", HEARS);
        voice.prepare();
        voice.prepare();
        let started = starts(&voice);
        assert_eq!(started, [format!("--ouvir programa/whisper-bin/libparakeet.so um.bin {}", threads())]);
        for samples in [100, 200, 300] {
            let audio = wav(samples);
            assert_eq!(voice.transcribe(&audio, &Control::default()).unwrap(), format!("Ouvi {}.", audio.len()));
        }
        assert_eq!(starts(&voice), started);
        assert_eq!(sounds(&voice), Vec::<String>::new());
    }

    #[test]
    fn trocar_ou_remover_o_modelo_tira_o_outro_da_memoria() {
        let voice = stays("solta", HEARS);
        voice.install("dois", &Control::default(), |_| {}).unwrap();
        voice.prepare();
        voice.select("dois").unwrap();
        assert!(voice.ready().ear.is_none());
        voice.transcribe(&wav(10), &Control::default()).unwrap();
        assert_eq!(voice.ready().ear.as_ref().unwrap().model, "dois");
        voice.remove("dois").unwrap();
        assert!(voice.ready().ear.is_none());
    }

    #[test]
    fn desistir_nao_espera_e_a_resposta_atrasada_nao_e_a_da_proxima() {
        let voice = stays("desiste", "while read -r id data; do sleep 1; echo \"$id ok Resposta $id.\"; done");
        let control = Control::default();
        let other = control.clone();
        thread::spawn(move || {
            thread::sleep(Duration::from_millis(300));
            other.stop();
        });
        let start = Instant::now();
        // More than a pipe holds.
        assert_eq!(voice.transcribe(&wav(100_000), &control).unwrap_err(), "cancelado");
        assert!(start.elapsed() < Duration::from_millis(900));
        assert_eq!(voice.transcribe(&wav(10), &Control::default()).unwrap(), "Resposta 2.");
    }

    #[test]
    fn o_ouvido_que_cai_diz_o_motivo_e_outro_toma_o_lugar() {
        let voice = stays("cai", "read -r id data; [ -e caiu ] && echo \"$id ok Voltei.\" && exit; touch caiu; echo falta memoria >&2; exit 3");
        assert_eq!(voice.transcribe(&wav(10), &Control::default()).unwrap_err(), "a transcrição falhou: falta memoria");
        assert_eq!(voice.transcribe(&wav(10), &Control::default()).unwrap(), "Voltei.");
        let deaf = stays("recusa-ouvir", "while read -r id data; do echo \"$id erro não deu\"; done");
        assert_eq!(deaf.transcribe(&wav(10), &Control::default()).unwrap_err(), "a transcrição falhou: não deu");
    }

    #[test]
    fn o_whisper_olha_so_o_tamanho_da_fala() {
        assert_eq!(context(44 + 2 * 32000), "164");
        assert_eq!(context(44 + 30 * 32000), "1500");
    }
}
