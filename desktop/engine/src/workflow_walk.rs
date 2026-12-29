//! O desenho de um workflow e as suas regras. Sem banco e sem relógio.

use std::collections::HashSet;

use serde::{Deserialize, Serialize};

use crate::schedule;

/// Passos de um workflow, o gatilho entre eles.
pub const MAX_NODES: usize = 30;
/// Caracteres de cada texto de um passo.
pub const MAX_TEXT: usize = 32000;
/// Caracteres da entrada de um passo.
pub const MAX_INPUT: usize = 32000;
/// A saída de um passo de condição, que diz o lado que segue.
pub const YES: &str = "sim";
pub const NO: &str = "não";
const CUT: &str = "\n\n[cortado pela Veronica: a entrada passava de 32000 caracteres]";

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Graph {
    pub nodes: Vec<Node>,
    pub edges: Vec<Edge>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Node {
    pub id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub x: f64,
    #[serde(default)]
    pub y: f64,
    #[serde(flatten)]
    pub step: Step,
}

/// O que um passo faz. O campo vazio é o que ainda falta preencher.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum Step {
    /// Sem cron, só à mão.
    Trigger {
        #[serde(default)]
        cron: String,
    },
    Agent {
        #[serde(default)]
        agent: String,
        #[serde(default)]
        task: String,
    },
    Condition {
        #[serde(default)]
        agent: String,
        #[serde(default)]
        rule: String,
    },
    Approval {
        #[serde(default)]
        question: String,
    },
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Edge {
    pub id: String,
    pub from: String,
    pub to: String,
    /// O lado da condição de onde a seta sai; só elas têm.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub branch: Option<Branch>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Branch {
    Yes,
    No,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum State {
    Queued,
    Running,
    /// Espera a decisão do usuário.
    Approval,
    Done,
    Failed,
    Stopped,
    Skipped,
}

/// Um passo de uma execução; o que ainda não começou não tem um.
#[derive(Debug, Clone)]
pub struct StepRun {
    pub node: String,
    pub state: State,
    pub input: String,
    /// Na condição, `YES` ou `NO`.
    pub output: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Move {
    Run { node: String, input: String },
    Skip { node: String },
}

impl Step {
    fn texts(&self) -> Vec<&str> {
        match self {
            Step::Trigger { cron } => vec![cron],
            Step::Agent { agent, task } => vec![agent, task],
            Step::Condition { agent, rule } => vec![agent, rule],
            Step::Approval { question } => vec![question],
        }
    }

    /// Falta um campo sem o qual o passo não roda.
    fn incomplete(&self) -> bool {
        !matches!(self, Step::Trigger { .. }) && self.texts().iter().any(|t| t.trim().is_empty())
    }
}

impl Graph {
    pub fn node(&self, id: &str) -> Option<&Node> {
        self.nodes.iter().find(|n| n.id == id)
    }

    pub fn trigger(&self) -> Option<&Node> {
        self.nodes.iter().find(|n| matches!(n.step, Step::Trigger { .. }))
    }

    /// Os passos a que o gatilho chega, e ele.
    pub fn reached(&self) -> HashSet<&str> {
        let mut found = HashSet::new();
        let mut next: Vec<&str> = self.trigger().map(|t| t.id.as_str()).into_iter().collect();
        while let Some(id) = next.pop() {
            if found.insert(id) {
                next.extend(self.edges.iter().filter(|e| e.from == id).map(|e| e.to.as_str()));
            }
        }
        found
    }

    fn has_cycle(&self) -> bool {
        // Tira os passos sem entrada até não sobrar nenhum que saia.
        let mut left: HashSet<&str> = self.nodes.iter().map(|n| n.id.as_str()).collect();
        loop {
            let free: Vec<&str> = left.iter().copied().filter(|id| !self.edges.iter().any(|e| e.to == *id && left.contains(e.from.as_str()))).collect();
            if free.is_empty() {
                return !left.is_empty();
            }
            free.iter().for_each(|id| {
                left.remove(id);
            });
        }
    }
}

/// Se o desenho pode ser gravado. Passo incompleto pode: ver `missing`.
pub fn check(graph: &Graph) -> Result<(), String> {
    if graph.nodes.len() > MAX_NODES {
        return Err(format!("um workflow tem no máximo {MAX_NODES} passos"));
    }
    if graph.nodes.iter().filter(|n| matches!(n.step, Step::Trigger { .. })).count() != 1 {
        return Err("um workflow tem exatamente um gatilho".into());
    }
    let mut ids = HashSet::new();
    for node in &graph.nodes {
        if node.id.is_empty() || !ids.insert(node.id.as_str()) {
            return Err("há passos sem identificação própria".into());
        }
        if node.step.texts().into_iter().chain([node.name.as_str()]).any(|t| t.chars().count() > MAX_TEXT) {
            return Err(format!("o texto de um passo passa de {MAX_TEXT} caracteres"));
        }
    }
    let (mut arrows, mut links) = (HashSet::new(), HashSet::new());
    for edge in &graph.edges {
        if edge.id.is_empty() || !arrows.insert(edge.id.as_str()) {
            return Err("há setas sem identificação própria".into());
        }
        let (Some(from), Some(to)) = (graph.node(&edge.from), graph.node(&edge.to)) else {
            return Err("há uma seta para um passo que não existe".into());
        };
        if matches!(to.step, Step::Trigger { .. }) {
            return Err("nenhuma seta entra no gatilho".into());
        }
        match (&from.step, edge.branch) {
            (Step::Condition { .. }, None) => return Err("a seta que sai de uma condição precisa dizer se é do sim ou do não".into()),
            (Step::Condition { .. }, Some(_)) | (_, None) => {}
            _ => return Err("só a seta que sai de uma condição tem lado".into()),
        }
        if !links.insert((&edge.from, &edge.to, edge.branch)) {
            return Err("essa ligação já existe".into());
        }
    }
    if graph.has_cycle() {
        return Err("a ligação fecha um ciclo".into());
    }
    match graph.trigger().map(|t| &t.step) {
        Some(Step::Trigger { cron }) if !cron.is_empty() => schedule::check(cron),
        _ => Ok(()),
    }
}

/// Os passos ligados ao gatilho a que falta um campo obrigatório.
pub fn missing(graph: &Graph) -> Vec<String> {
    let reached = graph.reached();
    graph.nodes.iter().filter(|n| reached.contains(n.id.as_str()) && n.step.incomplete()).map(|n| n.id.clone()).collect()
}

fn run_of<'a>(steps: &'a [StepRun], node: &str) -> Option<&'a StepRun> {
    steps.iter().find(|s| s.node == node)
}

/// O que leva a seta, se ela foi seguida: a saída de quem terminou, ou, numa
/// condição do lado dela, o que a condição recebeu.
fn carried<'a>(graph: &Graph, edge: &Edge, steps: &'a [StepRun]) -> Option<&'a str> {
    let from = graph.node(&edge.from)?;
    let run = run_of(steps, &edge.from);
    // O gatilho está sempre feito; a saída dele é a data, no horário.
    if matches!(from.step, Step::Trigger { .. }) {
        return Some(run.map_or("", |r| r.output.as_str()));
    }
    let run = run.filter(|r| r.state == State::Done)?;
    match edge.branch {
        None => Some(&run.output),
        Some(side) => (run.output == if side == Branch::Yes { YES } else { NO }).then_some(run.input.as_str()),
    }
}

/// As entradas seguidas até o passo: de quem veio e o quê.
fn arrivals<'a>(graph: &'a Graph, node: &str, steps: &'a [StepRun]) -> Vec<(&'a Node, &'a str)> {
    let mut found: Vec<(&Node, &str)> = Vec::new();
    for edge in graph.edges.iter().filter(|e| e.to == node) {
        let (Some(from), Some(value)) = (graph.node(&edge.from), carried(graph, edge, steps)) else { continue };
        if !found.iter().any(|(n, _)| n.id == from.id) {
            found.push((from, value));
        }
    }
    found
}

/// Os primeiros `max` caracteres, com o aviso do corte dentro deles.
fn limited(text: &str, max: usize) -> String {
    if text.chars().count() <= max {
        return text.into();
    }
    let keep = max.saturating_sub(CUT.chars().count());
    text.chars().take(keep).chain(CUT.chars()).collect()
}

/// A entrada de um passo. Com várias, cada uma leva o nome de onde veio, e o
/// corte é repartido para nenhuma sumir.
pub fn input(graph: &Graph, node: &str, steps: &[StepRun]) -> String {
    let from = arrivals(graph, node, steps);
    if let [(_, value)] = from[..] {
        return limited(value, MAX_INPUT);
    }
    let heads: Vec<String> = from.iter().map(|(n, _)| format!("[{}]\n", if n.name.is_empty() { &n.id } else { &n.name })).collect();
    // O que sobra para os valores, tirados os nomes e as linhas em branco.
    let mut left = MAX_INPUT.saturating_sub(heads.iter().map(|h| h.chars().count() + 2).sum());
    let mut order: Vec<usize> = (0..from.len()).collect();
    order.sort_by_key(|&i| from[i].1.chars().count());
    let mut parts = heads;
    // Os menores primeiro: o que não usam fica para os maiores.
    for (done, i) in order.into_iter().enumerate() {
        let value = limited(from[i].1, left / (from.len() - done));
        left -= value.chars().count().min(left);
        parts[i].push_str(&value);
    }
    parts.join("\n\n")
}

/// O que rodar e o que pular agora. Depois de uma falha ou de uma parada,
/// nada mais começa.
pub fn next(graph: &Graph, steps: &[StepRun]) -> Vec<Move> {
    if steps.iter().any(|s| matches!(s.state, State::Failed | State::Stopped)) {
        return Vec::new();
    }
    let reached = graph.reached();
    let mut steps = steps.to_vec();
    let mut moves = Vec::new();
    // Um pulo pode deixar outro passo pronto: até nada mais mudar.
    loop {
        let before = moves.len();
        for node in &graph.nodes {
            if matches!(node.step, Step::Trigger { .. }) || !reached.contains(node.id.as_str()) || run_of(&steps, &node.id).is_some() {
                continue;
            }
            let ready = graph.edges.iter().filter(|e| e.to == node.id && reached.contains(e.from.as_str())).all(|e| {
                graph.node(&e.from).is_some_and(|n| matches!(n.step, Step::Trigger { .. }))
                    || run_of(&steps, &e.from).is_some_and(|r| matches!(r.state, State::Done | State::Skipped))
            });
            if !ready {
                continue;
            }
            let (state, step) = if arrivals(graph, &node.id, &steps).is_empty() {
                (State::Skipped, Move::Skip { node: node.id.clone() })
            } else {
                (State::Queued, Move::Run { node: node.id.clone(), input: input(graph, &node.id, &steps) })
            };
            steps.push(StepRun { node: node.id.clone(), state, input: String::new(), output: String::new() });
            moves.push(step);
        }
        if moves.len() == before {
            return moves;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::{json, Value};

    fn trigger() -> Value {
        json!({"id": "t", "name": "Início", "kind": "trigger", "cron": ""})
    }

    fn agent(id: &str) -> Value {
        json!({"id": id, "name": id.to_uppercase(), "kind": "agent", "agent": "ana", "task": "faça"})
    }

    fn condition(id: &str) -> Value {
        json!({"id": id, "name": id.to_uppercase(), "kind": "condition", "agent": "ana", "rule": "é urgente"})
    }

    fn edge(from: &str, to: &str) -> Value {
        json!({"id": format!("{from}-{to}"), "from": from, "to": to})
    }

    fn side(from: &str, to: &str, branch: &str) -> Value {
        json!({"id": format!("{from}-{branch}-{to}"), "from": from, "to": to, "branch": branch})
    }

    fn graph(nodes: Vec<Value>, edges: Vec<Value>) -> Graph {
        serde_json::from_value(json!({"nodes": nodes, "edges": edges})).unwrap()
    }

    fn refused(nodes: Vec<Value>, edges: Vec<Value>) -> String {
        check(&graph(nodes, edges)).unwrap_err()
    }

    #[test]
    fn o_desenho_le_e_volta_igual() {
        let sent = json!({"nodes": [
            {"id": "t", "name": "Início", "x": 0.0, "y": 0.0, "kind": "trigger", "cron": "0 9 * * *"},
            {"id": "c", "name": "C", "x": 10.5, "y": -3.0, "kind": "condition", "agent": "ana", "rule": "r"},
            {"id": "p", "name": "P", "x": 1.0, "y": 2.0, "kind": "approval", "question": "segue?"}],
            "edges": [{"id": "1", "from": "t", "to": "c"}, {"id": "2", "from": "c", "to": "p", "branch": "yes"}]});
        let read: Graph = serde_json::from_value(sent.clone()).unwrap();
        assert_eq!(check(&read), Ok(()));
        assert_eq!(serde_json::to_value(&read).unwrap(), sent);
    }

    #[test]
    fn os_dois_lados_de_uma_condicao_podem_ir_ao_mesmo_passo() {
        let g = graph(vec![trigger(), condition("c"), agent("a")], vec![edge("t", "c"), side("c", "a", "yes"), side("c", "a", "no")]);
        assert_eq!(check(&g), Ok(()));
    }

    #[test]
    fn recusa_o_ciclo() {
        let nodes = || vec![trigger(), agent("a"), agent("b")];
        assert_eq!(refused(nodes(), vec![edge("t", "a"), edge("a", "b"), edge("b", "a")]), "a ligação fecha um ciclo");
        assert_eq!(refused(nodes(), vec![edge("a", "a")]), "a ligação fecha um ciclo");
        // Também o que o gatilho não alcança.
        assert_eq!(refused(nodes(), vec![edge("a", "b"), edge("b", "a")]), "a ligação fecha um ciclo");
    }

    #[test]
    fn recusa_a_seta_no_gatilho() {
        assert_eq!(refused(vec![trigger(), agent("a")], vec![edge("a", "t")]), "nenhuma seta entra no gatilho");
    }

    #[test]
    fn recusa_a_ligacao_repetida() {
        let mut again = edge("t", "a");
        again["id"] = "outra".into();
        assert_eq!(refused(vec![trigger(), agent("a")], vec![edge("t", "a"), again]), "essa ligação já existe");
    }

    #[test]
    fn recusa_mais_de_30_passos_citando_o_limite() {
        let many = |n: usize| [trigger()].into_iter().chain((1..n).map(|i| agent(&format!("a{i}")))).collect::<Vec<_>>();
        assert_eq!(check(&graph(many(30), vec![])), Ok(()));
        assert_eq!(refused(many(31), vec![]), "um workflow tem no máximo 30 passos");
    }

    #[test]
    fn recusa_o_texto_de_um_passo_acima_de_32000_caracteres() {
        for (kind, field) in [("agent", "task"), ("condition", "rule"), ("approval", "question")] {
            let mut node = json!({"id": "a", "kind": kind, "agent": "ana"});
            // Conta caracteres, não bytes.
            node[field] = "ã".repeat(32000).into();
            assert_eq!(check(&graph(vec![trigger(), node.clone()], vec![])), Ok(()), "{field}");
            node[field] = "ã".repeat(32001).into();
            assert_eq!(refused(vec![trigger(), node], vec![]), "o texto de um passo passa de 32000 caracteres", "{field}");
        }
    }

    #[test]
    fn recusa_o_cron_invalido_do_gatilho_dizendo_a_regra() {
        let mut t = trigger();
        t["cron"] = "* * * * *".into();
        assert_eq!(refused(vec![t], vec![]), "o horário dispara com menos de 15 minutos de intervalo");
    }

    #[test]
    fn recusa_o_desenho_malformado() {
        assert_eq!(refused(vec![agent("a")], vec![]), "um workflow tem exatamente um gatilho");
        let mut second = trigger();
        second["id"] = "u".into();
        assert_eq!(refused(vec![trigger(), second], vec![]), "um workflow tem exatamente um gatilho");
        assert_eq!(refused(vec![trigger(), agent("a"), agent("a")], vec![]), "há passos sem identificação própria");
        assert_eq!(refused(vec![trigger()], vec![edge("t", "sumiu")]), "há uma seta para um passo que não existe");
        let mut same = edge("t", "b");
        same["id"] = "t-a".into();
        assert_eq!(refused(vec![trigger(), agent("a"), agent("b")], vec![edge("t", "a"), same]), "há setas sem identificação própria");
        assert_eq!(
            refused(vec![trigger(), condition("c"), agent("a")], vec![edge("c", "a")]),
            "a seta que sai de uma condição precisa dizer se é do sim ou do não"
        );
        assert_eq!(refused(vec![trigger(), agent("a")], vec![side("t", "a", "yes")]), "só a seta que sai de uma condição tem lado");
    }

    #[test]
    fn falta_o_campo_obrigatorio_dos_passos_ligados_ao_gatilho() {
        let g = graph(
            vec![
                trigger(),
                json!({"id": "sem-agente", "kind": "agent", "task": "faça"}),
                json!({"id": "sem-tarefa", "kind": "agent", "agent": "ana", "task": "  "}),
                json!({"id": "sem-regra", "kind": "condition", "agent": "ana"}),
                json!({"id": "sem-juiz", "kind": "condition", "rule": "r"}),
                json!({"id": "sem-pergunta", "kind": "approval"}),
                agent("completo"),
            ],
            vec![edge("t", "sem-agente"), edge("t", "sem-tarefa"), edge("t", "sem-regra"), edge("t", "completo"), edge("completo", "sem-juiz"), edge("completo", "sem-pergunta")],
        );
        assert_eq!(missing(&g), ["sem-agente", "sem-tarefa", "sem-regra", "sem-juiz", "sem-pergunta"]);
    }

    #[test]
    fn o_passo_solto_nao_entra_no_que_falta() {
        // Solto, e um que só é alcançado por outro solto.
        let empty = |id: &str| json!({"id": id, "kind": "agent"});
        let g = graph(vec![trigger(), empty("solto"), empty("depois")], vec![edge("solto", "depois")]);
        assert_eq!(check(&g), Ok(()));
        assert!(missing(&g).is_empty());
    }

    fn done(node: &str, output: &str) -> StepRun {
        StepRun { node: node.into(), state: State::Done, input: String::new(), output: output.into() }
    }

    /// Uma condição que respondeu `answer` sobre `input`.
    fn judged(node: &str, input: &str, answer: &str) -> StepRun {
        StepRun { input: input.into(), ..done(node, answer) }
    }

    fn in_state(node: &str, state: State) -> StepRun {
        StepRun { state, ..done(node, "") }
    }

    fn run(node: &str, input: &str) -> Move {
        Move::Run { node: node.into(), input: input.into() }
    }

    fn skip(node: &str) -> Move {
        Move::Skip { node: node.into() }
    }

    #[test]
    fn dois_ramos_independentes_saem_juntos() {
        let g = graph(vec![trigger(), agent("a"), agent("b")], vec![edge("t", "a"), edge("t", "b")]);
        assert_eq!(next(&g, &[]), [run("a", ""), run("b", "")]);
    }

    #[test]
    fn a_saida_de_um_passo_e_a_entrada_do_seguinte() {
        let g = graph(vec![trigger(), agent("a"), agent("b")], vec![edge("t", "a"), edge("a", "b")]);
        assert_eq!(next(&g, &[done("t", "1 de maio")]), [run("a", "1 de maio")]);
        assert_eq!(next(&g, &[done("a", "resumo")]), [run("b", "resumo")]);
    }

    #[test]
    fn o_passo_espera_todas_as_entradas_e_diz_de_onde_veio_cada_uma() {
        let g = graph(
            vec![trigger(), agent("a"), agent("b"), agent("c")],
            vec![edge("t", "a"), edge("t", "b"), edge("a", "c"), edge("b", "c")],
        );
        for state in [State::Queued, State::Running, State::Approval] {
            assert_eq!(next(&g, &[done("a", "um"), in_state("b", state)]), [], "{state:?}");
        }
        assert_eq!(next(&g, &[done("a", "um"), done("b", "dois")]), [run("c", "[A]\num\n\n[B]\ndois")]);
    }

    #[test]
    fn a_condicao_segue_so_o_lado_respondido_e_leva_o_que_recebeu() {
        let g = graph(
            vec![trigger(), condition("c"), agent("s"), agent("n"), agent("depois")],
            vec![edge("t", "c"), side("c", "s", "yes"), side("c", "n", "no"), edge("n", "depois")],
        );
        assert_eq!(next(&g, &[judged("c", "o pedido", YES)]), [run("s", "o pedido"), skip("n"), skip("depois")]);
        assert_eq!(next(&g, &[judged("c", "o pedido", NO)]), [skip("s"), run("n", "o pedido")]);
    }

    #[test]
    fn a_juncao_roda_com_o_que_terminou_e_pula_so_se_tudo_foi_pulado() {
        let g = graph(
            vec![trigger(), condition("c"), agent("s"), agent("n"), agent("fim")],
            vec![edge("t", "c"), side("c", "s", "yes"), side("c", "n", "no"), edge("s", "fim"), edge("n", "fim")],
        );
        let c = judged("c", "x", YES);
        assert_eq!(next(&g, &[c.clone(), done("s", "feito"), in_state("n", State::Skipped)]), [run("fim", "feito")]);
        assert_eq!(next(&g, &[c, in_state("s", State::Skipped), in_state("n", State::Skipped)]), [skip("fim")]);
    }

    #[test]
    fn a_falha_e_a_parada_nao_iniciam_mais_nada() {
        let g = graph(vec![trigger(), agent("a"), agent("b"), agent("c")], vec![edge("t", "a"), edge("t", "b"), edge("b", "c")]);
        for state in [State::Failed, State::Stopped] {
            assert_eq!(next(&g, &[in_state("a", state), done("b", "ok")]), [], "{state:?}");
        }
    }

    #[test]
    fn o_passo_solto_fica_fora_da_execucao() {
        let g = graph(vec![trigger(), agent("a"), agent("solto")], vec![edge("t", "a"), edge("solto", "a")]);
        assert_eq!(next(&g, &[]), [run("a", "")]);
        assert_eq!(next(&g, &[done("a", "ok")]), []);
    }

    fn joined() -> Graph {
        graph(vec![trigger(), agent("a"), agent("b"), agent("c")], vec![edge("t", "a"), edge("t", "b"), edge("a", "c"), edge("b", "c")])
    }

    #[test]
    fn a_entrada_para_em_32000_caracteres_e_diz_que_cortou() {
        let g = graph(vec![trigger(), agent("a"), agent("b")], vec![edge("t", "a"), edge("a", "b")]);
        let whole = "ã".repeat(32000);
        assert_eq!(input(&g, "b", &[done("a", &whole)]), whole);
        let cut = input(&g, "b", &[done("a", &"ã".repeat(32001))]);
        assert_eq!(cut.chars().count(), 32000);
        assert!(cut.starts_with("ãããã") && cut.ends_with("[cortado pela Veronica: a entrada passava de 32000 caracteres]"), "{}", &cut[cut.len() - 80..]);
    }

    #[test]
    fn o_corte_de_varias_entradas_nao_some_com_nenhuma() {
        let long = "x".repeat(40000);
        let got = input(&joined(), "c", &[done("a", &long), done("b", "curta")]);
        assert!(got.chars().count() <= 32000);
        assert!(got.starts_with("[A]\nxxx") && got.ends_with("\n\n[B]\ncurta") && got.contains("[cortado pela Veronica"), "{}", got.len());
        // Duas longas dividem o espaço.
        let got = input(&joined(), "c", &[done("a", &long), done("b", &"y".repeat(40000))]);
        assert!(got.chars().count() <= 32000);
        assert!(got.matches('x').count() > 15000 && got.matches('y').count() > 15000);
    }
}
