// The rules of the workflows screen that do not need the screen.
import { cronWords } from "./schedule";
import type { Graph, GraphEdge, GraphNode, RunState, RunStep, RunView, StepKind, StepState, WorkflowSummary, WorkflowView } from "./protocol";

export const MAX_STEPS = 30;
export const MAX_TEXT = 32000;
export const MAX_NAME = 100;
export const STEP_LIMIT = `um workflow tem no máximo ${MAX_STEPS} passos`;

export const kindNames: Record<StepKind, string> = { trigger: "Gatilho", agent: "Agente", condition: "Condição", approval: "Aprovação" };

export const branchNames = { yes: "sim", no: "não" } as const;

export type Branch = GraphEdge["branch"];

/** An arrow about to be drawn. */
export interface Link {
  from: string;
  to: string;
  branch?: Branch;
}

// --- the shape Svelte Flow draws, and back ---

export type FlowNode = {
  id: string;
  type: "step";
  position: { x: number; y: number };
  /** `who`: the agent's name; `missing`: a field to fill; `standing`: in a run. */
  data: { step: GraphNode; who?: string; missing?: boolean; standing?: Standing };
  deletable: boolean;
};

export type FlowEdge = { id: string; source: string; target: string; sourceHandle: string | null; label?: string };

export function toFlow(graph: Graph): { nodes: FlowNode[]; edges: FlowEdge[] } {
  return {
    nodes: graph.nodes.map((step) => ({ id: step.id, type: "step", position: { x: step.x, y: step.y }, data: { step }, deletable: step.kind !== "trigger" })),
    edges: graph.edges.map((e) => ({ id: e.id, source: e.from, target: e.to, sourceHandle: e.branch ?? null, ...(e.branch && { label: branchNames[e.branch] }) })),
  };
}

export function fromFlow(nodes: FlowNode[], edges: FlowEdge[]): Graph {
  return {
    nodes: nodes.map((n) => ({ ...n.data.step, x: n.position.x, y: n.position.y })),
    edges: edges.map((e) => ({ id: e.id, from: e.source, to: e.target, ...((e.sourceHandle === "yes" || e.sourceHandle === "no") && { branch: e.sourceHandle }) })),
  };
}

// --- changing the drawing ---

/** Whether `from` can be reached from `start` by the arrows. */
function reaches(graph: Graph, start: string, from: string): boolean {
  const seen = new Set<string>();
  const next = [start];
  while (next.length) {
    const id = next.pop()!;
    if (id === from) return true;
    if (seen.has(id)) continue;
    seen.add(id);
    next.push(...graph.edges.filter((e) => e.from === id).map((e) => e.to));
  }
  return false;
}

/** Why the arrow cannot be drawn, or "". The engine refuses the same. */
export function refusal(graph: Graph, { from, to, branch }: Link): string {
  const source = graph.nodes.find((n) => n.id === from);
  const target = graph.nodes.find((n) => n.id === to);
  if (!source || !target) return "há uma seta para um passo que não existe";
  if (target.kind === "trigger") return "nenhuma seta entra no gatilho";
  if (source.kind === "condition" && !branch) return "a seta que sai de uma condição precisa dizer se é do sim ou do não";
  if (source.kind !== "condition" && branch) return "só a seta que sai de uma condição tem lado";
  if (graph.edges.some((e) => e.from === from && e.to === to && e.branch === branch)) return "essa ligação já existe";
  if (reaches(graph, to, from)) return "a ligação fecha um ciclo";
  return "";
}

export function link(graph: Graph, id: string, { from, to, branch }: Link): Graph {
  if (refusal(graph, { from, to, branch })) return graph;
  return { ...graph, edges: [...graph.edges, { id, from, to, ...(branch && { branch }) }] };
}

const blank = (kind: Exclude<StepKind, "trigger">) =>
  kind === "agent" ? { kind, agent: "", task: "" } : kind === "condition" ? { kind, agent: "", rule: "" } : { kind, question: "" };

/** The steps an arrow from here (from this side, on a condition) can go to. */
export const targets = (graph: Graph, from: string, branch?: Branch) => graph.nodes.filter((n) => !refusal(graph, { from, to: n.id, branch }));

/** What the step still lacks to run, in words. */
export function lacking(step: GraphNode): string[] {
  const empty = (value: string) => !value.trim();
  if (step.kind === "trigger") return [];
  if (step.kind === "approval") return empty(step.question) ? ["pergunta"] : [];
  const rest = step.kind === "agent" ? (empty(step.task) ? ["tarefa"] : []) : empty(step.rule) ? ["regra"] : [];
  return [...(empty(step.agent) ? ["agente"] : []), ...rest];
}

/** The room a step takes on the board, with its fields. */
const WIDE = 340;
const TALL = 320;

/** Where a step of a column fits without covering another. */
function free(graph: Graph, x: number, y: number) {
  while (graph.nodes.some((n) => Math.abs(n.x - x) < WIDE - 60 && Math.abs(n.y - y) < TALL - 40)) y += TALL;
  return { x, y };
}

/** A new step, empty, to the right of `after` or of the last one, on no other. */
export function addStep(graph: Graph, kind: Exclude<StepKind, "trigger">, id: string, after?: string): Graph {
  if (graph.nodes.length >= MAX_STEPS) return graph;
  const beside = graph.nodes.find((n) => n.id === after) ?? graph.nodes.reduce((a, b) => (b.x > a.x ? b : a), graph.nodes[0]);
  const at = free(graph, (beside?.x ?? 0) + WIDE, beside?.y ?? 0);
  const same = graph.nodes.filter((n) => n.kind === kind).length;
  let number = same + 1;
  const name = () => `${kindNames[kind]} ${number}`;
  while (graph.nodes.some((n) => n.name === name())) number++;
  return { ...graph, nodes: [...graph.nodes, { id, name: name(), ...at, ...blank(kind) } as GraphNode] };
}

/** The same step again, below, tied to nothing. The trigger is one only. */
export function duplicate(graph: Graph, of: string, id: string): Graph {
  const step = graph.nodes.find((n) => n.id === of);
  if (!step || step.kind === "trigger" || graph.nodes.length >= MAX_STEPS) return graph;
  const copy = " (cópia)";
  const name = `${(step.name || kindNames[step.kind]).slice(0, MAX_NAME - copy.length)}${copy}`;
  return { ...graph, nodes: [...graph.nodes, { ...step, id, name, ...free(graph, step.x, step.y) }] };
}

/** Without these steps and arrows. The trigger stays. */
export function remove(graph: Graph, nodes: string[], edges: string[] = []): Graph {
  const gone = new Set(graph.nodes.filter((n) => n.kind !== "trigger" && nodes.includes(n.id)).map((n) => n.id));
  return {
    nodes: graph.nodes.filter((n) => !gone.has(n.id)),
    edges: graph.edges.filter((e) => !edges.includes(e.id) && !gone.has(e.from) && !gone.has(e.to)),
  };
}

const GAP = 40;

/**
 * The steps in columns by how far they are from the start, left to right, none
 * over another. A step stays level with the one it follows when there is room,
 * so a straight flow reads as a straight line. `heights` is what the board
 * measured of each card.
 */
export function arrange(graph: Graph, heights: Record<string, number> = {}): Graph {
  const height = (id: string) => heights[id] ?? TALL - GAP;
  const into = (id: string) => graph.edges.filter((e) => e.to === id);
  const columns = new Map<string, number>();
  const column = (id: string): number => {
    const known = columns.get(id);
    if (known !== undefined) return known;
    const found = Math.max(0, ...into(id).map((e) => column(e.from) + 1));
    columns.set(id, found);
    return found;
  };
  const trigger = graph.nodes.find((n) => n.kind === "trigger");
  const tied = new Set(graph.edges.flatMap((e) => [e.from, e.to]));
  const flow = graph.nodes.filter((n) => n === trigger || tied.has(n.id));
  const at = new Map<string, { x: number; y: number }>();
  const last = Math.max(0, ...flow.map((n) => column(n.id)));
  let bottom = 0;
  for (let c = 0; c <= last; c++) {
    // Where each would like to be: level with the first it follows, the yes above the no.
    const wanted = flow
      .filter((n) => column(n.id) === c)
      .map((n) => {
        const parents = into(n.id).map((e) => ({ y: at.get(e.from)!.y, side: e.branch === "no" ? 1 : 0 }));
        const first = parents.sort((a, b) => a.y - b.y || a.side - b.side)[0];
        return { id: n.id, y: first?.y ?? 0, side: first?.side ?? 0, was: n.y };
      })
      .sort((a, b) => a.y - b.y || a.side - b.side || a.was - b.was);
    let free = 0;
    for (const step of wanted) {
      const y = Math.max(step.y, free);
      at.set(step.id, { x: c * WIDE, y });
      free = y + height(step.id) + GAP;
      bottom = Math.max(bottom, free);
    }
  }
  // Those tied to nothing wait in a row below.
  graph.nodes.filter((n) => !at.has(n.id)).forEach((n, i) => at.set(n.id, { x: i * WIDE, y: bottom }));
  return { ...graph, nodes: graph.nodes.map((n) => ({ ...n, ...at.get(n.id)! })) };
}

export const change = (graph: Graph, id: string, fields: Partial<Record<"name" | "cron" | "agent" | "task" | "rule" | "question", string>>): Graph => ({
  ...graph,
  nodes: graph.nodes.map((n) => (n.id === id ? ({ ...n, ...fields } as GraphNode) : n)),
});

/** The steps where they were dropped. */
export function place(graph: Graph, moved: { id: string; position: { x: number; y: number } }[]): Graph {
  const to = new Map(moved.map((m) => [m.id, m.position]));
  return {
    ...graph,
    nodes: graph.nodes.map((n) => {
      const at = to.get(n.id);
      return at ? { ...n, x: Math.round(at.x), y: Math.round(at.y) } : n;
    }),
  };
}

export const cronOf = (graph: Graph) => graph.nodes.find((n) => n.kind === "trigger")?.cron ?? "";

// --- a run ---

export const stepStates: Record<StepState, string> = {
  queued: "na fila",
  running: "rodando",
  approval: "esperando você",
  done: "concluído",
  failed: "falhou",
  stopped: "parado",
  skipped: "pulado",
};

export const runStates: Record<RunState, string> = { running: "rodando", done: "concluída", failed: "falhou", stopped: "parada", skipped: "pulada" };

/** How a step or a run stands: the color it takes and the words. */
export interface Standing {
  tone: StepState;
  label: string;
}

export function standing(step: Pick<RunStep, "state" | "waiting">): Standing {
  if (step.state === "approval" || (step.state === "running" && step.waiting)) return { tone: "approval", label: stepStates.approval };
  return { tone: step.state, label: stepStates[step.state] };
}

export function runStanding(run: { state: RunState; waiting?: boolean }): Standing {
  if (run.state === "running" && run.waiting) return { tone: "approval", label: stepStates.approval };
  return { tone: run.state, label: runStates[run.state] };
}

/** How each step of the run stands; one not started is not there. */
export const runSteps = (run: RunView): Record<string, Standing> => Object.fromEntries(run.steps.map((s) => [s.node, standing(s)]));

// --- the list ---

/** A date of the engine, short: "28/12, 09:00". */
export const when = (at: string) => new Date(at).toLocaleString("pt-BR", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" });

/** What the list says under the name. */
export function summaryLine(w: WorkflowSummary): string {
  if (w.run) return w.run.waiting ? stepStates.approval : stepStates.running;
  if (w.halted) return w.halted;
  if (!w.cron) return "só à mão";
  if (w.paused) return "horário pausado";
  return w.nextDue ? `próximo: ${when(w.nextDue)}` : cronWords(w.cron);
}

// --- what is edited and what arrives ---

/**
 * The drawing being edited. Saves go one at a time, and what the engine sends
 * never takes the place of an edit still to be saved.
 */
export function createDraft(view: WorkflowView, send: (revision: number, graph: Graph) => Promise<number>, changed: (graph: Graph) => void) {
  let { revision, graph } = view;
  let latest = view;
  let unsaved = false;
  let saving: Promise<void> | null = null;

  function take() {
    if (latest.revision <= revision) return;
    ({ revision, graph } = latest);
    changed(graph);
  }

  async function save() {
    try {
      while (unsaved) {
        unsaved = false;
        revision = await send(revision, graph);
      }
    } catch (error) {
      // Refused: back to what the engine has, which it sends before saying so.
      unsaved = false;
      ({ revision, graph } = latest);
      changed(graph);
      throw error;
    } finally {
      saving = null;
    }
    // What someone else saved meanwhile.
    take();
  }

  return {
    id: view.id,
    get graph() {
      return graph;
    },
    get unsaved() {
      return unsaved || !!saving;
    },
    receive(next: WorkflowView) {
      if (next.id !== view.id) return;
      latest = next;
      if (!unsaved && !saving) take();
    },
    edit(next: Graph) {
      graph = next;
      unsaved = true;
      changed(graph);
    },
    /** Saves what is left; rejects with what the engine said. */
    flush(): Promise<void> {
      if (saving) return saving;
      return unsaved ? (saving = save()) : Promise.resolve();
    },
  };
}

export type Draft = ReturnType<typeof createDraft>;
