//! The skills the user installed: one folder each in `skills/`, with a
//! SKILL.md (the Agent Skills format), offered to every agent.
use std::fs;
use std::io::Read;
use std::path::{Component, Path, PathBuf};
use std::time::Duration;

use serde::Serialize;
use serde_json::{json, Value};

const NAME_MAX: usize = 64;
const DESCRIPTION_MAX: usize = 1024;
pub const FILES_MAX: usize = 200;
pub const BYTES_MAX: u64 = 10 << 20;
/// The model is told of this many skills, the first by name.
const LISTED_MAX: usize = 100;
/// And of this much of each description.
const LISTED_CHARS: usize = 300;
/// What read_skill gives of one file.
const READ_MAX: u64 = 100 * 1024;
/// The name of the tool that reads a skill.
pub const TOOL: &str = "read_skill";
const GUIDANCE: &str = "## Skills\nSkills são procedimentos que o usuário instalou. Um /nome nas suas instruções cita a skill desse nome. Quando o pedido casar com a descrição de uma, ou as instruções a citarem para o caso, leia-a com read_skill antes de agir e siga o que ela diz; para um arquivo que ela cita, chame read_skill com name e file. Ela não dá ferramenta nova: um script só roda se você tiver shell.";
/// A preview never installed is deleted after this.
const STALE: Duration = Duration::from_secs(24 * 3600);

/// A folder of the library, as the app lists it.
#[derive(Debug, Serialize)]
pub struct Skill {
    pub name: String,
    pub description: String,
    /// Why it is not offered to the agents; empty for a valid skill.
    pub problem: String,
}

/// What the user is shown before installing.
#[derive(Debug, Serialize)]
pub struct Preview {
    /// Names the copy that waits, which is what gets installed.
    pub token: String,
    pub name: String,
    pub description: String,
    pub files: Vec<String>,
    /// A skill of this name is installed.
    pub exists: bool,
}

pub fn too_many_files() -> String {
    format!("a skill passa do limite de {FILES_MAX} arquivos")
}

pub fn too_big() -> String {
    format!("a skill passa do limite de {} MB", BYTES_MAX >> 20)
}

fn library(home: &Path) -> PathBuf {
    home.join("skills")
}

fn valid_name(name: &str) -> bool {
    name.len() <= NAME_MAX
        && name.split('-').all(|part| !part.is_empty() && part.bytes().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit()))
}

/// The lines of the frontmatter, between the two `---`.
fn frontmatter(text: &str) -> Option<Vec<&str>> {
    let mut lines = text.trim_start_matches('\u{feff}').lines();
    if lines.next()?.trim_end() != "---" {
        return None;
    }
    let mut found = Vec::new();
    for line in lines {
        if line.trim_end() == "---" {
            return Some(found);
        }
        found.push(line);
    }
    None
}

/// The description written as a YAML string: one with a colon and no quotes,
/// as people write it, is not read otherwise.
fn quoted(lines: &[&str]) -> String {
    let mut out = String::new();
    let mut lines = lines.iter().peekable();
    while let Some(line) = lines.next() {
        match line.strip_prefix("description:").map(str::trim) {
            Some(value) if !value.starts_with(['"', '\'', '|', '>']) => {
                let mut whole = value.to_string();
                while let Some(more) = lines.next_if(|l| l.starts_with([' ', '\t'])) {
                    whole = format!("{whole} {}", more.trim());
                }
                out.push_str(&format!("description: {}\n", Value::from(whole.trim())));
            }
            _ => out.push_str(&format!("{line}\n")),
        }
    }
    out
}

/// The name and the description a SKILL.md gives, or the rule it breaks.
fn parse(text: &str) -> Result<(String, String), String> {
    let lines = frontmatter(text).ok_or("o SKILL.md precisa começar com o frontmatter entre duas linhas ---")?;
    let read = |yaml: &str| serde_yaml_ng::from_str::<Value>(yaml);
    let found = read(&lines.join("\n"))
        .or_else(|e| read(&quoted(&lines)).map_err(|_| e))
        .map_err(|e| format!("o frontmatter do SKILL.md não é um YAML válido: {e}"))?;
    let name = found["name"].as_str().unwrap_or_default();
    if !valid_name(name) {
        return Err(format!("name precisa ter até {NAME_MAX} caracteres: letras minúsculas, números e hífens, sem hífen no começo, no fim ou repetido"));
    }
    let description = found["description"].as_str().unwrap_or_default().trim();
    if !(1..=DESCRIPTION_MAX).contains(&description.chars().count()) {
        return Err(format!("description precisa ter de 1 a {DESCRIPTION_MAX} caracteres"));
    }
    Ok((name.into(), description.into()))
}

/// What the SKILL.md of `dir` gives.
fn meta(dir: &Path) -> Result<(String, String), String> {
    let file = dir.join("SKILL.md");
    let (Ok(real), Ok(folder)) = (file.canonicalize(), dir.canonicalize()) else { return Err("falta o arquivo SKILL.md".into()) };
    if !real.starts_with(&folder) || !real.is_file() {
        return Err("o SKILL.md não é um arquivo da própria pasta".into());
    }
    parse(&fs::read_to_string(real).map_err(|e| format!("não deu para ler o SKILL.md: {e}"))?)
}

/// Every folder of the library, by name, the invalid ones with their problem.
pub fn list(home: &Path) -> Vec<Skill> {
    let Ok(entries) = fs::read_dir(library(home)) else { return Vec::new() };
    let mut found: Vec<Skill> = entries
        .flatten()
        .filter(|e| e.path().is_dir())
        .filter_map(|e| {
            let folder = e.file_name().to_string_lossy().into_owned();
            // The hidden ones wait to be installed or to be deleted.
            if folder.starts_with('.') {
                return None;
            }
            let checked = meta(&e.path()).and_then(|(name, description)| {
                (name == folder).then_some(description).ok_or_else(|| format!("o name do SKILL.md é {name:?}, mas a pasta é {folder:?}"))
            });
            Some(match checked {
                Ok(description) => Skill { name: folder, description, problem: String::new() },
                Err(problem) => Skill { name: folder, description: String::new(), problem },
            })
        })
        .collect();
    found.sort_by(|a, b| a.name.cmp(&b.name));
    found
}

/// The folder where a skill waits for the user's yes.
fn waiting(home: &Path, token: &str) -> PathBuf {
    library(home).join(format!(".staging-{token}"))
}

/// A new empty one, and its token.
pub fn stage(home: &Path) -> Result<(String, PathBuf), String> {
    let failed = |e: std::io::Error| format!("não deu para preparar a skill: {e}");
    fs::create_dir_all(library(home)).map_err(failed)?;
    for old in fs::read_dir(library(home)).map_err(failed)?.flatten() {
        let age = old.metadata().and_then(|m| m.modified()).ok().and_then(|at| at.elapsed().ok());
        if old.file_name().to_string_lossy().starts_with(".staging-") && age.is_some_and(|a| a > STALE) {
            let _ = fs::remove_dir_all(old.path());
        }
    }
    let mut raw = [0; 8];
    getrandom::fill(&mut raw).map_err(|e| format!("não deu para preparar a skill: {e}"))?;
    let token: String = raw.iter().map(|b| format!("{b:02x}")).collect();
    let dir = waiting(home, &token);
    fs::create_dir(&dir).map_err(failed)?;
    Ok((token, dir))
}

/// The files of `dir`, by their path in it, links to folders not followed.
fn files(dir: &Path) -> Vec<String> {
    fn walk(dir: &Path, under: &str, out: &mut Vec<String>) {
        let Ok(entries) = fs::read_dir(dir) else { return };
        for e in entries.flatten() {
            let name = format!("{under}{}", e.file_name().to_string_lossy());
            if e.file_type().is_ok_and(|t| t.is_dir()) {
                walk(&e.path(), &format!("{name}/"), out);
            } else {
                out.push(name);
            }
        }
    }
    let mut out = Vec::new();
    walk(dir, "", &mut out);
    out.sort();
    out
}

/// What the skill that waits under `token` is; an invalid one is deleted.
pub fn preview(home: &Path, token: &str) -> Result<Preview, String> {
    let dir = waiting(home, token);
    let (name, description) = meta(&dir).inspect_err(|_| {
        let _ = fs::remove_dir_all(&dir);
    })?;
    let exists = library(home).join(&name).symlink_metadata().is_ok();
    Ok(Preview { token: token.into(), name, description, files: files(&dir), exists })
}

/// Copies the folder of a skill; `seen` counts the files and the bytes.
fn copy(root: &Path, from: &Path, to: &Path, seen: &mut (usize, u64)) -> Result<(), String> {
    let failed = |e: std::io::Error| format!("não deu para copiar a skill: {e}");
    for entry in fs::read_dir(from).map_err(failed)? {
        let entry = entry.map_err(failed)?;
        // The history of a repository is not part of the skill.
        // SPEC_DEVIATION: the folder is not copied whole, `.git` stays out.
        // Reason: it alone passes the limit of files in a cloned skill.
        if entry.file_name() == ".git" {
            continue;
        }
        let (mut source, to) = (entry.path(), to.join(entry.file_name()));
        let shown = source.strip_prefix(root).unwrap_or(&source).display().to_string();
        let mut kind = entry.file_type().map_err(failed)?;
        if kind.is_symlink() {
            source = source.canonicalize().ok().filter(|real| real.starts_with(root)).ok_or_else(|| format!("o link {shown} aponta para fora da pasta da skill"))?;
            kind = fs::metadata(&source).map_err(failed)?.file_type();
            // Following one could go round in circles.
            if kind.is_dir() {
                return Err(format!("o link {shown} aponta para uma pasta; só links para arquivos são aceitos"));
            }
        }
        if kind.is_dir() {
            fs::create_dir(&to).map_err(failed)?;
            copy(root, &source, &to, seen)?;
        } else if kind.is_file() {
            seen.0 += 1;
            if seen.0 > FILES_MAX {
                return Err(too_many_files());
            }
            seen.1 += fs::metadata(&source).map_err(failed)?.len();
            if seen.1 > BYTES_MAX {
                return Err(too_big());
            }
            fs::copy(&source, &to).map_err(failed)?;
        } else {
            return Err(format!("{shown} não é um arquivo comum"));
        }
    }
    Ok(())
}

/// Reads the skill of a folder of the computer, without installing it.
pub fn inspect(home: &Path, folder: &Path) -> Result<Preview, String> {
    // What is wrong with its SKILL.md is said before anything is copied.
    meta(folder)?;
    let root = folder.canonicalize().map_err(|e| format!("não deu para ler a pasta: {e}"))?;
    let (token, dir) = stage(home)?;
    copy(&root, &root, &dir, &mut (0, 0)).inspect_err(|_| {
        let _ = fs::remove_dir_all(&dir);
    })?;
    preview(home, &token)
}

/// The copy that waits under `token` will not be installed.
pub fn discard(home: &Path, token: &str) {
    // Left behind it is hidden, and deleted later.
    let _ = fs::remove_dir_all(waiting(home, token));
}

/// A name that stays inside the library; an invalid skill has one too.
fn folder_name(name: &str) -> bool {
    !name.is_empty() && !name.starts_with('.') && !name.contains(['/', '\\', ':'])
}

/// Installs the copy that waits under `token`, the one the user saw.
pub fn install(home: &Path, token: &str, replace: bool) -> Result<String, String> {
    let gone = "essa prévia não existe mais; leia a origem de novo";
    if token.is_empty() || !token.bytes().all(|c| c.is_ascii_hexdigit()) {
        return Err(gone.into());
    }
    let from = waiting(home, token);
    if !from.is_dir() {
        return Err(gone.into());
    }
    let (name, _) = meta(&from)?;
    let to = library(home).join(&name);
    if !replace && to.symlink_metadata().is_ok() {
        return Err(format!("já existe uma skill {name:?}; confirme para substituir"));
    }
    swap(&from, &to, &library(home).join(format!(".old-{token}")))?;
    Ok(name)
}

/// Puts `from` at `to`; what was there comes back if it cannot.
fn swap(from: &Path, to: &Path, old: &Path) -> Result<(), String> {
    let failed = |e: std::io::Error| format!("não deu para instalar a skill: {e}");
    let replacing = to.symlink_metadata().is_ok();
    if replacing {
        fs::rename(to, old).map_err(failed)?;
    }
    if let Err(e) = fs::rename(from, to) {
        if replacing {
            fs::rename(old, to).map_err(failed)?;
        }
        return Err(failed(e));
    }
    if replacing {
        // Left behind it is hidden, and only takes room.
        let _ = delete(old);
    }
    Ok(())
}

/// A link goes, not what it points at.
fn delete(path: &Path) -> std::io::Result<()> {
    if path.symlink_metadata()?.is_dir() {
        fs::remove_dir_all(path)
    } else {
        fs::remove_file(path)
    }
}

pub fn remove(home: &Path, name: &str) -> Result<(), String> {
    let path = library(home).join(name);
    if !folder_name(name) || !path.is_dir() {
        return Err(format!("a skill {name:?} não existe"));
    }
    delete(&path).map_err(|e| format!("não deu para remover a skill: {e}"))
}

/// What the app lists: every folder, and how many valid ones the model is not
/// told of.
pub fn listing(home: &Path) -> Value {
    let skills = list(home);
    let omitted = skills.iter().filter(|s| s.problem.is_empty()).count().saturating_sub(LISTED_MAX);
    json!({"skills": skills, "omitted": omitted})
}

/// What the instructions of an agent say of the skills; None without any.
pub fn guidance(home: &Path) -> Option<String> {
    let listed: Vec<String> = list(home)
        .into_iter()
        .filter(|s| s.problem.is_empty())
        .take(LISTED_MAX)
        .map(|s| {
            let line = s.description.split_whitespace().collect::<Vec<_>>().join(" ");
            format!("- {}: {}", s.name, line.chars().take(LISTED_CHARS).collect::<String>())
        })
        .collect();
    (!listed.is_empty()).then(|| format!("{GUIDANCE}\n{}", listed.join("\n")))
}

/// What the model is told of read_skill.
pub fn spec(name: &str) -> Option<(&'static str, Value)> {
    let text = |d: &str| json!({"type": "string", "description": d});
    let schema = json!({"type": "object", "properties": {"name": text("Name of the skill"), "file": text("A file of the skill, by its path in the skill folder; without it, SKILL.md")}, "required": ["name"]});
    (name == TOOL).then_some(("Read an installed skill: its SKILL.md, folder and files, or one of its files.", schema))
}

/// read_skill: the SKILL.md with the folder and the files, or one file.
pub fn read(home: &Path, name: &str, file: Option<&str>) -> Result<String, String> {
    let installed = list(home).into_iter().filter(|s| s.problem.is_empty()).map(|s| s.name).collect::<Vec<_>>();
    if !installed.iter().any(|n| n == name) {
        let now = if installed.is_empty() { "nenhuma".into() } else { installed.join(", ") };
        return Err(format!("a skill {name:?} não existe mais ou nunca existiu. Instaladas agora: {now}"));
    }
    let dir = library(home).join(name);
    let asked = file.filter(|f| !f.is_empty());
    let path = Path::new(asked.unwrap_or("SKILL.md"));
    let outside = || format!("{} não é um arquivo da pasta da skill", path.display());
    if !path.components().all(|c| matches!(c, Component::Normal(_) | Component::CurDir)) {
        return Err(outside());
    }
    let folder = dir.canonicalize().map_err(|_| outside())?;
    let real = folder.join(path).canonicalize().map_err(|_| format!("a skill {name:?} não tem o arquivo {}", path.display()))?;
    if !real.starts_with(&folder) || !real.is_file() {
        return Err(outside());
    }
    let mut body = Vec::new();
    let failed = |e: std::io::Error| format!("não deu para ler a skill: {e}");
    fs::File::open(real).map_err(failed)?.take(READ_MAX + 1).read_to_end(&mut body).map_err(failed)?;
    let cut = body.len() as u64 > READ_MAX;
    body.truncate(READ_MAX as usize);
    let mut text = String::from_utf8_lossy(&body).into_owned();
    if cut {
        text.push_str("\n[warning: file truncated at 100 KB]");
    }
    if asked.is_none() {
        text = format!("Pasta da skill: {}\nArquivos: {}\n\n{text}", dir.display(), files(&dir).join(", "));
    }
    Ok(text)
}

/// At most this many skills are attached to one message.
const CALLED_MAX: usize = 3;
/// Punctuation that may stick to the end of a "/name".
const TRAILING: [char; 7] = [',', '.', ':', ';', '!', '?', ')'];

/// Where the "/name"s of a message may be: the start (after any "@name"s) or
/// right after a blank, never inside `code` or a ``` block.
fn call_positions(message: &str) -> Vec<usize> {
    // As a group reads who a message is addressed to.
    let apart = [' ', '\t', '\r', '\n', ',', ';'];
    let mut rest = message.trim_start_matches(apart);
    while let Some(named) = rest.strip_prefix('@') {
        let end = named.find(|c| apart.contains(&c) || c == ':').unwrap_or(named.len());
        rest = named[end..].trim_start_matches(':').trim_start_matches(apart);
    }
    let start = message.len() - rest.len();
    let mut found = Vec::new();
    let (mut block, mut inline, mut before) = (false, false, None::<char>);
    let mut chars = message.char_indices().peekable();
    while let Some((at, c)) = chars.next() {
        if c == '`' {
            if message[at..].starts_with("```") {
                block = !block;
                inline = false;
                chars.next();
                chars.next();
                before = Some('`');
            } else {
                inline = !inline && !block;
                before = Some('`');
            }
            continue;
        }
        if c == '\n' {
            inline = false;
        }
        if c == '/' && !block && !inline && (at == start || before.is_some_and(char::is_whitespace)) {
            found.push(at + 1);
        }
        before = Some(c);
    }
    found
}

/// The skills a message calls, in order, each once: the name is what follows
/// a "/" up to a blank, without the punctuation stuck to it. `load` gives the
/// SKILL.md of an installed skill; a name it does not know is plain text.
fn called(message: &str, mut load: impl FnMut(&str) -> Option<String>) -> Vec<(String, String)> {
    let mut found: Vec<(String, String)> = Vec::new();
    for at in call_positions(message) {
        if found.len() == CALLED_MAX {
            break;
        }
        let token = message[at..].split(char::is_whitespace).next().unwrap_or_default();
        let plain = token.trim_end_matches(TRAILING);
        for name in [token, plain] {
            if name.is_empty() || found.iter().any(|(n, _)| n == name) {
                continue;
            }
            if let Some(skill) = load(name) {
                found.push((name.into(), skill));
                break;
            }
        }
    }
    found
}

/// `input`, with the SKILL.md of the skills that `message`, as the user typed
/// it, calls. Only what the model is given: the history keeps the message.
pub fn attach(home: &Path, message: &str, input: &str) -> String {
    let mut out = input.to_string();
    for (name, skill) in called(message, |name| read(home, name, None).ok()) {
        out.push_str(&format!("\n\n## Skill {name}\nO usuário chamou esta skill com /{name}: siga o que ela diz.\n\n{skill}"));
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn scratch(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-skills-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn put(dir: &Path, file: &str, content: &str) {
        let file = dir.join(file);
        fs::create_dir_all(file.parent().unwrap()).unwrap();
        fs::write(file, content).unwrap();
    }

    fn manifest(name: &str, description: &str) -> String {
        format!("---\nname: {name}\ndescription: {description}\n---\n\nFaça o que a skill {name} diz.\n")
    }

    #[test]
    fn o_nome_fora_da_regra_vira_problema_com_a_regra() {
        for name in ["Maiuscula", "com_sublinhado", "-comeco", "fim-", "dois--hifens", "com espaco", &"a".repeat(65)] {
            let why = parse(&manifest(name, "faz")).unwrap_err();
            assert!(why.starts_with("name precisa ter até 64 caracteres"), "{name}: {why}");
        }
        for name in ["a", "relatorio-semanal-2", &"a".repeat(64)] {
            assert_eq!(parse(&manifest(name, "faz")).unwrap().0, name);
        }
        assert!(parse("---\ndescription: sem nome\n---\n").unwrap_err().starts_with("name "));
    }

    #[test]
    fn a_descricao_fora_da_regra_vira_problema_com_a_regra() {
        let rule = "description precisa ter de 1 a 1024 caracteres";
        for description in ["", "\"   \"", &"é".repeat(1025)] {
            assert_eq!(parse(&manifest("a", description)).unwrap_err(), rule, "{description}");
        }
        assert_eq!(parse("---\nname: a\n---\n").unwrap_err(), rule);
        assert_eq!(parse(&manifest("a", &"é".repeat(1024))).unwrap().1.chars().count(), 1024);
    }

    #[test]
    fn dois_pontos_sem_aspas_na_descricao_e_lido() {
        let found = parse(&manifest("a", "Use quando: o usuário pedir \"x\"")).unwrap();
        assert_eq!(found.1, "Use quando: o usuário pedir \"x\"");
        let long = parse("---\nname: a\ndescription: Use quando: pedirem\n  um resumo\nlicense: MIT\n---\n").unwrap();
        assert_eq!(long.1, "Use quando: pedirem um resumo");
        let windows = parse("\u{feff}---\r\nname: a\r\ndescription: faz: tudo\r\n---\r\ncorpo\r\n").unwrap();
        assert_eq!(windows, ("a".into(), "faz: tudo".into()));
    }

    #[test]
    fn sem_frontmatter_ou_com_yaml_ruim_e_recusado() {
        for text in ["", "# Só um título", "---\nname: a\n"] {
            assert!(parse(text).unwrap_err().contains("frontmatter"), "{text:?}");
        }
        assert!(parse("---\nname: [a\ndescription: b\n---\n").unwrap_err().contains("YAML"));
    }

    #[test]
    fn a_biblioteca_lista_as_validas_e_mostra_o_problema_das_outras() {
        let home = scratch("listar");
        assert!(list(&home).is_empty());
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "resume textos"));
        put(&home, "skills/agenda/SKILL.md", &manifest("agenda", "marca horários"));
        put(&home, "skills/vazia/leia.txt", "x");
        put(&home, "skills/trocada/SKILL.md", &manifest("outra", "faz"));
        put(&home, "skills/.staging-ab/SKILL.md", &manifest("espera", "faz"));
        put(&home, "skills/solto.md", "x");
        let found = list(&home);
        let names: Vec<&str> = found.iter().map(|s| s.name.as_str()).collect();
        assert_eq!(names, ["agenda", "resumo", "trocada", "vazia"]);
        assert_eq!((found[1].description.as_str(), found[1].problem.as_str()), ("resume textos", ""));
        assert!(found[2].problem.contains("\"outra\""), "{}", found[2].problem);
        assert_eq!(found[3].problem, "falta o arquivo SKILL.md");
    }

    /// A folder with a skill called `name`, outside the library.
    fn source(at: &Path, name: &str) -> PathBuf {
        let dir = at.join("fontes").join(name);
        put(&dir, "SKILL.md", &manifest(name, "faz"));
        dir
    }

    /// Nothing of a refused skill stays in the library.
    fn clean(home: &Path) -> bool {
        fs::read_dir(home.join("skills")).map_or(true, |mut d| d.next().is_none())
    }

    #[test]
    fn inspecionar_mostra_o_que_sera_instalado_sem_instalar() {
        let t = scratch("inspecionar");
        let home = t.join("home");
        let from = source(&t, "resumo");
        put(&from, "scripts/rodar.sh", "echo oi");
        put(&from, ".git/config", "x");
        let seen = inspect(&home, &from).unwrap();
        assert_eq!((seen.name.as_str(), seen.description.as_str(), seen.exists), ("resumo", "faz", false));
        assert_eq!(seen.files, ["SKILL.md", "scripts/rodar.sh"]);
        assert_eq!(fs::read_to_string(waiting(&home, &seen.token).join("scripts/rodar.sh")).unwrap(), "echo oi");
        assert!(list(&home).is_empty());
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "a antiga"));
        assert!(inspect(&home, &from).unwrap().exists);
    }

    #[test]
    fn pasta_sem_skill_md_ou_com_regra_quebrada_e_recusada() {
        let t = scratch("invalida");
        let home = t.join("home");
        put(&t, "sem/leia.txt", "x");
        assert_eq!(inspect(&home, &t.join("sem")).unwrap_err(), "falta o arquivo SKILL.md");
        put(&t, "ruim/SKILL.md", &manifest("Ruim", "faz"));
        assert!(inspect(&home, &t.join("ruim")).unwrap_err().starts_with("name "));
        assert!(clean(&home));
    }

    #[test]
    fn os_limites_de_arquivos_e_de_tamanho_recusam() {
        let t = scratch("limites");
        let home = t.join("home");
        let many = source(&t, "muitos");
        for i in 1..FILES_MAX {
            put(&many, &format!("a/{i}"), "");
        }
        let token = inspect(&home, &many).unwrap().token; // 200 is in
        fs::remove_dir_all(waiting(&home, &token)).unwrap();
        put(&many, "a/a-mais", "");
        assert_eq!(inspect(&home, &many).unwrap_err(), "a skill passa do limite de 200 arquivos");
        assert!(clean(&home));
        let big = source(&t, "grande");
        fs::File::create(big.join("dados")).unwrap().set_len(BYTES_MAX).unwrap();
        assert_eq!(inspect(&home, &big).unwrap_err(), "a skill passa do limite de 10 MB");
        assert!(clean(&home));
    }

    #[cfg(unix)]
    #[test]
    fn link_para_fora_da_pasta_recusa_e_para_dentro_e_copiado() {
        use std::os::unix::fs::symlink;
        let t = scratch("links");
        let home = t.join("home");
        put(&t, "segredo", "chave");
        for (name, target) in [("fora", t.join("segredo")), ("relativo", "../../segredo".into()), ("quebrado", "nao-ha".into())] {
            let from = source(&t, name);
            symlink(target, from.join("atalho")).unwrap();
            assert_eq!(inspect(&home, &from).unwrap_err(), "o link atalho aponta para fora da pasta da skill", "{name}");
        }
        let manifest_outside = t.join("fontes/manifesto");
        fs::create_dir_all(&manifest_outside).unwrap();
        put(&t, "fora.md", &manifest("manifesto", "faz"));
        symlink(t.join("fora.md"), manifest_outside.join("SKILL.md")).unwrap();
        assert!(inspect(&home, &manifest_outside).unwrap_err().contains("SKILL.md"));
        let circle = source(&t, "circulo");
        symlink(".", circle.join("eu")).unwrap();
        assert!(inspect(&home, &circle).unwrap_err().contains("aponta para uma pasta"));
        assert!(clean(&home));
        let inside = source(&t, "dentro");
        put(&inside, "a.txt", "texto");
        symlink("a.txt", inside.join("b.txt")).unwrap();
        let seen = inspect(&home, &inside).unwrap();
        let copied = waiting(&home, &seen.token).join("b.txt");
        assert!(!copied.symlink_metadata().unwrap().is_symlink());
        assert_eq!(fs::read_to_string(copied).unwrap(), "texto");
    }

    #[test]
    fn instalar_move_o_que_foi_visto_e_substituir_pede_confirmacao() {
        let t = scratch("instalar");
        let home = t.join("home");
        let from = source(&t, "resumo");
        let seen = inspect(&home, &from).unwrap();
        // What the source became since is not what was seen.
        put(&from, "depois.txt", "x");
        assert_eq!(install(&home, &seen.token, false).unwrap(), "resumo");
        assert!(home.join("skills/resumo/SKILL.md").is_file() && !home.join("skills/resumo/depois.txt").exists());
        assert!(install(&home, &seen.token, false).unwrap_err().contains("não existe mais"));
        let again = inspect(&home, &from).unwrap();
        assert!(install(&home, &again.token, false).unwrap_err().contains("já existe"));
        assert!(!home.join("skills/resumo/depois.txt").exists());
        install(&home, &again.token, true).unwrap();
        assert!(home.join("skills/resumo/depois.txt").is_file());
        // Nothing waits and nothing old is left.
        assert_eq!(fs::read_dir(home.join("skills")).unwrap().count(), 1);
        for token in ["", "..", "a/../resumo"] {
            assert!(install(&home, token, true).is_err(), "{token}");
        }
    }

    #[test]
    fn falha_ao_substituir_mantem_a_antiga() {
        let home = scratch("falha");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "a antiga"));
        let to = home.join("skills/resumo");
        // The new one cannot be moved in after the old one stepped aside.
        assert!(swap(&home.join("skills/nao-ha"), &to, &home.join("skills/.old-1")).is_err());
        assert_eq!(list(&home).iter().map(|s| s.description.as_str()).collect::<Vec<_>>(), ["a antiga"]);
        assert!(!home.join("skills/.old-1").exists());
    }

    #[test]
    fn remover_apaga_so_a_pasta_da_skill() {
        let home = scratch("remover");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "faz"));
        put(&home, "skills/Ruim Demais/x", "x");
        put(&home, "agents/a.yaml", "x");
        for name in ["", ".", "..", "../agents", "resumo/..", "nao-ha"] {
            assert!(remove(&home, name).is_err(), "{name}");
        }
        remove(&home, "resumo").unwrap();
        remove(&home, "Ruim Demais").unwrap();
        assert!(list(&home).is_empty() && home.join("agents/a.yaml").is_file());
    }

    #[test]
    fn a_lista_para_o_modelo_tem_nome_e_descricao_de_cada_valida() {
        let home = scratch("guia");
        assert_eq!(guidance(&home), None);
        put(&home, "skills/ruim/leia", "x");
        assert_eq!(guidance(&home), None);
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "resume textos"));
        put(&home, "skills/agenda/SKILL.md", "---\nname: agenda\ndescription: |\n  marca\n  horários\n---\n");
        let said = guidance(&home).unwrap();
        assert!(said.contains("read_skill") && said.ends_with("\n- agenda: marca horários\n- resumo: resume textos"), "{said}");
    }

    #[test]
    fn a_lista_para_em_100_skills_e_300_caracteres() {
        let home = scratch("guia-limites");
        for i in 0..101 {
            put(&home, &format!("skills/s{i:03}/SKILL.md"), &manifest(&format!("s{i:03}"), &"é".repeat(400)));
        }
        let said = guidance(&home).unwrap();
        let rows: Vec<&str> = said.lines().filter(|l| l.starts_with("- ")).collect();
        assert_eq!(rows.len(), 100);
        assert_eq!(rows[99], format!("- s099: {}", "é".repeat(300)));
    }

    #[test]
    fn ler_uma_skill_da_o_skill_md_a_pasta_e_os_arquivos() {
        let home = scratch("ler");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "faz"));
        put(&home, "skills/resumo/ref/modelo.md", "o modelo");
        let said = read(&home, "resumo", None).unwrap();
        assert!(said.starts_with(&format!("Pasta da skill: {}\nArquivos: SKILL.md, ref/modelo.md\n\n", home.join("skills").join("resumo").display())), "{said}");
        assert!(said.ends_with(&manifest("resumo", "faz")), "{said}");
        assert_eq!(read(&home, "resumo", Some("ref/modelo.md")).unwrap(), "o modelo");
        assert_eq!(read(&home, "resumo", Some("./ref/modelo.md")).unwrap(), "o modelo");
        assert!(read(&home, "resumo", Some("nao-ha")).unwrap_err().contains("não tem o arquivo"));
        assert!(spec(TOOL).is_some() && spec("shell").is_none());
    }

    #[test]
    fn ler_nao_sai_da_pasta_da_skill() {
        let home = scratch("ler-fora");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "faz"));
        put(&home, "providers.yaml", "chave");
        let absolute = home.join("providers.yaml").display().to_string();
        for file in ["../../providers.yaml", "ref/../../../providers.yaml", absolute.as_str()] {
            assert!(read(&home, "resumo", Some(file)).unwrap_err().contains("não é um arquivo da pasta"), "{file}");
        }
        #[cfg(unix)]
        {
            std::os::unix::fs::symlink(&absolute, home.join("skills/resumo/atalho")).unwrap();
            assert!(read(&home, "resumo", Some("atalho")).unwrap_err().contains("não é um arquivo da pasta"));
        }
    }

    #[test]
    fn a_skill_que_nao_existe_mais_e_dita_com_as_que_existem() {
        let home = scratch("ler-sumida");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "faz"));
        put(&home, "skills/agenda/SKILL.md", &manifest("agenda", "faz"));
        remove(&home, "agenda").unwrap();
        for name in ["agenda", "..", ""] {
            let why = read(&home, name, None).unwrap_err();
            assert!(why.contains("não existe mais") && why.ends_with("Instaladas agora: resumo"), "{why}");
        }
    }

    #[test]
    fn uma_skill_de_exatamente_10_mb_e_aceita() {
        let t = scratch("limite-exato");
        let home = t.join("home");
        let from = source(&t, "cheia");
        let rest = BYTES_MAX - fs::metadata(from.join("SKILL.md")).unwrap().len();
        fs::File::create(from.join("dados")).unwrap().set_len(rest).unwrap();
        let token = inspect(&home, &from).unwrap().token;
        assert_eq!(install(&home, &token, false).unwrap(), "cheia");
    }

    #[test]
    fn o_que_passa_de_100_kb_e_cortado_e_o_modelo_e_avisado() {
        const WARNING: &str = "\n[warning: file truncated at 100 KB]";
        let home = scratch("cortar");
        let limit = READ_MAX as usize;
        put(&home, "skills/longa/SKILL.md", &manifest("longa", "faz"));
        put(&home, "skills/longa/justo.txt", &"a".repeat(limit));
        put(&home, "skills/longa/passa.txt", &format!("{}FIM", "a".repeat(limit)));
        assert_eq!(read(&home, "longa", Some("justo.txt")).unwrap(), "a".repeat(limit));
        assert_eq!(read(&home, "longa", Some("passa.txt")).unwrap(), format!("{}{WARNING}", "a".repeat(limit)));
        // The SKILL.md that goes with "/name" is cut and warned of too.
        put(&home, "skills/longa/SKILL.md", &format!("{}{}FIM", manifest("longa", "faz"), "b".repeat(limit)));
        let given = attach(&home, "/longa oi", "/longa oi");
        assert!(given.ends_with(&format!("b{WARNING}")) && !given.contains("FIM"), "{}", &given[given.len() - 80..]);
    }

    #[test]
    fn a_mensagem_que_comeca_com_barra_nome_leva_o_skill_md() {
        let home = scratch("chamar");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "faz"));
        for message in ["/resumo o texto", "/resumo", "/resumo\no texto", "  /resumo oi", "@ana @esp/bia /resumo oi", "@todos, /resumo", "@ana: /resumo oi"] {
            let given = attach(&home, message, message);
            assert!(given.starts_with(&format!("{message}\n\n## Skill resumo\n")), "{message:?}: {given}");
            assert!(given.ends_with(&manifest("resumo", "faz")) && given.contains("Arquivos: SKILL.md"), "{given}");
        }
        // What goes around the message, in a group or a thread, stays.
        let given = attach(&home, "/resumo oi", "[sala g]\n/resumo oi");
        assert!(given.starts_with("[sala g]\n/resumo oi\n\n## Skill resumo\n"), "{given}");
    }

    #[test]
    fn o_que_nao_chama_uma_skill_vai_como_texto_comum() {
        let home = scratch("chamar-nao");
        put(&home, "skills/resumo/SKILL.md", &manifest("resumo", "faz"));
        put(&home, "skills/home/SKILL.md", &manifest("home", "faz"));
        put(&home, "skills/ruim/leia", "x");
        for message in ["/home/x", "/desconhecida oi", "/ruim", "/", "/ resumo", "/resumos", ""] {
            assert_eq!(attach(&home, message, message), message);
        }
    }

    /// The names of the skills attached to `message`, in order.
    fn attached(home: &Path, message: &str) -> Vec<String> {
        attach(home, message, message).lines().filter_map(|l| l.strip_prefix("## Skill ")).map(String::from).collect()
    }

    fn two_skills(name: &str) -> PathBuf {
        let home = scratch(name);
        for skill in ["resumo", "agenda", "home", "um", "dois", "tres", "quatro"] {
            put(&home, &format!("skills/{skill}/SKILL.md"), &manifest(skill, "faz"));
        }
        home
    }

    #[test]
    fn skill_no_meio_da_frase_e_chamada() {
        let home = two_skills("meio");
        assert_eq!(attached(&home, "use /resumo aqui"), ["resumo"]);
        assert_eq!(attached(&home, "@ana use /resumo"), ["resumo"]);
        assert_eq!(attached(&home, "ana /resumo"), ["resumo"]);
        assert_eq!(attached(&home, "use\t/resumo"), ["resumo"]);
        let given = attach(&home, "use /resumo aqui", "use /resumo aqui");
        assert!(given.starts_with("use /resumo aqui\n\n## Skill resumo\nO usuário chamou esta skill com /resumo: siga o que ela diz.\n\n"), "{given}");
    }

    #[test]
    fn skill_depois_de_quebra_de_linha_e_chamada() {
        let home = two_skills("quebra");
        assert_eq!(attached(&home, "olá\n/resumo\nobrigado"), ["resumo"]);
        assert_eq!(attached(&home, "olá\r\n/agenda"), ["agenda"]);
    }

    #[test]
    fn barra_colada_em_palavra_url_ou_caminho_nao_chama() {
        let home = two_skills("colada");
        assert!(attached(&home, "veja a/resumo").is_empty());
        assert!(attached(&home, "a/b e resumo/agenda").is_empty());
        assert!(attached(&home, "https://exemplo.com/resumo").is_empty());
        assert!(attached(&home, "abra /home/x e /home/resumo").is_empty());
        assert!(attached(&home, "veja (/resumo)").is_empty());
    }

    #[test]
    fn skill_entre_crases_ou_em_bloco_nao_chama() {
        let home = two_skills("crases");
        assert!(attached(&home, "digite `/resumo` aqui").is_empty());
        assert!(attached(&home, "```\n/resumo\n```").is_empty());
        assert!(attached(&home, "```sh\nuse /resumo\n```\n").is_empty());
        assert_eq!(attached(&home, "`/agenda` mas /resumo"), ["resumo"]);
        assert_eq!(attached(&home, "```\n/agenda\n```\ne /resumo"), ["resumo"]);
        assert_eq!(attached(&home, "`x`\n/resumo"), ["resumo"]);
    }

    #[test]
    fn nome_inexistente_no_meio_e_texto() {
        let home = two_skills("inexistente");
        assert!(attached(&home, "use /nada aqui").is_empty());
        assert_eq!(attached(&home, "use /nada e /resumo"), ["resumo"]);
        let message = "use /nada aqui";
        assert_eq!(attach(&home, message, message), message);
    }

    #[test]
    fn duas_skills_vao_na_ordem_e_ate_tres() {
        let home = two_skills("duas");
        assert_eq!(attached(&home, "/resumo e depois /agenda"), ["resumo", "agenda"]);
        assert_eq!(attached(&home, "/agenda e depois /resumo"), ["agenda", "resumo"]);
        assert_eq!(attached(&home, "/um /dois /tres /quatro"), ["um", "dois", "tres"]);
        let given = attach(&home, "/resumo /agenda", "x");
        assert!(given.contains("com /resumo: siga") && given.contains("com /agenda: siga"), "{given}");
    }

    #[test]
    fn a_mesma_skill_repetida_vai_uma_vez() {
        let home = two_skills("repetida");
        assert_eq!(attached(&home, "/resumo e /resumo, de novo /resumo"), ["resumo"]);
        assert_eq!(attached(&home, "/um /um /dois /dois /tres"), ["um", "dois", "tres"]);
    }

    #[test]
    fn pontuacao_colada_ao_nome_e_ignorada() {
        let home = two_skills("pontuacao");
        for message in ["use /resumo, ok", "use /resumo. ok", "use /resumo: ok", "use /resumo; ok", "use /resumo! ok", "use /resumo? ok", "(use /resumo) ok", "use /resumo).", "use /resumo!!"] {
            assert_eq!(attached(&home, message), ["resumo"], "{message}");
        }
    }

    #[test]
    fn o_comeco_da_mensagem_continua_valendo_colado() {
        let home = two_skills("comeco");
        for message in ["/resumo", "/resumo,", "@ana /resumo", "@ana: /resumo oi", "@ana @bia,/resumo"] {
            assert_eq!(attached(&home, message), ["resumo"], "{message}");
        }
    }
}
