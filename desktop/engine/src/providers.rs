//! The programs of the providers: where they are, how they are installed,
//! logged in and asked whether they are.
use crate::skills_github::Bases as GitHub;
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use serde::Deserialize;
use serde_json::{json, Value};

use crate::accounts::{self, Account};
use crate::process::{self, Control, End};

/// The first word that is a version `x.y.z`: its numbers and its text.
fn numbers(text: &str) -> Option<(Vec<u64>, String)> {
    text.split_whitespace().find_map(|word| {
        let core = word.split(['-', '+']).next()?;
        let parts: Vec<u64> = core.split('.').map(|p| p.parse().ok()).collect::<Option<_>>()?;
        (parts.len() == 3).then(|| (parts, core.to_string()))
    })
}

/// Whether version `out` is newer than `have`.
fn newer(out: &str, have: &str) -> bool {
    matches!((numbers(out), numbers(have)), (Some(out), Some(have)) if out.0 > have.0)
}

/// The program that was there before an update: a link to point again, or a
/// copy to put back.
struct Kept {
    program: PathBuf,
    target: Option<PathBuf>,
    copy: Option<PathBuf>,
}

impl Kept {
    fn drop_copy(self) {
        if let Some(copy) = self.copy {
            let _ = fs::remove_file(copy);
        }
    }

    /// The update did not work: the old program is the one that runs.
    fn restore(self) {
        let moved = |program: &Path| {
            let mut aside = program.as_os_str().to_owned();
            aside.push(".nao-verificado");
            PathBuf::from(aside)
        };
        // What the check put aside is not kept either.
        let _ = fs::remove_file(moved(&self.program));
        if let Some(target) = &self.target {
            if fs::read_link(&self.program).ok().as_ref() == Some(target) && self.program.is_file() {
                return;
            }
            let _ = fs::remove_file(&self.program);
            #[cfg(unix)]
            let _ = std::os::unix::fs::symlink(target, &self.program);
            #[cfg(windows)]
            let _ = std::os::windows::fs::symlink_file(target, &self.program);
        } else if let Some(copy) = &self.copy {
            let _ = fs::remove_file(&self.program);
            let _ = fs::rename(copy, &self.program);
        }
    }
}

/// Where the connector of codex is kept.
fn connector(data: &std::path::Path) -> PathBuf {
    data.join("codex-acp/node_modules/@agentclientprotocol/codex-acp/dist/index.js")
}

pub const KINDS: [&str; 4] = ["claude-code", "codex", "muse", "gemini"];

/// The version of Gemini CLI that was tried: its policies are what keep its
/// own tools off.
const GEMINI: &str = "@google/gemini-cli@0.74.1";

/// Where Gemini CLI is kept: the app downloads it beside its data.
fn gemini_program(data: &Path) -> PathBuf {
    data.join("gemini-cli/node_modules/@google/gemini-cli/bundle/gemini.js")
}

fn gemini_installer(data: &Path) -> Vec<String> {
    let npm = if cfg!(windows) { "npm.cmd" } else { "npm" };
    let mut args: Vec<String> = [npm, "install", "--ignore-scripts", "--no-audit", "--no-fund", "--prefix"].map(String::from).to_vec();
    args.extend([data.join("gemini-cli").display().to_string(), GEMINI.into()]);
    args
}
/// Who signs each one, in the order of KINDS.
const SIGNERS: [&str; 4] = ["O=\"Anthropic, PBC\"", "O=\"OpenAI OpCo, LLC\"", "O=\"Meta Platforms, Inc.\"", ""];
// The file and the signer come by the environment: nothing is quoted into
// the command. muse.cmd is a script; the program beside it is what is signed.
const VERIFY: &str = "$f = $env:VERONICA_FILE; if ($f -like '*.cmd') { $d = Split-Path $f; $f = Join-Path $d ('muse-bin-' + (Get-Content -LiteralPath (Join-Path $d '.muse-version') -Raw).Trim() + '.exe') }; $s = Get-AuthenticodeSignature -LiteralPath $f; if ($s.Status -eq 'Valid' -and $s.SignerCertificate.Subject.Contains($env:VERONICA_SIGNER)) { exit 0 }; exit 1";
/// Where Claude Code's makers say which version is the latest.
const RELEASES: &str = "https://downloads.claude.ai/claude-code-releases/latest";
const INSTALL_LIMIT: Duration = Duration::from_secs(20 * 60);
const LOGIN_LIMIT: Duration = Duration::from_secs(15 * 60);
const CHECK_LIMIT: Duration = Duration::from_secs(60);

/// Where each program is and what installs it, in the order of KINDS. Full
/// paths only: a `claude` of the PATH may be something else.
#[derive(Clone)]
pub struct Tools {
    pub claude: PathBuf,
    pub codex: PathBuf,
    pub muse: PathBuf,
    /// The connector that lets veronica talk to codex.
    pub adapter: PathBuf,
    pub gemini: PathBuf,
    /// The command that installs each one; empty where there is none.
    pub installers: [Vec<String>; 4],
    /// Says, by exiting well, that what was installed is its maker's.
    pub verifiers: [Vec<String>; 4],
    /// Where it is noted that a download was not checked yet.
    pub marks: PathBuf,
    /// A wait for the provider lasts this many times less; 1, but in tests.
    pub pace: u32,
    /// Where a skill asked for in the conversation is downloaded from.
    pub github: GitHub,
    /// Where the apps' services are in the tests, on 127.0.0.1; none is the
    /// real ones.
    pub apps: Option<String>,
    /// Where the latest version of Claude Code is told, in the tests; none is
    /// the real one.
    pub releases: Option<String>,
    /// What turns speech into text.
    pub voice: crate::voice::Voice,
}

impl Tools {
    pub fn from_env() -> Tools {
        let var = |name: &str| PathBuf::from(env::var_os(name).unwrap_or_default());
        if cfg!(windows) {
            let (user, local) = (var("USERPROFILE"), var("LOCALAPPDATA"));
            // The official installers, as each maker publishes them.
            let script = |url: &str| {
                let irm = format!("$ErrorActionPreference='Stop'; irm {url} | iex");
                ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", &irm].map(String::from).to_vec()
            };
            Tools {
                claude: user.join(r".local\bin\claude.exe"),
                codex: local.join(r"Programs\OpenAI\Codex\bin\codex.exe"),
                muse: local.join(r"Programs\muse\muse.cmd"),
                adapter: connector(&local.join("veronica-beta")),
                gemini: gemini_program(&local.join("veronica-beta")),
                marks: local.join("veronica-beta-conferir"),
                pace: 1,
                apps: None,
                releases: None,
                voice: crate::voice::Voice::at(local.join(r"veronica-beta\voz")),
                installers: [
                    script("https://claude.ai/install.ps1"),
                    script("https://chatgpt.com/codex/install.ps1"),
                    script("https://dev.meta.ai/install.ps1"),
                    gemini_installer(&local.join("veronica-beta")),
                ],
                // Gemini is a package of npm, which checks what it downloads.
                verifiers: std::array::from_fn(|at| match at {
                    3 => Vec::new(),
                    _ => ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", VERIFY].map(String::from).to_vec(),
                }),
                github: Default::default(),
            }
        } else {
            let bin = var("HOME").join(".local/bin");
            // Only Claude Code's: the official installer.
            let claude = ["bash", "-c", "set -o pipefail; curl -fsSL https://claude.ai/install.sh | bash"].map(String::from).to_vec();
            Tools { claude: bin.join("claude"), codex: bin.join("codex"), muse: bin.join("muse"), adapter: connector(&var("HOME").join(".local/state/veronica-beta")), gemini: gemini_program(&var("HOME").join(".local/state/veronica-beta")), installers: [claude, Vec::new(), Vec::new(), gemini_installer(&var("HOME").join(".local/state/veronica-beta"))], verifiers: Default::default(), marks: var("HOME").join(".local/state/veronica-beta"), pace: 1, github: Default::default(), apps: None, releases: None, voice: crate::voice::Voice::at(var("HOME").join(".local/state/veronica-beta/voz")) }
        }
    }

    pub fn program(&self, kind: &str) -> Option<&Path> {
        match kind {
            "claude-code" => Some(&self.claude),
            "codex" => Some(&self.codex),
            "muse" => Some(&self.muse),
            "gemini" => Some(&self.gemini),
            _ => None,
        }
    }

    pub fn installed(&self, kind: &str) -> bool {
        // One that is downloading, or was not checked, does not count.
        self.program(kind).is_some_and(Path::is_file) && !self.mark(kind).exists()
    }

    fn mark(&self, kind: &str) -> PathBuf {
        self.marks.join(format!("{kind}.conferindo"))
    }

    pub fn list(&self) -> Value {
        KINDS.iter().map(|k| json!({"kind": k, "installed": self.installed(k)})).collect::<Vec<_>>().into()
    }

    /// What is installed and what is out, for each provider the app can
    /// update: the version, the latest, and whether the latest is newer. A
    /// provider without a place that tells its latest version, or one that
    /// does not answer, has no latest and no update.
    pub fn updates(&self, control: &Control) -> Value {
        KINDS
            .iter()
            .enumerate()
            .map(|(at, kind)| {
                let installed = self.installed(kind);
                let version = if installed { self.version(kind, control) } else { None };
                let latest = if installed && !self.installers[at].is_empty() { self.latest(kind) } else { None };
                let update = matches!((&version, &latest), (Some(have), Some(out)) if newer(out, have));
                json!({"kind": kind, "installed": installed, "version": version, "latest": latest, "update": update})
            })
            .collect::<Vec<_>>()
            .into()
    }

    /// The version the installed program says it is.
    fn version(&self, kind: &str, control: &Control) -> Option<String> {
        let mut command = Command::new(self.program(kind)?);
        command.arg("--version");
        let mut said = String::new();
        match process::run(&mut command, control, CHECK_LIMIT, |text| said.push_str(&format!("{text}\n"))) {
            Ok(End::Done(Some(0))) => numbers(&said).map(|(_, text)| text),
            _ => None,
        }
    }

    /// The latest version its maker publishes; only Claude Code tells it.
    /// Gemini is held at the version that was tried, and the others have no
    /// public place to ask.
    fn latest(&self, kind: &str) -> Option<String> {
        if kind != "claude-code" {
            return None;
        }
        let url = self.releases.clone().unwrap_or_else(|| RELEASES.into());
        let agent: ureq::Agent = ureq::Agent::config_builder().timeout_global(Some(Duration::from_secs(10))).max_redirects(3).build().into();
        let body = agent.get(&url).call().ok()?.body_mut().read_to_string().ok()?;
        numbers(&body).map(|(_, text)| text)
    }

    pub fn install(&self, kind: &str, control: &Control, mut line: impl FnMut(&str)) -> Result<(), String> {
        let at = KINDS.iter().position(|k| *k == kind).ok_or("provedor desconhecido")?;
        let (program, args) = self.installers[at].split_first().ok_or("este programa o app não baixa aqui; instale pelo terminal")?;
        let mut command = Command::new(program);
        command.args(args).env("CODEX_NON_INTERACTIVE", "1").env("MUSE_LOGIN", "0");
        // An account's folder must not end up holding the program.
        for name in ["CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME"] {
            command.env_remove(name);
        }
        // An update keeps the program that is there in use, and gets it back if
        // anything goes wrong; only a first download waits behind its mark.
        let update = self.installed(kind);
        let kept = if update { self.keep(kind) } else { None };
        // Stays if anything goes wrong, even the app dying: then nothing runs.
        let mark = self.mark(kind);
        if !update {
            fs::create_dir_all(&self.marks)
                .and_then(|()| fs::write(&mark, ""))
                .map_err(|e| format!("não deu para preparar o download: {e}"))?;
        }
        let mut last = Vec::new();
        let ran = process::run(&mut command, control, INSTALL_LIMIT, |text| {
            let text = text.trim();
            if !text.is_empty() {
                line(text);
                last.push(text.to_string());
                if last.len() > 3 {
                    last.remove(0);
                }
            }
        });
        // Whatever happened, what is there is checked before it counts.
        let there = self.program(kind).is_some_and(Path::is_file);
        let checked = if there { self.verify(at) } else { Ok(()) };
        let _ = fs::remove_file(&mark);
        let why = || last.join(" ");
        let done = checked.and_then(|()| match ran? {
            End::Done(Some(0)) if there => Ok(()),
            End::Done(Some(0)) => Err(format!("o instalador terminou, mas o programa não apareceu. {}", why())),
            End::Done(_) => Err(format!("o instalador falhou: {}", why())),
            End::Stopped => Err("download cancelado".into()),
            End::TimedOut => Err("o instalador demorou demais; tente de novo".into()),
        });
        match (&done, kept) {
            // The new one stays; the old one's copy is not needed.
            (Ok(()), Some(old)) => old.drop_copy(),
            (Err(_), Some(old)) => old.restore(),
            _ => {}
        }
        done
    }

    /// What it takes to put the program that is there back.
    fn keep(&self, kind: &str) -> Option<Kept> {
        let program = self.program(kind)?.to_path_buf();
        if let Ok(target) = fs::read_link(&program) {
            return Some(Kept { program, target: Some(target), copy: None });
        }
        let mut copy = program.as_os_str().to_owned();
        copy.push(".anterior");
        let copy = PathBuf::from(copy);
        fs::copy(&program, &copy).ok()?;
        Some(Kept { program, target: None, copy: Some(copy) })
    }

    /// What was just installed is only used when it is its maker's.
    fn verify(&self, at: usize) -> Result<(), String> {
        let Some((program, args)) = self.verifiers[at].split_first() else { return Ok(()) };
        let installed = self.program(KINDS[at]).ok_or("provedor desconhecido")?;
        let mut command = Command::new(program);
        command.args(args).env("VERONICA_FILE", installed).env("VERONICA_SIGNER", SIGNERS[at]);
        // Its own control: a cancelled download is checked all the same.
        let ran = process::run(&mut command, &Control::default(), CHECK_LIMIT, |_| {});
        if matches!(ran, Ok(End::Done(Some(0)))) {
            return Ok(());
        }
        // Kept aside, so it is never run.
        let mut aside = installed.as_os_str().to_owned();
        aside.push(".nao-verificado");
        let _ = fs::rename(installed, aside);
        Err("a assinatura digital do programa baixado não confere; ele não será usado".into())
    }

    /// The program of an account, pointed at its folder.
    pub(crate) fn of(&self, account: &Account, args: &[&str]) -> Option<Command> {
        let mut command = Command::new(self.program(&account.kind)?);
        command.args(args);
        // A key of the machine would answer in place of the account.
        for name in ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "META_API_KEY"] {
            command.env_remove(name);
        }
        let folder = match account.kind.as_str() {
            "claude-code" => "CLAUDE_CONFIG_DIR",
            "codex" => "CODEX_HOME",
            _ => "XDG_CONFIG_HOME",
        };
        if account.home.is_empty() {
            command.env_remove(folder);
        } else {
            command.env(folder, &account.home);
        }
        Some(command)
    }

    /// Whether the account is logged in. No password or token is kept.
    pub fn check(&self, account: &Account, control: &Control) -> Value {
        let state = |state: &str, detail: &str| json!({"state": state, "detail": detail});
        if self.program(&account.kind).is_none() {
            return state("erro", "conta de chave de API não é conferida no Beta");
        }
        if !self.installed(&account.kind) {
            return state("não instalado", "Ainda não baixado");
        }
        if account.kind == "gemini" {
            let kept = !account.home.is_empty() && Path::new(&account.home).join(accounts::KEY_FILE).is_file();
            return if kept { state("logada", "") } else { state("sem login", "") };
        }
        if account.kind == "muse" {
            return if muse_logged_in(account) { state("logada", "") } else { state("sem login", "") };
        }
        let args: &[&str] = if account.kind == "codex" { &["login", "status"] } else { &["auth", "status"] };
        let Some(mut command) = self.of(account, args) else { return state("erro", "provedor desconhecido") };
        let mut said = String::new();
        let end = process::run(&mut command, control, CHECK_LIMIT, |text| {
            said.push_str(text);
            said.push('\n');
        });
        let code = match end {
            Ok(End::Done(code)) => code,
            Ok(_) => return state("erro", "o programa demorou demais para responder"),
            Err(e) => return state("erro", &e),
        };
        if account.kind == "codex" {
            return if code == Some(0) { state("logada", "") } else { state("sem login", "") };
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Status {
            logged_in: bool,
            #[serde(default)]
            email: Option<String>,
        }
        let json_of = said.find('{').zip(said.rfind('}')).and_then(|(a, b)| said.get(a..=b));
        match json_of.and_then(|j| serde_json::from_str::<Status>(j).ok()) {
            Some(s) if s.logged_in => json!({"state": "logada", "email": s.email.unwrap_or_default()}),
            Some(_) => state("sem login", ""),
            None => state("erro", said.lines().next().unwrap_or("o programa não respondeu")),
        }
    }

    /// Runs the program's own login, telling the link (and code) it shows.
    pub fn login(&self, account: &Account, control: &Control, mut shown: impl FnMut(Value)) -> Result<Value, String> {
        if account.kind == "gemini" {
            return Err("o Gemini entra com uma chave de API, colada na janela da conta".into());
        }
        if !self.installed(&account.kind) {
            return Err("baixe o programa antes de entrar".into());
        }
        if !account.home.is_empty() {
            accounts::prepare(Path::new(&account.home), &account.kind)?;
        }
        let args: &[&str] = if account.kind == "claude-code" { &["auth", "login"] } else { &["login"] };
        let mut command = self.of(account, args).ok_or("provedor desconhecido")?;
        command.env("MUSE_NO_AUTO_UPDATE", "1");
        let paste = account.kind == "claude-code";
        let mut told = false;
        let mut last = String::new();
        let end = process::run(&mut command, control, LOGIN_LIMIT, |text| {
            if let Some(url) = link(text).filter(|_| !told) {
                told = true;
                let code = if account.kind == "muse" { url.split("?code=").nth(1) } else { None };
                shown(json!({"url": url, "code": code.unwrap_or_default(), "paste": paste}));
            }
            if !text.trim().is_empty() {
                last = text.trim().to_string();
            }
        })?;
        match end {
            End::Stopped => Err("login cancelado".into()),
            End::TimedOut => Err("o login demorou demais; tente de novo".into()),
            End::Done(code) => {
                let status = self.check(account, control);
                if status["state"] == "logada" {
                    Ok(status)
                } else {
                    let why = if code == Some(0) { String::new() } else { format!(": {last}") };
                    Err(format!("o login não terminou{why}"))
                }
            }
        }
    }
}

/// The first https address of a line, without the terminal's marks.
fn link(text: &str) -> Option<String> {
    let rest = &text[text.find("https://")?..];
    let end = rest.find(|c: char| c.is_control() || c.is_whitespace() || c == '"').unwrap_or(rest.len());
    Some(rest[..end].to_string())
}

// Only how it logged in is read; the token is skipped.
fn muse_logged_in(account: &Account) -> bool {
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct Meta {
        mechanism: String,
    }
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct Providers {
        meta: Meta,
    }
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct Auth {
        providers: Providers,
    }
    let base = if account.home.is_empty() {
        PathBuf::from(env::var_os(if cfg!(windows) { "USERPROFILE" } else { "HOME" }).unwrap_or_default()).join(".config")
    } else {
        PathBuf::from(&account.home)
    };
    fs::read(base.join("muse/auth.json"))
        .ok()
        .and_then(|d| serde_json::from_slice::<Auth>(&d).ok())
        .is_some_and(|a| a.providers.meta.mechanism == "oauth")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn o_link_sai_sem_as_marcas_do_terminal() {
        let osc = "\u{1b}]8;;https://claude.ai/a?b=1\u{7}https://claude.ai/a?b=1\u{1b}]8;;\u{7}";
        assert_eq!(link(osc).as_deref(), Some("https://claude.ai/a?b=1"));
        assert_eq!(link("local server on http://localhost:1455."), None);
    }

    #[test]
    fn a_versao_e_a_primeira_palavra_x_y_z() {
        assert_eq!(numbers("2.1.30 (Claude Code)").unwrap().1, "2.1.30");
        assert_eq!(numbers("claude 0.74.1-beta.2\n").unwrap().0, [0, 74, 1]);
        assert_eq!(numbers("2.1.0\n").unwrap().1, "2.1.0");
        for text in ["", "<html>erro</html>", "v2.1", "2.1", "1.2.x"] {
            assert!(numbers(text).is_none(), "{text:?}");
        }
    }

    #[test]
    fn so_o_que_e_mais_novo_conta_e_pelos_numeros() {
        assert!(newer("2.1.1", "2.1.0") && newer("2.10.0", "2.9.9") && newer("3.0.0", "2.99.99"));
        assert!(!newer("2.1.0", "2.1.0") && !newer("2.0.9", "2.1.0"));
        assert!(!newer("erro", "2.1.0") && !newer("2.1.0", "erro"));
    }
}

#[cfg(all(test, unix))]
mod linux {
    use super::*;

    #[test]
    fn no_linux_o_app_baixa_o_claude_code() {
        let [claude, ..] = Tools::from_env().installers;
        assert!(claude.last().is_some_and(|line| line.contains("https://claude.ai/install.sh")), "{claude:?}");
    }
}
