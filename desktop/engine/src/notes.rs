//! What is kept beside a card: the comments on it and the files of the work,
//! each file a copy under anexos/. The user writes, edits and removes their
//! own; the agents only add, and are always the author of what they add.
use std::fs;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};

use base64::prelude::{Engine, BASE64_STANDARD};
use rusqlite::{Connection, OptionalExtension};
use serde_json::{json, Value};

use crate::boards::{self, AGENT_USER, NO_CARD, USER};
use crate::db::{self, said};
use crate::{claude, permit, session};

const MAX_TEXT: usize = 5000;
const MAX_COMMENTS: i64 = 200;
const NO_COMMENT: &str = "o comentário não existe mais";
const MAX_FILE: usize = 10 << 20;
const MAX_FILES: i64 = 20;
/// Under what the systems take, in bytes.
const MAX_NAME: usize = 200;
const TOO_BIG: &str = "o arquivo passa de 10 MB";
const NO_FILE: &str = "o anexo não existe mais";
/// Characters of comments that one reading of a card brings.
const MAX_TOLD: usize = 20_000;
/// The tools that touch the folder the agent works in: the engine says which.
pub const IN_FOLDER: [&str; 2] = ["attach_file", "get_attachment"];
/// Names tried for a copy before giving up.
const MAX_SAME: usize = 100;

/// The commands of the screen, inside the transaction of the board.
pub fn command(db: &Connection, method: &str, params: &Value) -> Result<Option<Value>, String> {
    let id = params["id"].as_str().unwrap_or_default();
    match method {
        "comment.add" => add(db, params["card"].as_str().unwrap_or_default(), USER, &params["text"], false).map(|id| Some(json!({ "id": id }))),
        "comment.update" => update(db, id, &params["text"]).map(|()| None),
        "comment.delete" => delete(db, id).map(|()| None),
        _ => Err(format!("método desconhecido: {method}")),
    }
}

fn card_exists(db: &Connection, id: &str) -> Result<(), String> {
    let found = db.query_row("select 1 from cards where id = ?1", [id], |_| Ok(())).optional().map_err(said)?;
    found.ok_or_else(|| NO_CARD.into())
}

fn text_of(value: &Value) -> Result<&str, String> {
    let text = value.as_str().unwrap_or_default();
    if text.trim().is_empty() {
        return Err("o comentário está vazio".into());
    }
    if text.chars().count() > MAX_TEXT {
        return Err(format!("o comentário passa de {MAX_TEXT} caracteres"));
    }
    Ok(text)
}

pub fn add(db: &Connection, card: &str, author: &str, text: &Value, careful: bool) -> Result<String, String> {
    card_exists(db, card)?;
    let text = text_of(text)?;
    let held: i64 = db.query_row("select count(*) from comments where card = ?1", [card], |r| r.get(0)).map_err(said)?;
    if held >= MAX_COMMENTS {
        return Err(format!("o cartão já tem {MAX_COMMENTS} comentários, o máximo"));
    }
    let id = claude::uuid();
    db.execute("insert into comments values (?1, ?2, ?3, ?4, ?5, ?6, '')", rusqlite::params![id, card, author, text, careful, boards::now()]).map_err(said)?;
    boards::touch(db, card, author, careful)?;
    Ok(id)
}

/// The card and the author of a comment.
fn find(db: &Connection, id: &str) -> Result<(String, String), String> {
    let found = db.query_row("select card, author from comments where id = ?1", [id], |r| Ok((r.get(0)?, r.get(1)?))).optional().map_err(said)?;
    found.ok_or_else(|| NO_COMMENT.into())
}

fn update(db: &Connection, id: &str, text: &Value) -> Result<(), String> {
    let (card, author) = find(db, id)?;
    if author != USER {
        return Err("só os seus comentários podem ser editados".into());
    }
    db.execute("update comments set text = ?1, edited = ?2 where id = ?3", [text_of(text)?, &boards::now(), id]).map_err(said)?;
    boards::touch(db, &card, USER, false)
}

fn delete(db: &Connection, id: &str) -> Result<(), String> {
    let (card, _) = find(db, id)?;
    db.execute("delete from comments where id = ?1", [id]).map_err(said)?;
    boards::touch(db, &card, USER, false)
}

/// The name the copy is kept under: no folders, nothing hidden in it and
/// nothing a system refuses.
pub(crate) fn clean(name: &str) -> String {
    let unseen = |c: &char| c.is_control() || matches!(c, '\u{200b}'..='\u{200f}' | '\u{202a}'..='\u{202e}' | '\u{2066}'..='\u{2069}');
    let last = name.rsplit(['/', '\\']).next().unwrap_or_default();
    let kept: String = last.chars().filter(|c| !unseen(c)).map(|c| if "<>:\"|?*".contains(c) { '_' } else { c }).collect();
    let mut name = kept.trim().trim_end_matches(['.', ' ']).to_string();
    if name.len() > MAX_NAME {
        let end = name.rfind('.').map(|at| name.split_off(at)).filter(|end| end.len() <= 20).unwrap_or_default();
        let mut at = (MAX_NAME - end.len()).min(name.len());
        while !name.is_char_boundary(at) {
            at -= 1;
        }
        name.truncate(at);
        name.push_str(&end);
    }
    // On Windows these are devices, whatever comes after the dot.
    let stem = name.split('.').next().unwrap_or_default().trim_end().to_ascii_uppercase();
    let numbered = stem.len() == 4 && (stem.starts_with("COM") || stem.starts_with("LPT")) && stem.ends_with(|c: char| c.is_ascii_digit());
    if numbered || ["CON", "PRN", "AUX", "NUL"].contains(&stem.as_str()) {
        name.insert(0, '_');
    }
    if name.is_empty() {
        "anexo".into()
    } else {
        name
    }
}

fn folder(home: &Path, id: &str) -> PathBuf {
    home.join("anexos").join(id)
}

/// Written apart and renamed: there is no file by half.
pub(crate) fn store(dir: &Path, name: &str, bytes: &[u8]) -> std::io::Result<()> {
    session::make_dir(dir)?;
    let part = dir.join(".parte");
    session::private().write(true).create_new(true).open(&part)?.write_all(bytes)?;
    fs::rename(part, dir.join(name))
}

/// Copies a file to a card. The record comes only after the copy, and when
/// anything fails neither stays.
pub fn attach(home: &Path, card: &str, author: &str, name: &str, bytes: &[u8], careful: bool) -> Result<String, String> {
    let id = claude::uuid();
    let dir = folder(home, &id);
    let done = boards::write(home, |tx| {
        card_exists(tx, card)?;
        if bytes.len() > MAX_FILE {
            return Err(TOO_BIG.into());
        }
        let held: i64 = tx.query_row("select count(*) from attachments where card = ?1", [card], |r| r.get(0)).map_err(said)?;
        if held >= MAX_FILES {
            return Err(format!("o cartão já tem {MAX_FILES} anexos, o máximo"));
        }
        let name = clean(name);
        store(&dir, &name, bytes).map_err(|e| format!("não deu para guardar o anexo: {e}"))?;
        tx.execute("insert into attachments values (?1, ?2, ?3, ?4, ?5, ?6, ?7)", rusqlite::params![id, card, name, bytes.len() as i64, author, careful, boards::now()])
            .map_err(said)?;
        boards::touch(tx, card, author, careful)
    });
    match done {
        Ok(()) => Ok(id),
        Err(why) => {
            remove_files(home, &[id]);
            Err(why)
        }
    }
}

/// The card of an attachment, its name and where the copy is.
fn kept(db: &Connection, home: &Path, id: &str) -> Result<(String, String, PathBuf), String> {
    let found = db.query_row("select card, name from attachments where id = ?1", [id], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))).optional().map_err(said)?;
    let (card, name) = found.ok_or(NO_FILE)?;
    let path = folder(home, id).join(&name);
    Ok((card, name, path))
}

fn read(path: &Path) -> Result<Vec<u8>, String> {
    fs::read(path).map_err(|e| format!("não deu para ler o anexo: {e}"))
}

/// The commands of the screen about files: each keeps to its own transaction.
pub fn files(home: &Path, method: &str, params: &Value) -> Result<Option<Value>, String> {
    let id = params["id"].as_str().unwrap_or_default();
    match method {
        "attachment.add" => {
            let data = params["data"].as_str().ok_or("falta o conteúdo do arquivo")?;
            // Not even decoded when it cannot fit.
            if data.len() > MAX_FILE.div_ceil(3) * 4 {
                return Err(TOO_BIG.into());
            }
            let bytes = BASE64_STANDARD.decode(data).map_err(|e| format!("o conteúdo do arquivo não é base64: {e}"))?;
            let card = params["card"].as_str().unwrap_or_default();
            let id = attach(home, card, USER, params["name"].as_str().unwrap_or_default(), &bytes, false)?;
            Ok(Some(json!({ "id": id })))
        }
        "attachment.get" => {
            let (_, name, path) = kept(&db::open(home)?, home, id)?;
            Ok(Some(json!({"name": name, "data": BASE64_STANDARD.encode(read(&path)?)})))
        }
        "attachment.path" => {
            let (_, _, path) = kept(&db::open(home)?, home, id)?;
            Ok(Some(json!({"path": path.display().to_string()})))
        }
        "attachment.delete" => {
            boards::write(home, |tx| {
                let (card, ..) = kept(tx, home, id)?;
                tx.execute("delete from attachments where id = ?1", [id]).map_err(said)?;
                boards::touch(tx, &card, USER, false)
            })?;
            remove_files(home, &[id.to_string()]);
            Ok(None)
        }
        _ => Err(format!("método desconhecido: {method}")),
    }
}

/// The attachments of a card, the oldest first, without their bytes.
pub fn attachments(db: &Connection, card: &str) -> Result<Vec<Value>, String> {
    let mut found = db.prepare("select id, name, size, author, created from attachments where card = ?1 order by rowid").map_err(said)?;
    let rows = found
        .query_map([card], |r| {
            Ok(json!({"id": r.get::<_, String>(0)?, "name": r.get::<_, String>(1)?, "size": r.get::<_, i64>(2)?,
                "author": r.get::<_, String>(3)?, "created": r.get::<_, String>(4)?}))
        })
        .map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

/// The comments of a card, the oldest first. `edited` is empty when it never was.
pub fn comments(db: &Connection, card: &str) -> Result<Vec<Value>, String> {
    let mut found = db.prepare("select id, author, text, created, edited from comments where card = ?1 order by rowid").map_err(said)?;
    let rows = found
        .query_map([card], |r| {
            Ok(json!({"id": r.get::<_, String>(0)?, "author": r.get::<_, String>(1)?, "text": r.get::<_, String>(2)?,
                "created": r.get::<_, String>(3)?, "edited": r.get::<_, String>(4)?}))
        })
        .map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

/// The author as the agents read it.
fn who(author: &Value) -> Value {
    if author == USER {
        AGENT_USER.into()
    } else {
        author.clone()
    }
}

// SPEC_DEVIATION: COM-13 asks for a path in the reading of the card; it brings
// an id, and get_attachment gives the path.
// Reason: the design keeps every file tool out of veronica's folder, so the
// agent is given a copy, made only when it asks.
/// What an agent reads of them in a card: every attachment, and the newest
/// comments that fit, the oldest of them first. `skip` leaves out the newest.
pub fn told(db: &Connection, card: &str, skip: usize, out: &mut Value) -> Result<(), String> {
    let all = comments(db, card)?;
    let mut left = MAX_TOLD;
    let mut shown: Vec<Value> = Vec::new();
    for c in all.iter().rev().skip(skip) {
        let Some(rest) = left.checked_sub(c["text"].as_str().unwrap_or_default().chars().count()) else { break };
        left = rest;
        let mut one = json!({"commentId": c["id"], "author": who(&c["author"]), "created": c["created"], "text": c["text"]});
        if c["edited"] != "" {
            one["edited"] = c["edited"].clone();
        }
        shown.push(one);
    }
    let read = skip + shown.len();
    if read < all.len() {
        out["commentsOffset"] = read.into();
    }
    shown.reverse();
    out["comments"] = shown.into();
    out["attachments"] = attachments(db, card)?
        .iter()
        .map(|a| json!({"attachmentId": a["id"], "name": a["name"], "size": a["size"], "author": who(&a["author"]), "created": a["created"]}))
        .collect();
    Ok(())
}

pub fn spec(name: &str) -> Option<(&'static str, Value)> {
    let text = |description: &str| json!({"type": "string", "description": description});
    Some(match name {
        "comment_card" => (
            "Comenta num cartão, assinado por você: o usuário e os outros agentes leem depois. Só registra: ninguém é avisado nem começa nada. Grava na hora, sem confirmação; não dá para editar nem apagar.",
            json!({"type": "object", "required": ["cardId", "text"], "properties": {
                "cardId": text("O cartão, como read_board mostrou"),
                "text": text("O comentário em Markdown (até 5000 caracteres)")}}),
        ),
        "attach_file" => (
            "Anexa a um cartão uma cópia de um arquivo da sua pasta de trabalho (até 10 MB), assinada por você: o usuário e os outros agentes abrem depois, mesmo que o original mude. Grava na hora, sem confirmação; não dá para apagar.",
            json!({"type": "object", "required": ["cardId", "path"], "properties": {
                "cardId": text("O cartão, como read_board mostrou"),
                "path": text("O arquivo, na sua pasta de trabalho")}}),
        ),
        "get_attachment" => (
            "Copia um anexo de cartão para anexos/ na sua pasta de trabalho e devolve o caminho da cópia, para você abrir. Não sobrescreve arquivo.",
            json!({"type": "object", "required": ["attachmentId"], "properties": {"attachmentId": text("O anexo, como read_board mostrou")}}),
        ),
        _ => return None,
    })
}

/// The folder of the call, which the engine put in it.
fn workdir(input: &Value) -> &Path {
    Path::new(input["workdir"].as_str().unwrap_or_default())
}

/// What the engine puts in a call before it is decided: the folder, and for a
/// copy the file it will make, so that the card shows it and nothing else is
/// written.
pub fn prepare(home: &Path, folder: &Path, name: &str, input: &mut Value) -> Result<(), String> {
    // Only what the tool takes: the card shows the call, and a field of the
    // agent's own would be read there as part of it.
    let taken: &[&str] = if name == "get_attachment" { &["attachmentId"] } else { &["cardId", "path"] };
    if let Some(sent) = input.as_object_mut() {
        sent.retain(|key, _| taken.contains(&key.as_str()));
    }
    input["workdir"] = folder.display().to_string().into();
    if name != "get_attachment" {
        return Ok(());
    }
    let db = db::open(home)?;
    let (_, name, _) = kept(&db, home, input["attachmentId"].as_str().unwrap_or_default())?;
    // A link called anexos does not take the copy elsewhere.
    let dir = permit::reachable(home, folder, "anexos")?;
    // The first name nothing has, a link either.
    let free = (1..=MAX_SAME).map(|n| dir.join(numbered(&name, n))).find(|copy| fs::symlink_metadata(copy).is_err());
    let copy = free.ok_or_else(|| format!("já há {MAX_SAME} arquivos com o nome {name} em {}", dir.display()))?.display().to_string();
    permit::reachable(home, folder, &copy)?;
    input["path"] = copy.into();
    Ok(())
}

/// attach_file of an agent: the id of the attachment.
pub fn attach_file(home: &Path, agent: &str, input: &Value, careful: bool) -> Result<String, String> {
    let given = input["path"].as_str().filter(|p| !p.is_empty()).ok_or("falta o caminho do arquivo")?;
    let folder = workdir(input);
    let file = permit::reachable(home, folder, given)?;
    let failed = |e: std::io::Error| format!("não deu para ler {given}: {e}");
    // Only a file: reading a pipe would never end.
    if !fs::metadata(&file).map_err(failed)?.is_file() {
        return Err(format!("{given} não é um arquivo"));
    }
    let bytes = read_same(home, folder, given, &file)?;
    let name = Path::new(given).file_name().unwrap_or_default().to_string_lossy();
    attach(home, input["cardId"].as_str().unwrap_or_default(), agent, &name, &bytes, careful)
}

/// The bytes of `file`, which is where `given` led: a link put in its place
/// meanwhile takes nothing from outside.
fn read_same(home: &Path, folder: &Path, given: &str, file: &Path) -> Result<Vec<u8>, String> {
    let failed = |e: std::io::Error| format!("não deu para ler {given}: {e}");
    let mut bytes = Vec::new();
    fs::File::open(file).map_err(failed)?.take(MAX_FILE as u64 + 1).read_to_end(&mut bytes).map_err(failed)?;
    if permit::reachable(home, folder, given)? != file {
        return Err(format!("{given} mudou enquanto era lido; nada foi anexado"));
    }
    Ok(bytes)
}

/// "name (2).ext", for the one that finds the name taken.
fn numbered(name: &str, n: usize) -> String {
    if n == 1 {
        return name.into();
    }
    match name.rfind('.').filter(|at| *at > 0) {
        Some(at) => format!("{} ({n}){}", &name[..at], &name[at..]),
        None => format!("{name} ({n})"),
    }
}

/// get_attachment of an agent, once decided: makes the file that `prepare`
/// named, and says whether the card it came from is read with care.
pub fn get_attachment(home: &Path, input: &Value) -> Result<(PathBuf, bool), String> {
    let db = db::open(home)?;
    let (card, _, source) = kept(&db, home, input["attachmentId"].as_str().unwrap_or_default())?;
    let careful = db.query_row("select careful from cards where id = ?1", [card], |r| r.get(0)).map_err(said)?;
    let bytes = read(&source)?;
    let given = input["path"].as_str().ok_or("falta o destino da cópia")?;
    let copy = permit::reachable(home, workdir(input), given)?;
    // What was decided is what is written.
    if copy != Path::new(given) {
        return Err("o destino da cópia mudou; peça de novo".into());
    }
    let failed = |e: std::io::Error| format!("não deu para copiar o anexo: {e}");
    fs::create_dir_all(copy.parent().unwrap_or(&copy)).map_err(failed)?;
    // Only a new file: what is there, a link too, stays as it is.
    let mut file = fs::OpenOptions::new().write(true).create_new(true).open(&copy).map_err(failed)?;
    if let Err(why) = file.write_all(&bytes) {
        let _ = fs::remove_file(&copy);
        return Err(failed(why));
    }
    Ok((copy, careful))
}

/// The agents change the authors' paths as the cards do.
pub fn moved(db: &Connection, from: &str, to: &str) -> Result<usize, String> {
    let mut changed = 0;
    for table in ["comments", "attachments"] {
        changed += db.execute(&format!("update {table} set author = ?1 where author = ?2"), [to, from]).map_err(said)?;
    }
    Ok(changed)
}

/// What a card of the board shows of them: nothing when there is none.
pub fn count(db: &Connection, card: &str, shown: &mut Value) -> Result<(), String> {
    for (table, field) in [("comments", "commentCount"), ("attachments", "attachmentCount")] {
        let held: i64 = db.query_row(&format!("select count(*) from {table} where card = ?1"), [card], |r| r.get(0)).map_err(said)?;
        if held > 0 {
            shown[field] = held.into();
        }
    }
    Ok(())
}

/// Goes with a card that is removed. Returns the attachments whose copies go
/// after the commit.
pub fn drop_card(db: &Connection, card: &str) -> Result<Vec<String>, String> {
    let files = attachments(db, card)?.iter().filter_map(|a| a["id"].as_str().map(String::from)).collect();
    for table in ["comments", "attachments"] {
        db.execute(&format!("delete from {table} where card = ?1"), [card]).map_err(said)?;
    }
    Ok(files)
}

/// The record is gone: a copy that cannot be removed is only left over.
pub fn remove_files(home: &Path, ids: &[String]) {
    for id in ids {
        let _ = fs::remove_dir_all(folder(home, id));
    }
}

#[cfg(test)]
mod tests {
    use std::path::{Path, PathBuf};

    use super::*;
    use crate::db;

    fn ok(home: &Path, method: &str, params: Value) -> Value {
        boards::command(home, method, &params).unwrap_or_else(|e| panic!("{method}: {e}")).unwrap_or_default()
    }

    fn refused(home: &Path, method: &str, params: Value) -> String {
        boards::command(home, method, &params).expect_err(method)
    }

    fn id(value: &Value) -> String {
        value["id"].as_str().unwrap().to_string()
    }

    /// A home with a board: its id and the card "um" of it.
    fn with_card(name: &str) -> (PathBuf, String, String) {
        on_board(empty(name))
    }

    fn empty(name: &str) -> PathBuf {
        let home = std::env::temp_dir().join(format!("veronica-notas-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&home);
        std::fs::create_dir_all(&home).unwrap();
        home
    }

    fn on_board(home: PathBuf) -> (PathBuf, String, String) {
        let board = id(&ok(&home, "board.create", json!({"name": "Site"})));
        let card = another(&home, &board, "um");
        (home, board, card)
    }

    fn another(home: &Path, board: &str, title: &str) -> String {
        let status: String = db::open(home).unwrap().query_row("select id from statuses where board = ?1 order by position", [board], |r| r.get(0)).unwrap();
        id(&ok(home, "card.create", json!({"status": status, "title": title})))
    }

    fn say(home: &Path, card: &str, text: &str) -> String {
        id(&ok(home, "comment.add", json!({"card": card, "text": text})))
    }

    fn texts(home: &Path, card: &str) -> Vec<String> {
        ok(home, "card.get", json!({"id": card}))["comments"].as_array().unwrap().iter().map(|c| c["text"].as_str().unwrap().to_string()).collect()
    }

    fn rows(home: &Path, table: &str) -> i64 {
        db::open(home).unwrap().query_row(&format!("select count(*) from {table}"), [], |r| r.get(0)).unwrap()
    }

    fn attach_to(home: &Path, card: &str, name: &str, bytes: &[u8]) -> String {
        id(&ok(home, "attachment.add", json!({"card": card, "name": name, "data": BASE64_STANDARD.encode(bytes)})))
    }

    /// The folders of the copies.
    fn copies(home: &Path) -> usize {
        fs::read_dir(home.join("anexos")).map_or(0, |d| d.count())
    }

    fn age(home: &Path) {
        db::open(home).unwrap().execute("update cards set updated_by = 'ana', updated = 'antes'", []).unwrap();
    }

    fn touched_by_the_user(home: &Path, card: &str) {
        let kept = ok(home, "card.get", json!({"id": card}));
        assert_eq!(kept["updatedBy"], "@user");
        assert_ne!(kept["updated"], "antes");
    }

    #[test]
    fn o_comentario_vai_para_o_fim_com_o_autor_e_a_hora() {
        let (home, _, card) = with_card("comentar");
        age(&home);
        let revision = boards::revision(&home);
        let first = say(&home, &card, "  primeiro\n");
        // The open page reads it again by this.
        assert_ne!(boards::revision(&home), revision);
        touched_by_the_user(&home, &card);
        say(&home, &card, "segundo");
        let kept = ok(&home, "card.get", json!({"id": card}))["comments"].clone();
        let at = kept[0]["created"].as_str().unwrap();
        assert!(chrono::DateTime::parse_from_rfc3339(at).is_ok(), "{at}");
        assert_eq!(kept[0], json!({"id": first, "author": "@user", "text": "  primeiro\n", "created": at, "edited": ""}));
        assert_eq!(texts(&home, &card), ["  primeiro\n", "segundo"]);
    }

    #[test]
    fn comentario_vazio_longo_ou_alem_do_limite_e_recusado_sem_gravar() {
        let (home, _, card) = with_card("limites");
        for (text, why) in [(" \n ".to_string(), "o comentário está vazio"), ("é".repeat(5001), "o comentário passa de 5000 caracteres")] {
            assert_eq!(refused(&home, "comment.add", json!({"card": card, "text": text})), why);
        }
        assert_eq!(refused(&home, "comment.add", json!({"card": "x", "text": "a"})), "o cartão não existe mais");
        assert_eq!(rows(&home, "comments"), 0);
        for _ in 0..199 {
            say(&home, &card, "a");
        }
        say(&home, &card, &"é".repeat(5000));
        assert_eq!(refused(&home, "comment.add", json!({"card": card, "text": "mais um"})), "o cartão já tem 200 comentários, o máximo");
        assert_eq!(rows(&home, "comments"), 200);
    }

    #[test]
    fn o_usuario_edita_so_os_seus_e_apaga_qualquer_um() {
        let (home, _, card) = with_card("editar");
        let mine = say(&home, &card, "meu");
        let theirs = add(&db::open(&home).unwrap(), &card, "ana", &json!("dela"), false).unwrap();
        age(&home);
        ok(&home, "comment.update", json!({"id": mine, "text": "novo"}));
        touched_by_the_user(&home, &card);
        let kept = ok(&home, "card.get", json!({"id": card}))["comments"].clone();
        assert_eq!(kept[0]["text"], "novo");
        assert!(chrono::DateTime::parse_from_rfc3339(kept[0]["edited"].as_str().unwrap()).is_ok(), "{kept}");
        assert_eq!(refused(&home, "comment.update", json!({"id": theirs, "text": "x"})), "só os seus comentários podem ser editados");
        assert_eq!(refused(&home, "comment.update", json!({"id": mine, "text": ""})), "o comentário está vazio");
        assert_eq!(texts(&home, &card), ["novo", "dela"]);
        age(&home);
        ok(&home, "comment.delete", json!({"id": theirs}));
        touched_by_the_user(&home, &card);
        assert_eq!(texts(&home, &card), ["novo"]);
        for method in ["comment.update", "comment.delete"] {
            assert_eq!(refused(&home, method, json!({"id": theirs, "text": "x"})), "o comentário não existe mais", "{method}");
        }
    }

    #[test]
    fn o_quadro_conta_os_comentarios_so_de_quem_tem() {
        let (home, board, card) = with_card("contar");
        another(&home, &board, "dois");
        say(&home, &card, "a");
        say(&home, &card, "b");
        let cards = boards::view(&home, &board).unwrap()["cards"].clone();
        assert_eq!(cards[0]["commentCount"], 2);
        assert!(cards[1].get("commentCount").is_none(), "{cards}");
    }

    #[test]
    fn apagar_o_cartao_ou_o_quadro_leva_os_comentarios() {
        let (home, board, card) = with_card("apagar");
        let kept = another(&home, &board, "dois");
        say(&home, &card, "vai");
        say(&home, &kept, "fica");
        ok(&home, "card.delete", json!({"id": card}));
        assert_eq!((rows(&home, "comments"), texts(&home, &kept)), (1, vec!["fica".to_string()]));
        ok(&home, "board.delete", json!({"id": board}));
        assert_eq!(rows(&home, "comments"), 0);
    }

    #[test]
    fn o_banco_na_versao_16_ganha_as_tabelas_com_os_cartoes_intactos() {
        let (home, board, card) = with_card("versao-16");
        let before = ok(&home, "card.get", json!({"id": card}));
        db::open(&home).unwrap().execute_batch("drop table comments; drop table attachments; insert or replace into meta values ('schema', '16')").unwrap();
        assert_eq!(ok(&home, "card.get", json!({"id": card})), before);
        assert_eq!(boards::view(&home, &board).unwrap()["cards"][0]["title"], "um");
        say(&home, &card, "depois");
        assert_eq!(texts(&home, &card), ["depois"]);
        assert_eq!(db::value(&db::open(&home).unwrap(), "schema").unwrap().unwrap(), "25");
    }

    #[test]
    fn o_anexo_guarda_uma_copia_com_nome_tamanho_autor_e_hora() {
        let (home, board, card) = with_card("anexar");
        age(&home);
        let revision = boards::revision(&home);
        let one = attach_to(&home, &card, "nota.txt", b"ola");
        assert_ne!(boards::revision(&home), revision);
        touched_by_the_user(&home, &card);
        let listed = ok(&home, "card.get", json!({"id": card}))["attachments"].clone();
        let at = listed[0]["created"].as_str().unwrap();
        assert!(chrono::DateTime::parse_from_rfc3339(at).is_ok(), "{at}");
        assert_eq!(listed, json!([{"id": one, "name": "nota.txt", "size": 3, "author": "@user", "created": at}]));
        assert_eq!(ok(&home, "attachment.get", json!({"id": one})), json!({"name": "nota.txt", "data": "b2xh"}));
        let path = home.join("anexos").join(&one).join("nota.txt");
        assert_eq!(ok(&home, "attachment.path", json!({"id": one})), json!({"path": path.display().to_string()}));
        assert_eq!(fs::read(&path).unwrap(), b"ola");
        assert_eq!(fs::read_dir(path.parent().unwrap()).unwrap().count(), 1);
        assert_eq!(boards::view(&home, &board).unwrap()["cards"][0]["attachmentCount"], 1);
    }

    #[test]
    fn o_nome_com_caminho_ou_controle_fica_limpo_dentro_da_pasta_do_anexo() {
        let (home, _, card) = with_card("nomes");
        let long = format!("{}.png", "é".repeat(150));
        let cut = format!("{}.png", "é".repeat(98));
        for (sent, kept) in [
            ("../../etc/passwd", "passwd"),
            ("C:\\temp\\a.txt", "a.txt"),
            ("a\nb\u{202e}c\u{7}.txt", "abc.txt"),
            ("o que?.txt", "o que_.txt"),
            ("..", "anexo"),
            ("pasta/", "anexo"),
            ("", "anexo"),
            ("nul.txt", "_nul.txt"),
            (".env", ".env"),
            (long.as_str(), cut.as_str()),
        ] {
            let one = attach_to(&home, &card, sent, b"x");
            let path = ok(&home, "attachment.path", json!({"id": one}))["path"].as_str().unwrap().to_string();
            assert_eq!(Path::new(&path), home.join("anexos").join(&one).join(kept), "{sent:?}");
            assert!(Path::new(&path).is_file(), "{sent:?}");
            ok(&home, "attachment.delete", json!({"id": one}));
        }
    }

    #[test]
    fn os_limites_dos_anexos_sao_recusados_sem_gravar() {
        let (home, _, card) = with_card("limites-anexo");
        for bytes in [vec![0u8; MAX_FILE + 1], vec![0u8; MAX_FILE + 100]] {
            let sent = json!({"card": card, "name": "g", "data": BASE64_STANDARD.encode(bytes)});
            assert_eq!(refused(&home, "attachment.add", sent), "o arquivo passa de 10 MB");
        }
        assert!(refused(&home, "attachment.add", json!({"card": card, "name": "g", "data": "%%%"})).starts_with("o conteúdo do arquivo não é base64"));
        assert_eq!(refused(&home, "attachment.add", json!({"card": "x", "name": "g", "data": ""})), "o cartão não existe mais");
        assert_eq!((rows(&home, "attachments"), copies(&home)), (0, 0));
        // At the limit it is accepted.
        attach_to(&home, &card, "g", &vec![0u8; MAX_FILE]);
        for _ in 1..20 {
            attach_to(&home, &card, "p", b"x");
        }
        assert_eq!(refused(&home, "attachment.add", json!({"card": card, "name": "p", "data": "eA=="})), "o cartão já tem 20 anexos, o máximo");
        assert_eq!((rows(&home, "attachments"), copies(&home)), (20, 20));
    }

    #[test]
    fn a_copia_ou_o_registro_que_falha_nao_deixa_nada() {
        let (home, _, card) = with_card("falha");
        let sent = json!({"card": card, "name": "a", "data": "eA=="});
        fs::write(home.join("anexos"), "no lugar da pasta").unwrap();
        assert!(refused(&home, "attachment.add", sent.clone()).starts_with("não deu para guardar o anexo: "));
        assert_eq!(rows(&home, "attachments"), 0);
        fs::remove_file(home.join("anexos")).unwrap();
        db::open(&home).unwrap().execute_batch("create trigger falha before insert on attachments begin select raise(abort, 'quebrou'); end").unwrap();
        assert!(refused(&home, "attachment.add", sent).contains("quebrou"));
        assert_eq!((rows(&home, "attachments"), copies(&home)), (0, 0));
    }

    #[test]
    fn apagar_o_anexo_o_cartao_ou_o_quadro_leva_as_copias() {
        let (home, board, card) = with_card("apagar-anexo");
        let second = another(&home, &board, "dois");
        let one = attach_to(&home, &card, "a", b"x");
        let two = attach_to(&home, &card, "b", b"x");
        let kept = attach_to(&home, &second, "c", b"x");
        age(&home);
        ok(&home, "attachment.delete", json!({"id": one}));
        touched_by_the_user(&home, &card);
        assert!(!home.join("anexos").join(&one).exists());
        for method in ["attachment.get", "attachment.path", "attachment.delete"] {
            assert_eq!(refused(&home, method, json!({"id": one})), "o anexo não existe mais", "{method}");
        }
        ok(&home, "card.delete", json!({"id": card}));
        assert!(!home.join("anexos").join(&two).exists());
        assert!(home.join("anexos").join(&kept).exists());
        ok(&home, "board.delete", json!({"id": board}));
        assert_eq!((rows(&home, "attachments"), copies(&home)), (0, 0));
    }


    // A call of an agent; ana only is free.
    fn tool(home: &Path, agent: &str, name: &str, input: Value) -> boards::Done {
        call(home, agent, name, input).unwrap_or_else(|e| panic!("{name}: {e}"))
    }

    /// As the engine makes it, once it may run.
    fn call(home: &Path, agent: &str, name: &str, mut input: Value) -> Result<boards::Done, String> {
        if name == "get_attachment" {
            let folder = PathBuf::from(input["workdir"].as_str().unwrap_or_default());
            prepare(home, &folder, name, &mut input).map_err(|why| format!("{name}: {why}"))?;
        }
        boards::call(home, agent, name, &input, false)
    }

    fn denied(home: &Path, name: &str, input: Value) -> String {
        call(home, "ana", name, input).err().unwrap_or_else(|| panic!("{name}: accepted"))
    }

    /// The card as ana reads it.
    fn read(home: &Path, board: &str, card: &str, skip: Option<u64>) -> Value {
        let mut input = json!({"boardId": board, "cardId": card});
        if let Some(skip) = skip {
            input["commentsOffset"] = skip.into();
        }
        serde_json::from_str::<Value>(&tool(home, "ana", "read_board", input).said).unwrap()["cards"][0].clone()
    }

    fn with_agents(name: &str) -> (PathBuf, String, String) {
        let home = empty(name);
        // Before the database: it takes the agents in when it is made.
        fs::create_dir_all(home.join("agents")).unwrap();
        fs::write(home.join("agents/ana.yaml"), "name: ana\npermissoes: liberado\n").unwrap();
        fs::write(home.join("agents/bia.yaml"), "name: bia\n").unwrap();
        on_board(home)
    }

    fn marked(home: &Path) -> bool {
        db::open(home).unwrap().query_row("select careful from cards", [], |r| r.get(0)).unwrap()
    }

    #[test]
    fn o_agente_comenta_assinando_e_le_do_mais_antigo_ao_mais_novo() {
        let (home, board, card) = with_agents("agente-comenta");
        say(&home, &card, "do usuário");
        let done = tool(&home, "ana", "comment_card", json!({"cardId": card, "text": "feito", "author": "@user"}));
        let kept = ok(&home, "card.get", json!({"id": card}));
        assert_eq!(done.said, format!("comentário gravado (commentId {})", kept["comments"][1]["id"].as_str().unwrap()));
        assert_eq!((kept["comments"][1]["author"].as_str(), kept["updatedBy"].as_str()), (Some("ana"), Some("ana")));
        // One in a task of its own is the agent too.
        tool(&home, "!t1/ana", "comment_card", json!({"cardId": card, "text": "na tarefa"}));
        let read = read(&home, &board, &card, None);
        let told = read["comments"].as_array().unwrap();
        let of: Vec<_> = told.iter().map(|c| (c["author"].as_str().unwrap(), c["text"].as_str().unwrap())).collect();
        assert_eq!(of, [("usuario", "do usuário"), ("ana", "feito"), ("ana", "na tarefa")]);
        let at = told[0]["created"].clone();
        assert!(chrono::DateTime::parse_from_rfc3339(at.as_str().unwrap()).is_ok(), "{at}");
        assert_eq!(told[0], json!({"commentId": told[0]["commentId"], "author": "usuario", "created": at, "text": "do usuário"}));
        assert!(read.get("commentsOffset").is_none(), "{read}");
    }

    #[test]
    fn a_leitura_do_cartao_traz_os_anexos_e_o_quadro_sem_cartao_nao() {
        let (home, board, card) = with_agents("agente-anexos");
        let one = attach_to(&home, &card, "nota.txt", b"ola");
        say(&home, &card, "a");
        ok(&home, "comment.update", json!({"id": ok(&home, "card.get", json!({"id": card}))["comments"][0]["id"], "text": "b"}));
        let read = read(&home, &board, &card, None);
        let at = read["attachments"][0]["created"].clone();
        assert_eq!(read["attachments"], json!([{"attachmentId": one, "name": "nota.txt", "size": 3, "author": "usuario", "created": at}]));
        assert!(chrono::DateTime::parse_from_rfc3339(read["comments"][0]["edited"].as_str().unwrap()).is_ok(), "{read}");
        let all: Value = serde_json::from_str(&tool(&home, "ana", "read_board", json!({"boardId": board})).said).unwrap();
        assert!(all["cards"][0].get("comments").is_none() && all["cards"][0].get("attachments").is_none(), "{all}");
    }

    #[test]
    fn a_leitura_longa_traz_os_mais_recentes_e_diz_de_onde_continuar() {
        let (home, board, card) = with_agents("agente-longo");
        for n in 0..6 {
            say(&home, &card, &format!("{n}{}", "é".repeat(4999)));
        }
        let firsts = |read: &Value| -> Vec<char> { read["comments"].as_array().unwrap().iter().map(|c| c["text"].as_str().unwrap().chars().next().unwrap()).collect() };
        let newest = read(&home, &board, &card, None);
        assert_eq!((firsts(&newest), newest["commentsOffset"].as_u64()), (vec!['2', '3', '4', '5'], Some(4)));
        let older = read(&home, &board, &card, Some(4));
        assert_eq!(firsts(&older), ['0', '1']);
        assert!(older.get("commentsOffset").is_none(), "{older}");
        assert_eq!(read(&home, &board, &card, Some(99))["comments"], json!([]));
    }

    #[test]
    fn o_comentario_recusado_diz_a_razao_e_nada_grava() {
        let (home, _, card) = with_agents("agente-recusa");
        assert_eq!(denied(&home, "comment_card", json!({"cardId": "x", "text": "a"})), "comment_card: o cartão \"x\" não existe: veja os ids com read_board");
        assert_eq!(denied(&home, "comment_card", json!({"cardId": card})), "comment_card: o comentário está vazio");
        assert_eq!(denied(&home, "comment_card", json!({"cardId": card, "text": "é".repeat(5001)})), "comment_card: o comentário passa de 5000 caracteres");
        assert_eq!(rows(&home, "comments"), 0);
    }

    #[test]
    fn o_comentario_de_quem_pede_confirmacao_marca_o_cartao_e_quem_o_le() {
        let (home, board, card) = with_agents("agente-cautela");
        let reading = |home: &Path| tool(home, "ana", "read_board", json!({"boardId": board, "cardId": card})).careful;
        tool(&home, "ana", "comment_card", json!({"cardId": card, "text": "de quem é liberado"}));
        assert!(!marked(&home) && !reading(&home));
        tool(&home, "bia", "comment_card", json!({"cardId": card, "text": "de quem pergunta"}));
        assert!(marked(&home) && reading(&home));
    }

    #[test]
    fn o_autor_segue_o_agente_renomeado_e_fica_no_apagado() {
        let (home, _, card) = with_agents("agente-nome");
        tool(&home, "ana", "comment_card", json!({"cardId": card, "text": "a"}));
        attach(&home, &card, "ana", "a", b"x", false).unwrap();
        let authors = |home: &Path| {
            let kept = ok(home, "card.get", json!({"id": card}));
            (kept["comments"][0]["author"].as_str().unwrap().to_string(), kept["attachments"][0]["author"].as_str().unwrap().to_string())
        };
        let revision = boards::revision(&home);
        boards::moved(&db::open(&home).unwrap(), "ana", "time/nina").unwrap();
        assert_ne!(boards::revision(&home), revision);
        assert_eq!(authors(&home), ("time/nina".into(), "time/nina".into()));
        boards::drop_of(&db::open(&home).unwrap(), "time/nina").unwrap();
        assert_eq!(authors(&home), ("time/nina".into(), "time/nina".into()));
    }


    /// Ana's home with a folder she works in, a file there and one outside.
    fn with_folder(name: &str) -> (PathBuf, String, String, PathBuf, PathBuf) {
        let (home, board, card) = with_agents(name);
        let around = home.with_extension("pastas");
        let _ = fs::remove_dir_all(&around);
        let (work, out) = (around.join("work"), around.join("fora"));
        fs::create_dir_all(work.join("sub")).unwrap();
        fs::create_dir_all(&out).unwrap();
        fs::write(work.join("nota.txt"), "da ana").unwrap();
        fs::write(out.join("segredo.txt"), "alheio").unwrap();
        (home, board, card, work, out)
    }

    fn attached(home: &Path, agent: &str, card: &str, work: &Path, path: &str) -> boards::Done {
        tool(home, agent, "attach_file", json!({"cardId": card, "path": path, "workdir": work}))
    }

    #[test]
    fn o_pedido_de_confirmacao_so_leva_o_que_a_ferramenta_recebe() {
        let mut input = json!({"cardId": "c", "path": "a.txt", "content": "outra coisa", "workdir": "/alheia"});
        prepare(Path::new("/nao/usado"), Path::new("/trabalho"), "attach_file", &mut input).unwrap();
        assert_eq!(input, json!({"cardId": "c", "path": "a.txt", "workdir": "/trabalho"}));
    }

    #[cfg(unix)]
    #[test]
    fn o_agente_anexa_uma_copia_assinada_de_um_arquivo_da_pasta_dele() {
        let (home, _, card, work, _) = with_folder("anexa");
        std::os::unix::fs::symlink(work.join("nota.txt"), work.join("sub/atalho.txt")).unwrap();
        let done = attached(&home, "ana", &card, &work, "nota.txt");
        let listed = ok(&home, "card.get", json!({"id": card}))["attachments"].clone();
        let one = listed[0]["id"].as_str().unwrap().to_string();
        assert_eq!(done.said, format!("arquivo anexado (attachmentId {one})"));
        assert_eq!((listed[0]["name"].as_str(), listed[0]["author"].as_str(), listed[0]["size"].as_i64()), (Some("nota.txt"), Some("ana"), Some(6)));
        // The copy stays as it was.
        fs::write(work.join("nota.txt"), "mudou").unwrap();
        assert_eq!(ok(&home, "attachment.get", json!({"id": one}))["data"], BASE64_STANDARD.encode("da ana"));
        assert!(!marked(&home));
        // A whole path and a link that stays inside are of the folder too.
        attached(&home, "ana", &card, &work, work.join("nota.txt").to_str().unwrap());
        attached(&home, "ana", &card, &work, "sub/atalho.txt");
        let names: Vec<Value> = ok(&home, "card.get", json!({"id": card}))["attachments"].as_array().unwrap().iter().map(|a| a["name"].clone()).collect();
        assert_eq!(names, ["nota.txt", "nota.txt", "atalho.txt"]);
    }

    #[cfg(unix)]
    #[test]
    fn o_arquivo_de_fora_protegido_ou_grande_nao_e_anexado() {
        let (home, _, card, work, out) = with_folder("recusa-anexo");
        std::os::unix::fs::symlink(out.join("segredo.txt"), work.join("link.txt")).unwrap();
        std::os::unix::fs::symlink(&out, work.join("porta")).unwrap();
        fs::create_dir_all(work.join(".codex")).unwrap();
        fs::write(work.join(".codex/auth.json"), "chave").unwrap();
        fs::write(work.join("grande"), vec![0u8; MAX_FILE + 1]).unwrap();
        let outside = "attach_file: o arquivo está fora da sua pasta de trabalho";
        let protected = "attach_file: esse arquivo guarda chaves ou os dados da Veronica; as ferramentas de arquivo não o alcançam";
        let whole = out.join("segredo.txt").display().to_string();
        for (path, why) in [
            (whole.as_str(), outside),
            ("../fora/segredo.txt", outside),
            ("link.txt", outside),
            ("porta/segredo.txt", outside),
            (".codex/auth.json", protected),
            ("grande", "attach_file: o arquivo passa de 10 MB"),
            ("sub", "attach_file: sub não é um arquivo"),
            ("", "attach_file: falta o caminho do arquivo"),
        ] {
            assert_eq!(denied(&home, "attach_file", json!({"cardId": card, "path": path, "workdir": work})), why, "{path}");
        }
        // Veronica's own folder, even when the agent works above it.
        let data = home.join("veronica.db").display().to_string();
        assert_eq!(denied(&home, "attach_file", json!({"cardId": card, "path": data, "workdir": home.parent().unwrap()})), protected);
        assert!(denied(&home, "attach_file", json!({"cardId": card, "path": "nada", "workdir": work})).starts_with("attach_file: não deu para ler nada: "));
        for folder in ["", "/nao/existe"] {
            let why = denied(&home, "attach_file", json!({"cardId": card, "path": whole, "workdir": folder}));
            assert_eq!(why, format!("attach_file: a pasta de trabalho {folder} não existe"));
        }
        assert_eq!(denied(&home, "attach_file", json!({"cardId": "x", "path": "nota.txt", "workdir": work})), "attach_file: o cartão \"x\" não existe: veja os ids com read_board");
        assert_eq!((rows(&home, "attachments"), copies(&home)), (0, 0));
    }

    #[cfg(unix)]
    #[test]
    fn o_agente_pega_uma_copia_sem_sobrescrever() {
        let (home, _, card, work, out) = with_folder("pega");
        let one = attach_to(&home, &card, "nota.txt", b"do usuario");
        let get = |home: &Path| tool(home, "ana", "get_attachment", json!({"attachmentId": one, "workdir": work}));
        let dir = work.canonicalize().unwrap().join("anexos");
        let first = get(&home);
        assert_eq!(first.said, format!("anexo copiado para {}", dir.join("nota.txt").display()));
        assert_eq!(fs::read(dir.join("nota.txt")).unwrap(), b"do usuario");
        assert!(!first.careful);
        fs::write(dir.join("nota.txt"), "mexido pela ana").unwrap();
        // A link with the next name is not written through either.
        std::os::unix::fs::symlink(out.join("alvo.txt"), dir.join("nota (2).txt")).unwrap();
        assert_eq!(get(&home).said, format!("anexo copiado para {}", dir.join("nota (3).txt").display()));
        assert_eq!(fs::read(dir.join("nota.txt")).unwrap(), b"mexido pela ana");
        assert!(!out.join("alvo.txt").exists());
        assert_eq!(fs::read(dir.join("nota (3).txt")).unwrap(), b"do usuario");
        assert_eq!(denied(&home, "get_attachment", json!({"attachmentId": "x", "workdir": work})), "get_attachment: o anexo não existe mais");
    }

    #[cfg(unix)]
    #[test]
    fn a_pasta_anexos_que_e_um_link_para_fora_e_recusada() {
        let (home, _, card, work, out) = with_folder("pega-link");
        let one = attach_to(&home, &card, "nota.txt", b"x");
        std::os::unix::fs::symlink(&out, work.join("anexos")).unwrap();
        let why = denied(&home, "get_attachment", json!({"attachmentId": one, "workdir": work}));
        assert_eq!(why, "get_attachment: o arquivo está fora da sua pasta de trabalho");
        assert!(!out.join("nota.txt").exists());
    }

    #[test]
    fn o_anexo_de_quem_pede_confirmacao_marca_o_cartao_e_quem_o_pega() {
        let (home, _, card, work, _) = with_folder("anexo-cautela");
        attached(&home, "bia", &card, &work, "nota.txt");
        assert!(marked(&home));
        let one = ok(&home, "card.get", json!({"id": card}))["attachments"][0]["id"].clone();
        assert!(tool(&home, "ana", "get_attachment", json!({"attachmentId": one, "workdir": work})).careful);
    }


    /// A call through the gate, as the engine makes it: what it says, the card
    /// that was shown (target and "always") and what the record says.
    fn gate(home: &Path, agent: &str, turn: bool, work: &Path, name: &str, mut input: Value, answer: bool) -> (Result<String, String>, Option<(PathBuf, bool)>, bool) {
        prepare(home, work, name, &mut input).unwrap();
        let shown = std::cell::RefCell::new(None);
        let question = |_: &str, _: &Value, card: permit::Card| {
            *shown.borrow_mut() = Some((card.target.unwrap(), card.always));
            let (send, heard) = std::sync::mpsc::channel();
            send.send(answer).unwrap();
            heard
        };
        let stop = std::sync::atomic::AtomicBool::new(false);
        let caller = permit::Caller { home, agent, workdir: work, stop: &stop };
        let done = permit::run(caller, name, &input, &question, || Some(boards::call(home, agent, name, &input, turn).map(|d| d.said)));
        let log = fs::read_to_string(home.join("audit.jsonl")).unwrap();
        let allowed = serde_json::from_str::<Value>(log.lines().last().unwrap()).unwrap()["allowed"] == true;
        (done, shown.into_inner(), allowed)
    }

    const DENIED: &str = "o usuário negou";

    #[cfg(unix)]
    #[test]
    fn pegar_um_anexo_e_decidido_como_gravar_um_arquivo() {
        let (home, _, card, work, _) = with_folder("portao-pegar");
        let one = attach_to(&home, &card, "nota.txt", b"x");
        let dir = work.canonicalize().unwrap().join("anexos");
        let get = |agent: &str, turn: bool, answer: bool| gate(&home, agent, turn, &work, "get_attachment", json!({"attachmentId": one, "path": "/tmp/outro"}), answer);
        // Refused by who asks.
        let (done, shown, allowed) = get("bia", false, false);
        assert!(done.unwrap_err().contains(DENIED));
        assert_eq!(shown, Some((dir.join("nota.txt"), false)));
        assert!(!allowed && !dir.exists());
        // Who is free is not asked, even in a careful turn.
        let (done, shown, allowed) = get("ana", true, false);
        assert_eq!(done.unwrap(), format!("anexo copiado para {}", dir.join("nota.txt").display()));
        assert!(shown.is_none() && allowed);
        let (done, shown, allowed) = get("bia", false, true);
        assert!(done.is_ok() && shown == Some((dir.join("nota (2).txt"), false)) && allowed);
        assert!(dir.join("nota (2).txt").is_file());
        // What was allowed for good to write_file in the folder counts.
        permit::remember(&home, "bia", &work, "write_file", &json!({"path": "a.txt"})).unwrap();
        let (done, shown, _) = get("bia", false, false);
        assert!(done.is_ok() && shown.is_none());
        // Nor from a card read with care.
        db::open(&home).unwrap().execute("update cards set careful = 1", []).unwrap();
        let (done, shown, allowed) = get("ana", false, false);
        assert!(done.is_ok() && shown.is_none() && allowed);
        assert!(dir.join("nota (4).txt").is_file());
    }

    #[cfg(unix)]
    #[test]
    fn a_definicao_ilegivel_nao_da_acesso_total() {
        let (home, _, _, work, _) = with_folder("portao-ilegivel");
        fs::write(home.join("agents/zed.yaml"), "name: zed\npermissoes: liberado\n: [\n").unwrap();
        let (done, shown, allowed) = gate(&home, "zed", false, &work, "write_file", json!({"path": "novo.txt", "content": "x"}), false);
        assert!(done.unwrap_err().contains(DENIED));
        assert!(shown.is_some() && !allowed);
    }

    #[cfg(unix)]
    #[test]
    fn anexar_o_que_esta_escondido_pergunta_ate_de_quem_e_liberado() {
        let (home, _, card, work, _) = with_folder("portao-anexar");
        fs::create_dir_all(work.join(".git")).unwrap();
        fs::write(work.join(".env"), "segredo").unwrap();
        fs::write(work.join(".git/config"), "url").unwrap();
        std::os::unix::fs::symlink(work.join(".env"), work.join("visivel")).unwrap();
        std::os::unix::fs::symlink(work.join("nota.txt"), work.join(".atalho")).unwrap();
        permit::remember(&home, "ana", &work, "write_file", &json!({"path": "a.txt"})).unwrap();
        let attach = |path: &str, answer: bool| gate(&home, "ana", false, &work, "attach_file", json!({"cardId": card, "path": path}), answer);
        let whole = work.join(".env").display().to_string();
        for path in [".env", ".git/config", "sub/../.env", "visivel", ".atalho", whole.as_str()] {
            let (done, shown, allowed) = attach(path, false);
            assert!(done.unwrap_err().contains(DENIED), "{path}");
            assert!(shown.is_some_and(|(_, always)| !always), "{path}");
            assert!(!allowed, "{path}");
        }
        assert_eq!((rows(&home, "attachments"), copies(&home)), (0, 0));
        let (done, shown, _) = attach("nota.txt", false);
        assert!(done.is_ok() && shown.is_none());
        let (done, shown, allowed) = attach(".env", true);
        assert!(done.is_ok() && allowed);
        assert_eq!(shown, Some((work.canonicalize().unwrap().join(".env"), false)));
        assert_eq!(rows(&home, "attachments"), 2);
    }

    #[cfg(unix)]
    #[test]
    fn anexar_de_uma_pasta_tao_larga_quanto_a_do_usuario_pergunta() {
        let (home, _, card, work, _) = with_folder("portao-larga");
        let user = PathBuf::from(std::env::var_os("HOME").unwrap());
        for folder in [user.as_path(), user.parent().unwrap(), Path::new("/")] {
            let asked = permit::card_for(&home, "ana", folder, "attach_file", &json!({"path": "qualquer.txt"}));
            // Outside the folder or protected it is refused, not asked.
            assert!(asked.is_some_and(|c| !c.always), "{}", folder.display());
        }
        assert!(permit::card_for(&home, "ana", &work, "attach_file", &json!({"path": "nota.txt"})).is_none());
        let file = work.join("nota.txt").display().to_string();
        let (done, shown, allowed) = gate(&home, "ana", false, Path::new("/"), "attach_file", json!({"cardId": card, "path": file}), false);
        assert!(done.unwrap_err().contains(DENIED) && shown.is_some() && !allowed);
        assert_eq!((rows(&home, "attachments"), copies(&home)), (0, 0));
    }


    /// get_attachment decided and not yet made: what will be written.
    fn decided(home: &Path, work: &Path, attachment: &str) -> Value {
        let mut input = json!({"attachmentId": attachment});
        prepare(home, work, "get_attachment", &mut input).unwrap();
        input
    }

    #[test]
    fn o_arquivo_criado_enquanto_o_usuario_decide_nao_e_sobrescrito() {
        let (home, _, card, work, _) = with_folder("corrida-arquivo");
        let one = attach_to(&home, &card, "nota.txt", b"do cartao");
        let input = decided(&home, &work, &one);
        let copy = PathBuf::from(input["path"].as_str().unwrap());
        fs::create_dir_all(copy.parent().unwrap()).unwrap();
        fs::write(&copy, "feito na espera").unwrap();
        let why = boards::call(&home, "ana", "get_attachment", &input, false).err().unwrap();
        assert!(why.starts_with("get_attachment: não deu para copiar o anexo: "), "{why}");
        assert_eq!(fs::read_to_string(&copy).unwrap(), "feito na espera");
    }

    #[cfg(unix)]
    #[test]
    fn a_pasta_anexos_trocada_depois_da_decisao_nao_leva_a_copia() {
        let (home, _, card, work, _) = with_folder("corrida-pasta");
        let one = attach_to(&home, &card, "nota.txt", b"x");
        let input = decided(&home, &work, &one);
        // Still inside the folder: only the decided destination is refused.
        std::os::unix::fs::symlink(work.join("sub"), work.join("anexos")).unwrap();
        let why = boards::call(&home, "ana", "get_attachment", &input, false).err().unwrap();
        assert_eq!(why, "get_attachment: o destino da cópia mudou; peça de novo");
        assert_eq!(fs::read_dir(work.join("sub")).unwrap().count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn o_link_trocado_enquanto_o_arquivo_e_lido_nao_leva_nada() {
        let (home, _, _, work, out) = with_folder("corrida-leitura");
        let link = work.join("link.txt");
        std::os::unix::fs::symlink(work.join("nota.txt"), &link).unwrap();
        let file = permit::reachable(&home, &work, "link.txt").unwrap();
        assert_eq!(read_same(&home, &work, "link.txt", &file).unwrap(), b"da ana");
        for (target, why) in [(work.join("sub/outro"), "link.txt mudou enquanto era lido; nada foi anexado"), (out.join("segredo.txt"), "o arquivo está fora da sua pasta de trabalho")] {
            fs::remove_file(&link).unwrap();
            std::os::unix::fs::symlink(target, &link).unwrap();
            assert_eq!(read_same(&home, &work, "link.txt", &file).unwrap_err(), why);
        }
    }

}
