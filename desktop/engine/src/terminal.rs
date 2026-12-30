//! The terminals of the app: a shell in a pseudo-terminal each, kept by the
//! engine. What they say goes to the screen as plain messages, and what the
//! screen sends goes in; none of it is kept.
use std::collections::HashMap;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::mpsc::{self, Sender};
use std::sync::{Arc, Condvar, Mutex};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use portable_pty::{native_pty_system, ChildKiller, CommandBuilder, MasterPty, PtySize};
use serde_json::{json, Value};

use crate::{chat, Event};

/// What a read of the shell gives at most.
const CHUNK: usize = 16 * 1024;
/// What may be said and not yet shown by the screen before the shell waits.
const UNACKED_MAX: usize = 256 * 1024;
const OPEN_MAX: usize = 10;
/// How long closing waits for the shells to be gone.
const CLOSE_WAIT: Duration = Duration::from_secs(2);
/// How long what a shell started has to leave on its own.
#[cfg(unix)]
const HANG_UP_WAIT: Duration = Duration::from_millis(500);

#[derive(Clone, Copy)]
pub struct Size {
    pub cols: u16,
    pub rows: u16,
}

impl Size {
    /// `cols` and `rows` of a request; a screen that says nothing gets 80x24.
    pub fn of(params: &Value) -> Size {
        let at = |key: &str, other: u16| params[key].as_u64().filter(|n| *n > 0).map_or(other, |n| n.min(u16::MAX as u64) as u16);
        Size { cols: at("cols", 80), rows: at("rows", 24) }
    }

    fn pty(self) -> PtySize {
        PtySize { rows: self.rows, cols: self.cols, pixel_width: 0, pixel_height: 0 }
    }
}

pub struct Opened {
    pub id: u64,
    pub title: String,
}

/// What the reader and the screen agree on: how much was said and not
/// confirmed, and whether the terminal is closed.
struct Flow {
    unacked: Mutex<usize>,
    wake: Condvar,
    closed: AtomicBool,
    /// How many reads gave something, and whether there is nothing more to read.
    reads: AtomicU64,
    read_all: AtomicBool,
}

struct Terminal {
    input: Sender<String>,
    master: Arc<Mutex<Box<dyn MasterPty + Send>>>,
    flow: Arc<Flow>,
    killer: Box<dyn ChildKiller + Send + Sync>,
    /// On Unix the shell leads a session: what it starts is in it.
    #[cfg(unix)]
    session: Option<i32>,
    /// On Windows the job holds the shell and what it starts.
    #[cfg(windows)]
    job: Option<crate::process::tie::Tie>,
}

pub struct Terminals {
    next: u64,
    open: HashMap<u64, Terminal>,
    /// The threads that end the shells that were closed.
    ending: Vec<JoinHandle<()>>,
}

/// The program the shell is, and what it is started with.
pub fn shell() -> (PathBuf, Vec<String>) {
    if cfg!(windows) {
        let found = std::env::var_os("PATH").into_iter().flat_map(|p| std::env::split_paths(&p).collect::<Vec<_>>()).map(|d| d.join("pwsh.exe")).find(|p| p.is_file());
        return (found.unwrap_or_else(|| "powershell.exe".into()), Vec::new());
    }
    let own = std::env::var_os("SHELL").map(PathBuf::from).filter(|p| p.is_file());
    // An app that opens from the desktop has no PATH of a login on the Mac.
    let args = if cfg!(target_os = "macos") { vec!["-l".to_string()] } else { Vec::new() };
    (own.unwrap_or_else(|| "/bin/sh".into()), args)
}

fn personal() -> PathBuf {
    PathBuf::from(std::env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).unwrap_or_default())
}

/// The folder of the agent, or the user's own when there is none.
pub fn folder(home: &Path, agent: Option<&str>) -> PathBuf {
    agent.and_then(|a| chat::workdir(home, a).ok()).filter(|d| d.is_dir()).unwrap_or_else(personal)
}

/// "<program> · <folder>": what the tab of a terminal says.
fn title(program: &Path, folder: &Path) -> String {
    let name = program.file_stem().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
    let place = folder.file_name().map_or_else(|| folder.display().to_string(), |n| n.to_string_lossy().into_owned());
    format!("{name} · {place}")
}

impl Default for Terminals {
    fn default() -> Self {
        Terminals::new()
    }
}

impl Terminals {
    /// Nothing runs until a terminal is opened.
    pub fn new() -> Terminals {
        let mut raw = [0; 4];
        let _ = getrandom::fill(&mut raw);
        // Not the ids of an earlier run of the engine.
        Terminals { next: (u32::from_le_bytes(raw) as u64) << 20, open: HashMap::new(), ending: Vec::new() }
    }

    pub fn open(&mut self, home: &Path, agent: Option<&str>, size: Size, say: Sender<Event>) -> Result<Opened, String> {
        let (program, args) = shell();
        self.start(&folder(home, agent), (&program, &args), size, say)
    }

    fn start(&mut self, folder: &Path, (program, args): (&Path, &[String]), size: Size, say: Sender<Event>) -> Result<Opened, String> {
        if self.open.len() >= OPEN_MAX {
            return Err(format!("limite: Limite de {OPEN_MAX} terminais abertos"));
        }
        let failed = |why: String| format!("spawn: Não foi possível abrir o terminal: {why}");
        let pair = native_pty_system().openpty(size.pty()).map_err(|e| failed(e.to_string()))?;
        let mut command = CommandBuilder::new(program);
        command.args(args);
        command.cwd(folder);
        command.env("TERM", "xterm-256color");
        command.env("COLORTERM", "truecolor");
        let mut child = pair.slave.spawn_command(command).map_err(|e| failed(e.to_string()))?;
        drop(pair.slave);
        let (reader, writer) = match (pair.master.try_clone_reader(), pair.master.take_writer()) {
            (Ok(r), Ok(w)) => (r, w),
            (Err(e), _) | (_, Err(e)) => {
                let _ = child.kill();
                return Err(failed(e.to_string()));
            }
        };
        self.next += 1;
        let id = self.next;
        let flow = Arc::new(Flow { unacked: Mutex::new(0), wake: Condvar::new(), closed: AtomicBool::new(false), reads: AtomicU64::new(0), read_all: AtomicBool::new(false) });
        #[cfg(unix)]
        let session = child.process_id().and_then(|pid| i32::try_from(pid).ok());
        #[cfg(windows)]
        let job = child.as_raw_handle().and_then(crate::process::tie::Tie::from_handle);
        let killer = child.clone_killer();
        let (input, typed) = mpsc::channel::<String>();
        // A shell that does not read holds this thread, and nothing else.
        thread::spawn(move || {
            let mut writer = writer;
            while let Ok(text) = typed.recv() {
                if writer.write_all(text.as_bytes()).and_then(|()| writer.flush()).is_err() {
                    break;
                }
            }
        });
        let (seen, heard) = (flow.clone(), say.clone());
        thread::spawn(move || read(id, reader, seen, heard));
        let seen = flow.clone();
        thread::spawn(move || wait(id, child, seen, say));
        self.open.insert(
            id,
            Terminal {
                input,
                master: Arc::new(Mutex::new(pair.master)),
                flow,
                killer,
                #[cfg(unix)]
                session,
                #[cfg(windows)]
                job,
            },
        );
        Ok(Opened { id, title: title(program, folder) })
    }

    /// What the user typed. A terminal that is gone is ignored.
    pub fn input(&self, id: u64, data: &str) {
        if let Some(t) = self.open.get(&id) {
            let _ = t.input.send(data.to_string());
        }
    }

    pub fn resize(&self, id: u64, size: Size) {
        if let Some(t) = self.open.get(&id) {
            let _ = t.master.lock().unwrap_or_else(|e| e.into_inner()).resize(size.pty());
        }
    }

    /// The screen showed `bytes` of what was said: the shell may go on.
    pub fn ack(&self, id: u64, bytes: usize) {
        if let Some(t) = self.open.get(&id) {
            let mut unacked = t.flow.unacked.lock().unwrap_or_else(|e| e.into_inner());
            *unacked = unacked.saturating_sub(bytes);
            t.flow.wake.notify_all();
        }
    }

    /// Ends the shell and what it started, aside: the engine does not wait.
    pub fn close(&mut self, id: u64) {
        let Some(t) = self.open.remove(&id) else { return };
        t.flow.closed.store(true, Ordering::SeqCst);
        t.flow.wake.notify_all();
        let Terminal {
            input,
            master,
            mut killer,
            #[cfg(unix)]
            session,
            #[cfg(windows)]
            job,
            ..
        } = t;
        self.ending.retain(|h| !h.is_finished());
        self.ending.push(thread::spawn(move || {
            drop(input);
            // Not the killer: the shell may be gone and its number be another's.
            #[cfg(unix)]
            match session {
                Some(sid) => end_session(sid),
                None => drop(killer.kill()),
            }
            #[cfg(windows)]
            {
                drop(job);
                let _ = killer.kill();
            }
            // Closing the master hangs the shell up, and lets the reader end.
            drop(master);
        }));
    }
}

impl Drop for Terminals {
    fn drop(&mut self) {
        for id in self.open.keys().copied().collect::<Vec<_>>() {
            self.close(id);
        }
        let until = Instant::now() + CLOSE_WAIT;
        for handle in std::mem::take(&mut self.ending) {
            while !handle.is_finished() && Instant::now() < until {
                thread::sleep(Duration::from_millis(10));
            }
        }
    }
}

/// The text in `bytes` and what is left of a letter that was cut: that is for
/// the next read. Bytes that are not text become U+FFFD.
fn decode(bytes: &[u8]) -> (String, Vec<u8>) {
    let mut text = String::new();
    let mut rest = bytes;
    loop {
        match std::str::from_utf8(rest) {
            Ok(all) => {
                text.push_str(all);
                return (text, Vec::new());
            }
            Err(e) => {
                let (good, bad) = rest.split_at(e.valid_up_to());
                text.push_str(std::str::from_utf8(good).unwrap_or_default());
                match e.error_len() {
                    None => return (text, bad.to_vec()),
                    Some(n) => {
                        text.push('\u{fffd}');
                        rest = &bad[n..];
                    }
                }
            }
        }
    }
}

/// The processes of a session that still run.
#[cfg(target_os = "linux")]
fn session(sid: i32) -> Vec<i32> {
    let in_it = |pid: i32| {
        let stat = std::fs::read_to_string(format!("/proc/{pid}/stat")).unwrap_or_default();
        // "pid (name) state ppid group session ...": the name may hold anything.
        let after: Vec<&str> = stat.rsplit_once(')').map_or("", |(_, rest)| rest).split_whitespace().take(4).collect();
        after.first() != Some(&"Z") && after.get(3).and_then(|s| s.parse().ok()) == Some(sid)
    };
    let all = std::fs::read_dir("/proc").into_iter().flatten().flatten();
    all.filter_map(|e| e.file_name().to_str()?.parse().ok()).filter(|pid| in_it(*pid)).collect()
}

#[cfg(all(unix, not(target_os = "linux")))]
fn session(sid: i32) -> Vec<i32> {
    let out = std::process::Command::new("pgrep").args(["-s", &sid.to_string()]).output();
    out.map(|o| String::from_utf8_lossy(&o.stdout).split_whitespace().filter_map(|p| p.parse().ok()).collect()).unwrap_or_default()
}

/// Hangs up on everything in the session, then kills what stayed.
#[cfg(unix)]
fn end_session(sid: i32) {
    let signal = |pids: &[i32], signal: i32| {
        for pid in pids.iter().filter(|p| **p > 1) {
            // SAFETY: a signal to a process touches no memory of ours.
            unsafe { libc::kill(*pid, signal) };
        }
    };
    let found = session(sid);
    signal(&found, libc::SIGHUP);
    // A stopped program only hears once it goes on.
    signal(&found, libc::SIGCONT);
    let until = Instant::now() + HANG_UP_WAIT;
    while Instant::now() < until {
        if session(sid).is_empty() {
            return;
        }
        thread::sleep(Duration::from_millis(20));
    }
    signal(&session(sid), libc::SIGKILL);
}

/// Says how the shell ended. A program it left behind may keep the terminal
/// open, and ConPTY keeps it open anyway: the end does not wait for the reader
/// to finish, only for it to have gone quiet.
fn wait(id: u64, mut child: Box<dyn portable_pty::Child + Send + Sync>, flow: Arc<Flow>, say: Sender<Event>) {
    let code = child.wait().ok().map(|s| s.exit_code());
    let (mut seen, mut quiet, mut ticks) = (flow.reads.load(Ordering::SeqCst), 0, 0);
    // Three seconds at most for what is left behind and never goes quiet.
    while quiet < 3 && ticks < 30 && !flow.read_all.load(Ordering::SeqCst) && !flow.closed.load(Ordering::SeqCst) {
        thread::sleep(Duration::from_millis(100));
        // While the screen is behind, the reader is not reading: that is not quiet.
        if *flow.unacked.lock().unwrap_or_else(|e| e.into_inner()) > UNACKED_MAX {
            continue;
        }
        let now = flow.reads.load(Ordering::SeqCst);
        quiet = if now == seen { quiet + 1 } else { 0 };
        seen = now;
        ticks += 1;
    }
    if !flow.closed.load(Ordering::SeqCst) {
        let _ = say.send(Event::Say(json!({"type": "terminal.end", "id": id, "code": code})));
    }
}

/// Says what the shell writes, up to the end.
fn read(id: u64, mut reader: Box<dyn Read + Send>, flow: Arc<Flow>, say: Sender<Event>) {
    let mut buf = vec![0; CHUNK];
    let mut cut: Vec<u8> = Vec::new();
    loop {
        {
            let mut unacked = flow.unacked.lock().unwrap_or_else(|e| e.into_inner());
            while *unacked > UNACKED_MAX && !flow.closed.load(Ordering::SeqCst) {
                unacked = flow.wake.wait(unacked).unwrap_or_else(|e| e.into_inner());
            }
        }
        let n = match reader.read(&mut buf) {
            Ok(0) | Err(_) => break,
            Ok(n) => n,
        };
        // Closed: what comes is read and dropped, so the end can come.
        if flow.closed.load(Ordering::SeqCst) {
            continue;
        }
        let mut bytes = std::mem::take(&mut cut);
        bytes.extend_from_slice(&buf[..n]);
        let (data, left) = decode(&bytes);
        cut = left;
        flow.reads.fetch_add(1, Ordering::SeqCst);
        *flow.unacked.lock().unwrap_or_else(|e| e.into_inner()) += n;
        if say.send(Event::Say(json!({"type": "terminal", "id": id, "data": data, "bytes": n}))).is_err() {
            break;
        }
    }
    flow.read_all.store(true, Ordering::SeqCst);
}

#[cfg(all(test, unix))]
mod tests {
    use super::*;
    use std::sync::mpsc::Receiver;

    const SH: (&str, &[&str]) = ("/bin/sh", &[]);

    fn scratch(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-term-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir.canonicalize().unwrap()
    }

    fn open(terminals: &mut Terminals, folder: &Path, size: Size) -> (Opened, Receiver<Event>) {
        let (say, heard) = mpsc::channel();
        let none: Vec<String> = Vec::new();
        let opened = terminals.start(folder, (Path::new(SH.0), &none), size, say).unwrap();
        (opened, heard)
    }

    /// What the terminal said, until `wanted` is in it. Whatever came is acked.
    fn until(terminals: &Terminals, id: u64, heard: &Receiver<Event>, wanted: &str) -> String {
        let (mut said, limit) = (String::new(), Instant::now() + Duration::from_secs(10));
        while !said.contains(wanted) {
            let left = limit.saturating_duration_since(Instant::now());
            match heard.recv_timeout(left) {
                Ok(Event::Say(m)) if m["type"] == "terminal" => {
                    said.push_str(m["data"].as_str().unwrap());
                    terminals.ack(id, m["bytes"].as_u64().unwrap() as usize);
                }
                Ok(_) => {}
                Err(_) => panic!("o terminal não disse {wanted:?}; disse {said:?}"),
            }
        }
        said
    }

    fn size(cols: u16, rows: u16) -> Size {
        Size { cols, rows }
    }

    #[test]
    fn term_02_o_shell_abre_na_pasta_do_agente() {
        let (home, work) = (scratch("home"), scratch("pasta-do-agente"));
        let db = crate::db::open(&home).unwrap();
        let saved: crate::agents::Saved = serde_json::from_value(json!({"name": "ana", "instructions": "i", "workdir": work.display().to_string()})).unwrap();
        crate::agents::save(&db, "ana", &saved).unwrap();
        drop(db);
        assert_eq!(folder(&home, Some("ana")), work);
        let mut terminals = Terminals::new();
        let (opened, heard) = open(&mut terminals, &folder(&home, Some("ana")), size(80, 24));
        assert!(opened.title.ends_with(&format!("· {}", work.file_name().unwrap().to_string_lossy())), "{}", opened.title);
        terminals.input(opened.id, "printf 'A%sB\\n' \"$(pwd)\"\n");
        until(&terminals, opened.id, &heard, &format!("A{}B", work.display()));
    }

    #[test]
    fn term_04_o_que_se_digita_chega_ao_shell_e_ele_se_ve_num_terminal() {
        let mut terminals = Terminals::new();
        let (opened, heard) = open(&mut terminals, &scratch("teclas"), size(80, 24));
        // The keys come one by one, as typed.
        for key in "echo olá-$((6*7))".chars().chain(['\r']) {
            terminals.input(opened.id, &key.to_string());
        }
        until(&terminals, opened.id, &heard, "olá-42\r\n");
        terminals.input(opened.id, "test -t 0 && echo t\"\"ty\n");
        until(&terminals, opened.id, &heard, "tty\r\n");
        terminals.input(opened.id, "echo $TERM $COLORTERM\n");
        until(&terminals, opened.id, &heard, "xterm-256color truecolor");
    }

    #[test]
    fn term_05_o_tamanho_do_pty_segue_o_da_tela() {
        let mut terminals = Terminals::new();
        let (opened, heard) = open(&mut terminals, &scratch("tamanho"), size(80, 24));
        terminals.input(opened.id, "stty size\n");
        until(&terminals, opened.id, &heard, "24 80\r\n");
        terminals.resize(opened.id, size(100, 30));
        terminals.input(opened.id, "stty size\n");
        until(&terminals, opened.id, &heard, "30 100\r\n");
    }

    #[test]
    fn term_04_letra_cortada_entre_duas_leituras_nao_vira_lixo() {
        let (text, left) = decode(&"aé".as_bytes()[..2]);
        assert_eq!((text.as_str(), left.as_slice()), ("a", &[0xC3][..]));
        let mut next = left;
        next.extend_from_slice(&"é".as_bytes()[1..]);
        assert_eq!(decode(&next), ("é".to_string(), Vec::new()));
        assert_eq!(decode(&[b'a', 0xFF, b'b']).0, "a\u{fffd}b");
    }

    #[test]
    fn term_04_o_titulo_diz_o_programa_e_a_pasta() {
        assert_eq!(title(Path::new("/bin/zsh"), Path::new("/a/b/obra")), "zsh · obra");
        assert_eq!(title(Path::new(r"C:\x\pwsh.exe"), Path::new("/a/obra")).split(" · ").last(), Some("obra"));
    }

    #[test]
    fn sem_ack_o_shell_para_de_ser_lido_e_o_ack_o_solta() {
        let mut terminals = Terminals::new();
        let (opened, heard) = open(&mut terminals, &scratch("ack"), size(80, 24));
        terminals.input(opened.id, "head -c 2000000 /dev/zero | tr '\\0' 'x'; echo FIM\n");
        let mut bytes = 0;
        let quiet = Instant::now() + Duration::from_secs(2);
        while Instant::now() < quiet {
            if let Ok(Event::Say(m)) = heard.recv_timeout(Duration::from_millis(300)) {
                bytes += m["bytes"].as_u64().unwrap_or_default() as usize;
            }
        }
        // It stopped a little after the limit: nothing was acked.
        assert!(bytes > UNACKED_MAX && bytes < UNACKED_MAX + 2 * CHUNK, "{bytes}");
        terminals.ack(opened.id, bytes);
        until(&terminals, opened.id, &heard, "FIM");
    }

    #[test]
    fn o_shell_que_acaba_diz_o_codigo() {
        let mut terminals = Terminals::new();
        let (opened, heard) = open(&mut terminals, &scratch("fim"), size(80, 24));
        terminals.input(opened.id, "exit 7\n");
        let limit = Instant::now() + Duration::from_secs(10);
        loop {
            match heard.recv_timeout(limit.saturating_duration_since(Instant::now())).expect("sem fim") {
                Event::Say(m) if m["type"] == "terminal.end" => {
                    assert_eq!((m["id"].as_u64(), m["code"].as_u64()), (Some(opened.id), Some(7)));
                    break;
                }
                _ => {}
            }
        }
    }

    #[test]
    fn o_decimo_primeiro_e_recusado_sem_abrir_shell() {
        let mut terminals = Terminals::new();
        let folder = scratch("limite");
        let held: Vec<_> = (0..OPEN_MAX).map(|_| open(&mut terminals, &folder, size(80, 24))).collect();
        let (say, _heard) = mpsc::channel();
        let none: Vec<String> = Vec::new();
        let refused = terminals.start(&folder, (Path::new(SH.0), &none), size(80, 24), say).err().unwrap();
        assert_eq!(refused, "limite: Limite de 10 terminais abertos");
        drop(held);
    }

    /// The processes still running in the session of a shell.
    #[cfg(target_os = "linux")]
    fn running(sid: i32) -> Vec<i32> {
        session(sid)
    }

    #[cfg(target_os = "linux")]
    fn gone(sid: i32) {
        let limit = Instant::now() + Duration::from_secs(5);
        while !running(sid).is_empty() {
            assert!(Instant::now() < limit, "ainda rodam {:?}", running(sid));
            thread::sleep(Duration::from_millis(20));
        }
    }

    /// A shell with a program behind, one that ignores the hang up, and one in front.
    #[cfg(target_os = "linux")]
    fn busy(terminals: &mut Terminals, name: &str) -> (u64, i32, Receiver<Event>) {
        let (opened, heard) = open(terminals, &scratch(name), size(80, 24));
        terminals.input(opened.id, "set -m; sleep 100 & (trap '' HUP TERM; exec sleep 101) &\n");
        terminals.input(opened.id, "echo S=$$=; sleep 102\n");
        let said = until(terminals, opened.id, &heard, "=\r\n");
        let sid: i32 = said.rsplit("S=").next().unwrap().split('=').next().unwrap().parse().unwrap();
        let limit = Instant::now() + Duration::from_secs(10);
        while running(sid).len() < 4 {
            assert!(Instant::now() < limit, "só {:?}", running(sid));
            thread::sleep(Duration::from_millis(20));
        }
        (opened.id, sid, heard)
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn term_12_fechar_encerra_o_shell_e_o_que_ele_iniciou() {
        let mut terminals = Terminals::new();
        let (id, sid, _heard) = busy(&mut terminals, "fechar");
        let (other, kept, _other) = busy(&mut terminals, "outro");
        terminals.close(id);
        gone(sid);
        // The other terminal is left alone.
        assert_eq!(running(kept).len(), 4);
        terminals.close(other);
        gone(kept);
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn term_07_o_fim_do_motor_encerra_todos() {
        let mut terminals = Terminals::new();
        let (_, one, _a) = busy(&mut terminals, "fim-um");
        let (_, two, _b) = busy(&mut terminals, "fim-dois");
        drop(terminals);
        // Drop only returns once they are gone.
        assert_eq!((running(one), running(two)), (Vec::new(), Vec::new()));
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn term_09_o_fim_e_dito_mesmo_com_um_programa_segurando_o_terminal() {
        let mut terminals = Terminals::new();
        let (opened, heard) = open(&mut terminals, &scratch("segura"), size(80, 24));
        terminals.input(opened.id, "set -m; sleep 100 & echo S=$$=; exit 3\n");
        let (mut said, limit) = (String::new(), Instant::now() + Duration::from_secs(5));
        loop {
            match heard.recv_timeout(limit.saturating_duration_since(Instant::now())).expect("sem fim") {
                Event::Say(m) if m["type"] == "terminal.end" => {
                    assert_eq!(m["code"].as_u64(), Some(3));
                    break;
                }
                Event::Say(m) => said.push_str(m["data"].as_str().unwrap_or_default()),
                _ => {}
            }
        }
        let sid: i32 = said.rsplit("S=").next().unwrap().split('=').next().unwrap().parse().unwrap();
        // What was left behind goes with the terminal.
        assert!(!running(sid).is_empty());
        terminals.close(opened.id);
        gone(sid);
    }

    #[test]
    fn term_03_sem_agente_ou_sem_a_pasta_abre_na_pasta_pessoal() {
        let (home, work) = (scratch("home-03"), scratch("pasta-apagada"));
        let db = crate::db::open(&home).unwrap();
        let saved: crate::agents::Saved = serde_json::from_value(json!({"name": "bia", "instructions": "i", "workdir": work.display().to_string()})).unwrap();
        crate::agents::save(&db, "bia", &saved).unwrap();
        drop(db);
        std::fs::remove_dir(&work).unwrap();
        let own = PathBuf::from(std::env::var_os("HOME").unwrap());
        assert_eq!(folder(&home, Some("bia")), own);
        assert_eq!(folder(&home, Some("ninguem")), own);
        assert_eq!(folder(&home, None), own);
    }

    #[test]
    fn term_08_o_shell_que_nao_abre_diz_o_motivo_e_nao_ocupa_vaga() {
        let mut terminals = Terminals::new();
        let (say, _heard) = mpsc::channel();
        let none: Vec<String> = Vec::new();
        let refused = terminals.start(&scratch("sem-shell"), (Path::new("/nao/existe/sh"), &none), size(80, 24), say).err().unwrap();
        let why = refused.strip_prefix("spawn: Não foi possível abrir o terminal: ").expect(&refused);
        assert!(!why.is_empty());
        assert!(terminals.open.is_empty());
    }

    #[test]
    fn term_04_o_ambiente_tem_um_shell_que_existe() {
        let (program, _) = shell();
        assert!(program.is_file(), "{}", program.display());
    }
}

#[cfg(all(test, windows))]
mod windows_tests {
    use super::*;

    fn alive(pid: &str) -> bool {
        let out = std::process::Command::new("tasklist").args(["/NH", "/FI", &format!("PID eq {pid}")]).output().unwrap();
        String::from_utf8_lossy(&out.stdout).contains(pid)
    }

    fn close_or_drop(by_drop: bool) {
        let mut terminals = Terminals::new();
        let (say, heard) = mpsc::channel();
        let opened = terminals.open(&std::env::temp_dir(), None, Size { cols: 120, rows: 30 }, say).unwrap();
        // ConPTY waits for the answer about where the cursor is before going on.
        terminals.input(opened.id, "\x1b[1;1R");
        terminals.input(opened.id, "$p = Start-Process ping -ArgumentList '-n','90','127.0.0.1' -PassThru -WindowStyle Hidden; \"P=$($p.Id)=\"\r");
        let (mut said, limit) = (String::new(), Instant::now() + Duration::from_secs(30));
        let pid = loop {
            let found = said.split("P=").skip(1).filter_map(|s| s.split_once('=')).map(|(n, _)| n).find(|n| !n.is_empty() && n.bytes().all(|b| b.is_ascii_digit()));
            if let Some(n) = found {
                break n.to_string();
            }
            match heard.recv_timeout(limit.saturating_duration_since(Instant::now())) {
                Ok(Event::Say(m)) => said.push_str(m["data"].as_str().unwrap_or_default()),
                Ok(_) => {}
                Err(_) => panic!("sem o pid; disse {said:?}"),
            }
        };
        assert!(alive(&pid), "o ping {pid} não está rodando");
        if by_drop {
            drop(terminals);
        } else {
            terminals.close(opened.id);
        }
        let limit = Instant::now() + Duration::from_secs(10);
        while alive(&pid) {
            assert!(Instant::now() < limit, "o ping {pid} ficou rodando");
            thread::sleep(Duration::from_millis(100));
        }
    }

    #[test]
    fn term_12_fechar_encerra_o_que_o_shell_iniciou() {
        close_or_drop(false);
    }

    #[test]
    fn term_07_o_fim_do_motor_encerra_o_que_o_shell_iniciou() {
        close_or_drop(true);
    }
}
