//! The interface an agent builds from the blocks of the app: cards that show,
//! and fields the user fills. What the model sends is not trusted.
use chrono::NaiveDate;
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};

pub const TOOL: &str = "show_ui";

/// The result of a call that only shows: the turn goes on.
pub const SHOWN: &str = "interface mostrada ao usuário; continue sua vez.";

/// The result of a recorded form: the agent has to stop to be answered.
pub const ASKED: &str = "formulário registrado; ele aparece para o usuário quando você encerrar. Encerre sua vez agora, sem repetir os campos; a resposta chega como a próxima mensagem.";

/// Why a turn that already asked cannot ask again.
pub const TWICE: &str = "já há uma pergunta ou um formulário nesta vez, e só um é mostrado: encerre a vez e aguarde a resposta.";

const BLOCKS: [&str; 3] = ["text", "fields", "table"];
const FIELDS: [&str; 7] = ["text", "longtext", "number", "date", "boolean", "choice", "multichoice"];
const MAX_BLOCKS: usize = 10;
const MAX_FIELDS: usize = 12;
const MAX_ROWS: usize = 50;
const MAX_COLUMNS: usize = 8;
const MAX_BYTES: usize = 32 * 1024;

#[derive(Serialize, Clone, Debug, PartialEq)]
pub struct Item {
    pub label: String,
    pub value: String,
}

#[derive(Serialize, Clone, Debug, PartialEq)]
#[serde(tag = "type", rename_all = "lowercase")]
pub enum Block {
    Text { text: String },
    Fields { items: Vec<Item> },
    Table { columns: Vec<String>, rows: Vec<Vec<String>> },
}

#[derive(Serialize, Deserialize, Clone, Copy, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum Kind {
    Text,
    LongText,
    Number,
    Date,
    Boolean,
    Choice,
    MultiChoice,
}

#[derive(Serialize, Deserialize, Clone, Debug, PartialEq)]
pub struct Field {
    pub name: String,
    pub label: String,
    #[serde(rename = "type")]
    pub kind: Kind,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub required: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub help: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub options: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub value: Option<Value>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Ui {
    pub title: String,
    pub blocks: Vec<Block>,
    pub fields: Vec<Field>,
}

/// The fields that wait to be filled; `id` tells one form from the next.
#[derive(Serialize, Deserialize, Clone, Debug, PartialEq)]
pub struct Form {
    pub id: String,
    pub title: String,
    pub fields: Vec<Field>,
}

pub fn spec() -> (&'static str, Value) {
    let string = |d: &str| json!({"type": "string", "description": d});
    let strings = |d: &str| json!({"type": "array", "items": {"type": "string"}, "description": d});
    // Flat on purpose: not every model takes oneOf. parse holds the rules.
    let block = json!({"type": "object", "required": ["type"], "properties": {
        "type": {"type": "string", "enum": BLOCKS},
        "text": string("text: o texto, em Markdown, sem HTML nem imagem"),
        "items": {"type": "array", "description": "fields: os pares de rótulo e valor", "items": {"type": "object", "required": ["label", "value"],
            "properties": {"label": string("Rótulo"), "value": string("Valor, em texto puro")}}},
        "columns": strings("table: o cabeçalho"),
        "rows": {"type": "array", "description": "table: as linhas, cada uma com uma célula de texto por coluna", "items": {"type": "array", "items": {"type": "string"}}}}});
    let field = json!({"type": "object", "required": ["name", "label", "type"], "properties": {
        "name": string("Identificador do campo, único no formulário"),
        "label": string("O que se pede, como o usuário lê"),
        "type": {"type": "string", "enum": FIELDS},
        "required": {"type": "boolean", "description": "Se o envio exige este campo"},
        "help": string("Uma dica curta"),
        "options": strings("choice e multichoice: as opções"),
        "value": {"description": "Valor inicial: texto em text, longtext, date (AAAA-MM-DD) e choice; número em number; true ou false em boolean; lista de textos em multichoice"}}});
    (
        "Mostra ao usuário uma interface montada com os blocos do app. Só com blocks, é um cartão: texto, pares de rótulo e valor, ou tabela; a vez continua, então escreva em seguida o que for preciso, sem repetir o cartão. Com fields, é um formulário: use para pedir de uma vez os dados que faltam (title obrigatório); a ferramenta não devolve a resposta, então encerre a vez e ela chega como a próxima mensagem. Limites: 10 blocos, 12 campos, tabela de 50 linhas por 8 colunas, 32 KB por chamada. Nunca peça senha, token ou outro segredo. Para uma decisão de múltipla escolha, prefira ask_user.",
        json!({"type": "object", "properties": {
            "title": string("Título; obrigatório quando há fields"),
            "blocks": {"type": "array", "maxItems": MAX_BLOCKS, "items": block},
            "fields": {"type": "array", "maxItems": MAX_FIELDS, "items": field}}}),
    )
}

fn line(s: &str) -> String {
    s.split_whitespace().collect::<Vec<_>>().join(" ")
}

fn list<'a>(input: &'a Value, key: &str) -> Result<&'a [Value], String> {
    match &input[key] {
        Value::Null => Ok(&[]),
        Value::Array(all) => Ok(all),
        _ => Err(format!("{key} precisa ser uma lista")),
    }
}

/// A property that has to be there, as text with something in it.
fn needed<'a>(input: &'a Value, key: &str) -> Result<&'a str, String> {
    input[key].as_str().filter(|s| !s.trim().is_empty()).ok_or_else(|| format!("falta {key} (texto)"))
}

fn texts(input: &Value) -> Option<Vec<String>> {
    input.as_array()?.iter().map(|v| v.as_str().map(String::from)).collect()
}

fn block(input: &Value) -> Result<Block, String> {
    match input["type"].as_str().unwrap_or_default() {
        "text" => Ok(Block::Text { text: needed(input, "text")?.into() }),
        "fields" => {
            let items = input["items"].as_array().filter(|a| !a.is_empty()).ok_or("falta items (lista de label e value)")?;
            let item = |(i, v): (usize, &Value)| {
                let value = v["value"].as_str().ok_or_else(|| format!("item {}: falta value (texto)", i + 1))?;
                let label = needed(v, "label").map_err(|why| format!("item {}: {why}", i + 1))?;
                Ok::<_, String>(Item { label: line(label), value: value.into() })
            };
            Ok(Block::Fields { items: items.iter().enumerate().map(item).collect::<Result<_, _>>()? })
        }
        "table" => {
            let columns = texts(&input["columns"]).filter(|c| !c.is_empty()).ok_or("falta columns (lista de textos)")?;
            if columns.len() > MAX_COLUMNS {
                return Err(format!("a tabela passa de {MAX_COLUMNS} colunas"));
            }
            let rows = input["rows"].as_array().ok_or("falta rows (lista de linhas)")?;
            if rows.len() > MAX_ROWS {
                return Err(format!("a tabela passa de {MAX_ROWS} linhas"));
            }
            let row = |(i, v): (usize, &Value)| {
                let cells = texts(v).ok_or_else(|| format!("linha {}: as células precisam ser textos", i + 1))?;
                if cells.len() != columns.len() {
                    return Err(format!("linha {}: {} células para {} colunas", i + 1, cells.len(), columns.len()));
                }
                Ok(cells)
            };
            let rows = rows.iter().enumerate().map(row).collect::<Result<_, _>>()?;
            Ok(Block::Table { columns, rows })
        }
        other => Err(format!("tipo desconhecido \"{other}\" (use {})", BLOCKS.join(", "))),
    }
}

/// A value as a field takes it: the one it starts with, or one sent.
fn check(kind: Kind, options: &[String], value: &Value) -> Result<(), String> {
    let known = |v: &Value| v.as_str().is_some_and(|s| options.iter().any(|o| o == s));
    let fits = match kind {
        Kind::Text | Kind::LongText => value.is_string(),
        Kind::Number => value.is_number(),
        Kind::Date => value.as_str().is_some_and(|s| s.len() == 10 && NaiveDate::parse_from_str(s, "%Y-%m-%d").is_ok()),
        Kind::Boolean => value.is_boolean(),
        Kind::Choice => known(value),
        Kind::MultiChoice => value.as_array().is_some_and(|all| all.iter().all(known)),
    };
    if fits {
        return Ok(());
    }
    Err(match kind {
        Kind::Text | Kind::LongText => "precisa ser um texto",
        Kind::Number => "precisa ser um número",
        Kind::Date => "precisa ser uma data AAAA-MM-DD",
        Kind::Boolean => "precisa ser true ou false",
        Kind::Choice => "precisa ser uma das opções",
        Kind::MultiChoice => "precisa ser uma lista com opções do campo",
    }
    .into())
}

fn field(input: &Value) -> Result<Field, String> {
    let name = line(needed(input, "name")?);
    let label = line(needed(input, "label")?);
    let kind = needed(input, "type")?;
    let kind = Kind::deserialize(Value::from(kind)).map_err(|_| format!("tipo desconhecido \"{kind}\" (use {})", FIELDS.join(", ")))?;
    let required = match &input["required"] {
        Value::Null => false,
        v => v.as_bool().ok_or("required precisa ser true ou false")?,
    };
    let help = line(input["help"].as_str().unwrap_or_default());
    let mut options = Vec::new();
    if matches!(kind, Kind::Choice | Kind::MultiChoice) {
        let given = texts(&input["options"]).filter(|o| !o.is_empty()).ok_or("falta options (lista de textos)")?;
        for option in given.iter().map(|o| line(o)) {
            if option.is_empty() || options.contains(&option) {
                return Err("há uma opção vazia ou repetida".into());
            }
            options.push(option);
        }
    }
    // Options are kept on one line, and so is what picks among them.
    let value = match (&input["value"], kind) {
        (Value::Null, _) => None,
        (Value::String(s), Kind::Choice) => Some(line(s).into()),
        (Value::Array(all), Kind::MultiChoice) => Some(all.iter().map(|v| v.as_str().map_or_else(|| v.clone(), |s| line(s).into())).collect()),
        (v, _) => Some(v.clone()),
    };
    if let Some(value) = &value {
        check(kind, &options, value).map_err(|why| format!("value {why}"))?;
    }
    Ok(Field { name, label, kind, required, help, options, value })
}

/// The interface of a call, or why none of it can be shown.
pub fn parse(input: &Value) -> Result<Ui, String> {
    if !input.is_object() {
        return Err("entrada JSON inválida: envie um objeto".into());
    }
    if input.to_string().len() > MAX_BYTES {
        return Err("a interface passa de 32 KB".into());
    }
    let (blocks, fields) = (list(input, "blocks")?, list(input, "fields")?);
    if blocks.is_empty() && fields.is_empty() {
        return Err("a interface está vazia: envie blocks ou fields".into());
    }
    if blocks.len() > MAX_BLOCKS {
        return Err(format!("passa de {MAX_BLOCKS} blocos"));
    }
    if fields.len() > MAX_FIELDS {
        return Err(format!("passa de {MAX_FIELDS} campos"));
    }
    let title = line(input["title"].as_str().unwrap_or_default());
    if title.is_empty() && !fields.is_empty() {
        return Err("falta title: um formulário precisa de título".into());
    }
    let blocks = blocks.iter().enumerate().map(|(i, v)| block(v).map_err(|why| format!("bloco {}: {why}", i + 1))).collect::<Result<_, _>>()?;
    let mut read: Vec<Field> = Vec::new();
    for (i, v) in fields.iter().enumerate() {
        let one = field(v).and_then(|f| match read.iter().any(|r| r.name == f.name) {
            true => Err(format!("o nome \"{}\" se repete", f.name)),
            false => Ok(f),
        });
        read.push(one.map_err(|why| format!("campo {}: {why}", i + 1))?);
    }
    Ok(Ui { title, blocks, fields: read })
}

/// Whether nothing was put in the field.
fn empty(value: &Value) -> bool {
    match value {
        Value::Null => true,
        Value::String(s) => s.trim().is_empty(),
        Value::Array(all) => all.is_empty(),
        _ => false,
    }
}

/// A value as the agent reads it; the lines after the first are indented, so
/// none of them passes for another field.
fn written(value: &Value) -> String {
    match value {
        Value::Bool(yes) => if *yes { "sim" } else { "não" }.into(),
        Value::String(s) => s.trim().replace("\r\n", "\n").replace('\r', "\n").replace('\n', "\n  "),
        Value::Array(all) => all.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", "),
        other => other.to_string(),
    }
}

/// The message that answers a form, or why what was sent does not.
pub fn answer(form: &Form, values: &Map<String, Value>) -> Result<String, String> {
    if let Some(name) = values.keys().find(|name| form.fields.iter().all(|f| f.name != **name)) {
        return Err(format!("campo desconhecido: {name}"));
    }
    let mut said = form.title.clone();
    for field in &form.fields {
        let fail = |why: &str| format!("{}: {why}", field.label);
        let Some(value) = values.get(&field.name).filter(|v| !empty(v)) else {
            if field.required {
                return Err(fail("preencha este campo"));
            }
            continue;
        };
        check(field.kind, &field.options, value).map_err(|why| fail(&why))?;
        said.push_str(&format!("\n{} → {}", field.label, written(value)));
    }
    if said == form.title {
        return Err("preencha ao menos um campo".into());
    }
    Ok(said)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn why(input: Value) -> String {
        parse(&input).unwrap_err()
    }

    fn table(columns: usize, rows: usize) -> Value {
        json!({"type": "table", "columns": vec!["c"; columns], "rows": vec![vec!["v"; columns]; rows]})
    }

    fn text_field(name: &str) -> Value {
        json!({"name": name, "label": name, "type": "text"})
    }

    #[test]
    fn a_interface_e_lida_na_ordem_recebida() {
        let ui = parse(&json!({"title": " Marcar\n reunião ", "blocks": [
                {"type": "text", "text": "Achei **2**"},
                {"type": "fields", "items": [{"label": "Sala", "value": "Azul"}]},
                {"type": "table", "columns": ["Dia", "Hora"], "rows": [["29/12", "10h"]]}],
            "fields": [
                {"name": "assunto", "label": "Assunto", "type": "text", "required": true, "help": "curto"},
                {"name": "sala", "label": "Sala", "type": "choice", "options": ["Azul", "Verde"], "value": "Azul"}]}))
        .unwrap();
        assert_eq!(ui.title, "Marcar reunião");
        assert_eq!(serde_json::to_value(&ui.blocks).unwrap(), json!([
            {"type": "text", "text": "Achei **2**"},
            {"type": "fields", "items": [{"label": "Sala", "value": "Azul"}]},
            {"type": "table", "columns": ["Dia", "Hora"], "rows": [["29/12", "10h"]]}]));
        assert_eq!(serde_json::to_value(&ui.fields).unwrap(), json!([
            {"name": "assunto", "label": "Assunto", "type": "text", "required": true, "help": "curto"},
            {"name": "sala", "label": "Sala", "type": "choice", "options": ["Azul", "Verde"], "value": "Azul"}]));
    }

    #[test]
    fn so_o_que_esta_no_catalogo_e_aceito() {
        let ok = json!({"type": "text", "text": "a"});
        assert_eq!(why(json!({"blocks": [ok, {"type": "iframe", "src": "x"}]})), "bloco 2: tipo desconhecido \"iframe\" (use text, fields, table)");
        assert_eq!(why(json!({"title": "T", "fields": [text_field("a"), {"name": "s", "label": "S", "type": "password"}]})),
            "campo 2: tipo desconhecido \"password\" (use text, longtext, number, date, boolean, choice, multichoice)");
    }

    #[test]
    fn a_propriedade_que_falta_e_dita_com_a_posicao() {
        let cases = [
            (json!({"type": "text"}), "bloco 1: falta text (texto)"),
            (json!({"type": "fields"}), "bloco 1: falta items (lista de label e value)"),
            (json!({"type": "fields", "items": [{"label": "a", "value": "b"}, {"value": "b"}]}), "bloco 1: item 2: falta label (texto)"),
            (json!({"type": "fields", "items": [{"label": "a", "value": 3}]}), "bloco 1: item 1: falta value (texto)"),
            (json!({"type": "table", "rows": []}), "bloco 1: falta columns (lista de textos)"),
            (json!({"type": "table", "columns": ["a"]}), "bloco 1: falta rows (lista de linhas)"),
        ];
        for (block, said) in cases {
            assert_eq!(why(json!({"blocks": [block]})), said);
        }
        let fields = [
            (json!({"label": "A", "type": "text"}), "campo 1: falta name (texto)"),
            (json!({"name": "a", "type": "text"}), "campo 1: falta label (texto)"),
            (json!({"name": "a", "label": "A"}), "campo 1: falta type (texto)"),
            (json!({"name": "a", "label": "A", "type": "choice"}), "campo 1: falta options (lista de textos)"),
            (json!({"name": "a", "label": "A", "type": "multichoice", "options": []}), "campo 1: falta options (lista de textos)"),
            (json!({"name": "a", "label": "A", "type": "choice", "options": ["x", " x "]}), "campo 1: há uma opção vazia ou repetida"),
        ];
        for (field, said) in fields {
            assert_eq!(why(json!({"title": "T", "fields": [field]})), said);
        }
        assert_eq!(why(json!({"fields": [text_field("a")]})), "falta title: um formulário precisa de título");
        assert_eq!(why(json!({"blocks": {}})), "blocks precisa ser uma lista");
    }

    #[test]
    fn o_valor_inicial_tem_de_servir_para_o_campo() {
        let with = |kind: &str, value: Value| parse(&json!({"title": "T", "fields": [{"name": "a", "label": "A", "type": kind, "options": ["x", "y"], "value": value}]}));
        let good = [("text", json!("a")), ("longtext", json!("a\nb")), ("number", json!(2.5)), ("date", json!("2026-12-29")), ("boolean", json!(false)), ("choice", json!("y")), ("multichoice", json!(["x", "y"]))];
        for (kind, value) in good {
            assert_eq!(with(kind, value.clone()).unwrap().fields[0].value, Some(value), "{kind}");
        }
        let bad = [("text", json!(1)), ("number", json!("2")), ("date", json!("29/12/2026")), ("date", json!("2026-02-30")), ("boolean", json!("sim")), ("choice", json!("z")), ("multichoice", json!(["z"])), ("multichoice", json!("x"))];
        for (kind, value) in bad {
            assert!(with(kind, value.clone()).unwrap_err().starts_with("campo 1: value precisa ser"), "{kind} {value}");
        }
    }

    #[test]
    fn o_que_passa_do_limite_e_recusado() {
        let text = json!({"type": "text", "text": "a"});
        assert!(parse(&json!({"blocks": vec![text.clone(); 10]})).is_ok());
        assert_eq!(why(json!({"blocks": vec![text; 11]})), "passa de 10 blocos");
        let fields: Vec<Value> = (0..13).map(|i| text_field(&format!("c{i}"))).collect();
        assert!(parse(&json!({"title": "T", "fields": fields[..12]})).is_ok());
        assert_eq!(why(json!({"title": "T", "fields": fields})), "passa de 12 campos");
        assert!(parse(&json!({"blocks": [table(8, 50)]})).is_ok());
        assert_eq!(why(json!({"blocks": [table(9, 1)]})), "bloco 1: a tabela passa de 8 colunas");
        assert_eq!(why(json!({"blocks": [table(1, 51)]})), "bloco 1: a tabela passa de 50 linhas");
        assert_eq!(why(json!({"blocks": [{"type": "text", "text": "a".repeat(32 * 1024)}]})), "a interface passa de 32 KB");
    }

    #[test]
    fn vazia_repetida_ou_torta_diz_por_que() {
        for empty in [json!({}), json!({"title": "T", "blocks": [], "fields": []})] {
            assert_eq!(why(empty), "a interface está vazia: envie blocks ou fields");
        }
        assert_eq!(why(json!({"title": "T", "fields": [text_field("a"), text_field("a")]})), "campo 2: o nome \"a\" se repete");
        for (row, said) in [(json!(["1"]), "bloco 1: linha 2: 1 células para 2 colunas"), (json!(["1", "2", "3"]), "bloco 1: linha 2: 3 células para 2 colunas")] {
            assert_eq!(why(json!({"blocks": [{"type": "table", "columns": ["a", "b"], "rows": [["1", "2"], row]}]})), said);
        }
    }

    #[test]
    fn todo_tipo_do_esquema_e_aceito() {
        let schema = spec().1;
        let kinds = |of: &str| schema["properties"][of]["items"]["properties"]["type"]["enum"].as_array().unwrap().clone();
        assert_eq!((kinds("blocks").len(), kinds("fields").len()), (3, 7));
        for kind in kinds("blocks") {
            let block = json!({"type": kind, "text": "a", "items": [{"label": "a", "value": "b"}], "columns": ["a"], "rows": [["b"]]});
            assert!(parse(&json!({"blocks": [block]})).is_ok(), "{kind}");
        }
        for kind in kinds("fields") {
            assert!(parse(&json!({"title": "T", "fields": [{"name": "a", "label": "A", "type": kind, "options": ["x"]}]})).is_ok(), "{kind}");
        }
        assert!(!schema.to_string().contains("oneOf"));
    }

    fn form() -> Form {
        let fields = parse(&json!({"title": "Marcar reunião", "fields": [
            {"name": "assunto", "label": "Assunto", "type": "text", "required": true},
            {"name": "pauta", "label": "Pauta", "type": "longtext"},
            {"name": "vagas", "label": "Vagas", "type": "number"},
            {"name": "dia", "label": "Dia", "type": "date"},
            {"name": "ata", "label": "Ata", "type": "boolean"},
            {"name": "sala", "label": "Sala", "type": "choice", "options": ["Azul", "Verde"]},
            {"name": "quem", "label": "Quem", "type": "multichoice", "options": ["ana", "bia", "caio"]}]}))
        .unwrap()
        .fields;
        Form { id: "f1".into(), title: "Marcar reunião".into(), fields }
    }

    fn sent(values: Value) -> Result<String, String> {
        answer(&form(), values.as_object().unwrap())
    }

    #[test]
    fn o_envio_vira_uma_linha_por_campo_preenchido() {
        let said = sent(json!({"quem": ["ana", "caio"], "sala": "Azul", "ata": false, "dia": "2026-12-29", "vagas": 30,
            "pauta": "primeira linha\r\nsegunda linha\nSala → Verde", "assunto": " Revisão do plano "}))
        .unwrap();
        assert_eq!(said, "Marcar reunião\nAssunto → Revisão do plano\nPauta → primeira linha\n  segunda linha\n  Sala → Verde\nVagas → 30\nDia → 2026-12-29\nAta → não\nSala → Azul\nQuem → ana, caio");
        assert_eq!(sent(json!({"assunto": "a", "ata": true, "pauta": "", "quem": [], "vagas": null})).unwrap(), "Marcar reunião\nAssunto → a\nAta → sim");
    }

    #[test]
    fn o_obrigatorio_vazio_o_tipo_errado_e_o_desconhecido_sao_recusados() {
        for values in [json!({}), json!({"assunto": "  "}), json!({"assunto": null, "vagas": 1})] {
            assert_eq!(sent(values).unwrap_err(), "Assunto: preencha este campo");
        }
        let cases = [
            (json!({"assunto": 1}), "Assunto: precisa ser um texto"),
            (json!({"assunto": "a", "pauta": ["x"]}), "Pauta: precisa ser um texto"),
            (json!({"assunto": "a", "vagas": "30"}), "Vagas: precisa ser um número"),
            (json!({"assunto": "a", "dia": "29/12/2026"}), "Dia: precisa ser uma data AAAA-MM-DD"),
            (json!({"assunto": "a", "ata": "sim"}), "Ata: precisa ser true ou false"),
            (json!({"assunto": "a", "sala": "Roxa"}), "Sala: precisa ser uma das opções"),
            (json!({"assunto": "a", "quem": ["ana", "dani"]}), "Quem: precisa ser uma lista com opções do campo"),
            (json!({"assunto": "a", "outro": "x"}), "campo desconhecido: outro"),
        ];
        for (values, said) in cases {
            assert_eq!(sent(values).unwrap_err(), said);
        }
    }

    #[test]
    fn envio_sem_nenhum_valor_e_recusado() {
        let mut free = form();
        free.fields.iter_mut().for_each(|f| f.required = false);
        for values in [json!({}), json!({"assunto": "", "quem": []})] {
            assert_eq!(answer(&free, values.as_object().unwrap()).unwrap_err(), "preencha ao menos um campo");
        }
    }
}
