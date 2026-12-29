<!-- A card an agent built from the blocks of the app (show_ui). It only shows. -->
<script lang="ts">
  import { render } from "../lib/markdown";
  import type { UiBlock } from "../lib/protocol";

  let { title = "", blocks }: { title?: string; blocks: UiBlock[] } = $props();
</script>

<article aria-label={title || "Cartão"}>
  {#if title}<h3>{title}</h3>{/if}
  {#each blocks as block}
    {#if block.type === "text"}
      <!-- render() lets no HTML and no image through (lib/markdown.ts). -->
      <div class="text">{@html render(block.text)}</div>
    {:else if block.type === "fields"}
      <dl>
        {#each block.items as item}
          <dt>{item.label}</dt>
          <dd>{item.value}</dd>
        {/each}
      </dl>
    {:else if block.type === "table"}
      <div class="wide">
        <table>
          <thead>
            <tr>{#each block.columns as column}<th scope="col">{column}</th>{/each}</tr>
          </thead>
          <tbody>
            {#each block.rows as row}
              <tr>{#each row as cell}<td>{cell}</td>{/each}</tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {/each}
</article>

<style>
  article { align-self: flex-start; width: fit-content; min-width: min(320px, 100%); max-width: 100%; display: flex; flex-direction: column; gap: 14px; background: var(--raised); border: 1px solid var(--edge); border-radius: 16px; padding: 14px 16px; }
  h3 { margin: 0; font-size: 15px; font-weight: 600; line-height: 1.4; text-wrap: balance; overflow-wrap: anywhere; }
  .text { min-width: 0; max-width: 70ch; overflow-wrap: anywhere; line-height: 1.6; }
  .text :global(:first-child) { margin-top: 0; }
  .text :global(:last-child) { margin-bottom: 0; }
  .text :global(pre) { overflow-x: auto; background: var(--canvas); border-radius: 10px; padding: 10px 12px; }
  .text :global(table) { display: block; overflow-x: auto; border-collapse: collapse; }
  .text :global(td), .text :global(th) { border: 1px solid var(--line); padding: 4px 8px; }
  dl { display: grid; grid-template-columns: fit-content(40%) minmax(0, 1fr); gap: 6px 20px; margin: 0; }
  dt { color: var(--muted); overflow-wrap: anywhere; }
  dd { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
  /* A wide table scrolls by itself; the conversation does not widen. */
  .wide { min-width: 0; max-width: 100%; overflow-x: auto; }
  table { width: 100%; border-collapse: collapse; font-variant-numeric: tabular-nums; }
  th, td { padding: 6px 20px 6px 0; border-bottom: 1px solid var(--line); text-align: left; vertical-align: top; white-space: pre-wrap; }
  th:last-child, td:last-child { padding-right: 0; }
  th { color: var(--muted); font-size: 12.5px; font-weight: 600; }
  tbody tr:last-child td { border-bottom: 0; }
</style>
