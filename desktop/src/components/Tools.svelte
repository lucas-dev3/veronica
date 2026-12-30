<!-- What an agent did between two things it said: one quiet line that counts
     what was done, closed, and opens on the history of the steps: what ran,
     when and for how long, each opening on what it gave back. -->
<script lang="ts">
  import { prefs } from "../lib/prefs.svelte";
  import type { Entry } from "../lib/protocol";
  import { traceOpen } from "../lib/trace";
  import { stepTime, took, toolSteps, toolsSummary, type Step } from "../lib/view";
  import Icon from "./Icon.svelte";

  let { items, live = false }: { items: Entry[]; live?: boolean } = $props();
  // Closed by the person during the work: it stays so until the turn ends.
  let closed = $state(false);
  $effect(() => {
    if (!live) closed = false;
  });
  const open = $derived(traceOpen(live, prefs.openSteps, closed));
  const steps = $derived(toolSteps(items));
  const s = $derived(toolsSummary(items));
  const has = (step: Step) => !!(step.full || step.result || step.error);
  // The mark of the line: a small grid of dots, some lit.
  const dots = [0.25, 0.25, 1, 0.25, 1, 0.55, 0.55, 0.25, 1];
</script>

{#snippet chevron()}<span class="chevron"><Icon name="chevron" size={14} /></span>{/snippet}

{#snippet told(step: Step, opens: boolean)}
  <span class={["node", step.error && "failed"]}><Icon name={step.icon} size={13} /></span>
  <span class="title">{step.note || step.action}</span>
  {#if step.note || step.target}
    <span class="detail" title={step.hint}>{step.note ? [step.action, step.target].filter(Boolean).join(" · ") : step.target}</span>
  {/if}
  {#if opens}{@render chevron()}{/if}
  {#if step.at}
    <span class="when">
      <time datetime={step.at} title={new Date(step.at).toLocaleString("pt-BR")}>{stepTime(step.at)}</time>
      {#if step.end}<span class="took" title="Tempo de execução">{took(step.at, step.end)}</span>{/if}
    </span>
  {/if}
{/snippet}

<details class="trace" {open} ontoggle={(e) => live && !e.currentTarget.open && (closed = true)}>
  <summary class="row head" title={s.title}>
    <svg class="mark" width="14" height="14" viewBox="0 0 14 14" fill="currentColor" aria-hidden="true">
      {#each dots as lit, i}<rect x={(i % 3) * 5} y={Math.floor(i / 3) * 5} width="4" height="4" rx="0.5" opacity={lit} />{/each}
    </svg>
    <span class="title">{s.title}</span>
    {#if s.failures}<span class="count">{s.failures === 1 ? "1 falha" : `${s.failures} falhas`}</span>{/if}
    {@render chevron()}
  </summary>
  <ol>
    {#each steps as step}
      <li>
        {#if has(step)}
          <details>
            <summary class="row">{@render told(step, true)}</summary>
            <div class="output">
              {#if step.full}<pre>{step.full}</pre>{/if}
              {#if step.error}<pre class="error">{step.error}</pre>{/if}
              {#if step.result}<pre>{step.result}</pre>{/if}
            </div>
          </details>
        {:else}
          <div class="row">{@render told(step, false)}</div>
        {/if}
      </li>
    {/each}
  </ol>
</details>

<style>
  /* No box: the line sits in the conversation, lighter than what is said. The
     negative margin keeps its icon on the edge of the text. */
  .trace { align-self: flex-start; max-width: calc(100% + 6px); margin-left: -6px; font-size: 13px; }
  details.trace[open] { align-self: stretch; }
  .head { gap: 10px; color: var(--muted); font-size: 14px; }
  .head .title { font-weight: 450; }
  .mark { flex: none; margin: 0 1px; }
  .row { display: flex; align-items: center; gap: 8px; min-width: 0; min-height: 28px; padding: 0 8px 0 6px; border-radius: 8px; list-style: none; }
  summary { width: fit-content; max-width: 100%; cursor: pointer; transition: background-color 120ms; }
  summary::-webkit-details-marker { display: none; }
  summary:hover { background: var(--raised); }
  summary:focus-visible { outline-offset: -2px; }
  .node { width: 16px; flex: none; display: grid; place-items: center; color: var(--muted); }
  .node.failed, .count { color: var(--danger); }
  .title, .detail { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .title { flex: 0 1 auto; min-width: 0; font-weight: 550; }
  .detail { flex: 0 9999 auto; min-width: 0; color: var(--muted); }
  .count, .when { flex: none; font-size: 12px; font-variant-numeric: tabular-nums; }
  /* When it ran and for how long, in a column at the end of the trail. */
  li summary { width: auto; }
  .when { display: flex; gap: 10px; margin-left: auto; padding-left: 8px; color: var(--muted); }
  .took { min-width: 4.5em; text-align: right; }
  .chevron { display: grid; flex: none; color: var(--muted); transform: rotate(-90deg); transition: transform 160ms cubic-bezier(0.22, 1, 0.36, 1); }
  details[open] > summary .chevron { transform: none; }

  /* The trail: a line through the icons, from the head to the last step. It
     stops short of each icon, so it needs no ground of its own to hide it. */
  ol { list-style: none; margin: 0; padding: 0; }
  li { position: relative; }
  li::before, li::after { content: ""; position: absolute; left: 13.5px; width: 1px; background: var(--line); }
  li::before { top: 0; height: 5px; }
  li::after { top: 23px; bottom: 0; }
  li:last-child::after { display: none; }
  li:last-child:has(details[open])::after { display: block; }
  li .title { font-weight: 450; }

  .output { display: flex; flex-direction: column; gap: 6px; padding: 4px 0 8px 30px; }
  pre { margin: 0; max-height: 260px; overflow: auto; background: var(--raised); border-radius: 8px; padding: 8px 12px; font-size: 12.5px; white-space: pre-wrap; overflow-wrap: anywhere; }
  pre.error { color: var(--danger); background: color-mix(in srgb, var(--danger) 8%, transparent); }
</style>
