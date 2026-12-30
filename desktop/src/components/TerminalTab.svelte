<script lang="ts">
  import { onMount } from "svelte";
  import type { Term } from "../lib/terminals";
  import { attach, fit, focus } from "../lib/terminal-view";

  let { term, move }: { term: Term; move: () => void } = $props();

  let host: HTMLDivElement;

  onMount(() => {
    attach(term.id, host);
    focus(term.id);
    const sized = new ResizeObserver(() => fit(term.id));
    sized.observe(host);
    return () => sized.disconnect();
  });
</script>

<section class="terminal" aria-label="Terminal {term.title}">
  <header>
    <span class="title">{term.title}</span>
    <button onclick={move}>Mover para o painel</button>
  </header>
  <div class="screen" bind:this={host}></div>
</section>

<style>
  .terminal { flex: 1; min-height: 0; display: flex; flex-direction: column; background: var(--canvas); }
  header { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; height: 36px; padding: 0 8px 0 14px; border-bottom: 1px solid var(--line); color: var(--muted); font-size: 13px; }
  .title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  button { flex: none; height: 26px; padding: 0 10px; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  button:hover { background: var(--on-frame); color: var(--text); }
  .screen { flex: 1; min-height: 0; margin: 8px 0 4px 14px; overflow: hidden; background: var(--canvas); color: var(--text); }
</style>
