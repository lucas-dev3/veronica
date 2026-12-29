<!-- The drawing of a workflow: its steps and the arrows between them. The graph
     given is the truth; what is done on the board is asked back through `edit`. -->
<script lang="ts">
  import { Background, BackgroundVariant, SvelteFlow, type Connection, type NodeTypes } from "@xyflow/svelte";
  import "@xyflow/svelte/dist/base.css";
  import { setContext, untrack } from "svelte";
  import { CARD, type Card, type CardActions } from "../lib/card";
  import { icons } from "../lib/icons";
  import type { Graph, StepKind } from "../lib/protocol";
  import { addStep, arrange, branchNames, duplicate, kindNames, link, MAX_STEPS, place, refusal, remove, STEP_LIMIT, targets, toFlow, type FlowEdge, type FlowNode, type Link, type Standing } from "../lib/workflows";
  import Menu, { type Item } from "./Menu.svelte";
  import WorkflowNode from "./WorkflowNode.svelte";
  import WorkflowReveal from "./WorkflowReveal.svelte";

  let {
    graph,
    who,
    missing = [],
    states,
    selected,
    select,
    edit,
    warn,
    card,
  }: {
    graph: Graph;
    who: (path: string) => string;
    missing?: string[];
    /** How each step stands in a run. */
    states?: Record<string, Standing>;
    selected: string | null;
    select: (id: string | null) => void;
    /** Without it the board is only read. */
    edit?: (graph: Graph) => void;
    warn?: (why: string) => void;
    /** What the cards do; without it they are only read. */
    card?: CardActions;
  } = $props();

  let menu = $state.raw<{ x: number; y: number; label: string; items: Item[] } | null>(null);

  /** The steps to tie this one to, and those it is tied to. */
  function ties(id: string, button: HTMLElement) {
    const step = graph.nodes.find((n) => n.id === id);
    if (!step) return;
    const nameOf = (to: string) => {
      const node = graph.nodes.find((n) => n.id === to);
      return node ? node.name || kindNames[node.kind] : to;
    };
    const sides = step.kind === "condition" ? (["yes", "no"] as const) : [undefined];
    const items: Item[] = [
      ...sides.flatMap((side) =>
        targets(graph, id, side).map((n) => ({
          label: `${side ? `Ligar o ${branchNames[side]} a` : "Ligar a"} ${nameOf(n.id)}`,
          icon: icons.link,
          run: () => edit?.(link(graph, crypto.randomUUID(), { from: id, to: n.id, branch: side })),
        })),
      ),
      ...graph.edges
        .filter((e) => e.from === id)
        .map((e) => ({ label: `Desligar ${e.branch ? `o ${branchNames[e.branch]} ` : ""}de ${nameOf(e.to)}`, icon: icons.close, line: true, run: () => edit?.(remove(graph, [], [e.id])) })),
    ];
    const box = button.getBoundingClientRect();
    if (!items.length) return warn?.("não há outro passo para ligar");
    menu = { x: box.left, y: box.bottom + 4, label: `Ligações de ${nameOf(id)}`, items };
  }

  // The board is made anew for each workflow and run, so this is taken once.
  // Its values are read through, so the cards follow them.
  const given = untrack(() => card);
  if (given) {
    const actions = Object.defineProperties({} as Card, Object.getOwnPropertyDescriptors(given));
    Object.defineProperty(actions, "full", { get: () => graph.nodes.length >= MAX_STEPS });
    Object.assign(actions, {
      ties,
      duplicate: (id: string) => {
        const copy = crypto.randomUUID();
        edit?.(duplicate(graph, id, copy));
        select(copy);
      },
      remove: (id: string) => {
        if (id === selected) select(null);
        edit?.(remove(graph, [id]));
      },
    });
    setContext(CARD, actions);
  }

  const nodeTypes = { step: WorkflowNode } as unknown as NodeTypes;
  let nodes = $state.raw<FlowNode[]>([]);
  let edges = $state.raw<FlowEdge[]>([]);
  let board = $state<HTMLDivElement>();

  $effect(() => {
    const flow = toFlow(graph);
    // What the library measured and marked stays with each step.
    const before = untrack(() => new Map(nodes.map((n) => [n.id, n])));
    const marked = untrack(() => new Map(edges.map((e) => [e.id, e])));
    nodes = flow.nodes.map((n) => {
      const step = n.data.step;
      const data = { step, who: "agent" in step && step.agent ? who(step.agent) : "", missing: missing.includes(n.id), standing: states?.[n.id] };
      return { selected: n.id === untrack(() => selected), ...before.get(n.id), ...n, data };
    });
    edges = flow.edges.map((e) => ({ ...marked.get(e.id), ...e }));
  });

  // Chosen from outside, or let go: that one alone.
  $effect(() => {
    const id = selected;
    untrack(() => {
      const marked = nodes.filter((n) => (n as { selected?: boolean }).selected);
      if (marked.length <= 1 && (marked[0]?.id ?? null) === id) return;
      nodes = nodes.map((n) => ({ ...n, selected: n.id === id }));
    });
  });

  const arrow = (c: Connection): Link => ({ from: c.source, to: c.target, ...((c.sourceHandle === "yes" || c.sourceHandle === "no") && { branch: c.sourceHandle }) });

  function connect(connection: Connection) {
    edit?.(link(graph, crypto.randomUUID(), arrow(connection)));
    // The arrow comes back drawn from the graph.
    return false as const;
  }

  function add(kind: Exclude<StepKind, "trigger">) {
    const id = crypto.randomUUID();
    edit?.(addStep(graph, kind, id, selected ?? undefined));
    select(id);
  }

  const full = $derived(graph.nodes.length >= MAX_STEPS);

  let arranged = $state(0);
  function organize() {
    const heights = Object.fromEntries(nodes.flatMap((n) => {
      const measured = (n as { measured?: { height?: number } }).measured?.height;
      return measured ? [[n.id, measured]] : [];
    }));
    edit?.(arrange(graph, heights));
    arranged++;
  }
</script>

<div class="canvas" bind:this={board}>
  <SvelteFlow
    bind:nodes
    bind:edges
    {nodeTypes}
    fitView
    fitViewOptions={{ maxZoom: 1 }}
    minZoom={0.2}
    nodesDraggable={!!edit}
    nodesConnectable={!!edit}
    selectionKey={[]}
    multiSelectionKey={[]}
    deleteKey={edit ? ["Backspace", "Delete"] : []}
    isValidConnection={(c) => !refusal(graph, arrow(c as Connection))}
    onbeforeconnect={connect}
    onconnectstart={() => warn?.("")}
    onconnectend={(_, end) => {
      if (end.isValid || !end.toNode || !end.fromNode) return;
      const out = end.fromHandle?.type === "source";
      const [source, target] = out ? [end.fromNode, end.toNode] : [end.toNode, end.fromNode];
      const side = (out ? end.fromHandle : end.toHandle)?.id ?? null;
      warn?.(refusal(graph, arrow({ source: source.id, target: target.id, sourceHandle: side, targetHandle: null })));
    }}
    onnodeschange={(changes) => {
      // Chosen or let go by click or keyboard.
      const picks = changes.getByType("select");
      const on = picks.find((c) => c.selected);
      if (on) select(on.id);
      else if (picks.some((c) => c.id === selected)) select(null);
      // Dropped by the hand, or moved by the arrows of the keyboard.
      const moved = changes.getByType("position").flatMap((c) => (!c.dragging && c.position ? [{ id: c.id, position: c.position }] : []));
      if (moved.length && edit) edit(place(graph, moved));
    }}
    ondelete={(gone) => {
      if (gone.nodes.some((n) => n.id === selected)) select(null);
      edit?.(remove(graph, gone.nodes.map((n) => n.id), gone.edges.map((e) => e.id)));
    }}
  >
    <Background variant={BackgroundVariant.Dots} gap={20} size={1.5} />
    {#if board}<WorkflowReveal id={selected} {board} {arranged} />{/if}
  </SvelteFlow>
  {#if menu}<Menu {...menu} close={() => (menu = null)} />{/if}
  {#if edit}
    <div class="add" role="toolbar" aria-label="Adicionar passo">
      <button class="pill" title="Dispor os passos na ordem do fluxo" disabled={graph.nodes.length < 2} onclick={organize}>Organizar</button>
      <span class="split" aria-hidden="true"></span>
      {#each ["agent", "condition", "approval"] as const as kind (kind)}
        <button class="pill" disabled={full} onclick={() => add(kind)}>+ {kindNames[kind]}</button>
      {/each}
      {#if full}<span class="muted" role="status">{STEP_LIMIT}</span>{/if}
    </div>
  {/if}
</div>

<style>
  .canvas { flex: 1; min-width: 0; min-height: 0; position: relative; }
  .canvas :global(.svelte-flow) {
    --xy-edge-stroke: light-dark(#8a8c94, #6a6c74);
    --xy-edge-stroke-selected: var(--accent);
    --xy-connectionline-stroke: var(--accent);
    --xy-attribution-background-color: transparent;
    --xy-background-pattern-color: light-dark(#c9cbd2, #2e3037);
    --xy-background-color: transparent;
    background: var(--canvas);
  }
  .canvas :global(.svelte-flow__handle) { width: 11px; height: 11px; border: 2px solid var(--canvas); border-radius: 50%; background: var(--muted); }
  .canvas :global(.svelte-flow__handle:hover) { background: var(--accent); }
  .canvas :global(.svelte-flow__edge-label) { padding: 1px 6px; border-radius: 6px; background: var(--raised); color: var(--text); font-size: 11px; }
  .canvas :global(.svelte-flow__node:focus-visible) { border-radius: 12px; outline: 2px solid var(--accent); outline-offset: 2px; }
  .add { position: absolute; top: 10px; left: 12px; z-index: 5; display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: 13px; }
  .split { width: 1px; height: 18px; margin: 0 4px; background: var(--line); }
  .add .pill { background: var(--canvas); }
  .add .pill:hover:not(:disabled) { background: var(--raised); }
</style>
