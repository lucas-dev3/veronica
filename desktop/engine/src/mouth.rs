//! The voice of this machine: Kokoro, run by ONNX Runtime in this same program
//! started apart with `--falar`. espeak-ng, which is GPL, says which sounds a
//! text has; it is a program of its own, run apart and never loaded here.
use std::fs;
use std::io::{BufRead, Read, Seek, SeekFrom, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, Instant};

use base64::{engine::general_purpose::STANDARD, Engine as _};
use ort::session::Session;
use ort::value::Tensor;

use crate::process::{self, Control, Running, Said};
use crate::session;
use crate::voice::{self, Remote, Voice};

const ASKED: &str = "--falar";
pub const VOICES: [(&str, usize); 3] = [("pf_dora", 42), ("pm_alex", 43), ("pm_santa", 44)];
/// Sounds that Kokoro takes at once, and the numbers of each style.
const MOST: usize = 509;
const STYLE: usize = 256;
const RATE: u32 = 24_000;
const PATIENCE: Duration = Duration::from_secs(90);

fn remote(url: &str, sha256: &str, size: u64) -> Remote {
    Remote { url: url.into(), sha256: sha256.into(), size }
}

/// What has to be downloaded, in order; espeak-ng only where it is not of the
/// system.
fn parts() -> Vec<(&'static str, Remote)> {
    let runtime = if cfg!(windows) {
        remote("https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/onnxruntime-win-x64-1.32.0.zip", "aaa1d04fcf86bd31e84b90bc0cbde80e632bd0720dcc5d8ba05c4fe45c09d127", 96_945_131)
    } else {
        remote("https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/onnxruntime-linux-x64-1.32.0.tgz", "bb169b7e374731730d2ae406fb39de7be4b315f413a9132efe896261c31bb503", 13_425_244)
    };
    let model = remote("https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/kokoro-multi-lang-v1_0.tar.bz2", "554078e536e7f426be00f3bda601307dbc26b3baa3607af962abe61fe167c25c", 349_894_751);
    let mut parts = vec![("motor", runtime), ("modelo", model)];
    if cfg!(windows) {
        parts.push(("fonemas", remote("https://github.com/espeak-ng/espeak-ng/releases/download/1.52.0/espeak-ng.msi", "7f673c709ea5dd579d3b5ebb98688cc575328a6ab7438d2bc405b88cedaeafb9", 12_765_862)));
    }
    parts
}

pub fn size() -> u64 {
    parts().iter().map(|(_, r)| r.size).sum()
}

fn dir(voice: &Voice) -> PathBuf {
    voice.dir.join("fala")
}

/// The first file of this name under a folder.
fn find(under: &Path, name: &str) -> Option<PathBuf> {
    let entries: Vec<PathBuf> = fs::read_dir(under).ok()?.flatten().map(|e| e.path()).collect();
    entries.iter().find(|p| p.file_name().is_some_and(|n| n == name) && p.is_file()).cloned().or_else(|| entries.iter().filter(|p| p.is_dir()).find_map(|p| find(p, name)))
}

fn runtime(voice: &Voice) -> Option<PathBuf> {
    find(&dir(voice).join("motor"), if cfg!(windows) { "onnxruntime.dll" } else { "libonnxruntime.so" })
}

fn model(voice: &Voice, name: &str) -> Option<PathBuf> {
    find(&dir(voice).join("modelo"), name)
}

fn espeak(voice: &Voice) -> Option<PathBuf> {
    if cfg!(windows) {
        return find(&dir(voice).join("fonemas"), "espeak-ng.exe");
    }
    std::env::split_paths(&std::env::var_os("PATH")?).map(|p| p.join("espeak-ng")).find(|p| p.is_file())
}

pub fn installed(voice: &Voice) -> bool {
    runtime(voice).is_some() && ["model.onnx", "tokens.txt", "voices.bin"].iter().all(|f| model(voice, f).is_some()) && espeak(voice).is_some()
}

pub fn remove(voice: &Voice) -> Result<(), String> {
    match fs::remove_dir_all(dir(voice)) {
        Err(e) if e.kind() != std::io::ErrorKind::NotFound => Err(format!("não deu para remover a voz: {e}")),
        _ => Ok(()),
    }
}

/// Downloads what is missing and opens it. `progress` hears the percentage.
pub fn install(voice: &Voice, control: &Control, mut progress: impl FnMut(u64)) -> Result<(), String> {
    if !cfg!(windows) && espeak(voice).is_none() {
        return Err("instale o espeak-ng pelo sistema (sudo apt install espeak-ng) e tente de novo".into());
    }
    let dir = dir(voice);
    session::make_dir(&dir).map_err(|e| e.to_string())?;
    let (total, mut came, mut last) = (size(), 0, u64::MAX);
    let mut count = |bytes: u64| {
        came += bytes;
        let percent = (came * 100 / total.max(1)).min(99);
        if percent != last {
            last = percent;
            progress(percent);
        }
    };
    for (name, what) in parts() {
        let at = dir.join(name);
        if at.is_dir() {
            count(what.size);
            continue;
        }
        let archive = dir.join(what.url.rsplit('/').next().unwrap_or(name));
        voice::fetch(&what, &archive, control, &mut count)?;
        // Opened aside: a folder half made is not taken for a whole one.
        let fresh = dir.join(format!("{name}.novo"));
        let _ = fs::remove_dir_all(&fresh);
        fs::create_dir_all(&fresh).map_err(|e| e.to_string())?;
        let done = voice::run(&mut open(&archive, &fresh), control, voice::TRANSCRIBE_LIMIT);
        let _ = fs::remove_file(&archive);
        done.map_err(|e| format!("não deu para abrir o arquivo baixado: {e}"))?;
        fs::rename(&fresh, &at).map_err(|e| e.to_string())?;
    }
    if !installed(voice) {
        return Err("a voz baixada veio incompleta; remova e baixe de novo".into());
    }
    Ok(())
}

/// The command that opens an archive into a folder.
fn open(archive: &Path, into: &Path) -> Command {
    let system = |program: &str| std::env::var_os("SystemRoot").map_or_else(|| PathBuf::from(program), |root| Path::new(&root).join("System32").join(program));
    if archive.extension().is_some_and(|e| e == "msi") {
        // Only its files, with nothing installed in the system.
        let mut command = Command::new(system("msiexec.exe"));
        command.arg("/a").arg(archive).arg("/qn").arg(format!("TARGETDIR={}", into.display()));
        return command;
    }
    let mut command = Command::new(if cfg!(windows) { system("tar.exe") } else { "tar".into() });
    command.arg("-xf").arg(archive).arg("-C").arg(into);
    command
}

fn punctuation(c: char) -> bool {
    matches!(c, ';' | ':' | ',' | '.' | '!' | '?' | '—' | '…' | '"' | '(' | ')' | '“' | '”')
}

/// The stretches of a text, each with the mark that ends it.
fn stretches(text: &str) -> Vec<(String, Option<char>)> {
    let mut out = Vec::new();
    let mut words = String::new();
    let mut chars = text.chars().peekable();
    while let Some(c) = chars.next() {
        // A dot inside a number is part of it.
        let inside = words.ends_with(|p: char| p.is_ascii_digit()) && chars.peek().is_some_and(char::is_ascii_digit);
        if punctuation(c) && !inside {
            out.push((std::mem::take(&mut words).trim().to_string(), Some(c)));
        } else {
            words.push(c);
        }
    }
    if !words.trim().is_empty() {
        out.push((words.trim().to_string(), None));
    }
    out
}

/// The sounds of a stretch without marks, as espeak-ng writes them.
fn phonemes(voice: &Voice, text: &str) -> Result<String, String> {
    let program = espeak(voice).ok_or("falta o espeak-ng da voz local")?;
    let mut command = Command::new(&program);
    command.args(["-q", "--ipa", "-v", "pt-br", "-b", "1", "--stdin"]);
    if cfg!(windows) {
        if let Some(home) = program.parent() {
            command.env("ESPEAK_DATA_PATH", home);
        }
    }
    let mut running = process::start(&mut command)?;
    let mut input = running.input().ok_or("o espeak-ng não abriu a entrada")?;
    input.write_all(format!("{text}\n").as_bytes()).map_err(|e| e.to_string())?;
    drop(input);
    let (mut said, start) = (Vec::new(), Instant::now());
    loop {
        match running.line(Duration::from_millis(50)) {
            Ok(Some((Said::Out, line))) => said.push(line.trim().to_string()),
            Ok(_) if start.elapsed() < Duration::from_secs(10) => {}
            Ok(_) => return Err("o espeak-ng demorou demais".into()),
            Err(()) => break,
        }
    }
    Ok(said.join(" "))
}

/// The numbers of the sounds of a text, in runs that Kokoro takes at once.
fn numbers(voice: &Voice, text: &str) -> Result<Vec<Vec<i64>>, String> {
    let table = model(voice, "tokens.txt").and_then(|p| fs::read_to_string(p).ok()).ok_or("falta a tabela de sons da voz local")?;
    let of: std::collections::HashMap<char, i64> = table
        .lines()
        .filter_map(|line| {
            let (sound, number) = line.rsplit_once(' ')?;
            Some((sound.chars().next().unwrap_or(' '), number.parse().ok()?))
        })
        .collect();
    let mut all = String::new();
    for (words, mark) in stretches(text) {
        if words.chars().any(char::is_alphanumeric) {
            all.push_str(&phonemes(voice, &words)?);
        }
        all.extend(mark);
        all.push(' ');
    }
    let numbers: Vec<i64> = all.trim().chars().filter_map(|c| of.get(&c).copied()).collect();
    let space = of.get(&' ').copied().unwrap_or(16);
    Ok(runs(numbers, space))
}

/// Cut at the last space that fits.
fn runs(mut rest: Vec<i64>, space: i64) -> Vec<Vec<i64>> {
    let mut runs = Vec::new();
    while rest.len() > MOST {
        let at = rest[..MOST].iter().rposition(|n| *n == space).filter(|at| *at > 0).unwrap_or(MOST);
        let tail = rest.split_off(at);
        runs.push(std::mem::replace(&mut rest, tail));
    }
    if !rest.is_empty() {
        runs.push(rest);
    }
    runs
}

/// The program that speaks, running while the call does.
pub struct Mouth {
    voice: Voice,
    running: Option<(Running, std::process::ChildStdin)>,
    asked: u64,
}

impl Mouth {
    pub fn new(voice: Voice) -> Mouth {
        Mouth { voice, running: None, asked: 0 }
    }

    /// A WAV of the text, in the voice of this name.
    pub fn speak(&mut self, name: &str, text: &str) -> Result<Vec<u8>, String> {
        let sid = VOICES.iter().find(|v| v.0 == name).unwrap_or(&VOICES[0]).1;
        let mut samples = Vec::new();
        for run in numbers(&self.voice, text)? {
            samples.extend(self.ask(sid, &run)?);
        }
        Ok(wav(&samples))
    }

    fn start(&self) -> Result<(Running, std::process::ChildStdin), String> {
        let missing = "a voz local não está baixada";
        let program = if self.voice.ear.as_os_str().is_empty() { std::env::current_exe().map_err(|e| e.to_string())? } else { self.voice.ear.clone() };
        let mut command = Command::new(program);
        command.arg(ASKED).arg(runtime(&self.voice).ok_or(missing)?).arg(model(&self.voice, "model.onnx").ok_or(missing)?).arg(model(&self.voice, "voices.bin").ok_or(missing)?);
        let mut running = process::start(&mut command)?;
        let input = running.input().ok_or("a voz não abriu a entrada")?;
        Ok((running, input))
    }

    fn ask(&mut self, sid: usize, run: &[i64]) -> Result<Vec<u8>, String> {
        let (running, mut input) = match self.running.take() {
            Some(open) => open,
            None => self.start()?,
        };
        self.asked += 1;
        let sounds: Vec<String> = run.iter().map(i64::to_string).collect();
        input.write_all(format!("{} {sid} {}\n", self.asked, sounds.join(",")).as_bytes()).and_then(|()| input.flush()).map_err(|_| "a voz local parou")?;
        let (mut last, start) = ("a voz local parou".to_string(), Instant::now());
        while start.elapsed() < PATIENCE {
            match running.line(Duration::from_millis(50)) {
                Ok(Some((Said::Out, line))) => {
                    let mut parts = line.splitn(3, ' ');
                    if parts.next().and_then(|id| id.parse().ok()) != Some(self.asked) {
                        continue;
                    }
                    let (how, rest) = (parts.next(), parts.next().unwrap_or_default());
                    if how != Some("ok") {
                        return Err(rest.to_string());
                    }
                    let samples = STANDARD.decode(rest).map_err(|e| e.to_string())?;
                    self.running = Some((running, input));
                    return Ok(samples);
                }
                Ok(Some((Said::Err, line))) if !line.trim().is_empty() => last = line,
                Ok(_) => {}
                Err(()) => return Err(last),
            }
        }
        Err("a voz local demorou demais".into())
    }
}

/// 16 bits, one channel.
fn wav(samples: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(44 + samples.len());
    let size = samples.len() as u32;
    out.extend(b"RIFF");
    out.extend((36 + size).to_le_bytes());
    out.extend(b"WAVEfmt ");
    for n in [16u32, 0x0001_0001, RATE, RATE * 2, 0x0010_0002] {
        out.extend(n.to_le_bytes());
    }
    out.extend(b"data");
    out.extend(size.to_le_bytes());
    out.extend(samples);
    out
}

struct Speaking {
    session: Session,
    voices: fs::File,
}

impl Speaking {
    fn open(runtime: &str, model: &str, voices: &str) -> Result<Speaking, String> {
        ort::init_from(runtime).map_err(|e| e.to_string())?.commit();
        let threads = std::thread::available_parallelism().map_or(4, |n| (n.get() / 2).clamp(2, 8));
        let mut builder = Session::builder().map_err(|e| e.to_string())?.with_intra_threads(threads).map_err(|e| e.to_string())?;
        let session = builder.commit_from_file(model).map_err(|e| e.to_string())?;
        Ok(Speaking { session, voices: fs::File::open(voices).map_err(|e| e.to_string())? })
    }

    /// The samples of the sounds, 16 bits.
    fn say(&mut self, sid: usize, numbers: &[i64]) -> Result<Vec<u8>, String> {
        // The style depends on the voice and on how much there is to say.
        let at = (sid * (MOST + 1) + numbers.len()) * STYLE * 4;
        let mut style = vec![0; STYLE * 4];
        self.voices.seek(SeekFrom::Start(at as u64)).and_then(|_| self.voices.read_exact(&mut style)).map_err(|e| e.to_string())?;
        let style: Vec<f32> = style.chunks_exact(4).map(|b| f32::from_le_bytes([b[0], b[1], b[2], b[3]])).collect();
        let mut tokens = vec![0];
        tokens.extend_from_slice(numbers);
        tokens.push(0);
        let said = |e: ort::Error| e.to_string();
        let out = self
            .session
            .run(ort::inputs![
                "tokens" => Tensor::from_array(([1, tokens.len()], tokens)).map_err(said)?,
                "style" => Tensor::from_array(([1, STYLE], style)).map_err(said)?,
                "speed" => Tensor::from_array(([1], vec![1.0f32])).map_err(said)?,
            ])
            .map_err(said)?;
        let (_, samples) = out[0].try_extract_tensor::<f32>().map_err(said)?;
        Ok(samples.iter().flat_map(|s| ((s.clamp(-1.0, 1.0) * 32767.0) as i16).to_le_bytes()).collect())
    }
}

/// Speaks until its input ends, if that is what this process was started for.
pub fn serve_if_asked() {
    let mut args = std::env::args().skip(1);
    if args.next().as_deref() != Some(ASKED) {
        return;
    }
    let mut arg = || args.next().unwrap_or_default();
    let (runtime, model, voices) = (arg(), arg(), arg());
    let mut speaking = match Speaking::open(&runtime, &model, &voices) {
        Ok(speaking) => speaking,
        Err(why) => {
            eprintln!("{why}");
            std::process::exit(1);
        }
    };
    for line in std::io::stdin().lock().lines() {
        let Ok(line) = line else { break };
        let mut parts = line.splitn(3, ' ');
        let (id, sid) = (parts.next().unwrap_or_default(), parts.next().and_then(|n| n.parse().ok()).unwrap_or(VOICES[0].1));
        let numbers: Vec<i64> = parts.next().unwrap_or_default().split(',').filter_map(|n| n.parse().ok()).collect();
        let (how, rest) = match speaking.say(sid, &numbers) {
            Ok(samples) => ("ok", STANDARD.encode(samples)),
            Err(why) => ("erro", why.replace(['\r', '\n'], " ")),
        };
        let mut out = std::io::stdout().lock();
        if writeln!(out, "{id} {how} {rest}").and_then(|()| out.flush()).is_err() {
            break;
        }
    }
    std::process::exit(0);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn as_marcas_ficam_e_o_ponto_do_numero_nao_corta() {
        assert_eq!(stretches("Oi, são 3.5 km. Fim"), [("Oi".into(), Some(',')), ("são 3.5 km".into(), Some('.')), ("Fim".into(), None)]);
    }

    #[test]
    fn o_que_nao_cabe_e_cortado_num_espaco() {
        let mut long = vec![1; 400];
        long.push(16);
        long.extend(vec![2; 300]);
        let cut = runs(long, 16);
        assert_eq!(cut.iter().map(Vec::len).collect::<Vec<_>>(), [400, 301]);
    }

    /// With the real downloads, on a machine that has them:
    /// `VERONICA_VOZ=<folder of the voice> cargo test -- --ignored fala_de_verdade`.
    #[test]
    #[ignore]
    fn fala_de_verdade() {
        let mut voice = Voice::at(PathBuf::from(std::env::var("VERONICA_VOZ").unwrap()));
        voice.ear = PathBuf::from(std::env::var("VERONICA_MOTOR").unwrap());
        install(&voice, &Control::default(), |p| println!("{p}%")).unwrap();
        let mut mouth = Mouth::new(voice.clone());
        for text in ["Alô?", "Encontrei três arquivos na pasta, e o mais recente foi alterado ontem à noite."] {
            let start = Instant::now();
            let sound = mouth.speak("pf_dora", text).unwrap();
            println!("{:.1}s para {:.1}s de áudio", start.elapsed().as_secs_f32(), (sound.len() - 44) as f32 / (RATE * 2) as f32);
            fs::write(voice.dir.join("fala-teste.wav"), sound).unwrap();
        }
    }
}
