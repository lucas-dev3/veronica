import { describe, expect, it, vi } from "vitest";
import type { Graph, RunView, WorkflowSummary, WorkflowView } from "./protocol";
import { initial, reduce } from "./state";
import { addStep, arrange, change, createDraft, cronOf, duplicate, fromFlow, lacking, link, place, refusal, remove, runStanding, runSteps, standing, summaryLine, targets, toFlow, when } from "./workflows";

const graph: Graph = {
  nodes: [
    { id: "t", name: "Início", x: 0, y: 0, kind: "trigger", cron: "0 9 * * *" },
    { id: "a", name: "Resumo", x: 280, y: 10.5, kind: "agent", agent: "empresa/redator", task: "resuma" },
    { id: "c", name: "Urgente?", x: 560, y: -40, kind: "condition", agent: "empresa/analista", rule: "é urgente" },
    { id: "p", name: "Ok?", x: 840, y: 0, kind: "approval", question: "envio?" },
  ],
  edges: [
    { id: "1", from: "t", to: "a" },
    { id: "2", from: "a", to: "c" },
    { id: "3", from: "c", to: "p", branch: "yes" },
  ],
};

const view = (revision: number, over: Graph = graph, id = "w"): WorkflowView => ({ type: "workflow", id, name: "W", revision, graph: over });
const renamed = (name: string) => change(graph, "a", { name });
const nameOf = (g: Graph) => g.nodes[1].name;

describe("desenho no quadro", () => {
  it("ida e volta não perde campo", () => {
    const flow = toFlow(graph);
    expect(fromFlow(flow.nodes, flow.edges)).toEqual(graph);
  });

  it("o lado da condição vira a alça e o rótulo da seta, e o gatilho não se apaga", () => {
    const { nodes, edges } = toFlow(graph);
    expect(edges[2]).toEqual({ id: "3", source: "c", target: "p", sourceHandle: "yes", label: "sim" });
    expect(edges[0]).toEqual({ id: "1", source: "t", target: "a", sourceHandle: null });
    expect(nodes.map((n) => n.deletable)).toEqual([false, true, true, true]);
  });

  it("o passo arrastado leva a posição nova", () => {
    const flow = toFlow(graph);
    flow.nodes[1].position = { x: 7, y: 8 };
    expect(fromFlow(flow.nodes, flow.edges).nodes[1]).toEqual({ ...graph.nodes[1], x: 7, y: 8 });
  });
});

describe("ligação recusada antes de soltar", () => {
  it.each([
    [{ from: "c", to: "a", branch: "no" }, "a ligação fecha um ciclo"],
    [{ from: "a", to: "a" }, "a ligação fecha um ciclo"],
    [{ from: "a", to: "t" }, "nenhuma seta entra no gatilho"],
    [{ from: "a", to: "c" }, "essa ligação já existe"],
    [{ from: "c", to: "p", branch: "yes" }, "essa ligação já existe"],
    [{ from: "c", to: "p" }, "a seta que sai de uma condição precisa dizer se é do sim ou do não"],
    [{ from: "a", to: "p", branch: "yes" }, "só a seta que sai de uma condição tem lado"],
    [{ from: "a", to: "x" }, "há uma seta para um passo que não existe"],
  ] as const)("%o", (arrow, why) => {
    expect(refusal(graph, arrow)).toBe(why);
    expect(link(graph, "n", arrow)).toBe(graph);
  });

  it("o outro lado da condição para o mesmo passo vale", () => {
    expect(link(graph, "n", { from: "c", to: "p", branch: "no" }).edges.at(-1)).toEqual({ id: "n", from: "c", to: "p", branch: "no" });
  });

  it("a seta comum entra sem lado", () => {
    expect(link(graph, "n", { from: "a", to: "p" }).edges.at(-1)).toStrictEqual({ id: "n", from: "a", to: "p" });
  });
});

describe("passos", () => {
  it("o passo novo nasce vazio, com nome próprio e sem cobrir outro", () => {
    const one = addStep(graph, "agent", "n1", "t");
    const added = one.nodes.at(-1)!;
    expect(added).toMatchObject({ id: "n1", kind: "agent", agent: "", task: "", name: "Agente 2", x: 340 });
    expect(Math.abs(added.y - 10.5)).toBeGreaterThanOrEqual(280);
    expect(addStep(one, "approval", "n2").nodes.at(-1)).toMatchObject({ kind: "approval", question: "", x: 1180 });
  });

  it("duplicar copia o que o passo faz, sem setas, e não cobre o original", () => {
    const copy = duplicate(graph, "a", "a2").nodes.at(-1)!;
    expect(copy).toMatchObject({ id: "a2", kind: "agent", agent: "empresa/redator", task: "resuma", name: "Resumo (cópia)" });
    expect(Math.abs(copy.y - 10.5)).toBeGreaterThanOrEqual(280);
    expect(duplicate(graph, "a", "a2").edges).toEqual(graph.edges);
    expect(duplicate(graph, "t", "t2")).toBe(graph);
  });

  it("organizar põe em colunas na ordem do fluxo, sem um sobre o outro", () => {
    const step = (id: string, y = 0) => ({ id, name: id, x: 9, y, kind: "approval" as const, question: "?" });
    const messy: Graph = {
      nodes: [{ id: "t", name: "Início", x: 500, y: 90, kind: "trigger", cron: "" }, step("c"), { id: "q", name: "q", x: 0, y: 0, kind: "condition", agent: "a", rule: "r" }, step("n"), step("s"), step("solto")],
      edges: [
        { id: "1", from: "t", to: "q" },
        { id: "2", from: "q", to: "n", branch: "no" },
        { id: "3", from: "q", to: "s", branch: "yes" },
        { id: "4", from: "s", to: "c" },
      ],
    };
    const at = Object.fromEntries(arrange(messy, { t: 300, q: 250, s: 200, n: 180, c: 200 }).nodes.map((n) => [n.id, [n.x, n.y]]));
    expect(at).toEqual({ t: [0, 0], q: [340, 0], s: [680, 0], n: [680, 240], c: [1020, 0], solto: [0, 460] });
    expect(arrange(messy).edges).toBe(messy.edges);
  });

  it("o trigésimo primeiro não entra", () => {
    let full = graph;
    for (let i = full.nodes.length; i < 30; i++) full = addStep(full, "agent", `n${i}`);
    expect(full.nodes).toHaveLength(30);
    expect(addStep(full, "agent", "n30")).toBe(full);
  });

  it("apagar leva as setas do passo; o gatilho fica", () => {
    const cut = remove(graph, ["t", "c"]);
    expect(cut.nodes.map((n) => n.id)).toEqual(["t", "a", "p"]);
    expect(cut.edges.map((e) => e.id)).toEqual(["1"]);
    expect(remove(graph, [], ["2"]).edges.map((e) => e.id)).toEqual(["1", "3"]);
  });

  it("o passo solto em outro lugar leva a posição, sem fração", () => {
    const moved = place(graph, [{ id: "a", position: { x: 10.6, y: -3.2 } }]);
    expect(moved.nodes[1]).toEqual({ ...graph.nodes[1], x: 11, y: -3 });
    expect(moved.nodes[2]).toBe(graph.nodes[2]);
  });

  it("o horário é o do gatilho", () => {
    expect(cronOf(graph)).toBe("0 9 * * *");
  });
});

describe("o que o painel oferece", () => {
  it("só os destinos cuja ligação vale", () => {
    expect(targets(graph, "a").map((n) => n.id)).toEqual(["p"]);
    expect(targets(graph, "c", "no").map((n) => n.id)).toEqual(["p"]);
    expect(targets(graph, "c", "yes")).toEqual([]);
  });

  it("o campo que falta para rodar", () => {
    const base = { id: "x", name: "", x: 0, y: 0 };
    expect(lacking({ ...base, kind: "agent", agent: "", task: " " })).toEqual(["agente", "tarefa"]);
    expect(lacking({ ...base, kind: "agent", agent: "ana", task: "faça" })).toEqual([]);
    expect(lacking({ ...base, kind: "condition", agent: "ana", rule: "" })).toEqual(["regra"]);
    expect(lacking({ ...base, kind: "approval", question: "" })).toEqual(["pergunta"]);
    expect(lacking({ ...base, kind: "approval", question: "ok?" })).toEqual([]);
    expect(lacking({ ...base, kind: "trigger", cron: "" })).toEqual([]);
  });
});

describe("estado de cada passo", () => {
  it("a aprovação e o agente que pergunta esperam você", () => {
    expect(standing({ state: "approval" })).toEqual({ tone: "approval", label: "esperando você" });
    expect(standing({ state: "running", waiting: true })).toEqual({ tone: "approval", label: "esperando você" });
    expect(standing({ state: "running" })).toEqual({ tone: "running", label: "rodando" });
    expect(runStanding({ state: "running", waiting: true }).label).toBe("esperando você");
    expect(runStanding({ state: "done" }).label).toBe("concluída");
  });

  it("o passo não começado fica fora", () => {
    const step = { agent: "", input: "", output: "", error: "", careful: false };
    const run = { steps: [{ ...step, node: "t", state: "done" }, { ...step, node: "a", state: "failed" }] } as unknown as RunView;
    expect(runSteps(run)).toEqual({ t: { tone: "done", label: "concluído" }, a: { tone: "failed", label: "falhou" } });
  });
});

describe("a linha da lista", () => {
  const due = new Date(2030, 4, 10, 9, 0).toISOString();
  const row: WorkflowSummary = { id: "w", name: "W", cron: "0 9 * * *", paused: false, halted: "", nextDue: due };

  it.each([
    [{ run: { id: "r", waiting: true } }, "esperando você"],
    [{ run: { id: "r", waiting: false }, halted: "x" }, "rodando"],
    [{ halted: "pausado depois de 10 execuções falhas seguidas", paused: true }, "pausado depois de 10 execuções falhas seguidas"],
    [{ cron: "", nextDue: null }, "só à mão"],
    [{ paused: true, nextDue: null }, "horário pausado"],
    [{}, "próximo: 10/05, 09:00"],
    [{ nextDue: null }, "todo dia às 09:00"],
  ])("%o", (over, line) => {
    expect(summaryLine({ ...row, ...over })).toBe(line);
  });

  it("a data sai curta", () => {
    expect(when(due)).toBe("10/05, 09:00");
  });
});

describe("edição e avisos do motor", () => {
  const draft = (send: (revision: number, g: Graph) => Promise<number>) => {
    const changed = vi.fn();
    return { d: createDraft(view(1), send, changed), changed };
  };
  /** A save answered when the test says. */
  const held = () => {
    const calls: { revision: number; graph: Graph; ok: (n: number) => void; no: (e: Error) => void }[] = [];
    const send = (revision: number, g: Graph) => new Promise<number>((ok, no) => calls.push({ revision, graph: g, ok, no }));
    return { calls, send };
  };

  it("o aviso velho não sobrescreve a edição não salva", () => {
    const { d } = draft(async () => 2);
    d.edit(renamed("meu"));
    d.receive(view(1));
    d.receive(view(3, renamed("de outro")));
    expect(nameOf(d.graph)).toBe("meu");
    expect(d.unsaved).toBe(true);
  });

  it("sem edição pendente, o desenho mais novo entra e o igual não redesenha", () => {
    const { d, changed } = draft(async () => 2);
    d.receive(view(1, renamed("eco")));
    d.receive(view(9, graph, "outro"));
    expect(changed).not.toHaveBeenCalled();
    d.receive(view(2, renamed("novo")));
    expect(nameOf(d.graph)).toBe("novo");
  });

  it("uma gravação por vez, cada uma com a revisão da anterior", async () => {
    const { calls, send } = held();
    const { d } = draft(send);
    d.edit(renamed("um"));
    const done = d.flush();
    d.edit(renamed("dois"));
    void d.flush();
    // The echo of the first save, before its answer.
    d.receive(view(2, renamed("um")));
    expect(calls).toHaveLength(1);
    expect(nameOf(d.graph)).toBe("dois");
    calls[0].ok(2);
    await vi.waitFor(() => expect(calls).toHaveLength(2));
    expect([calls[1].revision, nameOf(calls[1].graph)]).toEqual([2, "dois"]);
    calls[1].ok(3);
    await done;
    expect([d.unsaved, nameOf(d.graph)]).toEqual([false, "dois"]);
  });

  it("a gravação recusada volta ao que o motor tem e diz por quê", async () => {
    const { calls, send } = held();
    const { d, changed } = draft(send);
    d.edit(renamed("meu"));
    const done = d.flush();
    d.receive(view(4, renamed("do motor")));
    calls[0].no(new Error("o workflow foi gravado depois"));
    await expect(done).rejects.toThrow("gravado depois");
    expect([d.unsaved, nameOf(d.graph)]).toEqual([false, "do motor"]);
    expect(changed).toHaveBeenLastCalledWith(d.graph);
    d.edit(renamed("outra"));
    void d.flush();
    expect(calls[1].revision).toBe(4);
  });
});

describe("avisos no estado", () => {
  const listed = (id: string): WorkflowSummary => ({ id, name: id, cron: "", paused: false, halted: "", nextDue: null });

  it("guarda a lista, o aberto e a execução", () => {
    let state = reduce(initial(), { type: "workflows", workflows: [listed("w")] });
    state = reduce(state, view(1));
    const run = { type: "workflowRun", id: "r", workflow: "w" } as RunView;
    state = reduce(state, run);
    expect([state.workflows.length, state.workflow?.revision, state.workflowRun?.id]).toEqual([1, 1, "r"]);
  });

  it("o apagado sai com a execução dele", () => {
    let state = reduce(reduce(initial(), view(1)), { type: "workflowRun", id: "r", workflow: "w" } as RunView);
    state = reduce(state, { type: "workflows", workflows: [listed("outro")] });
    expect([state.workflow, state.workflowRun]).toEqual([null, null]);
  });
});
