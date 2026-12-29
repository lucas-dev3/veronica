//! What an agent asks the user: questions, or a form to fill.
use std::path::Path;

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::session;
use crate::ui::Form;

pub const TOOL: &str = "ask_user";

/// The result of a recorded question: the agent has to stop to be answered.
pub const ASKED: &str = "pergunta registrada; ela aparece para o usuário quando você encerrar. Encerre sua vez agora, sem repetir a pergunta; a resposta chega como a próxima mensagem.";

#[derive(Serialize, Deserialize, Default, Clone, Debug, PartialEq)]
#[serde(default)]
pub struct Choice {
    pub label: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub description: String,
}

#[derive(Serialize, Deserialize, Default, Clone, Debug, PartialEq)]
#[serde(default, rename_all = "camelCase")]
pub struct Question {
    pub question: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub header: String,
    pub options: Vec<Choice>,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub multi_select: bool,
}

#[derive(Deserialize, Default)]
#[serde(default)]
pub struct Answer {
    pub picked: Vec<usize>,
    pub other: String,
}

/// What an agent waits to be answered.
#[derive(Clone, Debug, PartialEq)]
pub enum Asked {
    Questions(Vec<Question>),
    Form(Form),
}

pub fn spec() -> (&'static str, Value) {
    let string = |d: &str| json!({"type": "string", "description": d});
    let option = json!({"type": "object", "required": ["label"], "properties": {
        "label": string("A opção (até 100 caracteres)"), "description": string("O que ela implica (até 300 caracteres)")}});
    let question = json!({"type": "object", "required": ["question", "options"], "properties": {
        "question": string("A pergunta (até 500 caracteres)"), "header": string("Rótulo curto (até 30 caracteres)"),
        "options": {"type": "array", "minItems": 2, "maxItems": 4, "items": option},
        "multiSelect": {"type": "boolean", "description": "Se mais de uma opção pode ser marcada"}}});
    (
        "Faz ao usuário perguntas de múltipla escolha. Use sempre que precisar de uma decisão dele e houver alternativas claras, em vez de perguntar em texto. Envie de 1 a 4 perguntas relacionadas em uma única chamada, cada uma com 2 a 4 opções curtas; se recomendar uma, ponha-a primeiro. Não inclua opção do tipo \"outro\": o usuário sempre pode escrever a própria resposta. Use multiSelect quando mais de uma opção puder valer. A ferramenta não devolve a resposta: depois de chamá-la, encerre a vez; a escolha do usuário chega como a próxima mensagem.",
        json!({"type": "object", "required": ["questions"], "properties": {"questions": {"type": "array", "minItems": 1, "maxItems": 4, "items": question}}}),
    )
}

/// The questions of a call, each text on one line, or why they cannot be asked.
pub fn parse(input: &Value) -> Result<Vec<Question>, String> {
    #[derive(Deserialize)]
    struct Input {
        questions: Vec<Question>,
    }
    let input = Input::deserialize(input).map_err(|e| format!("entrada JSON inválida: {e}"))?;
    validate(input.questions)
}

fn validate(mut questions: Vec<Question>) -> Result<Vec<Question>, String> {
    if !(1..=4).contains(&questions.len()) {
        return Err("envie de 1 a 4 perguntas".into());
    }
    let line = |s: &str| s.split_whitespace().collect::<Vec<_>>().join(" ");
    let long = |s: &str, n: usize| s.chars().count() > n;
    for (i, q) in questions.iter_mut().enumerate() {
        let fail = |why: &str| Err(format!("pergunta {}: {why}", i + 1));
        (q.question, q.header) = (line(&q.question), line(&q.header));
        if q.question.is_empty() {
            return fail("o texto está vazio");
        }
        if long(&q.question, 500) {
            return fail("o texto passa de 500 caracteres");
        }
        if long(&q.header, 30) {
            return fail("o header passa de 30 caracteres");
        }
        if !(2..=4).contains(&q.options.len()) {
            return fail("dê de 2 a 4 opções");
        }
        let mut seen = Vec::new();
        for o in &mut q.options {
            (o.label, o.description) = (line(&o.label), line(&o.description));
            if o.label.is_empty() {
                return fail("há uma opção sem label");
            }
            if seen.contains(&o.label) {
                return fail("há opções com o mesmo label");
            }
            if long(&o.label, 100) {
                return fail("um label passa de 100 caracteres");
            }
            if long(&o.description, 300) {
                return fail("uma description passa de 300 caracteres");
            }
            seen.push(o.label.clone());
        }
    }
    Ok(questions)
}

/// As shown in the conversation.
pub fn text(questions: &[Question]) -> String {
    let one = |q: &Question| {
        let mut text = format!("? {}", q.question);
        for (i, o) in q.options.iter().enumerate() {
            text.push_str(&format!("\n  {}. {}", i + 1, o.label));
            if !o.description.is_empty() {
                text.push_str(&format!(" — {}", o.description));
            }
        }
        text
    };
    questions.iter().map(one).collect::<Vec<_>>().join("\n\n")
}

/// The message that answers them.
pub fn answer(questions: &[Question], answers: &[Answer]) -> String {
    let one = |(i, q): (usize, &Question)| {
        let mut picked: Vec<&str> = Vec::new();
        if let Some(a) = answers.get(i) {
            picked.extend(a.picked.iter().filter_map(|p| q.options.get(*p)).map(|o| o.label.as_str()));
            if !a.other.is_empty() {
                picked.push(&a.other);
            }
        }
        format!("{}\n→ {}", q.question, picked.join(", "))
    };
    questions.iter().enumerate().map(one).collect::<Vec<_>>().join("\n\n")
}

/// Keeps what an agent waits to be answered; None forgets it. `delivered`
/// says it was asked in a turn the user did not start.
pub fn save(home: &Path, agent: &str, asked: Option<(&Asked, &str)>, delivered: bool) -> Result<(), String> {
    let data = asked.map(|(asked, at)| {
        let (key, what) = match asked {
            Asked::Questions(questions) => ("questions", json!(questions)),
            Asked::Form(form) => ("form", json!(form)),
        };
        json!({key: what, "at": at, "delivered": delivered}).to_string()
    });
    session::set_state(home, agent, "question", data.as_deref())
}

fn read(data: &Value) -> Option<Asked> {
    match data.get("form") {
        Some(form) => Form::deserialize(form).ok().map(Asked::Form),
        None => parse(data).ok().map(Asked::Questions),
    }
}

/// Whether `text` answers what was asked in a turn the user did not start:
/// the turn it opens goes on with that one, not with a request of the user.
pub fn answers_delivery(home: &Path, agent: &str, text: &str) -> bool {
    let data = session::state(home, agent, "question").and_then(|d| serde_json::from_str::<Value>(&d).ok());
    match data.filter(|d| d["delivered"] == true).and_then(|d| read(&d)) {
        Some(Asked::Questions(questions)) => questions.first().is_some_and(|q| text.starts_with(&format!("{}\n→ ", q.question))),
        Some(Asked::Form(form)) => form.fields.iter().any(|f| text.starts_with(&format!("{}\n{} → ", form.title, f.label))),
        None => false,
    }
}

pub fn load(home: &Path, agent: &str) -> Option<Asked> {
    let data = session::state(home, agent, "question")?;
    read(&serde_json::from_str(&data).ok()?)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn input() -> Value {
        json!({"questions": [{"question": " Qual\n banco? ", "options": [{"label": "um", "description": "o primeiro"}, {"label": "dois"}]}]})
    }

    #[test]
    fn a_pergunta_e_lida_mostrada_e_respondida() {
        let q = parse(&input()).unwrap();
        assert_eq!(text(&q), "? Qual banco?\n  1. um — o primeiro\n  2. dois");
        let a = Answer { picked: vec![1, 9], other: "e três".into() };
        assert_eq!(answer(&q, &[a]), "Qual banco?\n→ dois, e três");
        assert!(spec().1["properties"]["questions"].is_object());
    }

    #[test]
    fn o_que_nao_da_para_perguntar_diz_por_que() {
        assert_eq!(parse(&json!({"questions": []})).unwrap_err(), "envie de 1 a 4 perguntas");
        let one = json!({"questions": [{"question": "q", "options": [{"label": "a"}]}]});
        assert_eq!(parse(&one).unwrap_err(), "pergunta 1: dê de 2 a 4 opções");
        let same = json!({"questions": [{"question": "q", "options": [{"label": "a"}, {"label": "a"}]}]});
        assert_eq!(parse(&same).unwrap_err(), "pergunta 1: há opções com o mesmo label");
    }

    #[test]
    fn a_pergunta_fica_guardada_ate_ser_esquecida() {
        let home = std::env::temp_dir().join(format!("veronica-ask-{}", std::process::id()));
        let q = Asked::Questions(parse(&input()).unwrap());
        save(&home, "ana", Some((&q, "2026-12-23T10:00:00-03:00")), false).unwrap();
        assert_eq!(load(&home, "ana"), Some(q));
        save(&home, "ana", None, false).unwrap();
        save(&home, "ana", None, false).unwrap();
        assert_eq!(load(&home, "ana"), None);
    }

    #[test]
    fn o_formulario_fica_guardado_e_o_que_nao_se_le_e_esquecido() {
        let home = std::env::temp_dir().join(format!("veronica-ask-form-{}", std::process::id()));
        let fields = crate::ui::parse(&json!({"title": "Marcar", "fields": [{"name": "sala", "label": "Sala", "type": "choice", "options": ["Azul"], "value": "Azul", "required": true, "help": "h"}]})).unwrap().fields;
        let form = Asked::Form(Form { id: "f1".into(), title: "Marcar".into(), fields });
        save(&home, "ana", Some((&form, "2026-12-28T10:00:00-03:00")), false).unwrap();
        assert_eq!(load(&home, "ana"), Some(form.clone()));
        // Only what was asked in a turn the user did not start counts.
        assert!(!answers_delivery(&home, "ana", "Marcar\nSala → Azul"));
        save(&home, "ana", Some((&form, "2026-12-28T10:00:00-03:00")), true).unwrap();
        assert!(answers_delivery(&home, "ana", "Marcar\nSala → Azul"));
        assert!(!answers_delivery(&home, "ana", "Marcar outra coisa"));
        for data in ["{\"form\": {\"id\": \"f1\"}}", "{\"form\": {\"id\": \"f\", \"title\": \"t\", \"fields\": [{\"name\": \"a\", \"label\": \"A\", \"type\": \"password\"}]}}", "torto"] {
            session::set_state(&home, "ana", "question", Some(data)).unwrap();
            assert_eq!(load(&home, "ana"), None, "{data}");
        }
    }
}
