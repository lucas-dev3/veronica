<!-- The runs of a workflow, and the one open: how each step stands, what came
     in and went out of it, and what waits for the user. -->
<script lang="ts">
  import type { RunStep, RunSummary, RunView } from "../lib/protocol";
  import { kindNames, runStanding, standing, when } from "../lib/workflows";
  import Icon from "./Icon.svelte";

  let {
    runs,
    run,
    opening,
    selected,
    who,
    select,
    open,
    back,
    stop,
    decide,
    close,
  }: {
    /** Newest first. */
    runs: RunSummary[];
    /** The open one. */
    run: RunView | null;
    /** The one asked for, until the engine sends it. */
    opening: string | null;
    /** The step shown whole. */
    selected: string | null;
    who: (path: string) => string;
    select: (node: string | null) => void;
    open: (run: string) => void;
    back: () => void;
    stop: (run: string) => unknown;
    decide: (run: string, node: string, approve: boolean) => Promise<unknown>;
    close: () => void;
  } = $props();

  const sources = { manual: "à mão", schedule: "no horário", step: "teste de um passo" };

  const node = (step: RunStep) => run!.graph.nodes.find((n) => n.id === step.node);
  const nameOf = (step: RunStep) => {
    const found = node(step);
    return found ? found.name || kindNames[found.kind] : step.node;
  };
  const approvals = $derived(run?.steps.filter((s) => s.state === "approval") ?? []);

  let deciding = $state(false);
  async function answer(step: string, approve: boolean) {
    deciding = true;
    await decide(run!.id, step, approve);
    deciding = false;
  }

  function keys(event: KeyboardEvent) {
    if (event.key !== "Escape") return;
    event.preventDefault();
    if (run) back();
    else close();
  }
</script>

{#snippet said(title: string, text: string)}
  {#if text}
    <h4>{title}</h4>
    <pre>{text}</pre>
  {/if}
{/snippet}

<!-- svelte-ignore a11y_no_noninteractive_element_interactions (Escape of whatever has the focus inside) -->
<aside aria-label="Execuções" onkeydown={keys}>
  <header>
    {#if run}
      <button class="act" aria-label="Todas as execuções" title="Todas as execuções" onclick={back}><Icon name="back" size={16} /></button>
      <b>Execução {run.number}</b>
    {:else}
      <b>Execuções</b>
    {/if}
    <span class="spacer"></span>
    <button class="act" aria-label="Fechar o painel" title="Fechar" onclick={close}><Icon name="close" size={16} /></button>
  </header>
  <div class="body">
    {#if run}
      <p class="head">
        <span class={["tag", runStanding(run).tone]} role="status">{runStanding(run).label}</span>
        <span class="muted">{sources[run.source]}, {when(run.started)}{run.ended ? ` até ${when(run.ended)}` : ""}</span>
      </p>
      {#if run.error}<p class="error">{run.error}</p>{/if}
      {#if run.state === "running"}<button class="pill start" onclick={() => stop(run!.id)}>Parar</button>{/if}

      {#each approvals as step (step.node)}
        {const asked = $derived(node(step))}
        <div class="permit" role="group" aria-label="Aprovação de {nameOf(step)}">
          <b>{asked?.kind === "approval" ? asked.question : nameOf(step)}</b>
          {#if step.input}<pre>{step.input}</pre>{/if}
          <div class="buttons">
            <button class="primary" disabled={deciding} onclick={() => answer(step.node, true)}>Aprovar</button>
            <button class="pill" disabled={deciding} onclick={() => answer(step.node, false)}>Rejeitar</button>
          </div>
        </div>
      {/each}

      <ol>
        {#each run.steps as step (step.node)}
          {const stands = $derived(standing(step))}
          <li>
            <button class="row" aria-expanded={selected === step.node} onclick={() => select(selected === step.node ? null : step.node)}>
              <span class="name">{nameOf(step)}</span>
              <span class={["tag", stands.tone]}>{stands.label}</span>
            </button>
            {#if selected === step.node}
              <div class="whole">
                {#if step.agent}<p class="muted">Agente: {who(step.agent)}</p>{/if}
                {#if step.state === "running" && step.waiting}<p class="warn">O agente espera você responder na conversa dele.</p>{/if}
                {@render said("Entrada", step.input)}
                {@render said("Saída", step.output)}
                {#if step.error}<h4>Motivo</h4><p class="error">{step.error}</p>{/if}
                {#if !step.input && !step.output && !step.error}<p class="muted">Nada entrou nem saiu deste passo.</p>{/if}
              </div>
            {/if}
          </li>
        {/each}
      </ol>
    {:else if opening}
      <p class="muted">Abrindo…</p>
    {:else if !runs.length}
      <p class="muted">Nenhuma execução ainda. Use "Rodar" para a primeira.</p>
    {:else}
      <ol>
        {#each runs as r (r.id)}
          <li>
            <button class="row" onclick={() => open(r.id)}>
              <span class="name">Execução {r.number} <span class="muted">{sources[r.source]}, {when(r.started)}</span></span>
              <span class={["tag", runStanding(r).tone]}>{runStanding(r).label}</span>
            </button>
            {#if r.error}<p class="why muted">{r.error}</p>{/if}
          </li>
        {/each}
      </ol>
    {/if}
  </div>
</aside>

<style>
  aside { display: flex; flex-direction: column; flex: none; width: 340px; min-height: 0; border-left: 1px solid var(--line); background: var(--canvas); }
  header { display: flex; align-items: center; gap: 8px; flex: none; padding: 10px 10px 10px 16px; border-bottom: 1px solid var(--line); }
  .act { width: 28px; height: 28px; flex: none; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .act:hover { background: var(--active); color: var(--text); }
  .body { display: flex; flex-direction: column; gap: 10px; min-height: 0; overflow-y: auto; padding: 14px 12px 20px; }
  p { margin: 0; font-size: 13px; }
  .head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .start { align-self: flex-start; }
  ol { margin: 0; padding: 0; list-style: none; }
  li { border-bottom: 1px solid var(--line); }
  li:last-child { border-bottom: 0; }
  .row { display: flex; align-items: center; justify-content: space-between; gap: 8px; width: 100%; padding: 9px 6px; border: 0; border-radius: 8px; background: none; text-align: left; }
  .row:hover { background: var(--raised); }
  .name { min-width: 0; overflow-wrap: anywhere; font-weight: 600; }
  .name .muted { display: block; font-size: 12px; font-weight: 400; }
  .why { padding: 0 6px 8px; font-size: 12px; overflow-wrap: anywhere; }
  .tag { --tone: var(--muted); flex: none; padding: 1px 8px; border: 1px solid color-mix(in srgb, var(--tone) 50%, transparent); border-radius: 10px; color: var(--tone); font-size: 11.5px; font-weight: 600; white-space: nowrap; }
  .tag.approval { --tone: var(--warn); }
  .tag.running { --tone: var(--accent); }
  .tag.done { --tone: var(--ok); }
  .tag.failed { --tone: var(--danger); }
  .whole { display: flex; flex-direction: column; gap: 6px; padding: 0 6px 12px; }
  h4 { margin: 4px 0 0; font-size: 12px; color: var(--muted); }
  pre { flex: none; max-height: 220px; overflow: auto; margin: 0; padding: 8px 10px; border-radius: 8px; background: var(--raised); font: inherit; font-size: 13px; white-space: pre-wrap; overflow-wrap: anywhere; }
  .warn { color: var(--warn); }
  .permit { display: flex; flex-direction: column; flex: none; gap: 8px; padding: 12px; border: 1px solid var(--warn); border-radius: 12px; }
  .permit b { overflow-wrap: anywhere; }
  .buttons { display: flex; flex-wrap: wrap; gap: 8px; }
</style>
