<script lang="ts">
  import { onMount } from "svelte";
  import type { Terms } from "../lib/terminals";
  import { attach, fit, recolor } from "../lib/terminal-view";

  let { terms, hide, close }: { terms: Terms; hide: () => void; close: (id: number) => void } = $props();

  const MIN = 120;
  let wanted = $state(Number(localStorage.getItem("terminal.height")) || 260);
  let windowHeight = $state(window.innerHeight);
  // The conversation keeps room above it.
  const height = $derived(Math.max(MIN, Math.min(wanted, windowHeight - 260)));
  let host: HTMLDivElement;
  const shown = $derived(terms.list.filter((t) => t.place === "panel"));
  const active = $derived(shown.find((t) => t.id === terms.active));

  $effect(() => {
    if (active && terms.panel) attach(active.id, host);
  });

  onMount(() => {
    const sized = new ResizeObserver(() => active && fit(active.id));
    sized.observe(host);
    const painted = new MutationObserver(recolor);
    painted.observe(document.documentElement, { attributeFilter: ["data-theme"] });
    const system = matchMedia("(prefers-color-scheme: light)");
    system.addEventListener("change", recolor);
    return () => {
      sized.disconnect();
      painted.disconnect();
      system.removeEventListener("change", recolor);
    };
  });

  function drag(event: PointerEvent) {
    const from = event.clientY;
    const start = height;
    const handle = event.currentTarget as HTMLElement;
    handle.setPointerCapture(event.pointerId);
    const move = (e: PointerEvent) => (wanted = start + from - e.clientY);
    handle.addEventListener("pointermove", move);
    handle.addEventListener(
      "lostpointercapture",
      () => {
        handle.removeEventListener("pointermove", move);
        wanted = height;
        localStorage.setItem("terminal.height", String(height));
      },
      { once: true },
    );
  }
</script>

<svelte:window bind:innerHeight={windowHeight} />

<section class="terminal" aria-label="Terminal" hidden={!terms.panel} style:height="{height}px">
  <div class="edge" role="separator" aria-orientation="horizontal" aria-label="Altura do terminal" onpointerdown={drag}></div>
  <header>
    <span class="title">{active?.title}</span>
    <span class="actions">
      {#if active}
        <button aria-label="Fechar terminal" title="Fechar terminal" onclick={() => close(active.id)}>
          <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
        </button>
      {/if}
      <button aria-label="Esconder painel" title="Esconder painel (Ctrl+J)" onclick={hide}>
        <svg aria-hidden="true" width="12" height="12" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M2 4l3 3 3-3" /></svg>
      </button>
    </span>
  </header>
  <div class="screen" bind:this={host}></div>
</section>

<style>
  .terminal { flex: none; display: flex; flex-direction: column; border-top: 1px solid var(--line); background: var(--canvas); position: relative; z-index: 2; }
  .terminal[hidden] { display: none; }
  .edge { position: absolute; inset: -3px 0 auto 0; height: 7px; cursor: row-resize; touch-action: none; }
  header { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; height: 32px; padding: 0 8px 0 14px; color: var(--muted); font-size: 13px; }
  .actions { display: flex; gap: 2px; flex: none; }
  .title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  button { width: 24px; height: 24px; flex: none; display: grid; place-items: center; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  button:hover { background: var(--on-frame); color: var(--text); }
  .screen { flex: 1; min-height: 0; margin: 0 0 4px 14px; overflow: hidden; background: var(--canvas); color: var(--text); }
</style>
