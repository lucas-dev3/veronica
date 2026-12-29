<!-- The description of a card, as it reads. -->
<script lang="ts">
  import { renderDoc } from "../lib/markdown";

  let { text }: { text: string } = $props();
</script>

<!-- renderDoc lets no HTML through (lib/markdown.ts). -->
<div class="doc">{@html renderDoc(text)}</div>

<style>
  .doc { overflow-wrap: anywhere; line-height: 1.65; }
  .doc :global(> :first-child) { margin-top: 0; }
  .doc :global(> :last-child) { margin-bottom: 0; }
  .doc :global(h1), .doc :global(h2), .doc :global(h3), .doc :global(h4) { margin: 1.5em 0 0.5em; line-height: 1.3; letter-spacing: -0.01em; text-wrap: balance; }
  .doc :global(h1) { font-size: 20px; }
  .doc :global(h2) { font-size: 16px; }
  .doc :global(h3), .doc :global(h4) { font-size: 14px; }
  .doc :global(p), .doc :global(ul), .doc :global(ol), .doc :global(pre), .doc :global(blockquote), .doc :global(table) { margin: 0.6em 0; }
  .doc :global(ul), .doc :global(ol) { padding-left: 22px; }
  .doc :global(li + li) { margin-top: 3px; }
  .doc :global(li.task) { list-style: none; position: relative; }
  .doc :global(li.task input) { position: absolute; left: -22px; top: 0.3em; width: 14px; height: 14px; margin: 0; appearance: none; border: 1.5px solid var(--muted); border-radius: 4px; }
  .doc :global(li.task input:checked) { border-color: var(--ok); background: var(--ok); }
  .doc :global(li.task input:checked)::after { content: ""; position: absolute; left: 3.5px; top: 0.5px; width: 3px; height: 7px; border: solid var(--canvas); border-width: 0 1.5px 1.5px 0; transform: rotate(45deg); }
  .doc :global(pre) { overflow-x: auto; padding: 10px 12px; border: 1px solid var(--line); border-radius: 10px; background: var(--canvas); font-size: 12.5px; }
  .doc :global(:not(pre) > code) { padding: 1px 5px; border-radius: 5px; background: var(--active); font-size: 0.9em; }
  .doc :global(blockquote) { padding: 2px 12px; border: 1px solid var(--line); border-radius: 10px; background: var(--raised); color: var(--muted); }
  .doc :global(table) { display: block; overflow-x: auto; border-collapse: collapse; }
  .doc :global(td), .doc :global(th) { border: 1px solid var(--line); padding: 4px 8px; }
  .doc :global(hr) { border: 0; border-top: 1px solid var(--line); margin: 1.2em 0; }
</style>
