//! A skill downloaded from a link of GitHub, to wait for the user's yes.
use std::fs;
use std::io::Read;
use std::path::Path;
use std::time::Duration;

use serde::Serialize;
use serde_json::Value;

use crate::process::Control;
use crate::skills::{self, Preview, BYTES_MAX, FILES_MAX};

const LINK: &str = "o link precisa ser https://github.com/<dono>/<repo>, com ou sem /tree/<ref>/<caminho>";
const PATIENCE: Duration = Duration::from_secs(30);
/// The list of files of a repository; more than this comes truncated anyway.
const TREE_MAX: u64 = 16 << 20;

/// Where GitHub answers: the tests have servers of their own.
#[derive(Clone)]
pub struct Bases {
    pub api: String,
    pub raw: String,
}

impl Default for Bases {
    fn default() -> Bases {
        Bases { api: "https://api.github.com".into(), raw: "https://raw.githubusercontent.com".into() }
    }
}

/// One of the skills under a link that is not itself one.
#[derive(Debug, Serialize)]
pub struct Choice {
    /// The folder in the repository.
    pub path: String,
    /// The link to inspect for it.
    pub source: String,
}

#[derive(Debug)]
pub enum Found {
    Skill(Preview),
    Choices(Vec<Choice>),
}

struct Link {
    owner: String,
    repo: String,
    reference: String,
    path: String,
}

pub(crate) fn decoded(text: &str) -> String {
    let bytes = text.as_bytes();
    let (mut out, mut i) = (Vec::new(), 0);
    while i < bytes.len() {
        let hex = bytes.get(i + 1..i + 3).and_then(|h| std::str::from_utf8(h).ok()).filter(|_| bytes[i] == b'%');
        match hex.and_then(|h| u8::from_str_radix(h, 16).ok()) {
            Some(byte) => (out.push(byte), i += 3),
            None => (out.push(bytes[i]), i += 1),
        };
    }
    String::from_utf8_lossy(&out).into_owned()
}

pub(crate) fn encoded(path: &str) -> String {
    path.bytes()
        .map(|b| if b.is_ascii_alphanumeric() || b"-._~/".contains(&b) { char::from(b).to_string() } else { format!("%{b:02X}") })
        .collect()
}

/// A branch with "/" in its name is not told apart from the path.
fn parse(url: &str) -> Result<Link, String> {
    let rest = url.trim().strip_prefix("https://github.com/").ok_or(LINK)?;
    let rest = rest.split(['?', '#']).next().unwrap_or_default().trim_end_matches('/');
    let parts: Vec<String> = rest.split('/').map(decoded).collect();
    let name = |n: &str| !n.is_empty() && n != "." && n != ".." && n.bytes().all(|c| c.is_ascii_alphanumeric() || b"-._".contains(&c));
    let (owner, repo, reference, path) = match parts.as_slice() {
        [owner, repo] => (owner, repo.strip_suffix(".git").unwrap_or(repo), "HEAD", String::new()),
        [owner, repo, tree, reference, path @ ..] if tree == "tree" => (owner, repo.as_str(), reference.as_str(), path.join("/")),
        _ => return Err(LINK.into()),
    };
    let dots = |p: &str| p == "." || p == "..";
    if !name(owner) || !name(repo) || reference.is_empty() || dots(reference) || reference.contains('/') || path.split('/').any(dots) {
        return Err(LINK.into());
    }
    Ok(Link { owner: owner.clone(), repo: repo.into(), reference: reference.into(), path })
}

/// At most `limit` bytes of what `url` answers.
fn get(agent: &ureq::Agent, url: &str, limit: u64) -> Result<Vec<u8>, String> {
    let silent = |e: String| format!("o GitHub não respondeu: {e}");
    let mut response = agent.get(url).header("User-Agent", "veronica/0.1").call().map_err(|e| match e {
        ureq::Error::StatusCode(404) => "o GitHub não achou o repositório, a referência ou o arquivo (um repositório privado não pode ser lido)".into(),
        ureq::Error::StatusCode(403 | 429) => "o GitHub recusou o acesso; o limite de pedidos sem login (60 por hora) pode ter acabado".into(),
        ureq::Error::StatusCode(code) => format!("o GitHub respondeu com o erro {code}"),
        other => silent(other.to_string()),
    })?;
    let mut body = Vec::new();
    response.body_mut().as_reader().take(limit + 1).read_to_end(&mut body).map_err(|e| silent(e.to_string()))?;
    Ok(body)
}

/// A path of the repository that stays inside the folder it is written in.
fn inside(path: &str) -> bool {
    path.split('/').all(|p| !p.is_empty() && p != "." && p != ".." && !p.contains(['\\', ':']))
}

/// One file of the skill: its path in it and in the repository.
struct File {
    name: String,
    path: String,
    executable: bool,
}

fn download(agent: &ureq::Agent, bases: &Bases, link: &Link, files: &[File], into: &Path, control: &Control) -> Result<(), String> {
    let failed = |e: std::io::Error| format!("não deu para gravar a skill: {e}");
    let mut total = 0;
    for file in files {
        // The app is closing.
        if control.stopped() {
            return Err("o download foi interrompido".into());
        }
        let url = format!("{}/{}/{}/{}/{}", bases.raw, link.owner, link.repo, encoded(&link.reference), encoded(&file.path));
        let body = get(agent, &url, BYTES_MAX - total)?;
        total += body.len() as u64;
        if total > BYTES_MAX {
            return Err(skills::too_big());
        }
        let to = into.join(&file.name);
        fs::create_dir_all(to.parent().unwrap_or(into)).map_err(failed)?;
        fs::write(&to, body).map_err(failed)?;
        #[cfg(unix)]
        if file.executable {
            fs::set_permissions(&to, std::os::unix::fs::PermissionsExt::from_mode(0o755)).map_err(failed)?;
        }
    }
    Ok(())
}

/// Reads the skill a link points at, without installing it.
pub fn inspect(home: &Path, url: &str, bases: &Bases, control: &Control) -> Result<Found, String> {
    let link = parse(url)?;
    let agent: ureq::Agent = ureq::Agent::config_builder().timeout_global(Some(PATIENCE)).build().into();
    let tree = format!("{}/repos/{}/{}/git/trees/{}?recursive=1", bases.api, link.owner, link.repo, encoded(&link.reference));
    let body = get(&agent, &tree, TREE_MAX)?;
    let tree: Value = serde_json::from_slice(&body).map_err(|_| "o GitHub respondeu de um jeito ilegível")?;
    if tree["truncated"] == true || body.len() as u64 > TREE_MAX {
        return Err("o repositório é grande demais: o GitHub não lista todos os arquivos dele".into());
    }
    let prefix = if link.path.is_empty() { String::new() } else { format!("{}/", link.path) };
    let under: Vec<(&str, &Value)> = tree["tree"]
        .as_array()
        .ok_or("o GitHub respondeu de um jeito ilegível")?
        .iter()
        .filter_map(|e| Some((e["path"].as_str()?.strip_prefix(&prefix)?, e)))
        .collect();
    if !under.iter().any(|(name, e)| *name == "SKILL.md" && e["type"] == "blob") {
        let mut choices: Vec<Choice> = under
            .iter()
            .filter(|(_, e)| e["type"] == "blob")
            .filter_map(|(name, _)| name.strip_suffix("/SKILL.md").filter(|_| inside(name)))
            .map(|folder| {
                let path = format!("{prefix}{folder}");
                let source = format!("https://github.com/{}/{}/tree/{}/{}", link.owner, link.repo, encoded(&link.reference), encoded(&path));
                Choice { path, source }
            })
            .collect();
        choices.sort_by(|a, b| a.path.cmp(&b.path));
        return match choices.is_empty() {
            false => Ok(Found::Choices(choices)),
            true if under.is_empty() && !prefix.is_empty() => Err(format!("o caminho {} não existe no repositório", link.path)),
            true => Err("não há SKILL.md nesse caminho nem nas pastas dele".into()),
        };
    }
    let mut files = Vec::new();
    let mut size = 0;
    for (name, entry) in under {
        if entry["mode"] == "120000" {
            return Err(format!("o link simbólico {name} não é aceito"));
        }
        if entry["type"] != "blob" {
            continue;
        }
        if !inside(name) {
            return Err(format!("o caminho {name:?} não é aceito"));
        }
        size += entry["size"].as_u64().unwrap_or(0);
        files.push(File { name: name.into(), path: format!("{prefix}{name}"), executable: entry["mode"] == "100755" });
    }
    if files.len() > FILES_MAX {
        return Err(skills::too_many_files());
    }
    if size > BYTES_MAX {
        return Err(skills::too_big());
    }
    let (token, into) = skills::stage(home)?;
    download(&agent, bases, &link, &files, &into, control).inspect_err(|_| {
        let _ = fs::remove_dir_all(&into);
    })?;
    skills::preview(home, &token).map(Found::Skill)
}

/// The source as it is read, to be shown: a link without what GitHub is not
/// asked about (after "#" or "?"), a folder where it really is.
pub fn origin(source: &str) -> String {
    let Ok(link) = parse(source) else {
        let Ok(real) = Path::new(source).canonicalize() else { return source.into() };
        // Windows gives the long form of the disk.
        return real.display().to_string().trim_start_matches(r"\\?\").into();
    };
    let repo = format!("https://github.com/{}/{}", link.owner, link.repo);
    match (link.reference.as_str(), link.path.as_str()) {
        ("HEAD", "") => repo,
        (reference, "") => format!("{repo}/tree/{}", encoded(reference)),
        (reference, path) => format!("{repo}/tree/{}/{}", encoded(reference), encoded(path)),
    }
}

/// What an install reads, in Settings and in the conversation: a link, or a
/// folder of this computer.
pub fn read_source(home: &Path, source: &str, bases: &Bases, control: &Control) -> Result<Found, String> {
    let source = source.trim();
    if source.starts_with("https://") || source.starts_with("http://") {
        return inspect(home, source, bases, control);
    }
    if !Path::new(source).is_absolute() {
        return Err("informe uma pasta do computador ou um link https://github.com/…".into());
    }
    skills::inspect(home, Path::new(source)).map(Found::Skill)
}

#[cfg(test)]
pub(crate) mod tests {
    use std::collections::HashMap;
    use std::path::PathBuf;
    use std::sync::Arc;
    use std::thread;

    use serde_json::json;

    use super::*;

    const MANIFEST: &str = "---\nname: resumo\ndescription: faz: resumos\n---\n";

    pub(crate) fn home(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-github-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        dir
    }

    /// A GitHub that answers each url with what is given for it; 404 else.
    pub(crate) fn github(answers: Vec<(&str, u16, String)>) -> Bases {
        let http = Arc::new(tiny_http::Server::http("127.0.0.1:0").unwrap());
        let host = format!("http://{}", http.server_addr().to_ip().unwrap());
        let answers: HashMap<String, (u16, String)> = answers.into_iter().map(|(u, c, b)| (u.to_string(), (c, b))).collect();
        thread::spawn(move || {
            for request in http.incoming_requests() {
                let (code, body) = answers.get(request.url()).cloned().unwrap_or((404, String::new()));
                let _ = request.respond(tiny_http::Response::from_string(body).with_status_code(code));
            }
        });
        Bases { api: format!("{host}/api"), raw: format!("{host}/raw") }
    }

    pub(crate) fn blob(path: &str, mode: &str, size: u64) -> Value {
        json!({"path": path, "type": "blob", "mode": mode, "size": size})
    }

    pub(crate) fn tree(entries: Vec<Value>) -> String {
        json!({"tree": entries, "truncated": false}).to_string()
    }

    const HEAD: &str = "/api/repos/dono/repo/git/trees/HEAD?recursive=1";
    const URL: &str = "https://github.com/dono/repo";

    fn skill(found: Result<Found, String>) -> Preview {
        match found.unwrap() {
            Found::Skill(preview) => preview,
            other => panic!("{other:?}"),
        }
    }

    fn refused(home: &Path, url: &str, bases: &Bases) -> String {
        let why = inspect(home, url, bases, &Control::default()).unwrap_err();
        assert!(fs::read_dir(home.join("skills")).map_or(true, |mut d| d.next().is_none()), "{why}");
        why
    }

    #[test]
    fn o_link_do_repositorio_baixa_a_skill_que_esta_na_raiz() {
        let bases = github(vec![
            (HEAD, 200, tree(vec![blob("SKILL.md", "100644", 40), json!({"path": "scripts", "type": "tree", "mode": "040000"}), blob("scripts/um dois.sh", "100755", 7)])),
            ("/raw/dono/repo/HEAD/SKILL.md", 200, MANIFEST.into()),
            ("/raw/dono/repo/HEAD/scripts/um%20dois.sh", 200, "echo oi".into()),
        ]);
        let home = home("raiz");
        for url in [URL, "https://github.com/dono/repo/", "https://github.com/dono/repo.git"] {
            let seen = skill(inspect(&home, url, &bases, &Control::default()));
            assert_eq!((seen.name.as_str(), seen.description.as_str()), ("resumo", "faz: resumos"), "{url}");
            assert_eq!(seen.files, ["SKILL.md", "scripts/um dois.sh"]);
            skills::install(&home, &seen.token, true).unwrap();
        }
        assert_eq!(fs::read_to_string(home.join("skills/resumo/scripts/um dois.sh")).unwrap(), "echo oi");
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert!(fs::metadata(home.join("skills/resumo/scripts/um dois.sh")).unwrap().permissions().mode() & 0o100 != 0);
        }
    }

    #[test]
    fn o_link_com_tree_baixa_so_o_caminho() {
        let bases = github(vec![
            ("/api/repos/dono/repo/git/trees/v1?recursive=1", 200, tree(vec![blob("LEIA.md", "100644", 1), blob("skills/resumo/SKILL.md", "100644", 40), blob("skills/resumo-2/SKILL.md", "100644", 40)])),
            ("/raw/dono/repo/v1/skills/resumo/SKILL.md", 200, MANIFEST.into()),
        ]);
        let seen = skill(inspect(&home("caminho"), "https://github.com/dono/repo/tree/v1/skills/resumo", &bases, &Control::default()));
        assert_eq!(seen.files, ["SKILL.md"]);
    }

    #[test]
    fn um_caminho_com_varias_skills_devolve_a_escolha() {
        let listed = tree(vec![blob("skills/b/SKILL.md", "100644", 1), blob("skills/a c/SKILL.md", "100644", 1), blob("outra/SKILL.md", "100644", 1)]);
        let bases = github(vec![("/api/repos/dono/repo/git/trees/main?recursive=1", 200, listed)]);
        let home = home("escolha");
        let Ok(Found::Choices(found)) = inspect(&home, "https://github.com/dono/repo/tree/main/skills", &bases, &Control::default()) else { panic!() };
        let said: Vec<(&str, &str)> = found.iter().map(|c| (c.path.as_str(), c.source.as_str())).collect();
        assert_eq!(said, [
            ("skills/a c", "https://github.com/dono/repo/tree/main/skills/a%20c"),
            ("skills/b", "https://github.com/dono/repo/tree/main/skills/b"),
        ]);
        assert!(!home.join("skills").exists());
    }

    #[test]
    fn o_motivo_de_o_github_nao_entregar_e_dito() {
        let home = home("erros");
        for (code, said) in [(403, "limite de pedidos"), (429, "limite de pedidos"), (404, "não achou"), (500, "erro 500")] {
            let why = refused(&home, URL, &github(vec![(HEAD, code, String::new())]));
            assert!(why.contains(said), "{code}: {why}");
        }
        // One that hangs up without answering.
        let gone = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let at = format!("http://{}", gone.local_addr().unwrap());
        thread::spawn(move || gone.incoming().for_each(drop));
        let down = Bases { api: at.clone(), raw: at };
        assert!(refused(&home, URL, &down).starts_with("o GitHub não respondeu"));
        let empty = github(vec![(HEAD, 200, tree(vec![blob("LEIA.md", "100644", 1)]))]);
        assert!(refused(&home, URL, &empty).contains("não há SKILL.md"));
        let other = github(vec![("/api/repos/dono/repo/git/trees/main?recursive=1", 200, tree(vec![blob("SKILL.md", "100644", 1)]))]);
        assert_eq!(refused(&home, "https://github.com/dono/repo/tree/main/nao/ha", &other), "o caminho nao/ha não existe no repositório");
    }

    #[test]
    fn so_links_do_github_sao_lidos() {
        let home = home("links");
        let bases = github(vec![]);
        for url in ["http://github.com/dono/repo", "https://gitlab.com/dono/repo", "https://github.com/dono", "https://github.com/dono/repo/blob/main/SKILL.md", "https://github.com/../repo", "https://github.com/dono/repo/tree/main/%2E%2E/x", "https://github.com/dono/repo/tree/..%2F..%2F..%2Foutro%2Frepo", "https://github.com/dono/repo/tree/a%2Fb/x", "https://github.com/dono/repo/tree/%2F", "https://github.com/dono/repo/tree/%2E%2E/x"] {
            assert_eq!(refused(&home, url, &bases), LINK, "{url}");
        }
    }

    #[test]
    fn arvore_truncada_link_simbolico_e_caminho_para_fora_sao_recusados() {
        let home = home("recusas");
        let truncated = json!({"tree": [blob("SKILL.md", "100644", 1)], "truncated": true}).to_string();
        assert!(refused(&home, URL, &github(vec![(HEAD, 200, truncated)])).contains("grande demais"));
        for (bad, said) in [(blob("atalho", "120000", 4), "link simbólico"), (blob("../fora", "100644", 1), "não é aceito"), (blob("a/../../fora", "100644", 1), "não é aceito"), (blob("a\\..\\fora", "100644", 1), "não é aceito")] {
            let why = refused(&home, URL, &github(vec![(HEAD, 200, tree(vec![blob("SKILL.md", "100644", 1), bad]))]));
            assert!(why.contains(said), "{why}");
        }
    }

    #[test]
    fn os_limites_e_uma_falha_no_meio_nao_deixam_resto() {
        let home = home("limites");
        let many = (0..FILES_MAX).map(|i| blob(&format!("a/{i}"), "100644", 0)).chain([blob("SKILL.md", "100644", 1)]).collect();
        assert_eq!(refused(&home, URL, &github(vec![(HEAD, 200, tree(many))])), skills::too_many_files());
        let big = tree(vec![blob("SKILL.md", "100644", BYTES_MAX + 1)]);
        assert_eq!(refused(&home, URL, &github(vec![(HEAD, 200, big)])), skills::too_big());
        // The size the list says is not trusted.
        let lies = github(vec![
            (HEAD, 200, tree(vec![blob("SKILL.md", "100644", 1)])),
            ("/raw/dono/repo/HEAD/SKILL.md", 200, "x".repeat(BYTES_MAX as usize + 1)),
        ]);
        assert_eq!(refused(&home, URL, &lies), skills::too_big());
        let half = github(vec![
            (HEAD, 200, tree(vec![blob("SKILL.md", "100644", 40), blob("some", "100644", 1)])),
            ("/raw/dono/repo/HEAD/SKILL.md", 200, MANIFEST.into()),
        ]);
        assert!(refused(&home, URL, &half).contains("não achou"));
    }
}
