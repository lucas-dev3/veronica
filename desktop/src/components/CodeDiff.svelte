<!-- The patch of one file, both sides in one column. -->
<script lang="ts">
  import { highlight, patchLines, type Content } from "../lib/code";

  import { fromDiff, type Ref } from "../lib/refs.svelte";

  let {
    content,
    file = "",
    menu,
  }: {
    content: Content;
    /** Its name says the language. */
    file?: string;
    /** A right click, with the selected lines. */
    menu?: (at: { x: number; y: number }, chosen?: Ref) => void;
  } = $props();
  const lines = $derived(patchLines(content.text));
  const sign = { hunk: "", same: " ", added: "+", removed: "−" };

  function context(event: MouseEvent) {
    if (!menu) return;
    event.preventDefault();
    const selection = getSelection();
    const rows = Array.from((event.currentTarget as Element).children);
    const chosen = selection && !selection.isCollapsed ? rows.flatMap((row, i) => (selection.containsNode(row, true) ? [i] : [])) : [];
    menu({ x: event.clientX, y: event.clientY }, chosen.length ? fromDiff(file, lines, chosen[0]!, chosen.at(-1)!) : undefined);
  }
</script>

{#if content.binary}
  <p class="muted">Arquivo binário: não dá para mostrar o que mudou.</p>
{:else if content.large}
  <p class="muted">Diff grande demais para mostrar. Abra no VS Code.</p>
{:else if !lines.length}
  <p class="muted">Sem mudanças de conteúdo (arquivo vazio ou só a permissão mudou).</p>
{:else}
  <!-- svelte-ignore a11y_no_static_element_interactions (read with the pointer) -->
  <div class="diff" oncontextmenu={context}>
    {#each lines as line, i (i)}
      <div class={["line", line.kind]}><span class="n">{line.old ?? ""}</span><span class="n">{line.new ?? ""}</span><span class="sign">{sign[line.kind]}</span><!-- highlight() escapes the text. A line by itself: what spans lines is not colored. --><code>{#if line.kind === "hunk"}{line.text}{:else}{@html highlight(line.text, file)}{/if}</code></div>
    {/each}
  </div>
{/if}

<style>
  p { margin: 0; padding: 16px; }
  .diff { min-width: max-content; padding: 4px 0; font-family: ui-monospace, "Cascadia Code", var(--emoji), monospace; font-size: 12.5px; line-height: 19px; tab-size: 4; font-variant-ligatures: none; }
  .line { display: flex; }
  .n { width: 4ch; flex: none; padding-right: 4px; text-align: right; color: var(--muted); user-select: none; }
  .sign { width: 16px; flex: none; text-align: center; user-select: none; }
  code { white-space: pre; padding-right: 16px; font: inherit; }
  .hunk { color: var(--muted); background: var(--raised); }
  .added { background: color-mix(in srgb, var(--ok) 14%, transparent); }
  .removed { background: color-mix(in srgb, var(--danger) 14%, transparent); }
</style>
