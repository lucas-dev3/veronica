//! Whose turn it is to be heard in a call of a group: one member speaks at a
//! time, and what the others write meanwhile waits for it to end. While it uses
//! a tool, the answers of the others that are complete are heard.
use std::collections::{HashSet, VecDeque};

struct Waiting {
    who: String,
    sentences: Vec<String>,
    /// It writes no more for now: once said, the floor goes to the next.
    over: bool,
    /// Its answer is whole: it may be said while who holds the floor uses a tool.
    complete: bool,
}

#[derive(Default)]
pub struct Floor {
    holder: Option<String>,
    /// In the order they began.
    waiting: VecDeque<Waiting>,
    /// Who uses a tool.
    busy: HashSet<String>,
}

impl Floor {
    /// A sentence of `who`: what is to be said now, and by whom.
    pub fn feed(&mut self, who: &str, sentence: String) -> Vec<(String, String)> {
        self.busy.remove(who);
        if self.holder.get_or_insert_with(|| who.into()) == who {
            return vec![(who.into(), sentence)];
        }
        match self.waiting.iter_mut().find(|w| w.who == who) {
            Some(w) => {
                (w.over, w.complete) = (false, false);
                w.sentences.push(sentence);
            }
            None => self.waiting.push_back(Waiting { who: who.into(), sentences: vec![sentence], over: false, complete: false }),
        }
        Vec::new()
    }

    /// `who` uses a tool: it keeps the floor, and what this frees to be said
    /// meanwhile are the complete answers of the others.
    pub fn tool(&mut self, who: &str) -> Vec<(String, String)> {
        self.busy.insert(who.into());
        self.complete()
    }

    /// The tool of `who` is done.
    pub fn resume(&mut self, who: &str) {
        self.busy.remove(who);
    }

    /// The answer of `who` is over: what this frees to be said.
    pub fn end(&mut self, who: &str) -> Vec<(String, String)> {
        self.waiting.iter_mut().filter(|w| w.who == who).for_each(|w| w.complete = true);
        self.cede(who)
    }

    /// `who` stopped for a while, by a permission or a limit: what this frees
    /// to be said. Fed again, it waits its turn again.
    pub fn cede(&mut self, who: &str) -> Vec<(String, String)> {
        self.busy.remove(who);
        let mut said = Vec::new();
        if self.holder.as_deref() != Some(who) {
            self.waiting.iter_mut().filter(|w| w.who == who).for_each(|w| w.over = true);
            return self.complete();
        }
        self.holder = None;
        while let Some(next) = self.waiting.pop_front() {
            said.extend(next.sentences.into_iter().map(|s| (next.who.clone(), s)));
            if !next.over {
                self.holder = Some(next.who);
                break;
            }
        }
        said.extend(self.complete());
        said
    }

    /// The complete answers that wait, if who holds the floor uses a tool.
    fn complete(&mut self) -> Vec<(String, String)> {
        let mut said = Vec::new();
        if self.holder.as_ref().is_some_and(|h| self.busy.contains(h)) {
            self.waiting.retain_mut(|w| {
                if w.complete {
                    said.extend(w.sentences.drain(..).map(|s| (w.who.clone(), s)));
                }
                !w.complete
            });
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
    fn grupo_04_durante_a_ferramenta_so_passa_resposta_completa() {
        let mut floor = Floor::default();
        floor.feed("ana", "a1".into());
        floor.feed("bia", "b1".into());
        floor.feed("caio", "c1".into());
        floor.feed("dora", "d1".into());
        assert_eq!(floor.end("caio"), said(&[]));
        assert_eq!(floor.cede("dora"), said(&[]));
        // Caio had ended; bia still writes and dora only stopped.
        assert_eq!(floor.tool("ana"), said(&[("caio", "c1")]));
        // What ends during the tool passes right away.
        assert_eq!(floor.end("bia"), said(&[("bia", "b1")]));
        // The floor is still of who used the tool.
        floor.resume("ana");
        assert_eq!(floor.feed("eva", "e1".into()), said(&[]));
        assert_eq!(floor.end("eva"), said(&[]));
        assert_eq!(floor.feed("ana", "a2".into()), said(&[("ana", "a2")]));
        assert_eq!(floor.end("ana"), said(&[("dora", "d1"), ("eva", "e1")]));
    }

    #[test]
    fn grupo_04_quem_recebe_a_vez_numa_ferramenta_deixa_passar_as_completas() {
        let mut floor = Floor::default();
        floor.feed("ana", "a1".into());
        floor.feed("bia", "b1".into());
        floor.feed("caio", "c1".into());
        assert_eq!(floor.tool("bia"), said(&[]));
        floor.end("caio");
        assert_eq!(floor.end("ana"), said(&[("bia", "b1"), ("caio", "c1")]));
        assert_eq!(floor.feed("bia", "b2".into()), said(&[("bia", "b2")]));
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
