//! The code of an agent's folder, read with the git installed where the engine
//! runs. Nothing here moves the index, HEAD or a branch of the user's: the
//! folder is photographed with an index of its own.
use std::fs;
use std::io::{Read, Write};
use std::path::{Component, Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::collections::HashSet;
use std::sync::{mpsc, Mutex};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use rusqlite::Connection;
use serde::Serialize;
use serde_json::{json, Value};

use crate::{db, process};

/// A file, or a patch, above this is listed and not shown.
pub const LARGEST: usize = 512 * 1024;
/// The photos each repository keeps.
/// Names of a folder on screen at once.
const MOST_NAMES: usize = 2000;
/// How long a commit, a push or a pull may take, hooks and network included.
const ACT: Duration = Duration::from_secs(180);
const KEPT: usize = 200;
/// How long each command of a turn's photo may take: the agent waits for it.
const TURN: Duration = Duration::from_secs(15);
/// How long one command of git may take: the first photo of a big folder is slow.
const LIMIT: Duration = Duration::from_secs(60);
/// How long its pipes may stay open after it ended.
const GRACE: Duration = Duration::from_secs(2);
/// What any other command may say: the names of a very big repository.
const MOST: usize = 32 * 1024 * 1024;
const REFS: &str = "refs/veronica/turns/";

pub struct Repo {
    /// The top of the working tree.
    pub root: PathBuf,
}

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Change {
    pub path: String,
    /// git's letter: A, M, D or T.
    pub status: String,
    pub added: u64,
    pub removed: u64,
    pub binary: bool,
}

#[derive(Debug, Serialize)]
pub struct Branches {
    pub current: String,
    pub local: Vec<String>,
    pub remotes: Vec<String>,
    pub upstream: Option<String>,
    pub ahead: u64,
    pub behind: u64,
    /// There is a remote to send to.
    pub remote_exists: bool,
}

/// What a file holds, or the patch of one.
#[derive(Debug, Default, Serialize)]
pub struct Content {
    pub text: String,
    /// Not UTF-8: it is shown, and saving it would spoil it.
    pub locked: bool,
    pub binary: bool,
    pub large: bool,
}

/// Windows says `\\?\C:\…`, or `\\?\UNC\server\…` for a share, and git takes
/// neither as a folder.
fn plain(path: PathBuf) -> PathBuf {
    match path.to_str().and_then(|p| p.strip_prefix(r"\\?\")) {
        Some(rest) => match rest.strip_prefix(r"UNC\") {
            Some(share) => format!(r"\\{share}").into(),
            None => rest.into(),
        },
        None => path,
    }
}

/// A folder of a WSL distribution as Windows names it: the distribution and the
/// folder as it is called in there. git runs in there for it: the git of
/// Windows takes seconds over that share, and knows nothing of its settings.
fn in_wsl(path: &Path) -> Option<(String, String)> {
    let (server, rest) = path.to_str()?.strip_prefix(r"\\")?.split_once('\\')?;
    if !["wsl.localhost", "wsl$"].iter().any(|s| server.eq_ignore_ascii_case(s)) {
        return None;
    }
    let (distro, inside) = rest.split_once('\\').unwrap_or((rest, ""));
    Some((distro.into(), format!("/{}", inside.replace('\\', "/"))))
}

fn real(path: &Path) -> Option<PathBuf> {
    fs::canonicalize(path).ok().map(plain)
}

/// The repository `workdir` is in, found without running git. The one whose top
/// is the user's own folder does not count: its photo would take the machine.
pub fn repo(workdir: &Path, user: &Path) -> Option<Repo> {
    let start = real(workdir)?;
    let root = start.ancestors().find(|folder| folder.join(".git").exists())?;
    (real(user).as_deref() != Some(root)).then(|| Repo { root: root.into() })
}

/// What git says, or why it did not. None: it said more than `most`, and was
/// cut there. `partial`: ending with 1, having done what it could, is well.
fn run(command: &mut Command, most: usize, limit: Duration, partial: bool) -> Result<Option<Vec<u8>>, String> {
    run_with(command, b"", most, limit, partial)
}

/// `run`, with something for git to read.
fn run_with(command: &mut Command, input: &[u8], most: usize, limit: Duration, partial: bool) -> Result<Option<Vec<u8>>, String> {
    process::hide(command);
    let mut child = command
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("não deu para rodar o git: {e}"))?;
    // Said and closed; empty is what mktree reads.
    if let Some(mut stdin) = child.stdin.take() {
        let input = input.to_vec();
        thread::spawn(move || drop(stdin.write_all(&input)));
    }
    // Over channels: a program left behind may hold a pipe open for ever.
    let read = |from: Option<Box<dyn Read + Send>>, most: usize| {
        let (say, heard) = mpsc::channel();
        thread::spawn(move || {
            let mut said = Vec::new();
            if let Some(mut from) = from {
                let _ = from.by_ref().take(most as u64 + 1).read_to_end(&mut said);
                let cut = said.len() > most;
                let _ = say.send(said);
                // Past the cap the rest is let go, not refused: a full pipe
                // or a closed one would kill git.
                if cut {
                    let _ = std::io::copy(&mut from, &mut std::io::sink());
                }
                return;
            }
            let _ = say.send(said);
        });
        heard
    };
    let out = read(child.stdout.take().map(|o| Box::new(o) as _), most);
    let err = read(child.stderr.take().map(|e| Box::new(e) as _), 4096);
    let start = Instant::now();
    let (mut said, mut status) = (None, None);
    while said.is_none() || status.is_none() {
        said = said.or_else(|| out.recv_timeout(Duration::from_millis(5)).ok());
        if said.as_ref().is_some_and(|s: &Vec<u8>| s.len() > most) {
            process::kill_tree(&mut child);
            return Ok(None);
        }
        if status.is_none() {
            status = child.try_wait().map_err(|e| e.to_string())?.map(|s| (s, Instant::now()));
        }
        let held = status.is_some_and(|(_, ended)| ended.elapsed() > GRACE);
        if held || start.elapsed() > limit {
            process::kill_tree(&mut child);
            return Err("o git demorou demais, ou um programa do repositório ficou aberto".into());
        }
    }
    let why = err.recv_timeout(GRACE);
    if why.is_err() {
        process::kill_tree(&mut child);
    }
    match status {
        Some((status, _)) if status.success() || (partial && status.code() == Some(1)) => Ok(said),
        _ => Err(format!("git: {}", String::from_utf8_lossy(&why.unwrap_or_default()).trim())),
    }
}

fn said(command: &mut Command) -> Result<Vec<u8>, String> {
    run(command, MOST, LIMIT, false)?.ok_or_else(|| "o repositório é grande demais".into())
}

fn object_id(text: &str) -> Result<&str, String> {
    let hex = matches!(text.len(), 40 | 64) && text.bytes().all(|b| b.is_ascii_hexdigit());
    hex.then_some(text).ok_or_else(|| "versão desconhecida".into())
}

fn fields(out: &[u8]) -> impl Iterator<Item = String> + '_ {
    out.split(|b| *b == 0).filter(|f| !f.is_empty()).map(|f| String::from_utf8_lossy(f).into_owned())
}

impl Repo {
    /// A folder or file as git is to be told of it.
    fn theirs(&self, path: &Path) -> String {
        in_wsl(path).map_or_else(|| path.display().to_string(), |(_, inside)| inside)
    }

    /// A path git said, as this program reaches it.
    fn ours(&self, said: &str) -> PathBuf {
        match (in_wsl(&self.root), self.root.to_str()) {
            (Some((_, inside)), Some(root)) => {
                // What is left of the root without the folder inside: the
                // server and the distribution.
                let share = &root[..root.len() - inside.trim_end_matches('/').len()];
                format!("{}{}", share.trim_end_matches('\\'), said.replace('/', "\\")).into()
            }
            _ => said.into(),
        }
    }

    /// git in this folder, where the folder is.
    fn program(&self, env: &[(&str, &str)]) -> Command {
        let Some((distro, inside)) = in_wsl(&self.root) else {
            let mut command = Command::new("git");
            command.current_dir(&self.root).env_remove("GIT_DIR").env_remove("GIT_WORK_TREE").env_remove("GIT_INDEX_FILE");
            command.envs(env.iter().copied());
            return command;
        };
        // What is set here does not reach the distribution: it goes by `env`.
        let mut command = crate::place::wsl();
        command.args(["-d", &distro, "--cd", &inside, "--exec", "env"]);
        command.args(env.iter().map(|(name, value)| format!("{name}={value}"))).arg("git");
        command
    }

    /// Whether there is a git to run for this folder.
    pub fn installed(&self) -> bool {
        let mut command = self.program(&[]);
        command.arg("--version").stdout(Stdio::null()).stderr(Stdio::null());
        process::hide(&mut command);
        command.status().is_ok_and(|s| s.success())
    }

    /// git on this repository, with none of the programs the repository may
    /// name: no hooks, no watcher. Its filters do run, or a diff would lie.
    fn command(&self, args: &[&str]) -> Command {
        self.command_with(&[], args)
    }

    fn command_with(&self, env: &[(&str, &str)], args: &[&str]) -> Command {
        let mut command = self.program(&[&[("GIT_NO_LAZY_FETCH", "1"), ("LC_ALL", "C")], env].concat());
        // Both named: the repository may not point git at another folder
        // (core.worktree), nor a broken .git send it to the one above.
        command
            .arg(format!("--git-dir={}", self.theirs(&self.root.join(".git"))))
            .arg(format!("--work-tree={}", self.theirs(&self.root)))
            .args(["--no-optional-locks", "--literal-pathspecs"])
            .args(["-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.quotepath=false"])
            .args(args);
        command
    }

    fn git(&self, args: &[&str]) -> Result<Vec<u8>, String> {
        said(&mut self.command(args))
    }

    fn line(&self, args: &[&str]) -> Result<String, String> {
        Ok(String::from_utf8_lossy(&self.git(args)?).trim().to_string())
    }

    /// The commit a name stands for. A name is never read as an option.
    fn commit(&self, name: &str) -> Option<String> {
        self.line(&["rev-parse", "--verify", "-q", "--end-of-options", &format!("{name}^{{commit}}")]).ok()
    }

    /// Refuses what git would: a folder of another owner, unless the user
    /// listed it in safe.directory. Naming the git folder, as `command` does,
    /// skips that check, so it is asked here first.
    pub fn trusted(&self) -> Result<(), String> {
        // It may not answer for a repository above this one.
        let above = self.root.parent().map(|p| self.theirs(p));
        let mut env = vec![("LC_ALL", "C")];
        env.extend(above.as_deref().map(|p| ("GIT_CEILING_DIRECTORIES", p)));
        let mut command = self.program(&env);
        command.args(["rev-parse", "--show-toplevel"]);
        let top = String::from_utf8_lossy(&said(&mut command)?).trim().to_string();
        match real(&self.ours(&top)) {
            Some(top) if top == self.root => Ok(()),
            _ => Err(format!("o git não reconhece {} como um repositório", self.root.display())),
        }
    }

    /// The branch HEAD is on, or the start of its commit.
    pub fn head_name(&self) -> String {
        self.line(&["symbolic-ref", "--short", "-q", "HEAD"])
            .or_else(|_| self.line(&["rev-parse", "--short", "HEAD"]))
            .unwrap_or_default()
    }

    fn empty_tree(&self) -> Result<String, String> {
        self.line(&["mktree"])
    }

    /// The tree of the folder as it is now, new files included and ignored ones
    /// not. The index it is built in starts as a copy of the user's, so what
    /// did not change is not read again.
    pub fn photo(&self) -> Result<String, String> {
        self.photo_within(LIMIT)
    }

    /// The photo of a turn, which the agent waits for. A folder that was too
    /// slow once is not tried again while the engine runs.
    pub fn turn_photo(&self, limit: Duration) -> Result<String, String> {
        static SLOW: Mutex<Vec<PathBuf>> = Mutex::new(Vec::new());
        let slow = || SLOW.lock().unwrap_or_else(|e| e.into_inner());
        if slow().contains(&self.root) {
            return Err(format!("{} demora demais para fotografar", self.root.display()));
        }
        let start = Instant::now();
        let tree = self.photo_within(limit);
        if tree.is_err() && start.elapsed() >= limit {
            slow().push(self.root.clone());
        }
        tree
    }

    fn photo_within(&self, limit: Duration) -> Result<String, String> {
        static COUNT: AtomicU64 = AtomicU64::new(0);
        let dir = self.ours(&self.line(&["rev-parse", "--absolute-git-dir"])?);
        let index = dir.join(format!("veronica-index-{}-{}", std::process::id(), COUNT.fetch_add(1, Ordering::SeqCst)));
        let real = dir.join("index");
        if real.is_file() {
            fs::copy(&real, &index).map_err(|e| format!("não deu para copiar o índice do git: {e}"))?;
            // With a newer date git would trust entries it has to read again.
            let kept = fs::metadata(&real).and_then(|m| m.modified());
            let dated = kept.and_then(|at| fs::File::options().write(true).open(&index)?.set_modified(at));
            if dated.is_err() {
                let _ = fs::remove_file(&index);
            }
        }
        let own = |args: &[&str], partial: bool| {
            run(&mut self.command_with(&[("GIT_INDEX_FILE", &self.theirs(&index))], args), MOST, limit, partial)
        };
        // What git cannot read (a locked file, an empty repository inside) is
        // left out, not the whole photo.
        let tree = own(&["add", "-A", "--ignore-errors"], true).and_then(|_| own(&["write-tree"], false));
        let _ = fs::remove_file(&index);
        // Left by a git that was cut.
        let _ = fs::remove_file(index.with_extension("lock"));
        let tree = tree?.ok_or("o repositório é grande demais")?;
        Ok(String::from_utf8_lossy(&tree).trim().to_string())
    }

    /// The files that differ between two photos.
    pub fn compare(&self, from: &str, to: &str) -> Result<Vec<Change>, String> {
        let (from, to) = (object_id(from)?, object_id(to)?);
        let diff = |how: &str| self.git(&["diff", "--no-ext-diff", "--no-textconv", "--no-renames", "-z", how, from, to, "--"]);
        let mut named = fields(&diff("--name-status")?).collect::<Vec<_>>().into_iter();
        let mut status = std::collections::HashMap::new();
        while let (Some(letter), Some(path)) = (named.next(), named.next()) {
            status.insert(path, letter);
        }
        Ok(fields(&diff("--numstat")?)
            .filter_map(|line| {
                let mut parts = line.splitn(3, '\t');
                let (added, removed, path) = (parts.next()?, parts.next()?, parts.next()?);
                Some(Change {
                    status: status.get(path).cloned().unwrap_or_else(|| "M".into()),
                    path: path.into(),
                    binary: added == "-",
                    added: added.parse().unwrap_or(0),
                    removed: removed.parse().unwrap_or(0),
                })
            })
            .collect())
    }

    /// The patch of one file between two photos.
    pub fn patch(&self, from: &str, to: &str, path: &str) -> Result<Content, String> {
        let (from, to) = (object_id(from)?, object_id(to)?);
        let mut command = self.command(&["diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-color", from, to, "--", path]);
        let Some(out) = run(&mut command, LARGEST, LIMIT, false)? else {
            return Ok(Content { large: true, ..Content::default() });
        };
        let text = String::from_utf8_lossy(&out).into_owned();
        let binary = text.lines().any(|l| l.starts_with("Binary files "));
        Ok(Content { text, binary, ..Content::default() })
    }

    /// From the last commit to the folder as it is.
    pub fn since_head(&self) -> Result<(String, String), String> {
        let from = match self.commit("HEAD") {
            Some(head) => self.line(&["rev-parse", &format!("{head}^{{tree}}")])?,
            None => self.empty_tree()?,
        };
        Ok((from, self.photo()?))
    }

    pub fn changes(&self) -> Result<Vec<Change>, String> {
        let (from, to) = self.since_head()?;
        self.compare(&from, &to)
    }

    /// From where the branch left `base` to the folder as it is.
    pub fn since(&self, base: &str) -> Result<(String, String), String> {
        let unknown = || format!("não achei a base {base}");
        let base = self.commit(base).ok_or_else(unknown)?;
        let left = self.line(&["merge-base", &base, "HEAD"]).map_err(|_| "a branch não tem história em comum com a base".to_string())?;
        Ok((self.line(&["rev-parse", &format!("{left}^{{tree}}")])?, self.photo()?))
    }

    pub fn branch(&self, base: &str) -> Result<Vec<Change>, String> {
        let (from, to) = self.since(base)?;
        self.compare(&from, &to)
    }

    /// What a branch is compared with: the default of the remote, else main or
    /// master.
    pub fn base(&self) -> Option<String> {
        let remote = self.line(&["symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"]).ok();
        remote.into_iter().chain(["main".into(), "master".into()]).find(|name| self.commit(name).is_some())
    }

    /// The branches one may be compared with.
    pub fn bases(&self) -> Vec<String> {
        let out = self.git(&["for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/remotes"]).unwrap_or_default();
        String::from_utf8_lossy(&out).lines().filter(|n| *n != "origin").map(String::from).collect()
    }

    /// The files of the folder, without the ignored ones.
    pub fn files(&self) -> Result<Vec<String>, String> {
        let out = self.git(&["ls-files", "-z", "--cached", "--others", "--exclude-standard"])?;
        // What was deleted and not committed is left out. Over WSL's share a
        // look at each file takes seconds, and git says it in one go.
        let mut files: Vec<String> = if in_wsl(&self.root).is_some() {
            let gone: HashSet<String> = fields(&self.git(&["ls-files", "-z", "--deleted"])?).collect();
            fields(&out).filter(|f| !gone.contains(f)).collect()
        } else {
            fields(&out).filter(|f| self.root.join(f).symlink_metadata().is_ok()).collect()
        };
        files.sort();
        files.dedup();
        Ok(files)
    }

    /// What git ignores; a folder ignored whole ends in "/" and is not gone into.
    pub fn ignored(&self) -> Result<Vec<String>, String> {
        let out = self.git(&["ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory"])?;
        let mut ignored: Vec<String> = fields(&out).collect();
        ignored.sort();
        Ok(ignored)
    }

    /// What is right inside a folder, for those git says nothing of.
    pub fn folder(&self, path: &str) -> Result<Vec<String>, String> {
        let refused = || format!("{path} não é uma pasta deste repositório");
        let folder = self.within(path).filter(|f| f.is_dir()).ok_or_else(refused)?;
        let mut names: Vec<String> = fs::read_dir(folder)
            .map_err(|_| refused())?
            .filter_map(|entry| {
                let entry = entry.ok()?;
                let name = entry.file_name().into_string().ok()?;
                let slash = if entry.file_type().ok()?.is_dir() { "/" } else { "" };
                (!name.eq_ignore_ascii_case(".git")).then(|| format!("{path}/{name}{slash}"))
            })
            .take(MOST_NAMES)
            .collect();
        names.sort();
        Ok(names)
    }

    /// A path of the repository as it really is, never outside it nor in git's own.
    fn within(&self, path: &str) -> Option<PathBuf> {
        let inside = |p: &Path| p.components().all(|c| matches!(c, Component::Normal(n) if !n.eq_ignore_ascii_case(".git")));
        if !inside(Path::new(path)) {
            return None;
        }
        real(&self.root.join(path)).filter(|p| p.strip_prefix(&self.root).is_ok_and(inside))
    }

    /// Where a file of the repository really is; never one outside it, nor of
    /// git's own.
    fn resolve(&self, path: &str) -> Result<PathBuf, String> {
        self.within(path).filter(|f| f.is_file()).ok_or_else(|| format!("{path} não é um arquivo deste repositório"))
    }

    /// Opens the folder, and the file when one is said, in the editor.
    pub fn open_in(&self, editor: Option<PathBuf>, path: Option<&str>) -> Result<(), String> {
        let editor = editor.ok_or("não achei o VS Code (o comando code) onde os agentes rodam")?;
        let mut command = Command::new(editor);
        // A folder of WSL opens in there, as VS Code does from its terminal.
        if let Some((distro, _)) = in_wsl(&self.root) {
            command.args(["--remote", &format!("wsl+{distro}")]);
        }
        command.arg(self.theirs(&self.root));
        if let Some(path) = path {
            command.arg(self.theirs(&self.resolve(path)?));
        }
        command.stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::null());
        process::hide(&mut command);
        let mut child = command.spawn().map_err(|e| format!("não deu para abrir o VS Code: {e}"))?;
        // Reaped when it ends; nothing waits for it.
        thread::spawn(move || drop(child.wait()));
        Ok(())
    }

    pub fn read(&self, path: &str) -> Result<Content, String> {
        let refused = || format!("{path} não é um arquivo deste repositório");
        let file = self.resolve(path)?;
        if fs::metadata(&file).map_err(|_| refused())?.len() > LARGEST as u64 {
            return Ok(Content { large: true, ..Content::default() });
        }
        let bytes = fs::read(&file).map_err(|_| refused())?;
        if bytes.contains(&0) {
            return Ok(Content { binary: true, ..Content::default() });
        }
        Ok(match String::from_utf8(bytes) {
            Ok(text) => Content { text, ..Content::default() },
            Err(e) => Content { text: String::from_utf8_lossy(e.as_bytes()).into_owned(), locked: true, ..Content::default() },
        })
    }

    /// Writes a file that was read as `was`, unless somebody wrote there since.
    /// The text comes with "\n" for a line's end; the file keeps its own.
    pub fn save(&self, path: &str, text: &str, was: &str, over: bool) -> Result<(), String> {
        let file = self.resolve(path)?;
        let now = self.read(path)?;
        if now.locked || now.binary || now.large {
            return Err(format!("{path} não dá para editar aqui"));
        }
        let plain = |t: &str| t.replace("\r\n", "\n");
        if !over && plain(&now.text) != plain(was) {
            return Err(format!("{path} mudou no disco depois que você abriu"));
        }
        let text = if now.text.contains("\r\n") { plain(text).replace('\n', "\r\n") } else { plain(text) };
        fs::write(file, text).map_err(|e| format!("não deu para salvar {path}: {e}"))
    }

    /// git doing what the user asked for, as in their terminal: the hooks run.
    fn act(&self, args: &[&str], input: &str) -> Result<String, String> {
        let mut command = self.program(&[("LC_ALL", "C"), ("GIT_TERMINAL_PROMPT", "0")]);
        command
            .arg(format!("--git-dir={}", self.theirs(&self.root.join(".git"))))
            .arg(format!("--work-tree={}", self.theirs(&self.root)))
            .args(["--literal-pathspecs", "-c", "core.fsmonitor=false"])
            .args(args);
        let out = run_with(&mut command, input.as_bytes(), MOST, ACT, false)?.unwrap_or_default();
        Ok(String::from_utf8_lossy(&out).trim().to_string())
    }

    /// Commits these files as they are now, and nothing else.
    pub fn commit_files(&self, files: &[String], message: &str) -> Result<(), String> {
        if message.trim().is_empty() {
            return Err("escreva a mensagem do commit".into());
        }
        if files.is_empty() {
            return Err("marque ao menos um arquivo".into());
        }
        let inside = |p: &String| Path::new(p).components().all(|c| matches!(c, Component::Normal(n) if !n.eq_ignore_ascii_case(".git")));
        if !files.iter().all(inside) {
            return Err("arquivo fora do repositório".into());
        }
        let named = |first: &[&'static str]| first.iter().copied().chain(["--"]).chain(files.iter().map(String::as_str)).collect::<Vec<_>>();
        self.act(&named(&["add", "-A"]), "")?;
        // The message is read, not an argument: its lines and quotes stay.
        self.act(&named(&["commit", "-F", "-"]), message.trim())?;
        Ok(())
    }

    /// The branches, the one in use and how far it is from its remote one.
    pub fn branches(&self) -> Result<Branches, String> {
        let names = |of: &str| -> Result<Vec<String>, String> {
            let out = self.git(&["for-each-ref", "--sort=refname", "--format=%(refname:short)", of])?;
            Ok(String::from_utf8_lossy(&out).lines().map(String::from).collect())
        };
        let upstream = self.line(&["rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"]).ok();
        let count = upstream.as_ref().and_then(|_| self.line(&["rev-list", "--left-right", "--count", "HEAD...@{upstream}"]).ok()).unwrap_or_default();
        let mut counts = count.split_whitespace().map(|n| n.parse().unwrap_or(0));
        let mut remotes = names("refs/remotes")?;
        // The remote's HEAD is a name for another of them.
        remotes.retain(|r| r.contains('/') && !r.ends_with("/HEAD"));
        Ok(Branches {
            current: self.head_name(),
            local: names("refs/heads")?,
            remotes,
            upstream,
            ahead: counts.next().unwrap_or(0),
            behind: counts.next().unwrap_or(0),
            remote_exists: !self.line(&["remote"])?.is_empty(),
        })
    }

    pub fn switch(&self, branch: &str) -> Result<(), String> {
        let known = self.branches()?;
        if known.local.iter().any(|b| b == branch) {
            self.act(&["switch", "--no-guess", branch], "")?;
        } else if known.remotes.iter().any(|b| b == branch) {
            self.act(&["switch", "--track", branch], "")?;
        } else {
            return Err(format!("não achei a branch {branch}"));
        }
        Ok(())
    }

    /// Makes a branch from where one is, and goes to it.
    pub fn new_branch(&self, name: &str) -> Result<(), String> {
        let refused = || format!("\"{name}\" não serve de nome de branch, ou já existe");
        if name.starts_with('-') || self.line(&["check-ref-format", "--branch", name]).is_err() {
            return Err(refused());
        }
        self.act(&["switch", "-c", name], "").map(drop).map_err(|_| refused())
    }

    /// Sends the branch; one with no remote one yet gets it.
    pub fn push(&self) -> Result<(), String> {
        let now = self.branches()?;
        if now.upstream.is_some() {
            return self.act(&["push"], "").map(drop);
        }
        if !now.local.contains(&now.current) {
            return Err("você não está em uma branch".into());
        }
        let remotes = self.line(&["remote"])?;
        let remote = remotes.lines().find(|r| *r == "origin").or_else(|| remotes.lines().next()).ok_or("este repositório não tem remoto")?;
        self.act(&["push", "-u", remote, &now.current], "").map(drop)
    }

    /// Brings what the remote has, when nothing has to be merged.
    pub fn pull(&self) -> Result<(), String> {
        self.act(&["pull", "--ff-only"], "").map(drop)
    }

    /// Holds two photos under a ref, so git's cleaning leaves them. Says the
    /// name they got and the ones that gave way to it.
    pub fn keep(&self, before: &str, after: &str) -> Result<(String, Vec<String>), String> {
        self.keep_at_most(before, after, KEPT)
    }

    pub fn keep_at_most(&self, before: &str, after: &str, most: usize) -> Result<(String, Vec<String>), String> {
        static COUNT: AtomicU64 = AtomicU64::new(0);
        let commit = |args: &[&str]| {
            let who = [
                ("GIT_AUTHOR_NAME", "Veronica"),
                ("GIT_AUTHOR_EMAIL", "veronica@localhost"),
                ("GIT_COMMITTER_NAME", "Veronica"),
                ("GIT_COMMITTER_EMAIL", "veronica@localhost"),
            ];
            let mut command = self.command_with(&who, &["commit-tree", "-m", "Veronica"]);
            command.args(args);
            said(&mut command).map(|out| String::from_utf8_lossy(&out).trim().to_string())
        };
        let first = commit(&[object_id(before)?])?;
        let second = commit(&["-p", &first, object_id(after)?])?;
        let millis = SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_millis();
        let id = format!("{millis:015}-{}-{:06}", std::process::id(), COUNT.fetch_add(1, Ordering::SeqCst));
        self.git(&["update-ref", &format!("{REFS}{id}"), &second])?;
        let all = self.git(&["for-each-ref", "--sort=refname", "--format=%(refname)", REFS])?;
        let all: Vec<String> = String::from_utf8_lossy(&all).lines().map(String::from).collect();
        let dropped: Vec<String> = all[..all.len().saturating_sub(most)].to_vec();
        for name in &dropped {
            self.git(&["update-ref", "-d", name])?;
        }
        Ok((id, dropped.iter().map(|n| n.trim_start_matches(REFS).to_string()).collect()))
    }
}

/// Turns the area on or off, when `value` says so; says how it is.
pub fn switch(home: &Path, value: Option<bool>) -> Result<Value, String> {
    if let Some(on) = value {
        db::put(&db::open(home)?, "code", if on { "1" } else { "0" })?;
    }
    Ok(json!({ "enabled": enabled(home) }))
}

// The turns of an agent that changed its folder: the two photos of each, and
// the message the button of each is on.

fn editor() -> Option<PathBuf> {
    let name = if cfg!(windows) { "code.cmd" } else { "code" };
    std::env::split_paths(&std::env::var_os("PATH")?).map(|folder| folder.join(name)).find(|p| p.is_file())
}

/// The requests of the screen about the folder of an agent.
pub fn request(home: &Path, method: &str, params: &Value) -> Result<Value, String> {
    let text = |k: &str| params[k].as_str().unwrap_or_default();
    let agent = text("path");
    let folder = crate::chat::workdir(home, agent)?;
    let found = enabled(home).then(|| repo(&folder, &user_folder()));
    if method == "code.status" {
        let state = match found {
            None => "off",
            Some(None) => "none",
            Some(Some(repo)) if !repo.installed() => "missing",
            Some(Some(_)) => "ok",
        };
        return Ok(json!({ "state": state }));
    }
    let repo = found.flatten().ok_or("a área de código não está disponível para este agente")?;
    if !repo.installed() {
        return Err("o git não está instalado onde os agentes rodam; instale (https://git-scm.com) e tente de novo".into());
    }
    repo.trusted()?;
    let content = |c: Content| serde_json::to_value(c).map_err(|e| e.to_string());
    match method {
        "code.view" => view(home, &repo, agent, params),
        "code.diff" => content(repo.patch(text("from"), text("to"), text("file"))?),
        "code.file" => content(repo.read(text("file"))?),
        "code.folder" => Ok(json!({ "names": repo.folder(text("folder"))? })),
        "code.save" => repo.save(text("file"), text("text"), text("was"), params["over"].as_bool() == Some(true)).map(|()| Value::Null),
        "code.branches" => serde_json::to_value(repo.branches()?).map_err(|e| e.to_string()),
        "code.switch" => repo.switch(text("branch")).map(|()| Value::Null),
        "code.branch" => repo.new_branch(text("branch")).map(|()| Value::Null),
        "code.commit" => {
            let files: Vec<String> = params["files"].as_array().into_iter().flatten().filter_map(|f| f.as_str().map(String::from)).collect();
            repo.commit_files(&files, text("message")).map(|()| Value::Null)
        }
        "code.push" => repo.push().map(|()| Value::Null),
        "code.pull" => repo.pull().map(|()| Value::Null),
        "code.open" => repo.open_in(editor(), params["file"].as_str()).map(|()| Value::Null),
        _ => Err(format!("método desconhecido: {method}")),
    }
}

/// One of the parts of the screen: what changed (not committed, in the branch,
/// or in a turn) or the files.
fn view(home: &Path, repo: &Repo, agent: &str, params: &Value) -> Result<Value, String> {
    let text = |k: &str| params[k].as_str().filter(|v| !v.is_empty());
    let base = text("base").map(String::from).or_else(|| repo.base());
    let mut said = json!({"root": repo.root.display().to_string(), "head": repo.head_name(), "base": base, "bases": repo.bases()});
    let pair = match text("kind").unwrap_or_default() {
        "files" => {
            said["files"] = json!(repo.files()?);
            said["ignored"] = json!(repo.ignored()?);
            return Ok(said);
        }
        "changes" => repo.since_head()?,
        "branch" => match &base {
            Some(base) => repo.since(base)?,
            None => return Ok(said),
        },
        "turn" => {
            let db = db::open(home)?;
            db.query_row(
                "select before, after from code_turns where id = ?1 and agent = ?2 and repo = ?3",
                (text("turn").unwrap_or_default(), agent, repo.root.display().to_string()),
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .map_err(|_| "esse turno não está mais guardado".to_string())?
        }
        other => return Err(format!("parte desconhecida: {other}")),
    };
    said["changes"] = json!(repo.compare(&pair.0, &pair.1)?);
    (said["from"], said["to"]) = (pair.0.into(), pair.1.into());
    Ok(said)
}

/// Whether the user turned the code area on. Off, the engine runs no git.
pub fn enabled(home: &Path) -> bool {
    db::open(home).ok().and_then(|db| db::value(&db, "code").ok().flatten()).as_deref() == Some("1")
}

fn user_folder() -> PathBuf {
    PathBuf::from(std::env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).unwrap_or_default())
}

/// The folder as it was when a turn of the chat began.
pub struct Before {
    repo: Repo,
    tree: String,
}

/// Photographs the folder before a turn. None: there is nothing to tell of it.
/// A failure is only logged: the turn goes on.
pub fn before(home: &Path, workdir: &Path) -> Option<Before> {
    if !enabled(home) {
        return None;
    }
    let repo = repo(workdir, &user_folder())?;
    match repo.trusted().and_then(|()| repo.turn_photo(TURN)) {
        Ok(tree) => Some(Before { repo, tree }),
        Err(why) => {
            eprintln!("código: {why}");
            None
        }
    }
}

/// Photographs it again and keeps the pair, when they differ. `at` is the
/// message the button goes on; empty, one that is not saved. Says what the
/// screen is told.
pub fn after(home: &Path, agent: &str, before: Before, at: &str) -> Option<Value> {
    let keep = || -> Result<Option<Value>, String> {
        let Before { repo, tree } = &before;
        let after = repo.turn_photo(TURN)?;
        if *tree == after {
            return Ok(None);
        }
        let files = repo.compare(tree, &after)?.len();
        let (id, dropped) = repo.keep(tree, &after)?;
        let db = db::open(home)?;
        let folder = repo.root.display().to_string();
        db.execute(
            "insert into code_turns (id, agent, at, repo, before, after, files) values (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
            (&id, agent, at, &folder, tree, &after, files as i64),
        )
        .map_err(db::said)?;
        for gone in dropped {
            db.execute("delete from code_turns where id = ?1 and repo = ?2", (&gone, &folder)).map_err(db::said)?;
        }
        Ok(Some(json!({"id": id, "files": files})))
    };
    keep().unwrap_or_else(|why| {
        eprintln!("código: {why}");
        None
    })
}

/// The turns kept of an agent, each with the message it goes on.
pub fn turns(db: &Connection, agent: &str) -> Result<Vec<(String, Value)>, String> {
    let mut found = db.prepare("select at, id, files from code_turns where agent = ?1 and at <> '' order by id").map_err(db::said)?;
    let rows = found
        .query_map([agent], |r| Ok((r.get::<_, String>(0)?, json!({"id": r.get::<_, String>(1)?, "files": r.get::<_, i64>(2)?}))))
        .map_err(db::said)?;
    rows.collect::<Result<_, _>>().map_err(db::said)
}

/// Puts each turn on the last entry of its message that is not the user's.
pub fn attach(entries: &mut [Value], turns: &[(String, Value)]) {
    for (at, code) in turns {
        let found = entries.iter_mut().rev().find(|e| e["kind"] != "user" && e["at"].as_str() == Some(at.as_str()));
        if let Some(entry) = found {
            entry["code"] = code.clone();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn what_windows_says_of_a_folder_is_made_something_git_takes() {
        for (said, taken) in [
            (r"\\?\C:\projetos\loja", r"C:\projetos\loja"),
            (r"\\?\UNC\wsl.localhost\Ubuntu-24.04\home\a", r"\\wsl.localhost\Ubuntu-24.04\home\a"),
            ("/home/a", "/home/a"),
        ] {
            assert_eq!(plain(PathBuf::from(said)), PathBuf::from(taken));
        }
    }

    #[test]
    fn a_folder_of_a_distribution_is_told_apart() {
        let of = |p: &str| in_wsl(Path::new(p));
        assert_eq!(of(r"\\wsl.localhost\Ubuntu-24.04\home\a\loja"), Some(("Ubuntu-24.04".into(), "/home/a/loja".into())));
        assert_eq!(of(r"\\WSL$\Debian\srv"), Some(("Debian".into(), "/srv".into())));
        assert_eq!(of(r"\\servidor\pasta\x"), None);
        assert_eq!(of(r"C:\projetos"), None);
        assert_eq!(of("/home/a"), None);
    }
}
