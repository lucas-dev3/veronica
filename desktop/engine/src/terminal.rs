//! The terminals of the app: a shell in a pseudo-terminal each, kept by the
//! engine. What they say goes to the screen as plain messages, and what the
//! screen sends goes in; none of it is kept.
use std::collections::HashMap;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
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
}

struct Terminal {
    input: Sender<String>,
    master: Arc<Mutex<Box<dyn MasterPty + Send>>>,
    flow: Arc<Flow>,
    killer: Box<dyn ChildKiller + Send + Sync>,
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
        let flow = Arc::new(Flow { unacked: Mutex::new(0), wake: Condvar::new(), closed: AtomicBool::new(false) });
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
        let seen = flow.clone();
        thread::spawn(move || read(id, reader, child, seen, say));
        self.open.insert(id, Terminal { input, master: Arc::new(Mutex::new(pair.master)), flow, killer });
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

    /// Ends the shell, aside: the engine does not wait for it.
    pub fn close(&mut self, id: u64) {
        let Some(t) = self.open.remove(&id) else { return };
        t.flow.closed.store(true, Ordering::SeqCst);
        t.flow.wake.notify_all();
        let Terminal { input, master, mut killer, .. } = t;
        self.ending.retain(|h| !h.is_finished());
        self.ending.push(thread::spawn(move || {
            drop(input);
            let _ = killer.kill();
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

/// Says what the shell writes, up to the end, and then how it ended.
fn read(id: u64, mut reader: Box<dyn Read + Send>, mut child: Box<dyn portable_pty::Child + Send + Sync>, flow: Arc<Flow>, say: Sender<Event>) {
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
        *flow.unacked.lock().unwrap_or_else(|e| e.into_inner()) += n;
        if say.send(Event::Say(json!({"type": "terminal", "id": id, "data": data, "bytes": n}))).is_err() {
            break;
        }
    }
    let code = child.wait().ok().map(|s| s.exit_code());
    if !flow.closed.load(Ordering::SeqCst) {
        let _ = say.send(Event::Say(json!({"type": "terminal.end", "id": id, "code": code})));
    }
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

    #[test]
    fn term_04_o_ambiente_tem_um_shell_que_existe() {
        let (program, _) = shell();
        assert!(program.is_file(), "{}", program.display());
    }
}
