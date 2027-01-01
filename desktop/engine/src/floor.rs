//! Whose turn it is to be heard in a call of a group: one member speaks at a
//! time, and what the others write meanwhile waits for it to end.
use std::collections::VecDeque;

struct Waiting {
    who: String,
    sentences: Vec<String>,
    /// Its answer is over: once said, the floor goes to the next.
    over: bool,
}

#[derive(Default)]
pub struct Floor {
    holder: Option<String>,
    /// In the order they began.
    waiting: VecDeque<Waiting>,
}

impl Floor {
    /// A sentence of `who`: what is to be said now, and by whom.
    pub fn feed(&mut self, who: &str, sentence: String) -> Vec<(String, String)> {
        if self.holder.get_or_insert_with(|| who.into()) == who {
            return vec![(who.into(), sentence)];
        }
        match self.waiting.iter_mut().find(|w| w.who == who) {
            Some(w) => {
                w.over = false;
                w.sentences.push(sentence);
            }
            None => self.waiting.push_back(Waiting { who: who.into(), sentences: vec![sentence], over: false }),
        }
        Vec::new()
    }

    /// The answer of `who` is over, or stopped for a while: what this frees to
    /// be said. Fed again, it waits its turn again.
    pub fn end(&mut self, who: &str) -> Vec<(String, String)> {
        let mut said = Vec::new();
        if self.holder.as_deref() != Some(who) {
            self.waiting.iter_mut().filter(|w| w.who == who).for_each(|w| w.over = true);
            return said;
        }
        self.holder = None;
        while let Some(next) = self.waiting.pop_front() {
            said.extend(next.sentences.into_iter().map(|s| (next.who.clone(), s)));
            if !next.over {
                self.holder = Some(next.who);
                break;
            }
        }
        said
    }

    /// Spoken over: nothing that waited is said.
    pub fn clear(&mut self) {
        *self = Floor::default();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn said(pairs: &[(&str, &str)]) -> Vec<(String, String)> {
        pairs.iter().map(|(w, s)| (w.to_string(), s.to_string())).collect()
    }

    #[test]
    fn grupo_01_um_membro_por_vez_sem_intercalar_frases() {
        let mut floor = Floor::default();
        assert_eq!(floor.feed("ana", "a1".into()), said(&[("ana", "a1")]));
        assert_eq!(floor.feed("bia", "b1".into()), said(&[]));
        assert_eq!(floor.feed("caio", "c1".into()), said(&[]));
        assert_eq!(floor.feed("ana", "a2".into()), said(&[("ana", "a2")]));
        assert_eq!(floor.feed("bia", "b2".into()), said(&[]));
        // The end of who waits frees nothing yet.
        assert_eq!(floor.end("caio"), said(&[]));
        assert_eq!(floor.end("ana"), said(&[("bia", "b1"), ("bia", "b2")]));
        assert_eq!(floor.feed("bia", "b3".into()), said(&[("bia", "b3")]));
        // The next had ended already: all of it is said and the floor is free.
        assert_eq!(floor.end("bia"), said(&[("caio", "c1")]));
        assert_eq!(floor.feed("ana", "a3".into()), said(&[("ana", "a3")]));
    }

    #[test]
    fn grupo_01_a_vez_passa_a_quem_ainda_escreve_e_fica_com_ele() {
        let mut floor = Floor::default();
        floor.feed("ana", "a1".into());
        floor.feed("bia", "b1".into());
        assert_eq!(floor.end("ana"), said(&[("bia", "b1")]));
        // Bia has not ended: who comes now waits for it.
        assert_eq!(floor.feed("caio", "c1".into()), said(&[]));
        assert_eq!(floor.feed("bia", "b2".into()), said(&[("bia", "b2")]));
        assert_eq!(floor.end("bia"), said(&[("caio", "c1")]));
    }

    #[test]
    fn grupo_01_clear_descarta_o_que_esperava() {
        let mut floor = Floor::default();
        floor.feed("ana", "a1".into());
        floor.feed("bia", "b1".into());
        floor.clear();
        assert_eq!(floor.end("ana"), said(&[]));
        assert_eq!(floor.feed("caio", "c1".into()), said(&[("caio", "c1")]));
    }
}
