//! The lists of the instructions that change on their own in the middle of a
//! conversation: the notes, the skills and the libraries. The instructions
//! come ahead of the history, so another text there has the provider write the
//! whole history in its cache again. While that cache lives, the instructions
//! keep the lists the session has, and what changed goes with a message.

use crate::session::Marker;

/// How long the cache lives: what claude asks for with a subscription.
const LIFE: i64 = 3600;

/// The lists, in this order; empty is one there is nothing of.
pub type Lists = [String; 3];

const NONE: [&str; 3] = ["## Sua memória\nNenhuma nota essencial.", "## Skills\nNenhuma instalada.", "## Biblioteca\nNenhuma."];

/// What a session has in its instructions, while it is worth keeping: its
/// cache lives, its tools are the same (others would write it all again), and
/// no note in it is gone: what was erased leaves the instructions at once,
/// whoever erased it and whenever.
pub fn kept<'a>(marker: &'a Marker, account: &str, tools: &[String], lists: &Lists, now: i64) -> Option<&'a Lists> {
    let resumes = !marker.claude_session_id.is_empty() && marker.account == account;
    let stands = |listed: &&Lists| notes(&listed[0]).all(|line| notes(&lists[0]).any(|other| other == line));
    marker.listed.as_ref().filter(|_| resumes && marker.tools == tools && now - marker.at < LIFE).filter(stands)
}

/// The lines of the notes themselves, between their marks.
fn notes(block: &str) -> impl Iterator<Item = &str> {
    let inside = block.split_once("<<<INÍCIO NOTAS>>>\n").and_then(|(_, rest)| rest.rsplit_once("<<<FIM NOTAS>>>"));
    inside.map_or("", |(inside, _)| inside).lines()
}

/// What goes with the message: the lists that are not the ones last told.
pub fn note(told: &Lists, now: &Lists) -> String {
    let changed: Vec<&str> = (0..3).filter(|&i| told[i] != now[i]).map(|i| if now[i].is_empty() { NONE[i] } else { &now[i] }).collect();
    if changed.is_empty() {
        return String::new();
    }
    format!("\n\n[aviso da Veronica — não é o usuário] Mudou o que as suas instruções listam. Vale o que segue, no lugar do anterior:\n\n{}", changed.join("\n\n"))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn lists(a: &str, b: &str) -> Lists {
        [a.into(), b.into(), String::new()]
    }

    #[test]
    fn so_o_que_mudou_e_dito_e_o_que_sumiu_tambem() {
        assert_eq!(note(&lists("notas", "skills"), &lists("notas", "skills")), "");
        let said = note(&lists("notas", "skills"), &lists("", "skills"));
        assert!(said.contains("Nenhuma nota essencial") && !said.contains("skills"), "{said}");
    }

    #[test]
    fn so_se_guarda_o_que_o_cache_ainda_tem() {
        let marker = Marker { claude_session_id: "s".into(), account: "c".into(), at: 100, tools: vec!["a".into()], listed: Some(lists("n", "")), ..Default::default() };
        let (tools, now) = (["a".to_string()], lists("n", ""));
        assert!(kept(&marker, "c", &tools, &now, 100 + LIFE - 1).is_some());
        assert!(kept(&marker, "c", &tools, &now, 100 + LIFE).is_none());
        assert!(kept(&marker, "outra", &tools, &now, 101).is_none());
        assert!(kept(&marker, "c", &[], &now, 101).is_none());
    }

    #[test]
    fn nota_que_sumiu_nao_se_guarda() {
        let block = |notes: &str, others: u8| format!("## Sua memória\n<<<INÍCIO NOTAS>>>\n{notes}<<<FIM NOTAS>>>\nmais {others}");
        let listed = lists(&block("- (m1) a\n", 1), "");
        let marker = Marker { claude_session_id: "s".into(), account: "c".into(), at: 100, listed: Some(listed), ..Default::default() };
        let stays = |memory: &str| kept(&marker, "c", &[], &lists(memory, ""), 101).is_some();
        // One more note, or one more of those not listed, takes nothing away.
        assert!(stays(&block("- (m1) a\n- (m2) b\n", 1)) && stays(&block("- (m1) a\n", 2)));
        assert!(!stays(&block("- (m2) b\n", 1)) && !stays(""));
    }
}
