<!-- The workflows: the list, and the one chosen on its board of steps. -->
<script lang="ts">
  import { onDestroy, untrack } from "svelte";
  import type { CardActions } from "../lib/card";
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import { displayName, lastName } from "../lib/view";
  import type { Agent, Graph, RunView, WorkflowSummary, WorkflowView } from "../lib/protocol";
  import { change, createDraft, MAX_NAME, runSteps, summaryLine, when, type Draft } from "../lib/workflows";
  import Confirm from "./Confirm.svelte";
  import Menu, { type Item } from "./Menu.svelte";
  import NameDialog from "./NameDialog.svelte";
  import RunsPanel from "./RunsPanel.svelte";
  import WorkflowCanvas from "./WorkflowCanvas.svelte";

  let {
    workflows,
    workflow,
    run,
    agents,
    client,
    closed,
    runClosed,
  }: {
    workflows: WorkflowSummary[];
    /** What the engine sends of the open one. */
    workflow: WorkflowView | null;
    run: RunView | null;
    agents: Agent[];
    client: Client;
    /** The section left the screen: what it showed gets old. */
    closed: () => void;
    runClosed: () => void;
  } = $props();

  const LAST = "workflows.last";
  let wanted = $state(localStorage.getItem(LAST) ?? "");
  const current = $derived(workflows.find((w) => w.id === wanted) ?? workflows[0]);
  const currentId = $derived(current?.id);
  const shownId = $derived(workflow?.id);
  const shown = $derived(shownId === currentId ? workflow : null);

  let notice = $state("");
  async function call(method: string, params: object) {
    notice = "";
    try {
      await client.call(method, params);
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  // Also after the engine restarts: it forgets which one was open. Asked once
  // even with a view at hand: a save sent on the way out can leave one behind
  // that the engine no longer keeps up to date.
  let asked = "";
  $effect(() => {
    const id = currentId;
    if (!id || (shownId === id && asked === id)) return;
    asked = id;
    localStorage.setItem(LAST, id);
    untrack(() => call("workflow.open", { id }));
  });

  // The drawing being edited: what the engine sends never takes its place
  // while there is something to save.
  let draft: Draft | null = null;
  let graph = $state.raw<Graph | null>(null);
  let selected = $state<string | null>(null);
  let waiting: ReturnType<typeof setTimeout>;

  function save() {
    clearTimeout(waiting);
    const saving = draft?.flush() ?? Promise.resolve();
    return saving.then(
      () => true,
      (e: Error) => ((notice = e.message), false),
    );
  }

  /** `now` for what is done at once; typing waits for a pause. */
  function edit(next: Graph, now = true) {
    notice = "";
    draft?.edit(next);
    clearTimeout(waiting);
    if (now) void save();
    else waiting = setTimeout(save, 600);
  }

  /** The schedule is saved at once, after what else was typed: the engine may
   *  refuse it, and the rest is not lost with it. */
  async function schedule(cron: string) {
    const mine = draft;
    const trigger = mine?.graph.nodes.find((n) => n.kind === "trigger");
    // Another workflow may have been chosen while it was saving.
    if (!mine || !trigger || !(await save()) || draft !== mine) return;
    edit(change(mine.graph, trigger.id, { cron }));
  }

  // The runs beside the board, and the one of them drawn on it.
  let showingRuns = $state(false);
  let openRun = $state<string | null>(null);
  let openStep = $state<string | null>(null);
  const following = $derived(openRun && run?.id === openRun ? run : null);

  // Also after the engine restarts: it forgets which run was open.
  $effect(() => {
    const id = openRun;
    if (!id || following) return;
    untrack(() => call("workflow.run.open", { run: id }));
  });

  function watch(id: string) {
    notice = "";
    openStep = null;
    selected = null;
    showingRuns = true;
    openRun = id;
  }

  function leaveRun() {
    if (!openRun) return;
    openRun = openStep = null;
    client.call("workflow.run.close").catch(() => {});
    runClosed();
  }

  function seeRuns(on: boolean) {
    if (on) {
      void save();
      selected = null;
    } else leaveRun();
    showingRuns = on;
  }

  /** What is on the board is what runs: it is saved first. */
  async function start(id: string, node?: string) {
    if (!(await save())) return;
    notice = "";
    try {
      watch((await client.call<{ run: string }>(node ? "workflow.runStep" : "workflow.run", { id, node })).run);
      openStep = node ?? null;
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  const card: CardActions = {
    get agents() {
      return agents;
    },
    get busy() {
      return !!current?.run;
    },
    get nextDue() {
      return shown?.nextDue;
    },
    get paused() {
      return !!current?.paused;
    },
    edit: (id, fields) => edit(change(graph!, id, fields), false),
    commit: () => void save(),
    schedule: (cron) => void schedule(cron),
    runAll: () => void start(currentId!),
    runStep: (id) => void start(currentId!, id),
  };

  function open(view: WorkflowView) {
    const made: Draft = createDraft(
      view,
      async (revision, graph) => (await client.call<{ revision: number }>("workflow.save", { id: view.id, revision, graph })).revision,
      (next) => draft === made && (graph = next),
    );
    return made;
  }

  $effect(() => {
    const view = shown;
    untrack(() => {
      if (view && view.id === draft?.id) return draft.receive(view);
      // Another one, or none: what was typed is saved before letting go.
      void save();
      draft = view && open(view);
      graph = draft?.graph ?? null;
      selected = null;
      seeRuns(false);
    });
  });

  onDestroy(() => {
    void save();
    client.call("workflow.close").catch(() => {});
    closed();
  });

  function choose(id: string) {
    void save();
    notice = "";
    wanted = id;
    localStorage.setItem(LAST, id);
  }

  const who = (path: string) => displayName(lastName(path));

  let naming = $state.raw<{ title: string; value?: string; action: string; max: number; save: (name: string) => Promise<unknown> } | null>(null);
  let asking = $state.raw<{ title: string; text: string; action: string; run: () => void } | null>(null);
  let menu = $state.raw<{ x: number; y: number; label: string; items: Item[] } | null>(null);

  const create = () =>
    (naming = {
      title: "Novo workflow",
      action: "Criar",
      max: MAX_NAME,
      save: async (name) => choose((await client.call<{ id: string }>("workflow.create", { name })).id),
    });

  const pause = (w: WorkflowSummary, paused: boolean) => call("workflow.pause", { id: w.id, paused });

  function actions(w: WorkflowSummary): Item[] {
    const { id, name } = w;
    return [
      { label: "Renomear workflow", icon: icons.edit, run: () => (naming = { title: "Renomear workflow", value: name, action: "Salvar", max: MAX_NAME, save: (name) => client.call("workflow.rename", { id, name }) }) },
      ...(w.cron ? [{ label: w.paused ? "Ligar o horário" : "Pausar o horário", icon: icons.check, run: () => pause(w, !w.paused) }] : []),
      {
        label: "Apagar workflow",
        icon: icons.trash,
        line: true,
        danger: true,
        run: () =>
          (asking = {
            title: `Apagar ${name}?`,
            text: `O desenho e o histórico de execuções são apagados.${w.run ? " A execução aberta é parada." : ""} Não há como desfazer.`,
            action: "Apagar",
            run: () => call("workflow.delete", { id }),
          }),
      },
    ];
  }

  /** A menu under the button that opened it. */
  function under(event: MouseEvent, label: string, items: Item[]) {
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    menu = { x: box.left, y: box.bottom + 4, label, items };
  }
</script>

{#if menu}<Menu {...menu} close={() => (menu = null)} />{/if}
{#if naming}<NameDialog {...naming} close={() => (naming = null)} />{/if}
{#if asking}<Confirm {...asking} close={() => (asking = null)} />{/if}

<section class="flows" aria-label="Workflows">
  {#if !current}
    <div class="empty">
      <h1>Nenhum workflow ainda</h1>
      <p class="muted">Um workflow liga passos por setas: o que um agente responde segue para o próximo. Ele roda quando você mandar ou no horário.</p>
      <button class="primary" onclick={create}>Criar o primeiro workflow</button>
    </div>
  {:else}
    <aside>
      <header>
        <h2>Workflows</h2>
        <button class="pill" onclick={create}>Novo</button>
      </header>
      <ul>
        {#each workflows as w (w.id)}
          <li>
            <button aria-current={w.id === current.id ? "true" : undefined} onclick={() => choose(w.id)}>
              <b>{w.name}</b>
              <span class={["line", w.run?.waiting || w.halted ? "warn" : ""]}>{summaryLine(w)}</span>
            </button>
          </li>
        {/each}
      </ul>
    </aside>
    <div class="open">
      <header class="chat-head">
        <b>{current.name}</b>
        <button class="act" aria-label="Ações do workflow" title="Ações do workflow" aria-haspopup="menu" onclick={(e) => under(e, `Ações de ${current.name}`, actions(current))}>
          <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={icons.dots} /></svg>
        </button>
        <span class="spacer"></span>
        {#if current.cron}
          {#if current.nextDue}<span class="muted due">próximo: {when(current.nextDue)}</span>{/if}
          <label class="switch">Horário <input type="checkbox" role="switch" checked={!current.paused} onchange={(e) => pause(current, !e.currentTarget.checked)} /></label>
        {/if}
        <button class="pill" aria-pressed={showingRuns} onclick={() => seeRuns(!showingRuns)}>Execuções</button>
        {#if current.run}
          {#if current.run.waiting}<button class="pill waiting" onclick={() => watch(current.run!.id)}>Esperando você</button>{/if}
          <button class="pill" onclick={() => call("workflow.stop", { run: current.run!.id })}>Parar</button>
        {:else}
          <button class="primary" disabled={!shown} onclick={() => start(current.id)}>Rodar</button>
        {/if}
      </header>
      {#if notice}<p class="notice error" role="alert">{notice}</p>{/if}
      {#if current.halted}
        <p class="notice halted" role="status"><span>{current.halted}</span><button class="pill" onclick={() => pause(current, false)}>Retomar</button></p>
      {/if}
      <div class="stage">
        {#if shown && graph}
          {#if following}
            {#key following.id}
              <WorkflowCanvas graph={following.graph} {who} states={runSteps(following)} selected={openStep} select={(id) => (openStep = id)} />
            {/key}
          {:else}
            {#key shown.id}
              <WorkflowCanvas
                {graph}
                missing={shown.missing}
                {who}
                {selected}
                select={(id) => {
                  if (id) seeRuns(false);
                  selected = id;
                }}
                {edit}
                {card}
                warn={(why) => (notice = why)}
              />
            {/key}
          {/if}
          {#if showingRuns}
            <RunsPanel
              runs={shown.runs ?? []}
              run={following}
              opening={openRun}
              selected={openStep}
              {who}
              select={(id) => (openStep = id)}
              open={watch}
              back={leaveRun}
              stop={(run) => call("workflow.stop", { run })}
              decide={(run, node, approve) => call("workflow.decide", { run, node, approve })}
              close={() => seeRuns(false)}
            />
          {/if}
        {/if}
      </div>
    </div>
  {/if}
</section>

<style>
  .flows { display: flex; flex: 1; min-width: 0; min-height: 0; }
  .empty { max-width: 460px; margin: auto; padding: 24px; text-align: center; }
  .empty h1 { font-size: 20px; font-weight: 600; margin: 0 0 8px; }
  .empty p { margin: 0 0 20px; }
  aside { display: flex; flex-direction: column; flex: none; width: var(--side, 280px); border-right: 1px solid var(--line); background: var(--panel); }
  aside header { display: flex; align-items: center; justify-content: space-between; flex: none; height: 58px; padding: 0 12px 0 16px; }
  h2 { margin: 0; font-size: 16px; font-weight: 650; }
  ul { flex: 1; min-height: 0; overflow-y: auto; margin: 0; padding: 8px; list-style: none; }
  li button { display: block; width: 100%; padding: 8px 10px; border: 0; border-radius: 10px; background: none; text-align: left; }
  li button:hover { background: var(--raised); }
  li button[aria-current] { background: var(--active); }
  li b, li .line { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  li b { font-weight: 600; }
  .line { color: var(--muted); font-size: 12px; }
  .line.warn { color: var(--warn); }
  .open { display: flex; flex-direction: column; flex: 1; min-width: 0; container-type: inline-size; }
  /* In a narrow window the buttons go to a second line rather than out of it. */
  .chat-head { flex-wrap: wrap; height: auto; min-height: 58px; padding-block: 8px; row-gap: 6px; }
  .chat-head > b { max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
  @container (max-width: 700px) {
    .due { display: none; }
  }
  .due { font-size: 13px; white-space: nowrap; }
  .waiting { border-color: var(--warn); color: var(--warn); white-space: nowrap; }
  .pill[aria-pressed="true"] { background: var(--active); }
  .switch { display: flex; align-items: center; gap: 8px; font-size: 13px; }
  .notice { margin: 0; padding: 10px 24px; border-bottom: 1px solid var(--line); white-space: pre-line; }
  .halted { display: flex; align-items: center; justify-content: space-between; gap: 12px; color: var(--warn); }
  .stage { display: flex; flex: 1; min-height: 0; }
</style>
