<!-- What an agent did between two things it said: one quiet line that says what
     was being done, and opens on a trail of the steps, each opening on what
     it gave back. -->
<script lang="ts">
  import { prefs } from "../lib/prefs.svelte";
  import type { Entry } from "../lib/protocol";
  import { toolSteps, toolsSummary, type Step } from "../lib/view";
  import Icon from "./Icon.svelte";

  let { items }: { items: Entry[] } = $props();
  const steps = $derived(toolSteps(items));
  const s = $derived(toolsSummary(items));
  const has = (step: Step) => !!(step.full || step.result || step.error);
  // A single step is already told by the line: it opens only on the whole of it.
  const only = $derived(steps.length === 1 ? steps[0] : null);
</script>

{#snippet output(full: string, step: Step)}
  <div class="output">
    {#if full}<pre>{full}</pre>{/if}
    {#if step.error}<pre class="error">{step.error}</pre>{/if}
    {#if step.result}<pre>{step.result}</pre>{/if}
  </div>
{/snippet}

{#snippet chevron()}<span class="chevron"><Icon name="chevron" size={14} /></span>{/snippet}

{#snippet line(opens: boolean)}
  <span class={["node", s.failures && "failed"]}><Icon name={s.icon} size={15} /></span>
  <span class="title">{s.title}</span>
  <!-- Said by the agent, the steps need no listing: the count is enough. -->
  {#if s.detail && (only || !steps.some((step) => step.note))}<span class="detail">{s.detail}</span>{/if}
  {#if !only}
    {#if s.failures}<span class="count">{s.failures === 1 ? "1 falha" : `${s.failures} falhas`}</span>{/if}
    <span class="total">{steps.length} etapas</span>
  {/if}
  {#if opens}{@render chevron()}{/if}
{/snippet}

{#snippet told(step: Step, opens: boolean)}
  <span class={["node", step.error && "failed"]}><Icon name={step.icon} size={13} /></span>
  <span class="title">{step.note || step.action}</span>
  {#if step.note || step.target}
    <span class="detail" title={step.hint}>{step.note ? [step.action, step.target].filter(Boolean).join(" · ") : step.target}</span>
  {/if}
  {#if opens}{@render chevron()}{/if}
{/snippet}

{#if only && !has(only) && !only.hint.includes("\n")}
  <div class="trace row" title={only.hint}>{@render line(false)}</div>
{:else}
  <details class="trace" open={prefs.openSteps}>
    <summary class="row" title={s.title}>{@render line(true)}</summary>
    {#if only}
      {@render output(only.full || only.hint, only)}
    {:else}
      <ol>
        {#each steps as step}
          <li>
            {#if has(step)}
              <details>
                <summary class="row">{@render told(step, true)}</summary>
                {@render output(step.full, step)}
              </details>
            {:else}
              <div class="row">{@render told(step, false)}</div>
            {/if}
          </li>
        {/each}
      </ol>
    {/if}
  </details>
{/if}

<style>
  /* No box: the line sits in the conversation, lighter than what is said. The
     negative margin keeps its icon on the edge of the text. */
  .trace { align-self: flex-start; max-width: calc(100% + 6px); margin-left: -6px; font-size: 13px; }
  details.trace[open] { align-self: stretch; }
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
  .count, .total { flex: none; font-size: 12px; font-variant-numeric: tabular-nums; }
  .total { padding: 0 7px; border-radius: 9px; background: var(--raised); color: var(--muted); line-height: 18px; }
  summary:hover .total { background: var(--active); }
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
