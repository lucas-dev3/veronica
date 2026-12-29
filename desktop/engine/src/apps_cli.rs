//! GitHub and GitLab through their own programs, `gh` and `glab`, with the
//! login they already have where the agents run. No shell: the arguments go as
//! a list.
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicBool, Ordering};
use std::thread;
use std::time::Duration;

use serde_json::{json, Value};

use crate::apps_mcp::Tool;
use crate::process::{self, Control, End};
use crate::{apps, db, tools as run};

pub const APPS: [(&str, &str); 2] = [("gh", "GitHub CLI"), ("glab", "GitLab CLI")];

const LIMIT: Duration = Duration::from_secs(120);
/// The code of a login in the browser is good for this long.
const LOGIN: Duration = Duration::from_secs(900);
const ANY: &str = "executar";
/// What `executar` takes. A list of what is accepted: what shows the token or
/// runs other code (auth, config, alias, extension) has aliases of its own.
const GH: [&str; 16] = ["api", "cache", "gist", "issue", "label", "org", "pr", "project", "release", "repo", "ruleset", "run", "search", "secret", "variable", "workflow"];
const GLAB: [&str; 11] = ["api", "ci", "incident", "issue", "label", "milestone", "mr", "release", "repo", "schedule", "variable"];

pub fn is(id: &str) -> bool {
    APPS.iter().any(|a| a.0 == id)
}

/// The tool that takes any command: asked each time, never allowed for good.
pub fn runs_anything(name: &str) -> bool {
    name.split_once("__").is_some_and(|(id, tool)| is(id) && tool == ANY)
}

/// The program, in the PATH or where its installers put it: the engine may not
/// have the PATH of a terminal.
fn find(program: &str) -> Result<PathBuf, String> {
    let file = if cfg!(windows) { format!("{program}.exe") } else { program.to_string() };
    let mut dirs: Vec<PathBuf> = std::env::var_os("PATH").map(|p| std::env::split_paths(&p).collect()).unwrap_or_default();
    if let Some(home) = std::env::var_os("HOME") {
        dirs.push(Path::new(&home).join(".local/bin"));
    }
    dirs.extend(["/usr/local/bin", "/opt/homebrew/bin", "/home/linuxbrew/.linuxbrew/bin"].map(PathBuf::from));
    let site = if program == "gh" { "https://cli.github.com" } else { "https://gitlab.com/gitlab-org/cli" };
    dirs.iter().map(|d| d.join(&file)).find(|p| p.is_file()).ok_or_else(|| format!("não achei o {program} onde os agentes rodam; instale ({site}) e tente de novo"))
}

fn start(program: &Path, args: &[String], dir: &Path, stop: &AtomicBool, tail: bool) -> Result<(String, i32), String> {
    let mut command = Command::new(program);
    command.args(args).current_dir(dir);
    // Nothing waits for an answer or a pager, and no colors reach the model.
    command.envs([("GH_PROMPT_DISABLED", "1"), ("GH_PAGER", "cat"), ("NO_PROMPT", "1"), ("PAGER", "cat"), ("NO_COLOR", "1"), ("GLAB_CHECK_UPDATE", "false")]);
    run::spawn(command, "app", LIMIT, stop, tail)
}

/// Keeps the app with the login the program has; without one, logs in through
/// the browser first. `show` gets the address to open.
pub fn connect(home: &Path, id: &str, cancel: &AtomicBool, show: impl FnMut(&str)) -> Result<(), String> {
    connect_with(home, id, &find(id)?, cancel, show)
}

fn logged_in(program: &Path, stop: &AtomicBool) -> Result<bool, String> {
    let (said, code) = start(program, &["auth".into(), "status".into()], &std::env::temp_dir(), stop, false)?;
    // One of several hosts without a login fails the whole answer.
    Ok(code == 0 || said.contains("Logged in to"))
}

/// Runs `auth login`, which waits for the user in the browser.
fn login(id: &str, program: &Path, cancel: &AtomicBool, mut show: impl FnMut(&str)) -> Result<(), String> {
    let host = if id == "gh" { "github.com" } else { "gitlab.com" };
    let mut command = Command::new(program);
    command.args(["auth", "login", "--hostname", host, "--git-protocol", "https", "--web"]).current_dir(std::env::temp_dir());
    command.envs([("GH_PROMPT_DISABLED", "1"), ("NO_PROMPT", "1"), ("NO_COLOR", "1"), ("GLAB_CHECK_UPDATE", "false")]);
    let control = Control::default();
    let done = AtomicBool::new(false);
    let (mut code, mut last) = (String::new(), String::new());
    let end = thread::scope(|scope| {
        scope.spawn(|| {
            while !done.load(Ordering::SeqCst) {
                if cancel.load(Ordering::SeqCst) {
                    control.stop();
                }
                thread::sleep(Duration::from_millis(100));
            }
        });
        let end = process::run(&mut command, &control, LOGIN, |line| {
            if let Some((_, found)) = line.split_once("one-time code: ") {
                code = found.trim().to_string();
            } else if let Some(at) = line.find("https://") {
                // gh prints the address; glab only when it cannot open it.
                let url = line[at..].split_whitespace().next().unwrap_or_default();
                match code.is_empty() {
                    true => show(url),
                    // The code goes with the address, for the screen to show.
                    false => show(&format!("{url}#codigo={code}")),
                }
            }
            if !line.trim().is_empty() {
                last = line.chars().take(200).collect();
            }
        });
        done.store(true, Ordering::SeqCst);
        end
    })?;
    match end {
        End::Done(Some(0)) => Ok(()),
        End::Stopped => Err("conexão cancelada".into()),
        End::TimedOut => Err("o login não foi autorizado a tempo; tente de novo".into()),
        End::Done(_) => Err(format!("o {id} não conseguiu entrar: {last}")),
    }
}

fn connect_with(home: &Path, id: &str, program: &Path, cancel: &AtomicBool, show: impl FnMut(&str)) -> Result<(), String> {
    let name = APPS.iter().find(|a| a.0 == id).ok_or_else(|| format!("o app \"{id}\" não existe"))?.1;
    if !logged_in(program, cancel)? {
        login(id, program, cancel, show)?;
        if !logged_in(program, cancel)? {
            return Err(format!("o {id} continua sem login"));
        }
    }
    let record = json!({"name": name, "values": {}}).to_string();
    db::open(home)?.execute("insert or replace into servers (id, record) values (?1, ?2)", [id, &record]).map_err(db::said)?;
    Ok(())
}

fn number(input: &Value, key: &str) -> Result<String, String> {
    input[key].as_u64().filter(|n| *n > 0).map(|n| n.to_string()).ok_or_else(|| format!("informe {key} como um número"))
}

/// The command line of a call.
fn arguments(id: &str, tool: &str, input: &Value) -> Result<Vec<String>, String> {
    let gh = id == "gh";
    let words = |line: &str| line.split(' ').map(String::from).collect::<Vec<_>>();
    if tool == ANY {
        let args: Vec<String> = input["argumentos"].as_array().and_then(|a| a.iter().map(|v| v.as_str().map(String::from)).collect()).unwrap_or_default();
        let first = args.first().ok_or("informe os argumentos, em lista, começando pelo comando")?;
        let accepted: &[&str] = if gh { &GH } else { &GLAB };
        if !accepted.contains(&first.as_str()) {
            return Err(format!("o comando \"{first}\" não é aceito aqui"));
        }
        return Ok(args);
    }
    let state = input["estado"].as_str().unwrap_or_default();
    // glab has a flag for each state; open is what it lists without one.
    let filtered = |line: &str, merged: bool| {
        let mut args = words(line);
        match state {
            "" | "open" | "opened" => {}
            "closed" | "all" if gh => args.extend(["--state".into(), state.into()]),
            "merged" if gh && merged => args.extend(["--state".into(), state.into()]),
            "closed" => args.push("--closed".into()),
            "all" => args.push("--all".into()),
            "merged" if merged => args.push("--merged".into()),
            _ => return Err(format!("estado desconhecido: {state}")),
        }
        Ok::<_, String>(args)
    };
    let with = |mut args: Vec<String>, key: &str| {
        args.push(number(input, key)?);
        Ok::<_, String>(args)
    };
    let mut args = match (gh, tool) {
        (true, "listar_prs") => filtered("pr list --limit 30", true)?,
        (true, "ver_pr") => {
            let mut args = with(words("pr view"), "numero")?;
            args.extend(words("--json number,title,body,state,author,url,headRefName,baseRefName,mergeable,reviews,comments,statusCheckRollup"));
            args
        }
        (true, "diff_pr") => with(words("pr diff"), "numero")?,
        (true, "listar_issues") => filtered("issue list --limit 30", false)?,
        (true, "ver_issue") => {
            let mut args = with(words("issue view"), "numero")?;
            args.extend(words("--json number,title,body,state,author,labels,url,comments"));
            args
        }
        (true, "listar_execucoes") => words("run list --limit 20"),
        (true, "log_execucao") => {
            let mut args = with(words("run view"), "id")?;
            args.push("--log-failed".into());
            args
        }
        (false, "listar_mrs") => filtered("mr list --per-page 30", true)?,
        (false, "ver_mr") => with(words("mr view --comments"), "numero")?,
        (false, "diff_mr") => with(words("mr diff"), "numero")?,
        (false, "listar_issues") => filtered("issue list --per-page 30", false)?,
        (false, "ver_issue") => with(words("issue view --comments"), "numero")?,
        (false, "listar_pipelines") => words("ci list --per-page 20"),
        (false, "ver_pipeline") => with(words("ci get --with-job-details --pipeline-id"), "id")?,
        (false, "log_job") => with(words("ci trace"), "id")?,
        _ => return Err(format!("ferramenta desconhecida: {tool}")),
    };
    let repo = input["repositorio"].as_str().unwrap_or_default();
    if !repo.is_empty() {
        // These tools do not ask: a server of anyone's choosing would get the
        // token, so only a path on the one already set up is taken.
        let parts: Vec<&str> = repo.split('/').collect();
        let path = parts.len() >= 2 && (!gh || parts.len() == 2) && !parts[0].contains('.') && parts.iter().all(|p| !p.is_empty());
        if !path || repo.starts_with('-') || !repo.chars().all(|c| c.is_ascii_alphanumeric() || "._-/".contains(c)) {
            return Err(format!("repositório inválido: {repo}"));
        }
        args.extend(["--repo".into(), repo.into()]);
    }
    Ok(args)
}

/// The tools of one of the two, as its server would list them.
pub fn tools(id: &str) -> Vec<Tool> {
    let gh = id == "gh";
    let repo = json!({"type": "string", "description": if gh { "dono/repositorio; vazio: o da pasta de trabalho" } else { "grupo/projeto; vazio: o da pasta de trabalho" }});
    let one = |name: &str, about: &str, key: Option<&str>, states: &[&str]| {
        let mut properties = json!({"repositorio": repo.clone()});
        if let Some(key) = key {
            properties[key] = json!({"type": "integer"});
        }
        if !states.is_empty() {
            properties["estado"] = json!({"type": "string", "enum": states, "description": "Vazio: os abertos"});
        }
        Tool { name: name.into(), description: about.into(), schema: json!({"type": "object", "properties": properties, "required": key.into_iter().collect::<Vec<_>>()}), read_only: true }
    };
    let states: &[&str] = &["open", "closed", "merged", "all"];
    let issues: &[&str] = &["open", "closed", "all"];
    let mut all = if gh {
        vec![
            one("listar_prs", "Lista os pull requests.", None, states),
            one("ver_pr", "Mostra um pull request, com revisões, comentários e verificações.", Some("numero"), &[]),
            one("diff_pr", "Mostra o diff de um pull request.", Some("numero"), &[]),
            one("listar_issues", "Lista as issues.", None, issues),
            one("ver_issue", "Mostra uma issue, com os comentários.", Some("numero"), &[]),
            one("listar_execucoes", "Lista as execuções do GitHub Actions.", None, &[]),
            one("log_execucao", "Mostra o log do que falhou numa execução.", Some("id"), &[]),
        ]
    } else {
        vec![
            one("listar_mrs", "Lista os merge requests.", None, states),
            one("ver_mr", "Mostra um merge request, com os comentários.", Some("numero"), &[]),
            one("diff_mr", "Mostra o diff de um merge request.", Some("numero"), &[]),
            one("listar_issues", "Lista as issues.", None, issues),
            one("ver_issue", "Mostra uma issue, com os comentários.", Some("numero"), &[]),
            one("listar_pipelines", "Lista os pipelines.", None, &[]),
            one("ver_pipeline", "Mostra um pipeline e os seus jobs.", Some("id"), &[]),
            one("log_job", "Mostra o log de um job.", Some("id"), &[]),
        ]
    };
    all.push(Tool {
        name: ANY.into(),
        description: format!("Qualquer outro comando do {id} (criar, comentar, fazer merge, api). Os argumentos vão em lista, sem o nome do programa e sem shell, por exemplo [\"issue\", \"create\", \"--title\", \"...\"]. Só comandos do serviço (como pr, mr, issue, repo, release, api); auth, config, alias e extensões não são aceitos."),
        schema: json!({"type": "object", "properties": {"argumentos": {"type": "array", "items": {"type": "string"}}}, "required": ["argumentos"]}),
        read_only: false,
    });
    all
}

/// Runs a tool of one of the two in the folder of the agent.
pub fn call(home: &Path, name: &str, input: &Value, workdir: &Path, stop: &AtomicBool) -> Result<String, String> {
    let (id, _) = apps::split(name).ok_or_else(|| format!("ferramenta desconhecida: {name}"))?;
    call_with(home, name, input, workdir, stop, &find(id)?)
}

fn call_with(home: &Path, name: &str, input: &Value, workdir: &Path, stop: &AtomicBool, program: &Path) -> Result<String, String> {
    let (id, tool) = name.split_once("__").filter(|(id, _)| is(id)).ok_or_else(|| format!("ferramenta desconhecida: {name}"))?;
    let connected: i64 = db::open(home)?.query_row("select count(*) from servers where id = ?1", [id], |r| r.get(0)).map_err(db::said)?;
    if connected == 0 {
        return Err(format!("o {id} não está conectado"));
    }
    match start(program, &arguments(id, tool, input)?, workdir, stop, tool.starts_with("log_"))? {
        (said, 0) => Ok(said),
        (said, code) => Err(format!("{said}\n{id} saiu com o código {code}")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::permit;

    fn line(id: &str, tool: &str, input: Value) -> String {
        arguments(id, tool, &input).map(|a| a.join(" ")).unwrap_or_else(|e| format!("erro: {e}"))
    }

    #[test]
    fn os_argumentos_de_cada_ferramenta() {
        assert_eq!(line("gh", "listar_prs", json!({})), "pr list --limit 30");
        assert_eq!(line("gh", "listar_prs", json!({"estado": "merged", "repositorio": "a/b"})), "pr list --limit 30 --state merged --repo a/b");
        assert_eq!(line("gh", "log_execucao", json!({"id": 7})), "run view 7 --log-failed");
        assert_eq!(line("glab", "listar_mrs", json!({"estado": "merged"})), "mr list --per-page 30 --merged");
        assert_eq!(line("glab", "ver_pipeline", json!({"id": 9})), "ci get --with-job-details --pipeline-id 9");
        for tool in tools("gh").iter().chain(&tools("glab")) {
            assert_eq!(tool.read_only, tool.name != ANY, "{}", tool.name);
        }
    }

    #[test]
    fn o_que_nao_entra_na_linha_de_comando() {
        assert!(line("gh", "ver_pr", json!({"numero": "--web"})).starts_with("erro"));
        assert!(line("gh", "listar_prs", json!({"repositorio": "--web"})).starts_with("erro"));
        for repo in ["evil.com/a/b", "https://evil.com/a/b", "git@evil.com:a/b", "evil.com/a", "a"] {
            for (id, tool) in [("gh", "listar_prs"), ("glab", "listar_mrs")] {
                assert!(line(id, tool, json!({"repositorio": repo})).starts_with("erro"), "{id} {repo}");
            }
        }
        assert_eq!(line("glab", "listar_mrs", json!({"repositorio": "grupo/sub/projeto"})), "mr list --per-page 30 --repo grupo/sub/projeto");
        assert!(line("gh", "listar_issues", json!({"estado": "merged"})).starts_with("erro"));
        for first in ["auth", "config", "conf", "alias", "extension", "extensions", "ext", "minha-extensao", "-R"] {
            for id in ["gh", "glab"] {
                assert!(line(id, ANY, json!({"argumentos": [first, "x"]})).starts_with("erro"), "{id} {first}");
            }
        }
        assert_eq!(line("gh", ANY, json!({"argumentos": ["pr", "create", "--title", "a; rm -rf /"]})), "pr create --title a; rm -rf /");
    }

    #[test]
    fn executar_pergunta_sempre() {
        let home = apps::tests::home("cli-permissao");
        permit::remember(&home, "a", &home, "gh__executar", &json!({})).unwrap();
        db::open(&home).unwrap().execute("insert into allowed values ('a', 'app', 'glab__executar')", []).unwrap();
        for name in ["gh__executar", "glab__executar"] {
            assert!(!permit::app_card_for(&home, "a", name, false).unwrap().always);
        }
        assert_eq!(permit::rules(&home, "a").unwrap().len(), 1);
    }

    /// A program that answers as `gh`: what it got, or a login refused.
    #[cfg(unix)]
    fn fake(home: &Path, name: &str, body: &str) -> PathBuf {
        use std::os::unix::fs::PermissionsExt;
        let file = home.join(name);
        std::fs::write(&file, format!("#!/bin/sh\n{body}\n")).unwrap();
        std::fs::set_permissions(&file, std::fs::Permissions::from_mode(0o755)).unwrap();
        file
    }

    #[test]
    #[cfg(unix)]
    fn de_um_log_longo_fica_o_fim() {
        let home = apps::tests::home("cli-log");
        let long = fake(&home, "longo", "head -c 100000 /dev/zero | tr '\\0' x; echo ERRO-NO-FIM");
        let (said, _) = start(&long, &[], &home, &AtomicBool::new(false), true).unwrap();
        assert!(said.ends_with("ERRO-NO-FIM\n") && said.starts_with("[warning"), "{}", &said[said.len() - 40..]);
    }

    #[test]
    #[cfg(unix)]
    fn sem_login_abre_o_navegador_com_o_codigo() {
        let home = apps::tests::home("cli-web");
        let body = r#"cd "$(dirname "$0")"
if [ "$2" = status ]; then [ -f feito ]; exit; fi
echo "$*" > pedido
echo "! First copy your one-time code: ABCD-1234" >&2
echo "Open this URL to continue in your web browser: https://github.com/login/device" >&2
touch feito"#;
        let gh = fake(&home, "gh", body);
        let mut shown = Vec::new();
        connect_with(&home, "gh", &gh, &AtomicBool::new(false), |url| shown.push(url.to_string())).unwrap();
        assert_eq!(shown, ["https://github.com/login/device#codigo=ABCD-1234"]);
        assert_eq!(std::fs::read_to_string(home.join("pedido")).unwrap(), "auth login --hostname github.com --git-protocol https --web\n");
    }

    #[test]
    #[cfg(unix)]
    fn cancelar_o_login_encerra_o_programa() {
        let home = apps::tests::home("cli-cancela");
        let gh = fake(&home, "gh", r#"[ "$2" = status ] && exit 1; echo https://github.com/login/device; sleep 30"#);
        let cancel = AtomicBool::new(false);
        let done = connect_with(&home, "gh", &gh, &cancel, |_| cancel.store(true, Ordering::SeqCst));
        assert!(done.is_err(), "{done:?}");
        assert!(crate::apps_servers::load(&home, "gh").unwrap().is_none());
    }

    #[test]
    #[cfg(unix)]
    fn conecta_com_o_login_que_ja_existe_e_roda_na_pasta_do_agente() {
        let home = apps::tests::home("cli");
        let stop = AtomicBool::new(false);
        let gh = fake(&home, "gh", r#"echo "$*"; pwd"#);
        let call = |input: Value| call_with(&home, "gh__ver_pr", &input, &home, &stop, &gh);
        assert!(call(json!({"numero": 1})).unwrap_err().contains("não está conectado"));

        let out = fake(&home, "fora", "echo 'You are not logged in'; exit 1");
        assert!(connect_with(&home, "gh", &out, &stop, |_| {}).unwrap_err().contains("não conseguiu entrar"));
        connect_with(&home, "gh", &fake(&home, "um", "echo 'Logged in to github.com'; exit 1"), &stop, |_| panic!("no login")).unwrap();

        let said = call(json!({"numero": 1})).unwrap();
        assert!(said.starts_with("pr view 1 --json") && said.contains(&*home.file_name().unwrap().to_string_lossy()), "{said}");
        let (found, warnings) = apps::tools(&home, &["gh".to_string()]);
        assert_eq!((found.len(), warnings.len()), (8, 0));
        apps::disconnect(&home, "gh").unwrap();
        assert!(call(json!({"numero": 1})).is_err());
    }
}
