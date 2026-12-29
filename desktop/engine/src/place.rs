//! Where veronica runs: in this system, or in a distribution of the WSL, with
//! an engine of its own there and the window talking to it through the
//! input and output of wsl.exe.
use std::io::{BufRead, BufReader, Read, Write};
use std::process::{Child, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{self, Sender};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

/// How long the WSL has to answer: its first start is slow.
const PATIENCE: Duration = Duration::from_secs(60);
/// How long an engine told to close has to do so.
const GOODBYE: Duration = Duration::from_secs(10);

/// Keeps the program of the engine in the distribution, under a name of what
/// it holds, and says where. $1 is that name, $2 its size.
pub const INSTALL: &str = r#"set -e
dir="$HOME/.local/share/veronica-beta"; file="$dir/motor-$1"
if [ -x "$file" ] && [ "$(wc -c < "$file")" -eq "$2" ]; then
  cat > /dev/null
else
  mkdir -p "$dir"
  cat > "$file.novo"
  [ "$(wc -c < "$file.novo")" -eq "$2" ]
  chmod 755 "$file.novo"
  mv "$file.novo" "$file"
  for old in "$dir"/motor-*; do [ "$old" = "$file" ] || rm -f "$old"; done
fi
printf %s "$file""#;

/// The arguments of INSTALL for this program.
pub fn install_args(program: &[u8]) -> [String; 2] {
    // FNV-1a: it only tells one build from another.
    let name = program.iter().fold(0xcbf2_9ce4_8422_2325_u64, |h, b| (h ^ u64::from(*b)).wrapping_mul(0x0100_0000_01b3));
    [format!("{name:016x}"), program.len().to_string()]
}

/// What the command says when it ends well and in time, fed `input`.
pub fn answer(command: &mut Command, input: Vec<u8>, patience: Duration) -> Option<Vec<u8>> {
    let mut child = command.stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null()).spawn().ok()?;
    let mut to = child.stdin.take()?;
    // Aside: a program is more than a pipe holds.
    thread::spawn(move || drop(to.write_all(&input)));
    let mut from = child.stdout.take()?;
    let reading = thread::spawn(move || {
        let mut said = Vec::new();
        from.read_to_end(&mut said).map(|_| said)
    });
    let start = Instant::now();
    loop {
        match child.try_wait() {
            Ok(Some(status)) if status.success() => break,
            Ok(None) if start.elapsed() < patience => thread::sleep(Duration::from_millis(50)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return None;
            }
        }
    }
    reading.join().ok()?.ok()
}

pub(crate) fn wsl() -> Command {
    let mut command = Command::new("wsl.exe");
    command.env("WSL_UTF8", "1");
    #[cfg(windows)]
    std::os::windows::process::CommandExt::creation_flags(&mut command, 0x0800_0000); // no console window
    command
}

/// The distributions in what `wsl -l -q` says, without those of Docker.
pub fn distros(said: &[u8]) -> Vec<String> {
    // Without WSL_UTF8 it speaks UTF-16: of a name, every other byte is nil.
    let text: Vec<u8> = said.iter().copied().filter(|b| *b != 0).collect();
    String::from_utf8_lossy(&text)
        .lines()
        .map(|l| l.trim_matches(|c: char| c.is_whitespace() || c == '\u{feff}'))
        .filter(|l| !l.is_empty() && !l.starts_with("docker-desktop"))
        .map(String::from)
        .collect()
}

/// The distributions of this computer; none where there is no WSL.
pub fn list() -> Vec<String> {
    if !cfg!(windows) {
        return Vec::new();
    }
    let mut command = wsl();
    command.args(["-l", "-q"]);
    answer(&mut command, Vec::new(), PATIENCE).map(|said| distros(&said)).unwrap_or_default()
}

/// A folder chosen in the windows of Windows, as the distribution reaches it.
pub fn linux_path(distro: &str, path: &str) -> Result<String, String> {
    let slashed = path.replace('\\', "/");
    if let Some(rest) = slashed.strip_prefix("//") {
        let mut parts = rest.splitn(3, '/');
        let (server, share, inside) = (parts.next().unwrap_or_default(), parts.next().unwrap_or_default(), parts.next().unwrap_or_default());
        if !["wsl.localhost", "wsl$"].iter().any(|s| server.eq_ignore_ascii_case(s)) {
            return Err("uma pasta da rede não é alcançada pelo WSL".into());
        }
        if !share.eq_ignore_ascii_case(distro) {
            return Err(format!("essa pasta é do {share}; a Veronica está no {distro}"));
        }
        return Ok(format!("/{}", inside.trim_end_matches('/')));
    }
    match slashed.split_once(':') {
        Some((drive, rest)) if drive.len() == 1 => Ok(format!("/mnt/{}{}", drive.to_ascii_lowercase(), rest.trim_end_matches('/'))),
        _ => Err(format!("não sei como o WSL alcança {path}")),
    }
}

/// Puts the engine in the distribution and gives the command that runs it.
pub fn connect(distro: &str, program: &[u8]) -> Result<Command, String> {
    if program.is_empty() {
        return Err("este instalador veio sem o motor do Linux".into());
    }
    let mut install = wsl();
    install.args(["-d", distro, "--exec", "sh", "-c", INSTALL, "sh"]).args(install_args(program));
    let file = answer(&mut install, program.to_vec(), PATIENCE)
        .and_then(|said| String::from_utf8(said).ok())
        .filter(|file| file.starts_with('/'))
        .ok_or_else(|| format!("o {distro} não respondeu; abra ele uma vez e tente de novo"))?;
    let mut run = wsl();
    // A login and interactive shell: what the agents run finds what the
    // user's terminal finds.
    run.args(["-d", distro, "--cd", "~", "--exec", "bash", "-lic", r#"exec "$0""#, &file]);
    Ok(run)
}

/// An engine that runs as another process.
pub struct Remote {
    say: Sender<String>,
    child: Arc<Mutex<Child>>,
    closing: Arc<AtomicBool>,
    reader: JoinHandle<()>,
}

impl Remote {
    /// `on_end` gets the reason when the engine ends by itself.
    pub fn start(
        mut command: Command,
        mut on_line: impl FnMut(String) + Send + 'static,
        on_end: impl FnOnce(String) + Send + 'static,
    ) -> Result<Remote, String> {
        let mut child = command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .map_err(|e| format!("não deu para iniciar o motor: {e}"))?;
        let (Some(mut to), Some(from), Some(errors)) = (child.stdin.take(), child.stdout.take(), child.stderr.take()) else {
            return Err("não deu para falar com o motor".into());
        };
        // Its end closes the input, which tells the engine to close.
        let (say, heard) = mpsc::channel::<String>();
        thread::spawn(move || {
            for line in heard {
                if writeln!(to, "{line}").and_then(|()| to.flush()).is_err() {
                    break;
                }
            }
        });
        let last = thread::spawn(move || {
            let mut last: Vec<String> = Vec::new();
            for line in BufReader::new(errors).split(b'\n').map_while(Result::ok) {
                last.push(String::from_utf8_lossy(&line).trim().to_string());
                if last.len() > 4 {
                    last.remove(0);
                }
            }
            last.retain(|l| !l.is_empty());
            last.join("\n")
        });
        let (child, closing) = (Arc::new(Mutex::new(child)), Arc::new(AtomicBool::new(false)));
        let closed = closing.clone();
        let reader = thread::spawn(move || {
            for line in BufReader::new(from).split(b'\n').map_while(Result::ok) {
                let line = String::from_utf8_lossy(&line);
                // What the shell's profile prints is not of the engine.
                if line.starts_with('{') {
                    on_line(line.trim_end().to_string());
                }
            }
            if !closed.load(Ordering::SeqCst) {
                let why = last.join().unwrap_or_default();
                on_end(if why.is_empty() { "o motor parou sem dizer o motivo".into() } else { why });
            }
        });
        Ok(Remote { say, child, closing, reader })
    }

    pub fn send(&self, line: String) {
        let _ = self.say.send(line);
    }

    /// Ends it, giving it time to stop its agents.
    pub fn close(self) {
        self.closing.store(true, Ordering::SeqCst);
        drop(self.say);
        let start = Instant::now();
        let Ok(mut child) = self.child.lock() else { return };
        while matches!(child.try_wait(), Ok(None)) {
            if start.elapsed() > GOODBYE {
                let _ = child.kill();
                break;
            }
            thread::sleep(Duration::from_millis(20));
        }
        let _ = child.wait();
        let _ = self.reader.join();
    }
}
