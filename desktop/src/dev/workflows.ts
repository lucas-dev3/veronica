// The workflows of the canned engine: enough of the rules to see the screen
// answer and refuse. `#sem-workflows` starts with none. Development only.
import type { Graph, RunState, RunStep, RunView, StepState, WorkflowView } from "../lib/protocol";

type Kept = { id: string; name: string; revision: number; graph: Graph; paused: boolean; halted: string; runs: RunView[] };

export function workflows(say: (m: object) => void) {
  let made = 10;
  const id = (kind: string) => `${kind}${++made}`;
  const cronOf = (g: Graph) => g.nodes.find((n) => n.kind === "trigger")?.cron ?? "";
  const nextDue = (w: Kept) => {
    if (w.paused || !cronOf(w.graph)) return null;
    const at = new Date(Date.now() + 86_400_000);
    at.setHours(9, 0, 0, 0);
    return at.toISOString();
  };

  const report: Graph = {
    nodes: [
      { id: "trigger", name: "Início", x: 0, y: 60, kind: "trigger", cron: "0 9 * * 1" },
      { id: "n1", name: "Resumir a semana", x: 280, y: 60, kind: "agent", agent: "empresa/analista", task: "Resuma as vendas da semana por canal." },
      { id: "n2", name: "Caiu muito?", x: 560, y: 60, kind: "condition", agent: "empresa/revisor", rule: "Algum canal caiu mais de 10%." },
      { id: "n3", name: "Posso enviar?", x: 840, y: -10, kind: "approval", question: "Envio o relatório para a diretoria?" },
      { id: "n4", name: "Escrever o relatório", x: 1120, y: -10, kind: "agent", agent: "empresa/redator", task: "Escreva o relatório para a diretoria." },
      { id: "n5", name: "Anotar", x: 840, y: 150, kind: "agent", agent: "", task: "" },
    ],
    edges: [
      { id: "e1", from: "trigger", to: "n1" },
      { id: "e2", from: "n1", to: "n2" },
      { id: "e3", from: "n2", to: "n3", branch: "yes" },
      { id: "e4", from: "n3", to: "n4" },
      { id: "e5", from: "n2", to: "n5", branch: "no" },
    ],
  };

  const kept: Kept[] = [];
  if (location.hash !== "#sem-workflows") {
    kept.push(
      { id: "w1", name: "Relatório semanal", revision: 3, graph: report, paused: false, halted: "", runs: [] },
      { id: "w2", name: "Triagem de pedidos", revision: 1, graph: { nodes: [report.nodes[0]], edges: [] }, paused: true, halted: "pausado depois de 10 execuções falhas seguidas", runs: [] },
    );
  }
  // Runs in each of the states the screen tells apart.
  const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  const step = (node: string, state: StepState, over: Partial<RunStep> = {}): RunStep => ({ node, agent: "", state, input: "", output: "", error: "", careful: false, ...over });
  const run = (w: Kept, state: RunState, steps: RunStep[], over: Partial<RunView> = {}) => {
    const made: RunView = {
      type: "workflowRun", id: id("r"), workflow: w.id, number: w.runs.length + 1, source: "manual", state, error: "",
      started: ago(30), ended: state === "running" ? null : ago(20), graph: structuredClone(w.graph), steps, ...over,
    };
    w.runs.unshift(made);
    return made;
  };
  const sales = "Loja online: R$ 48 mil (+12%)\nLoja física: R$ 31 mil (-14%)\nRevenda: R$ 9 mil (+2%)";
  const trigger = step("trigger", "done", { output: "28/12/2026 09:00" });
  const summed = step("n1", "done", { agent: "empresa/analista", input: trigger.output, output: sales });
  const judged = step("n2", "done", { input: sales, output: "sim" });
  if (kept.length) {
    const [report] = kept;
    run(report, "done", [trigger, summed, judged, step("n5", "skipped"), step("n3", "done", { input: sales, output: sales }), step("n4", "done", { agent: "empresa/redator", input: sales, output: "Relatório enviado." })], { source: "schedule" });
    run(report, "failed", [trigger, step("n1", "failed", { agent: "empresa/analista", input: trigger.output, error: "a conta do provedor não está logada" })], { error: 'passo "Resumir a semana": a conta do provedor não está logada' });
    run(report, "skipped", [], { source: "schedule", error: "havia uma execução aberta" });
    run(report, "running", [trigger, summed, judged, step("n5", "skipped"), step("n3", "approval", { input: sales })], { waiting: true });
    const daily: Kept = { id: "w3", name: "Resumo diário", revision: 1, graph: structuredClone(report.graph), paused: false, halted: "", runs: [] };
    daily.graph.nodes[0] = { ...report.graph.nodes[0], kind: "trigger", cron: "" };
    run(daily, "running", [trigger, step("n1", "running", { agent: "empresa/analista", input: trigger.output })]);
    kept.push(daily);
  }
  let open = "";
  let watched = "";

  const reached = (g: Graph) => {
    const found = new Set<string>();
    const next = ["trigger"];
    while (next.length) {
      const at = next.pop()!;
      if (found.has(at)) continue;
      found.add(at);
      next.push(...g.edges.filter((e) => e.from === at).map((e) => e.to));
    }
    return found;
  };
  const missing = (g: Graph) => {
    const on = reached(g);
    return g.nodes.filter((n) => n.kind !== "trigger" && on.has(n.id) && Object.values(n).some((v) => v === "")).map((n) => n.id);
  };

  const push = () => {
    say({
      type: "workflows",
      workflows: kept.map((w) => {
        const going = w.runs.find((r) => r.state === "running");
        return { id: w.id, name: w.name, cron: cronOf(w.graph), paused: w.paused, halted: w.halted, nextDue: nextDue(w), ...(going && { run: { id: going.id, waiting: !!going.waiting } }) };
      }),
    });
    const seen = kept.flatMap((w) => w.runs).find((r) => r.id === watched);
    if (seen) say(structuredClone(seen));
    const w = kept.find((x) => x.id === open);
    if (!w) return;
    const view: WorkflowView = { type: "workflow", id: w.id, name: w.name, revision: w.revision, graph: structuredClone(w.graph) };
    const due = nextDue(w);
    if (due) view.nextDue = due;
    const lacking = missing(w.graph);
    if (lacking.length) view.missing = lacking;
    if (w.runs.length) view.runs = w.runs.map(({ type, workflow, graph, steps, ...r }) => r);
    say(view);
  };

  const refuse = (message: string): never => {
    throw new Error(message);
  };
  const find = (wanted: string) => kept.find((w) => w.id === wanted) ?? refuse("o workflow não existe mais");

  // The rules of the engine the screen can run into.
  function check(g: Graph) {
    if (g.nodes.length > 30) refuse("um workflow tem no máximo 30 passos");
    const cron = cronOf(g);
    if (!cron) return;
    const fields = cron.trim().split(/\s+/);
    if (fields.length !== 5) refuse(`o horário precisa de 5 campos (minuto, hora, dia do mês, mês e dia da semana) e veio com ${fields.length}`);
    const every = fields[0] === "*" ? 1 : Number(fields[0].match(/^\*\/(\d+)$/)?.[1] ?? 60);
    if (every < 15) refuse("o horário dispara com menos de 15 minutos de intervalo");
  }

  function handle(method: string, p: any): unknown {
    if (method === "workflow.create") {
      const made = { id: id("w"), name: p.name.trim() || refuse("o nome do workflow está vazio"), revision: 1, graph: { nodes: [{ id: "trigger", name: "Início", x: 0, y: 0, kind: "trigger" as const, cron: "" }], edges: [] }, paused: false, halted: "", runs: [] };
      kept.push(made);
      return { id: made.id };
    }
    if (method === "workflow.close") {
      open = watched = "";
      return;
    }
    if (method === "workflow.run.close") {
      watched = "";
      return;
    }
    if (["workflow.run.open", "workflow.stop", "workflow.decide"].includes(method)) return onRun(method, p);
    const w = find(p.id);
    if (method === "workflow.open") open = w.id;
    else if (method === "workflow.rename") w.name = p.name.trim() || refuse("o nome do workflow está vazio");
    else if (method === "workflow.delete") kept.splice(kept.indexOf(w), 1);
    else if (method === "workflow.pause") {
      w.paused = p.paused;
      if (!p.paused) w.halted = "";
    } else if (method === "workflow.save") {
      if (p.revision !== w.revision) refuse("o workflow foi gravado depois que você o abriu; o desenho foi recarregado");
      check(p.graph);
      w.graph = structuredClone(p.graph);
      return { revision: ++w.revision };
    } else if (method === "workflow.runStep") {
      if (w.runs.some((r) => r.state === "running")) refuse("o workflow já tem uma execução aberta");
      const node = w.graph.nodes.find((n) => n.id === p.node) ?? refuse("o passo não existe mais");
      if (missing({ nodes: w.graph.nodes, edges: [{ id: "step", from: "trigger", to: node.id }] }).includes(node.id)) refuse(`falta preencher o passo ${node.name}`);
      const only = { nodes: [w.graph.nodes[0], node], edges: [{ id: "step", from: "trigger", to: node.id }] };
      const steps = [step("trigger", "done"), step(node.id, node.kind === "approval" ? "approval" : "running", { agent: node.kind === "agent" ? node.agent : "" })];
      return { run: run(w, "running", steps, { source: "step", graph: structuredClone(only), started: new Date().toISOString(), waiting: node.kind === "approval" }).id };
    } else if (method === "workflow.run") {
      if (w.runs.some((r) => r.state === "running")) refuse("o workflow já tem uma execução aberta");
      const lacks = missing(w.graph).map((n) => w.graph.nodes.find((x) => x.id === n)!.name);
      if (lacks.length) refuse(`${w.name}: falta preencher os passos ${lacks.join(", ")}`);
      const first = w.graph.edges.find((e) => e.from === "trigger");
      const node = w.graph.nodes.find((n) => n.id === first?.to);
      const steps = [step("trigger", "done"), ...(node?.kind === "agent" ? [step(node.id, "running", { agent: node.agent })] : [])];
      return { run: run(w, "running", steps, { started: new Date().toISOString() }).id };
    } else refuse(`método desconhecido: ${method}`);
  }

  function onRun(method: string, p: any) {
    const found = kept.flatMap((w) => w.runs).find((r) => r.id === p.run) ?? refuse("a execução não existe mais");
    const end = (state: RunState) => Object.assign(found, { state, ended: new Date().toISOString(), waiting: false });
    if (method === "workflow.run.open") watched = found.id;
    else if (method === "workflow.stop") {
      if (found.state !== "running") refuse("a execução já terminou");
      for (const s of found.steps) if (s.state === "running" || s.state === "approval") s.state = "stopped";
      end("stopped");
    } else {
      const waiting = found.steps.find((s) => s.node === p.node && s.state === "approval") ?? refuse("esse passo já não espera uma decisão");
      Object.assign(waiting, p.approve ? { state: "done", output: waiting.input } : { state: "stopped", error: "rejeitado por você" });
      if (!p.approve) return void end("stopped");
      found.waiting = false;
      found.steps.push(step("n4", "running", { agent: "empresa/redator", input: waiting.input }));
    }
  }

  return {
    start: () => void (kept.length && push()),
    /** True when the request is one of the workflows. */
    send(r: { id: number; method: string; params?: any }) {
      if (!r.method.startsWith("workflow.")) return false;
      try {
        const result = handle(r.method, r.params ?? {});
        push();
        say({ type: "response", id: r.id, result });
      } catch (e) {
        push();
        say({ type: "response", id: r.id, error: { message: (e as Error).message } });
      }
      return true;
    },
  };
}
