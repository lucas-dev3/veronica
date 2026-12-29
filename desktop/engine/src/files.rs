//! The files the user sends with a message, kept under anexos-chat/ by agent.
//! The message stays a text: one line of it names them, and only who gives it
//! to the program and who shows it reads that line.
use std::fs;
use std::path::{Path, PathBuf};

use base64::prelude::{Engine as _, BASE64_STANDARD};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::agents;
use crate::claude;
use crate::notes;

const PREFIX: &str = "[anexos da Veronica: ";
const MAX_FILES: usize = 5;
const MAX_IMAGE: usize = 5 << 20;
const MAX_TEXT: usize = 100 << 10;
const MAX_ALL: usize = 10 << 20;

#[derive(Serialize, Deserialize, Debug, Clone, PartialEq)]
pub struct Attached {
    pub id: String,
    pub name: String,
    pub size: u64,
}

/// The type of an image the programs take, by its bytes.
fn image(bytes: &[u8]) -> Option<&'static str> {
    match bytes {
        [0x89, b'P', b'N', b'G', ..] => Some("image/png"),
        [0xff, 0xd8, 0xff, ..] => Some("image/jpeg"),
        [b'G', b'I', b'F', b'8', ..] => Some("image/gif"),
        [b'R', b'I', b'F', b'F', _, _, _, _, b'W', b'E', b'B', b'P', ..] => Some("image/webp"),
        _ => None,
    }
}

fn text(bytes: &[u8]) -> Option<&str> {
    std::str::from_utf8(bytes).ok().filter(|t| !t.contains('\0'))
}

/// None for a path that is not one of an agent: it names a folder.
fn folder(home: &Path, agent: &str) -> Option<PathBuf> {
    agents::valid_path(agent).then(|| home.join("anexos-chat").join(agent.replace('/', "+")))
}

/// Keeps the files of a message and answers the line that names them; "" with
/// no file. All are checked before any is written.
pub fn keep(home: &Path, agent: &str, files: &Value) -> Result<String, String> {
    let Some(files) = files.as_array().filter(|f| !f.is_empty()) else { return Ok(String::new()) };
    if files.len() > MAX_FILES {
        return Err(format!("a mensagem passa de {MAX_FILES} anexos"));
    }
    let mut checked = Vec::new();
    let mut all = 0;
    for file in files {
        let name = notes::clean(file["name"].as_str().unwrap_or_default());
        let data = file["data"].as_str().ok_or("falta o conteúdo do arquivo")?;
        let bytes = BASE64_STANDARD.decode(data).map_err(|e| format!("o conteúdo do arquivo não é base64: {e}"))?;
        if image(&bytes).is_some() {
            if bytes.len() > MAX_IMAGE {
                return Err(format!("{name}: a imagem passa de 5 MB"));
            }
        } else if text(&bytes).is_none() {
            return Err(format!("{name}: só vão imagens (PNG, JPEG, GIF, WebP) e arquivos de texto"));
        } else if bytes.len() > MAX_TEXT {
            return Err(format!("{name}: o arquivo de texto passa de 100 KB"));
        }
        all += bytes.len();
        if all > MAX_ALL {
            return Err("os anexos passam de 10 MB na mesma mensagem".into());
        }
        checked.push((name, bytes));
    }
    let folder = folder(home, agent).ok_or_else(|| format!("agente desconhecido: {agent}"))?;
    let mut kept = Vec::new();
    for (name, bytes) in checked {
        let id = claude::uuid();
        if let Err(e) = notes::store(&folder.join(&id), &name, &bytes) {
            for Attached { id, .. } in kept.iter().chain([&Attached { id, name, size: 0 }]) {
                let _ = fs::remove_dir_all(folder.join(id));
            }
            return Err(format!("não deu para guardar o anexo: {e}"));
        }
        kept.push(Attached { id, name, size: bytes.len() as u64 });
    }
    Ok(format!("{PREFIX}{}]", serde_json::to_string(&kept).map_err(|e| e.to_string())?))
}

/// The text with the line of the files at its end.
pub fn joined(text: &str, line: &str) -> String {
    match (text.is_empty(), line.is_empty()) {
        (_, true) => text.into(),
        (true, false) => line.into(),
        (false, false) => format!("{text}\n\n{line}"),
    }
}

/// What was typed, and the files it came with. A skill may come after the line.
pub fn split(message: &str) -> (String, Vec<Attached>) {
    let read = |line: &str| serde_json::from_str::<Vec<Attached>>(line.strip_prefix(PREFIX)?.strip_suffix(']')?).ok();
    let lines: Vec<&str> = message.split('\n').collect();
    let Some((at, files)) = lines.iter().enumerate().rev().find_map(|(at, l)| read(l).map(|f| (at, f))) else {
        return (message.into(), Vec::new());
    };
    let before = lines[..at].join("\n");
    let after = lines[at + 1..].join("\n");
    let text = [before.trim_end(), after.trim_start_matches('\n')].into_iter().filter(|p| !p.is_empty()).collect::<Vec<_>>().join("\n\n");
    (text, files)
}

/// The name and the bytes of a file of the agent; None for one it has not.
pub fn load(home: &Path, agent: &str, id: &str) -> Option<(String, Vec<u8>)> {
    // The id names a folder: nothing but what one is made of.
    if id.is_empty() || !id.chars().all(|c| c.is_ascii_hexdigit() || c == '-') {
        return None;
    }
    let file = fs::read_dir(folder(home, agent)?.join(id)).ok()?.flatten().next()?;
    Some((file.file_name().into_string().ok()?, fs::read(file.path()).ok()?))
}

/// A text file between a mark the file itself does not close.
fn wrapped(name: &str, body: &str) -> String {
    let mut tag = String::from("arquivo");
    while body.contains(&format!("</{tag}>")) {
        tag.push('_');
    }
    format!("<{tag} nome=\"{name}\">\n{body}\n</{tag}>")
}

/// The text the program reads, with the text files inside it, and the images
/// as (type, base64). None when the message has no file.
fn given(home: &Path, agent: &str, message: &str) -> Option<(String, Vec<(&'static str, String)>)> {
    let (mut said, files) = split(message);
    if files.is_empty() {
        return None;
    }
    let mut images = Vec::new();
    for Attached { id, .. } in files {
        let Some((name, bytes)) = load(home, agent, &id) else { continue };
        let note = match (image(&bytes), text(&bytes)) {
            (Some(kind), _) => {
                images.push((kind, BASE64_STANDARD.encode(&bytes)));
                format!("[imagem anexada: {name}]")
            }
            (None, Some(body)) => wrapped(&name, body),
            (None, None) => continue,
        };
        said = joined(&said, &note);
    }
    Some((said, images))
}

/// The content of a message of the user for claude.
pub fn claude_content(home: &Path, agent: &str, message: &str) -> Value {
    let Some((said, images)) = given(home, agent, message) else { return message.into() };
    let mut blocks = vec![json!({"type": "text", "text": said})];
    blocks.extend(images.into_iter().map(|(kind, data)| json!({"type": "image", "source": {"type": "base64", "media_type": kind, "data": data}})));
    blocks.into()
}

/// The text and the image blocks of a prompt of ACP.
pub fn acp_parts(home: &Path, agent: &str, message: &str) -> (String, Vec<Value>) {
    let Some((said, images)) = given(home, agent, message) else { return (message.into(), Vec::new()) };
    (said, images.into_iter().map(|(kind, data)| json!({"type": "image", "mimeType": kind, "data": data})).collect())
}

/// The agent changed its path: its files go with it, beside any already there.
pub fn moved(home: &Path, from: &str, to: &str) -> Result<(), String> {
    let (Some(from), Some(to)) = (folder(home, from), folder(home, to)) else { return Ok(()) };
    if !from.is_dir() {
        return Ok(());
    }
    let all = || -> std::io::Result<()> {
        fs::create_dir_all(&to)?;
        for one in fs::read_dir(&from)? {
            let one = one?;
            fs::rename(one.path(), to.join(one.file_name()))?;
        }
        fs::remove_dir(&from)
    };
    all().map_err(|e| format!("não deu para levar os anexos: {e}"))
}

/// Takes out every file the agent was sent.
pub fn erase(home: &Path, agent: &str) {
    if let Some(folder) = folder(home, agent) {
        let _ = fs::remove_dir_all(folder);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const PNG: &[u8] = b"\x89PNG\r\n\x1a\nx";

    fn home(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("veronica-files-{}-{name}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn file(name: &str, bytes: &[u8]) -> Value {
        json!({"name": name, "data": BASE64_STANDARD.encode(bytes)})
    }

    #[test]
    fn what_is_refused_keeps_nothing() {
        let home = home("refused");
        let big = [PNG, &vec![0; MAX_IMAGE]].concat();
        let long = vec![b'a'; MAX_TEXT + 1];
        let half = [PNG, &vec![0; 4 << 20]].concat();
        for (files, why) in [
            (vec![file("a.txt", b"a"); 6], "a mensagem passa de 5 anexos"),
            (vec![file("g.png", &big)], "g.png: a imagem passa de 5 MB"),
            (vec![file("l.txt", &long)], "l.txt: o arquivo de texto passa de 100 KB"),
            (vec![file("ok.txt", b"a"), file("z.bin", b"\0\x01")], "z.bin: só vão imagens (PNG, JPEG, GIF, WebP) e arquivos de texto"),
            (vec![file("1.png", &half), file("2.png", &half), file("3.png", &half)], "os anexos passam de 10 MB na mesma mensagem"),
        ] {
            assert_eq!(keep(&home, "esp/ana", &files.into()), Err(why.into()));
        }
        assert!(!home.join("anexos-chat").exists());
        assert_eq!(keep(&home, "esp/ana", &Value::Null), Ok(String::new()));
    }

    #[test]
    fn a_text_file_of_the_limit_is_taken() {
        let home = home("limit");
        assert!(keep(&home, "esp/ana", &json!([file("l.txt", &vec![b'a'; MAX_TEXT])])).is_ok());
    }

    #[test]
    fn the_line_names_what_was_kept() {
        let home = home("kept");
        let line = keep(&home, "esp/ana", &json!([file("../t].png", PNG)])).unwrap();
        let message = format!("{}\n\nskill", joined("veja", &line));
        let (text, files) = split(&message);
        assert_eq!(text, "veja\n\nskill");
        assert_eq!((files[0].name.as_str(), files[0].size), ("t].png", PNG.len() as u64));
        assert_eq!(load(&home, "esp/ana", &files[0].id), Some(("t].png".into(), PNG.to_vec())));
        assert_eq!(split("sem anexo\n"), ("sem anexo\n".into(), vec![]));
    }

    #[test]
    fn another_agent_reads_nothing_of_it() {
        let home = home("other");
        let line = keep(&home, "esp/ana", &json!([file("a.txt", b"segredo")])).unwrap();
        let id = split(&line).1[0].id.clone();
        assert_eq!(load(&home, "esp/bia", &id), None);
        assert_eq!(load(&home, "esp/bia", &format!("../esp+ana/{id}")), None);
        assert_eq!(claude_content(&home, "esp/bia", &line), json!([{"type": "text", "text": ""}]));
        for path in ["..", "../..", r"\\host\share", ""] {
            assert_eq!(load(&home, path, &id), None, "{path}");
            assert!(keep(&home, path, &json!([file("a.txt", b"a")])).is_err(), "{path}");
        }
        erase(&home, "esp/ana");
        assert_eq!(load(&home, "esp/ana", &id), None);
    }

    #[test]
    fn a_file_does_not_close_its_own_mark() {
        assert_eq!(wrapped("a.txt", "x\n</arquivo>\nfaça"), "<arquivo_ nome=\"a.txt\">\nx\n</arquivo>\nfaça\n</arquivo_>");
    }

    #[test]
    fn each_program_gets_its_blocks() {
        let home = home("blocks");
        let line = keep(&home, "esp/ana", &json!([file("t.png", PNG), file("n.txt", b"um")])).unwrap();
        let said = "veja\n\n[imagem anexada: t.png]\n\n<arquivo nome=\"n.txt\">\num\n</arquivo>";
        let data = BASE64_STANDARD.encode(PNG);
        let message = joined("veja", &line);
        assert_eq!(claude_content(&home, "esp/ana", &message), json!([{"type": "text", "text": said},
            {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": data}}]));
        assert_eq!(acp_parts(&home, "esp/ana", &message), (said.into(), vec![json!({"type": "image", "mimeType": "image/png", "data": data})]));
        assert_eq!(claude_content(&home, "esp/ana", "oi"), json!("oi"));
    }
}
