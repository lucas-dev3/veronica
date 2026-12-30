<script lang="ts">
  import { render } from "../lib/markdown";
  import { chips, typedChips, type Person } from "../lib/mentions";
  import { skillNames } from "../lib/skillNames.svelte";
  import type { Entry } from "../lib/protocol";
  import SentFiles from "./SentFiles.svelte";
  import UiBlocks from "./UiBlocks.svelte";

  let { entry, people = [] }: { entry: Entry; people?: Person[] } = $props();
  // render() lets no HTML through (lib/markdown.ts) and typedChips() escapes;
  // the chips only add buttons, which App opens.
  const html = (text: string) => chips(render(text), people);
</script>

{#if entry.kind === "user"}
  {#if entry.text}<div class="said plain">{@html typedChips(entry.text, people, skillNames())}</div>{/if}
  {#if entry.files}<SentFiles files={entry.files} />{/if}
{:else if entry.kind === "text"}
  {#if entry.text?.trim()}<div class="said">{@html html(entry.text)}</div>{/if}
{:else if entry.kind === "agent"}
  <div class="said">
    {#if entry.failed}<p class="error">Aviso de falha</p>{/if}
    {@html html(entry.text ?? "")}
  </div>
{:else if entry.kind === "ui"}
  <UiBlocks title={entry.title} blocks={entry.blocks ?? []} />
{:else if entry.kind === "ask"}
  <div class="said plain muted">{entry.text}</div>
{:else}
  <div class={["note", entry.kind === "error" ? "error" : "muted"]}>{entry.text}</div>
{/if}

<style>
  .said { overflow-wrap: anywhere; line-height: 1.6; }
  .plain { white-space: pre-wrap; }
  .note { font-size: 12.5px; white-space: pre-wrap; overflow-wrap: anywhere; }
  .said :global(:first-child) { margin-top: 0; }
  .said :global(:last-child) { margin-bottom: 0; }
  .said :global(pre) { overflow-x: auto; background: var(--raised); border-radius: 10px; padding: 10px 12px; }
  .said :global(table) { display: block; overflow-x: auto; border-collapse: collapse; }
  .said :global(td), .said :global(th) { border: 1px solid var(--line); padding: 4px 8px; }
  /* Someone called by name, in their colour: a click opens the conversation. */
  .said :global(.mention) { display: inline; padding: 1px 7px; border: 1px solid color-mix(in srgb, var(--own) 50%, transparent); border-radius: 999px; background: color-mix(in srgb, var(--own) 18%, transparent); color: inherit; font: inherit; font-weight: 600; line-height: inherit; white-space: nowrap; cursor: pointer; }
  .said :global(.mention)::before { content: "@"; margin-right: 1px; color: color-mix(in srgb, var(--own) 65%, var(--text)); }
  /* A skill called by "/name": the same chip as in the box one writes in. */
  .said :global(.skill) { display: inline-flex; align-items: center; gap: 4px; padding: 0 8px 0 6px; border-radius: 999px; background: color-mix(in srgb, var(--accent) 18%, transparent); color: color-mix(in srgb, var(--accent) 70%, var(--text)); font-weight: 600; white-space: nowrap; vertical-align: baseline; }
  .said :global(.skill i) { width: 1em; height: 1em; background: currentColor; mask: var(--skill-icon) center / contain no-repeat; }
  .said :global(.mention:hover) { background: color-mix(in srgb, var(--own) 34%, transparent); border-color: var(--own); }
</style>
