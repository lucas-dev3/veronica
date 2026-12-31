//! What Veronica, the chief of staff, does to the team: agents, spaces and
//! channels. Every change is shown to the user first.
use std::path::Path;

use serde_json::{json, Value};

use crate::agents::{self, BUILTIN};
use crate::{accounts, db};

pub const NAMES: [&str; 16] = [
    "list_team", "get_agent", "list_models", "create_agent", "update_agent", "delete_agent", "create_space", "update_space", "delete_space",
    "create_channel", "update_channel", "delete_channel", "get_call", "set_call", "install_local_voice", "connect_elevenlabs",
];

/// The ones that only look: no card.
pub fn reads(name: &str) -> bool {
    matches!(name, "list_team" | "get_agent" | "list_models" | "get_call")
}

pub const GUIDANCE: &str = "## Chefe de gabinete\n\
Você é a Veronica, chefe de gabinete desta equipe de agentes.\n\
- Conheça a equipe antes de agir (list_team, get_agent). Entregue cada parte do trabalho a quem é responsável por ela (send_message), cobre o que falta e junte as respostas numa só para o usuário.\n\
- Quando faltar alguém para um trabalho que vai se repetir, proponha criar o agente, com responsabilidade clara e instruções que se sustentem sozinhas. Não crie o que o usuário não precisa.\n\
- Toda mudança na equipe aparece num cartão para o usuário permitir ou negar, e só é aceita num pedido dele. Negada, não insista: pergunte o que mudar.\n\
- A ligação por voz é configurada por você: veja como está (get_call), escolha quem fala, a voz e quem ouve (set_call), baixe a voz local (install_local_voice) ou abra o login da ElevenLabs (connect_elevenlabs), que dispensa chave para falar. O login termina no navegador: peça para o usuário avisar e confira com get_call. Nunca peça uma chave na conversa; chaves são coladas em Configurações, Voz.\n\
- Você não libera um agente para agir sem perguntar; isso o usuário faz no formulário.";

const AGENT_FIELDS: [&str; 10] = ["name", "space", "description", "responsabilidade", "instructions", "model", "provider", "effort", "workdir", "falaComAgentes"];

/// The keys each tool takes; the first is the one it cannot do without.
fn fields(name: &str) -> Vec<&'static str> {
    match name {
        "get_agent" => vec!["agent"],
        "create_agent" => AGENT_FIELDS.to_vec(),
        "update_agent" => [&["agent"][..], &AGENT_FIELDS].concat(),
        "delete_agent" => vec!["agent", "history"],
        "create_space" => vec!["path", "description", "context", "workdir"],
        "update_space" => vec!["path", "new_path", "description", "context", "workdir"],
        "delete_space" => vec!["path"],
        "create_channel" | "update_channel" => vec!["name", "description", "instructions", "members", "lead"],
        "delete_channel" => vec!["name"],
        "set_call" => vec!["speaker", "voice", "localVoice", "ears"],
        _ => Vec::new(),
    }
}

fn required(name: &str) -> Vec<&'static str> {
    match name {
        "create_agent" => vec!["name", "instructions", "model"],
        "create_channel" => vec!["name", "members"],
        "list_team" | "list_models" | "set_call" => Vec::new(),
        _ => fields(name).into_iter().take(1).collect(),
    }
}

pub fn spec(name: &str) -> Option<(&'static str, Value)> {
    let description = match name {
        "list_team" => "Mostra os agentes, os espaços e os canais da equipe.",
        "get_agent" => "Mostra tudo sobre um agente, inclusive as instruções. \"agent\" é o caminho (espaço/nome).",
        "list_models" => "Lista as contas e os modelos que um agente pode usar. Chame antes de criar um agente.",
        "create_agent" => "Cria um agente. O usuário confirma num cartão. Escolha o modelo pela função: leve para tarefa simples, mais capaz para raciocínio difícil ou código. \"space\" vazio cria um agente avulso. Todo agente tem todas as ferramentas; para tirar, ponha nas instruções uma linha \"Restrições: ler, escrever, terminal, internet\" (escrever também tira o terminal).",
        "update_agent" => "Altera um agente; só os campos informados mudam. \"name\" renomeia e \"space\" move, levando a conversa. O usuário confirma num cartão.",
        "delete_agent" => "Exclui um agente. A conversa é mantida, a menos que \"history\" seja true. O usuário confirma num cartão.",
        "create_space" => "Cria um espaço. \"context\" vale para todos os agentes de dentro. O usuário confirma num cartão.",
        "update_space" => "Altera um espaço; \"new_path\" renomeia ou move, com tudo que há dentro. O usuário confirma num cartão.",
        "delete_space" => "Exclui um espaço vazio. O usuário confirma num cartão.",
        "create_channel" => "Cria um canal (grupo) em que o usuário e vários agentes conversam. \"members\" são caminhos de agentes; \"lead\" escolhe quem responde. O usuário confirma num cartão.",
        "update_channel" => "Altera um canal; só os campos informados mudam. O usuário confirma num cartão.",
        "delete_channel" => "Exclui um canal e o histórico dele. O usuário confirma num cartão.",
        "get_call" => "Mostra como está a ligação por voz: quem fala, a voz, quem ouve, se há login ou chave e as vozes disponíveis.",
        "set_call" => "Escolhe como é a ligação; só os campos informados mudam. \"speaker\": \"eleven\" (ElevenLabs, pelo login ou pela chave) ou \"kokoro\" (neste computador). \"voice\": o id de uma voz da ElevenLabs. \"localVoice\": pf_dora, pm_alex ou pm_santa. \"ears\": \"local\", \"openai\" ou \"eleven\" (os dois últimos precisam de chave). O usuário confirma num cartão.",
        "install_local_voice" => "Baixa a voz que fala neste computador. O usuário confirma num cartão.",
        "connect_elevenlabs" => "Abre no navegador o login da ElevenLabs, para a ligação falar sem chave. O usuário confirma num cartão e termina no navegador.",
        _ => return None,
    };
    let properties: serde_json::Map<String, Value> = fields(name)
        .into_iter()
        .map(|field| {
            let shape = match field {
                "members" => json!({"type": "array", "items": {"type": "string"}}),
                "history" | "falaComAgentes" => json!({"type": "boolean"}),
                _ => json!({"type": "string"}),
            };
            (field.to_string(), shape)
        })
        .collect();
    Some((description, json!({"type": "object", "properties": properties, "required": required(name), "additionalProperties": false})))
}

fn exists(home: &Path, table: &str, column: &str, value: &str) -> Result<bool, String> {
    let found = db::open(home)?.query_row(&format!("select count(*) from {table} where {column} = ?1"), [value], |r| r.get::<_, i64>(0));
    Ok(found.map_err(db::said)? > 0)
}

/// What is refused before the user is asked: the card shows only what will
/// be done.
pub fn check(home: &Path, name: &str, input: &Value) -> Result<(), String> {
    let allowed = fields(name);
    if let Some(key) = input.as_object().into_iter().flatten().map(|(k, _)| k).find(|k| !allowed.contains(&k.as_str())) {
        return Err(format!("o campo {key:?} não é aceito"));
    }
    if let Some(key) = required(name).into_iter().find(|k| input[*k].is_null() || input[*k] == "") {
        return Err(format!("falta o campo {key:?}"));
    }
    let wrong = input.as_object().into_iter().flatten().find(|(key, value)| match key.as_str() {
        "members" => !value.as_array().is_some_and(|all| all.iter().all(Value::is_string)),
        "history" | "falaComAgentes" => !value.is_boolean(),
        _ => !value.is_string(),
    });
    if let Some((key, _)) = wrong {
        return Err(format!("o campo {key:?} não tem o tipo certo"));
    }
    let text = |key: &str| input[key].as_str().unwrap_or_default();
    // A line that cannot be read must not free what the user meant to take.
    if matches!(name, "create_agent" | "update_agent") {
        agents::restrictions(text("instructions")).map_err(|why| format!("instructions: {why}"))?;
    }
    if name == "set_call" {
        check_call(home, input)?;
    }
    let found = |table: &str, column: &str, value: &str, what: &str| {
        if exists(home, table, column, value)? {
            Ok(())
        } else {
            Err(format!("{what} {value:?} não existe"))
        }
    };
    match name {
        "update_agent" | "delete_agent" if text("agent") == BUILTIN => Err(format!("a agente {BUILTIN} é fixa: não pode ser alterada nem excluída")),
        "update_agent" | "delete_agent" => found("agents", "path", text("agent"), "o agente"),
        "update_space" | "delete_space" => found("spaces", "path", text("path"), "o espaço"),
        "update_channel" | "delete_channel" => found("channels", "name", text("name"), "o canal"),
        _ => Ok(()),
    }
}

/// What `set_call` may choose.
fn check_call(home: &Path, input: &Value) -> Result<(), String> {
    if input.as_object().is_none_or(|o| o.is_empty()) {
        return Err("falta o que mudar: speaker, voice, localVoice ou ears".into());
    }
    let config = crate::call::config(home);
    let one_of = |field: &str, all: &[&str]| match input[field].as_str() {
        Some(value) if !all.contains(&value) => Err(format!("{field}: use um de {}", all.join(", "))),
        _ => Ok(()),
    };
    one_of("speaker", &["eleven", "kokoro"])?;
    one_of("localVoice", &["pf_dora", "pm_alex", "pm_santa"])?;
    one_of("ears", &["local", "openai", "eleven"])?;
    if input["voice"].as_str().is_some_and(|v| v.is_empty() || !v.chars().all(|c| c.is_ascii_alphanumeric())) {
        return Err("voice: use o id de uma voz que get_call mostra".into());
    }
    // The login of ElevenLabs gives no transcription.
    match input["ears"].as_str() {
        Some("openai") if config.openai_key.is_empty() => Err("ouvir pela OpenAI precisa da chave dela, que o usuário cola em Configurações, Voz".into()),
        Some("eleven") if config.key.is_empty() => Err("ouvir pela ElevenLabs precisa da chave dela, que o usuário cola em Configurações, Voz; o login não transcreve".into()),
        _ => Ok(()),
    }
}

/// The call as it will be done: checked, and with the account it will use.
pub fn prepare(home: &Path, name: &str, input: &Value) -> Result<Value, String> {
    check(home, name, input)?;
    let mut ready = input.clone();
    if let Some(model) = input["model"].as_str().filter(|_| input["provider"].is_null()) {
        let current = match input["agent"].as_str() {
            Some(path) => agents::saved(&db::open(home)?, path)?.get("provider").and_then(Value::as_str).unwrap_or_default().to_string(),
            None => String::new(),
        };
        ready["provider"] = account_of(home, model, &current)?.into();
    }
    Ok(ready)
}

/// What the card warns about, beside what was passed.
pub fn note(home: &Path, name: &str, input: &Value) -> Option<String> {
    let text = |key: &str| input[key].as_str().unwrap_or_default();
    let free = |path: &str| crate::permit::free(home, path);
    let said = |key: &str| !input[key].is_null();
    // What a space or a channel says reaches the agents of it.
    let reaches_free = match name {
        "update_space" if said("context") || said("workdir") || said("new_path") => {
            let inside = format!("{}/", text("path"));
            agents::load(home, &accounts::load(home)).agents.iter().any(|a| a.path.starts_with(&inside) && a.permissoes == "liberado")
        }
        "create_channel" | "update_channel" => {
            let kept = db::open(home).ok().and_then(|db| db.query_row("select definition from channels where name = ?1", [text("name")], |r| r.get::<_, String>(0)).ok());
            let kept: Value = kept.and_then(|d| serde_json::from_str(&d).ok()).unwrap_or_default();
            let members = if said("members") { &input["members"] } else { &kept["members"] };
            members.as_array().into_iter().flatten().filter_map(Value::as_str).any(free)
        }
        _ => false,
    };
    let channels = match name {
        "delete_agent" => db::open(home).and_then(|db| crate::rooms::of(&db, text("agent"))).unwrap_or_default(),
        _ => Vec::new(),
    };
    let leaves = format!("Ele sai dos canais: {}.", channels.join(", "));
    let download = format!("Baixa cerca de {} MB.", crate::mouth::size() / 1_000_000);
    let mut notes: Vec<&str> = Vec::new();
    match name {
        "install_local_voice" => notes.push(&download),
        "connect_elevenlabs" => notes.push("Abre o navegador para você autorizar a Veronica a gerar voz na sua conta da ElevenLabs. O que for falado gasta o seu crédito lá."),
        "delete_agent" if input["history"] == true => notes.push("A conversa do agente também será apagada. Não há como desfazer."),
        "delete_agent" => notes.push("A conversa do agente é mantida. A definição dele não volta."),
        "update_agent" if free(text("agent")) => notes.push("Este agente age sem perguntar: o que mudar aqui vale sem outra confirmação."),
        "update_space" if said("new_path") => notes.push("Os agentes de dentro mudam de caminho, com as conversas."),
        "delete_channel" => notes.push("O histórico do canal também é apagado. Não há como desfazer."),
        _ => {}
    }
    if !channels.is_empty() {
        notes.push(&leaves);
    }
    if reaches_free {
        notes.push("Há agentes aqui que agem sem perguntar: o que mudar vale para eles sem outra confirmação.");
    }
    (!notes.is_empty()).then(|| notes.join(" "))
}

/// The tools that only look.
pub fn read(home: &Path, name: &str, input: &Value) -> Result<String, String> {
    let accounts = accounts::load(home);
    let loaded = agents::load(home, &accounts);
    let said = match name {
        "list_models" => json!(accounts
            .iter()
            .filter(|a| a.kind == "claude-code")
            .map(|a| json!({"provider": a.id, "models": accounts::models(a).into_iter().filter(|m| m.2).map(|m| m.0).collect::<Vec<_>>()}))
            .collect::<Vec<_>>()),
        "get_agent" => {
            let path = input["agent"].as_str().unwrap_or_default();
            let mut def = Value::Object(agents::saved(&db::open(home)?, path)?);
            // The tools are not kept by agent: what an old file says is not shown.
            def.as_object_mut().map(|d| d.remove("tools"));
            def["path"] = path.into();
            def
        }
        _ => {
            let db = db::open(home)?;
            let mut found = db.prepare("select definition from channels order by name").map_err(db::said)?;
            let rows = found.query_map([], |r| r.get::<_, String>(0)).map_err(db::said)?;
            let channels: Vec<Value> = rows.filter_map(Result::ok).filter_map(|d| serde_json::from_str(&d).ok()).collect();
            json!({
                "agents": loaded.agents.iter().map(|a| json!({"path": a.path, "description": a.description, "responsabilidade": a.responsabilidade, "model": a.model})).collect::<Vec<_>>(),
                "spaces": loaded.spaces.iter().map(|s| s.path.clone()).collect::<Vec<_>>(),
                "channels": channels,
            })
        }
    };
    Ok(said.to_string())
}

/// The account that offers the model: `current` when it does.
pub fn account_of(home: &Path, model: &str, current: &str) -> Result<String, String> {
    let offering: Vec<String> = accounts::load(home)
        .iter()
        .filter(|a| a.kind == "claude-code" && accounts::models(a).iter().any(|m| m.2 && m.0 == model))
        .map(|a| a.id.clone())
        .collect();
    match offering.as_slice() {
        _ if offering.iter().any(|id| id == current) => Ok(current.into()),
        [one] => Ok(one.clone()),
        [] => Err(format!("o modelo {model:?} não está em nenhuma conta; veja list_models")),
        _ => Err(format!("o modelo {model:?} está em mais de uma conta; informe \"provider\"")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn nenhuma_ferramenta_de_agente_marca_apps() {
        for name in NAMES {
            assert!(!fields(name).contains(&"mcp"), "{name}");
        }
        for name in ["create_agent", "update_agent"] {
            let refused = check(Path::new("/nada"), name, &json!({"mcp": ["linear"]}));
            assert_eq!(refused.unwrap_err(), "o campo \"mcp\" não é aceito");
        }
    }

    mod restricoes {
        use super::*;

        #[test]
        fn res_04_as_ferramentas_de_administracao_nao_aceitam_tools() {
            for name in ["create_agent", "update_agent"] {
                assert!(!fields(name).contains(&"tools"), "{name}");
                assert!(!spec(name).unwrap().1["properties"].as_object().unwrap().contains_key("tools"), "{name}");
                let refused = check(Path::new("/nada"), name, &json!({"tools": ["shell"]}));
                assert_eq!(refused.unwrap_err(), "o campo \"tools\" não é aceito");
            }
        }

        #[test]
        fn res_11_a_linha_errada_e_recusada_antes_do_cartao() {
            let input = |instructions: &str| json!({"name": "x", "agent": "x", "model": "m", "instructions": instructions});
            for name in ["create_agent", "update_agent"] {
                let mut sent = input("Oi.\nRestrições: voar");
                if name == "update_agent" {
                    sent.as_object_mut().unwrap().retain(|k, _| k != "name" && k != "model");
                } else {
                    sent.as_object_mut().unwrap().remove("agent");
                }
                let refused = check(Path::new("/nada"), name, &sent);
                assert_eq!(refused.unwrap_err(), "instructions: restrição desconhecida \"voar\": use ler, escrever, terminal ou internet");
                sent["instructions"] = "Restrições: ler\nrestricoes: internet".into();
                let refused = check(Path::new("/nada"), name, &sent);
                assert_eq!(refused.unwrap_err(), "instructions: use uma só linha Restrições");
            }
        }
    }
}
