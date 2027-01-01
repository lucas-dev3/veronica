//! The agents and spaces, kept in the database.
use std::fs;
use std::path::Path;
use std::sync::{Mutex, MutexGuard};

use rusqlite::{Connection, OptionalExtension};
use serde::Deserialize;
use serde_json::{Map, Value};

use crate::accounts::{self, Account};
use crate::db::{self, said};

/// The agent that comes with veronica; it has no file.
pub const BUILTIN: &str = "veronica";
const BUILTIN_MODEL: &str = "claude-sonnet-5-5";
/// Where the permission of the fixed agent is kept: it has no definition.
pub const BUILTIN_PERMISSION: &str = "builtin_permissoes";
const MAX_DEPTH: usize = 4;

#[derive(Deserialize, Default, Clone)]
#[serde(default)]
pub struct Definition {
    pub name: String,
    pub description: String,
    pub model: String,
    pub backend: String,
    pub provider: String,
    pub responsabilidade: String,
    pub avatar: String,
    pub avatar_cor: String,
    /// Of the voice in a call: "f", "m" or empty, not said.
    pub voz_genero: String,
    /// The voice of ElevenLabs: chosen, or picked by the gender.
    pub voz: String,
    /// The same, of Kokoro.
    pub voz_local: String,
    pub instructions: String,
    pub effort: String,
    pub workdir: String,
    pub fala_com_agentes: Option<bool>,
    /// "liberado" acts without asking; anything else asks.
    pub permissoes: String,
    /// The apps of the store it may use, by id. One that is not of the catalog
    /// is kept and ignored.
    #[serde(deserialize_with = "list")]
    pub mcp: Vec<String>,
    /// None is yes.
    pub confere_termino: Option<bool>,
    #[serde(skip)]
    pub path: String,
    #[serde(skip)]
    pub space: String,
}

fn list<'de, D: serde::Deserializer<'de>>(d: D) -> Result<Vec<String>, D::Error> {
    Ok(Option::deserialize(d)?.unwrap_or_default())
}

/// The tools a line `Restrições: ler, terminal` of the instructions takes
/// away, or what is wrong with the lines. The line may be anywhere, begins
/// (after blanks) with `Restrições:` or `Restricoes:`, in any case.
pub fn restrictions(instructions: &str) -> Result<Vec<&'static str>, String> {
    let lines: Vec<String> = instructions
        .lines()
        .filter_map(|line| {
            let line = line.trim_start().to_lowercase();
            line.strip_prefix("restrições:").or_else(|| line.strip_prefix("restricoes:")).map(str::to_string)
        })
        .collect();
    if lines.len() > 1 {
        return Err("use uma só linha Restrições".into());
    }
    let mut taken: Vec<&'static str> = Vec::new();
    for word in lines.iter().flat_map(|line| line.split(',')).map(str::trim) {
        match word {
            "ler" => taken.push("read_file"),
            "escrever" => {
                taken.extend(["write_file", "edit_file", "shell"]);
                taken.extend(crate::background::NAMES);
            }
            "terminal" => {
                taken.push("shell");
                taken.extend(crate::background::NAMES);
            }
            "internet" => taken.push("fetch_url"),
            _ => return Err(format!("restrição desconhecida {word:?}: use ler, escrever, terminal ou internet")),
        }
    }
    taken.sort_unstable();
    taken.dedup();
    Ok(taken)
}

/// Every tool a restriction can take away.
pub fn restrictable() -> Vec<&'static str> {
    crate::tools::NAMES.iter().copied().chain(crate::background::NAMES).collect()
}

pub struct Space {
    pub path: String,
    pub description: String,
}

pub struct Loaded {
    pub agents: Vec<Definition>,
    pub spaces: Vec<Space>,
    pub problems: Vec<String>,
}

pub fn valid_name(name: &str) -> bool {
    let b = name.as_bytes();
    (1..=40).contains(&b.len())
        && b.iter().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'-')
        && b[0] != b'-'
}

/// Whether path is an agent path: it names files, so nothing else gets in.
pub fn valid_path(path: &str) -> bool {
    let parts: Vec<&str> = path.split('/').collect();
    parts.len() <= MAX_DEPTH + 1 && parts.iter().all(|p| valid_name(p))
}

// Links are never followed.
fn is_file(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok_and(|m| m.is_file())
}

/// A definition as it is kept: every key of the file, used by the app or not.
pub type Saved = Map<String, Value>;

/// The definition of an agent kept as `saved`, when it can be one.
fn agent(path: &str, saved: &str) -> Result<Definition, String> {
    let mut d: Definition = serde_json::from_str(saved).map_err(|e| e.to_string())?;
    let (space, name) = split(path);
    (d.path, d.space, d.name) = (path.into(), space.into(), name.into());
    Ok(d)
}

pub fn split(path: &str) -> (&str, &str) {
    path.rsplit_once('/').unwrap_or(("", path))
}

fn yaml(file: &Path) -> Result<Value, String> {
    let data = fs::read_to_string(file).map_err(|e| e.to_string())?;
    serde_yaml_ng::from_str(&data).map_err(|e| e.to_string())
}

/// Reads one file into the database; `file` is its path under home.
fn import_file(db: &Connection, home: &Path, file: &str) -> Result<(), String> {
    let full = home.join(file);
    let Some(path) = file.strip_prefix("agents/").and_then(|f| f.strip_suffix(".yaml")) else { return Ok(()) };
    if let Some(space) = path.strip_suffix("/_space") {
        let value = yaml(&full)?;
        let value = if value.is_null() { Value::Object(Map::new()) } else { value };
        if !value.is_object() {
            return Err(format!("parse {}: não é um espaço", full.display()));
        }
        db.execute("insert or ignore into spaces values (?1, ?2)", [space, &value.to_string()]).map_err(said)?;
        return Ok(());
    }
    if path == BUILTIN {
        return Err(format!(
            "{BUILTIN}.yaml: o nome {BUILTIN} é da agente fixa da Veronica; este arquivo não é carregado. Renomeie o arquivo e o campo name para usar esse agente"
        ));
    }
    if !is_file(&full) {
        return Err(format!("{}: não é um arquivo comum", full.display()));
    }
    let fail = |why: String| format!("parse {}: {why}", full.display());
    let value = yaml(&full).map_err(&fail)?;
    let found = serde_json::from_value::<Definition>(value.clone()).map_err(|e| fail(e.to_string()))?.name;
    let name = split(path).1;
    if found != name {
        return Err(format!(
            "{}: o campo name é {found:?}, mas o arquivo é do agente {name:?}; corrija para name: {name}",
            full.display()
        ));
    }
    db.execute("insert or ignore into agents values (?1, ?2)", [path, &value.to_string()]).map_err(said)?;
    Ok(())
}

// The files of agents and spaces, by their path under home.
fn files(dir: &Path, under: &str, depth: usize, out: &mut Vec<String>) {
    let Ok(entries) = fs::read_dir(dir) else { return };
    let mut entries: Vec<_> = entries.flatten().collect();
    entries.sort_by_key(|e| e.file_name());
    for e in entries {
        let Ok(file_name) = e.file_name().into_string() else { continue };
        let Ok(kind) = e.file_type() else { continue };
        if kind.is_dir() {
            if !valid_name(&file_name) || depth >= MAX_DEPTH || !is_file(&e.path().join("_space.yaml")) {
                continue;
            }
            let under = format!("{under}/{file_name}");
            out.push(format!("{under}/_space.yaml"));
            files(&e.path(), &under, depth + 1, out);
        } else if file_name.strip_suffix(".yaml").is_some_and(valid_name) {
            out.push(format!("{under}/{file_name}"));
        }
    }
}

pub fn import(db: &Connection, home: &Path) -> Result<(), String> {
    let mut found = Vec::new();
    files(&home.join("agents"), "agents", 0, &mut found);
    for file in found {
        if import_file(db, home, &file).is_err() {
            db.execute("insert or ignore into pending values (?1)", [&file]).map_err(said)?;
        }
    }
    Ok(())
}

/// Tries again what could not be read; returns why it still cannot.
fn retry(db: &Connection, home: &Path) -> Result<Vec<String>, String> {
    let pending: Vec<String> = column(db, "select file from pending order by rowid")?;
    let mut problems = Vec::new();
    for file in pending {
        let gone = !home.join(&file).exists() && fs::symlink_metadata(home.join(&file)).is_err();
        match if gone { Ok(()) } else { import_file(db, home, &file) } {
            Ok(()) => {
                db.execute("delete from pending where file = ?1", [&file]).map_err(said)?;
            }
            // Go says nothing of a space it cannot read.
            Err(why) if !file.ends_with("/_space.yaml") => problems.push(why),
            Err(_) => {}
        }
    }
    Ok(problems)
}

fn column(db: &Connection, query: &str) -> Result<Vec<String>, String> {
    let mut found = db.prepare(query).map_err(said)?;
    let rows = found.query_map([], |r| r.get(0)).map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

fn pairs(db: &Connection, query: &str) -> Result<Vec<(String, String)>, String> {
    let mut found = db.prepare(query).map_err(said)?;
    let rows = found.query_map([], |r| Ok((r.get(0)?, r.get(1)?))).map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

/// The definition of an agent as kept, with every key.
pub fn saved(db: &Connection, path: &str) -> Result<Saved, String> {
    let text: Option<String> = db.query_row("select definition from agents where path = ?1", [path], |r| r.get(0)).optional().map_err(said)?;
    let text = text.ok_or_else(|| format!("agente desconhecido: {path}"))?;
    serde_json::from_str(&text).map_err(|e| format!("agente {path}: {e}"))
}

pub fn save(db: &Connection, path: &str, saved: &Saved) -> Result<(), String> {
    db.execute("insert or replace into agents values (?1, ?2)", [path, &Value::Object(saved.clone()).to_string()]).map(|_| ()).map_err(said)
}

/// What a space says: its definition as kept.
pub fn space(db: &Connection, path: &str) -> Result<Option<Saved>, String> {
    let text: Option<String> = db.query_row("select definition from spaces where path = ?1", [path], |r| r.get(0)).optional().map_err(said)?;
    text.map(|t| serde_json::from_str(&t).map_err(|e| format!("espaço {path}: {e}"))).transpose()
}

/// The fixed agent, on the account the user chose or the default one.
// The catalog of models comes with the providers (part 2).
fn builtin(db: Option<&Connection>, all: &[Account]) -> Definition {
    let mut d = Definition {
        name: BUILTIN.into(),
        path: BUILTIN.into(),
        description: "chefe de gabinete: orquestra os agentes e cuida da equipe".into(),
        responsabilidade: "orquestrar os agentes; criar e ajustar agentes, espaços e canais".into(),
        ..Default::default()
    };
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct Chosen {
        provider: String,
        model: String,
    }
    let saved: Chosen = db
        .and_then(|db| db::value(db, "builtin_model").ok().flatten())
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_default();
    let chosen = all
        .iter()
        .find(|a| a.id == saved.provider && !saved.model.is_empty())
        .map(|a| (a, saved.model.clone()));
    let default = || {
        ["claude-code", "api"].iter().find_map(|k| accounts::default_of(all, k)).map(|a| (a, BUILTIN_MODEL.to_string()))
    };
    d.permissoes = db.and_then(|db| db::value(db, BUILTIN_PERMISSION).ok().flatten()).unwrap_or_default();
    if let Some((account, model)) = chosen.or_else(default) {
        d.provider = account.id.clone();
        d.backend = account.kind.clone();
        d.model = model;
    }
    d
}

/// Held while a definition is read and written back: the voice of a call is
/// kept from the thread that speaks.
pub fn writing() -> MutexGuard<'static, ()> {
    static WRITING: Mutex<()> = Mutex::new(());
    WRITING.lock().unwrap_or_else(|e| e.into_inner())
}

/// Keeps under `key` the voice picked for an agent of `gender`, unless it got
/// one or changed gender meanwhile. Gives the voice to use.
pub fn keep_voice(home: &Path, path: &str, key: &str, gender: &str, id: &str) -> Result<String, String> {
    let _held = writing();
    let mut db = db::open(home)?;
    db::transaction(&mut db, |tx| {
        let mut kept = saved(tx, path)?;
        if let Some(chosen) = kept.get(key).and_then(Value::as_str).filter(|v| !v.is_empty()) {
            return Ok(chosen.into());
        }
        if kept.get("voz_genero").and_then(Value::as_str) == Some(gender) {
            kept.insert(key.into(), id.into());
            save(tx, path, &kept)?;
        }
        Ok(id.into())
    })
}

/// The agent stops naming an account; the rest stays.
pub fn forget_provider(db: &Connection, path: &str) -> Result<(), String> {
    let _held = writing();
    let mut kept = saved(db, path)?;
    kept.remove("provider");
    save(db, path, &kept)
}

fn read(db: &Connection, home: &Path, out: &mut Loaded) -> Result<(), String> {
    out.problems = retry(db, home)?;
    for (path, text) in pairs(db, "select path, definition from agents order by path")? {
        match agent(&path, &text) {
            Ok(d) => {
                if let Err(why) = restrictions(&d.instructions) {
                    out.problems.push(format!("agente {path}: {why}"));
                }
                out.agents.push(d)
            }
            Err(why) => out.problems.push(format!("agente {path}: {why}")),
        }
    }
    for (path, text) in pairs(db, "select path, definition from spaces order by path")? {
        let said: Value = serde_json::from_str(&text).unwrap_or_default();
        out.spaces.push(Space { path, description: said["description"].as_str().unwrap_or_default().into() });
    }
    Ok(())
}

pub fn load(home: &Path, all: &[Account]) -> Loaded {
    let mut out = Loaded { agents: Vec::new(), spaces: Vec::new(), problems: Vec::new() };
    let db = db::open(home);
    match &db {
        Ok(db) => {
            if let Err(why) = read(db, home, &mut out) {
                out.problems.push(why);
            }
        }
        Err(why) => out.problems.push(why.clone()),
    }
    out.agents.push(builtin(db.as_ref().ok(), all));
    out.agents.sort_by(|a, b| a.path.cmp(&b.path));
    out.spaces.sort_by(|a, b| a.path.cmp(&b.path));
    out
}

#[cfg(test)]
mod restricoes {
    use super::*;

    const BACKGROUND: [&str; 2] = ["start_background", "stop_background"];

    fn taken(instructions: &str) -> Vec<&'static str> {
        let mut found = restrictions(instructions).unwrap();
        found.sort_unstable();
        found
    }

    fn sorted(names: &[&'static str]) -> Vec<&'static str> {
        let mut all = names.to_vec();
        all.sort_unstable();
        all
    }

    #[test]
    fn res_05_ler_tira_so_read_file() {
        assert_eq!(taken("Restrições: ler"), ["read_file"]);
    }

    #[test]
    fn res_06_terminal_tira_o_shell_e_os_comandos_em_segundo_plano() {
        assert_eq!(taken("Restrições: terminal"), sorted(&["shell", BACKGROUND[0], BACKGROUND[1]]));
    }

    #[test]
    fn res_07_escrever_tira_o_terminal_tambem() {
        assert_eq!(taken("Restrições: escrever"), sorted(&["write_file", "edit_file", "shell", BACKGROUND[0], BACKGROUND[1]]));
    }

    #[test]
    fn res_08_internet_tira_so_fetch_url() {
        assert_eq!(taken("Restrições: internet"), ["fetch_url"]);
    }

    #[test]
    fn res_09_varias_palavras_tiram_a_uniao_sem_repetir() {
        assert_eq!(taken("Restrições: ler, internet"), ["fetch_url", "read_file"]);
        assert_eq!(taken("Restrições: escrever, terminal, ler, internet"), sorted(&agents_all()));
    }

    fn agents_all() -> Vec<&'static str> {
        restrictable()
    }

    #[test]
    fn res_10_a_linha_vale_em_qualquer_posicao_e_em_qualquer_escrita() {
        let want = ["read_file"];
        for text in ["Restrições: ler", "Restricoes: ler", "RESTRIÇÕES: LER", "restricoes:ler", "  \tRestrições:   ler  ", "Seja breve.\nRestrições: ler", "Antes.\nRestrições: ler\nDepois.", "Seja breve.\r\nRestrições: ler\r\n"] {
            assert_eq!(taken(text), want, "{text:?}");
        }
        // Only a line that begins with the word is one.
        for text in ["", "Seja breve.", "Veja a Restrições: ler", "- Restrições: ler", "Restrições ler"] {
            assert!(taken(text).is_empty(), "{text:?}");
        }
    }

    #[test]
    fn res_11_palavra_fora_da_lista_e_erro_e_nunca_libera() {
        for (text, word) in [("Restrições: voar", "voar"), ("Restrições: ler, escrevr", "escrevr"), ("Restrições: lêr", "lêr"), ("Restrições:", ""), ("Restrições: ler,", ""), ("Restrições: ler terminal", "ler terminal")] {
            assert_eq!(restrictions(text), Err(format!("restrição desconhecida {word:?}: use ler, escrever, terminal ou internet")), "{text:?}");
        }
    }

    #[test]
    fn res_12_mais_de_uma_linha_e_erro() {
        for text in ["Restrições: ler\nRestrições: internet", "Restrições: ler\nTexto\nrestricoes: ler"] {
            assert_eq!(restrictions(text), Err("use uma só linha Restrições".into()), "{text:?}");
        }
    }

    #[test]
    fn res_13_a_linha_invalida_de_um_agente_salvo_entra_nos_problemas() {
        let home = std::env::temp_dir().join(format!("veronica-restricoes-{}", std::process::id()));
        let _ = fs::remove_dir_all(&home);
        let db = db::open(&home).unwrap();
        let saved = |instructions: &str| -> Saved { serde_json::from_value(serde_json::json!({"name": "x", "instructions": instructions})).unwrap() };
        save(&db, "ruim", &saved("Restrições: voar")).unwrap();
        save(&db, "dupla", &saved("Restrições: ler\nRestrições: ler")).unwrap();
        save(&db, "boa", &saved("Restrições: ler")).unwrap();
        drop(db);
        let loaded = load(&home, &[]);
        assert_eq!(
            loaded.problems,
            ["agente dupla: use uma só linha Restrições", "agente ruim: restrição desconhecida \"voar\": use ler, escrever, terminal ou internet"]
        );
        // Who cannot be read takes all, as the engine asks.
        assert_eq!(restrictable().len(), 7);
        let _ = fs::remove_dir_all(&home);
    }
}

#[cfg(test)]
mod voz {
    use super::*;
    use serde_json::json;

    fn home(name: &str) -> std::path::PathBuf {
        let home = std::env::temp_dir().join(format!("veronica-voz-{name}-{}", std::process::id()));
        let _ = fs::remove_dir_all(&home);
        crate::edit::create(&home, &json!({"agent": {"name": "ana", "instructions": "i"}})).unwrap();
        home
    }

    fn update(home: &Path, sent: Value) -> Result<String, String> {
        crate::edit::update(home, &json!({"path": "ana", "agent": sent})).map_err(|r| r.message)
    }

    /// The gender and the two voices, as kept.
    fn kept(home: &Path) -> (String, String, String) {
        let d = load(home, &[]).agents.into_iter().find(|a| a.path == "ana").unwrap();
        (d.voz_genero, d.voz, d.voz_local)
    }

    fn all(g: &str, v: &str, l: &str) -> (String, String, String) {
        (g.into(), v.into(), l.into())
    }

    #[test]
    fn voz_01_genero_e_vozes_sao_salvos_e_lidos() {
        let home = home("salvos");
        update(&home, json!({"vozGenero": "f", "voz": "v1", "vozLocal": "pf_dora"})).unwrap();
        assert_eq!(kept(&home), all("f", "v1", "pf_dora"));
        let shown = crate::model::get(&home, "ana").unwrap();
        assert_eq!((&shown["vozGenero"], &shown["voz"], &shown["vozLocal"]), (&json!("f"), &json!("v1"), &json!("pf_dora")));
        // What is not sent stays; empty, it is forgotten.
        update(&home, json!({"description": "d"})).unwrap();
        assert_eq!(kept(&home), all("f", "v1", "pf_dora"));
        update(&home, json!({"voz": ""})).unwrap();
        assert_eq!(kept(&home), all("f", "", "pf_dora"));
        let _ = fs::remove_dir_all(home);
    }

    #[test]
    fn voz_01_genero_invalido_e_recusado() {
        let home = home("invalido");
        assert_eq!(update(&home, json!({"vozGenero": "x"})), Err("gênero de voz desconhecido: \"x\"".into()));
        assert_eq!(kept(&home), all("", "", ""));
        let _ = fs::remove_dir_all(home);
    }

    #[test]
    fn voz_01_trocar_o_genero_apaga_as_vozes_gravadas() {
        let home = home("troca");
        update(&home, json!({"vozGenero": "f", "voz": "v1", "vozLocal": "pf_dora"})).unwrap();
        // The form sends back what it was shown: that is not a new choice.
        update(&home, json!({"vozGenero": "f", "voz": "v1", "vozLocal": "pf_dora"})).unwrap();
        assert_eq!(kept(&home), all("f", "v1", "pf_dora"));
        update(&home, json!({"vozGenero": "m", "voz": "v1", "vozLocal": "pf_dora"})).unwrap();
        assert_eq!(kept(&home), all("m", "", ""));
        // A voice chosen along with the new gender is kept.
        update(&home, json!({"vozGenero": "f", "voz": "v2"})).unwrap();
        assert_eq!(kept(&home), all("f", "v2", ""));
        let _ = fs::remove_dir_all(home);
    }
}
