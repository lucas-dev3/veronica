<script lang="ts">
  import { onMount } from "svelte";
  import type { Terms } from "../lib/terminals";
  import { attach, fit, recolor } from "../lib/terminal-view";

  let { terms, hide, close, add, select, move }: { terms: Terms; hide: () => void; close: (id: number) => void; add: () => void; select: (id: number) => void; move: (id: number) => void } = $props();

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
    <div class="list" role="tablist" aria-label="Terminais">
      {#each shown as term (term.id)}
        <div class={["tab", term.id === terms.active && "active"]} role="presentation" onauxclick={(e) => e.button === 1 && close(term.id)}>
          <button class={["pick", term.ended !== undefined && "ended"]} role="tab" aria-selected={term.id === terms.active} title={term.title} onclick={() => select(term.id)}>{term.title}</button>
          <button class="icon" aria-label="Fechar o terminal {term.title}" title="Fechar terminal" onclick={() => close(term.id)}>
            <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
          </button>
        </div>
      {/each}
      <button class="icon" aria-label="Novo terminal" title="Novo terminal" onclick={add}>+</button>
    </div>
    <span class="actions">
      {#if active}
        <button class="icon" aria-label="Mover para aba" title="Mover para aba" onclick={() => move(active.id)}>
          <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 4h6v6M20 4l-8 8M10 5H5v14h14v-5" /></svg>
        </button>
      {/if}
      <button class="icon" aria-label="Esconder painel" title="Esconder painel (Ctrl+J)" onclick={hide}>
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
  header { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; height: 32px; padding: 0 8px; color: var(--muted); font-size: 13px; }
  .list { display: flex; align-items: center; gap: 2px; min-width: 0; overflow-x: auto; scrollbar-width: none; }
  .tab { flex: 0 1 auto; min-width: 88px; max-width: 220px; height: 26px; display: flex; align-items: center; padding-right: 2px; border-radius: 7px; }
  .tab.active { background: var(--on-frame); color: var(--text); }
  button { border: 0; background: none; color: inherit; }
  .pick { flex: 1; min-width: 0; height: 100%; padding: 0 4px 0 8px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pick.ended { text-decoration: line-through; }
  .actions { display: flex; flex: none; gap: 2px; }
  .icon { width: 22px; height: 22px; flex: none; display: grid; place-items: center; border-radius: 7px; color: var(--muted); }
  .icon:hover { background: var(--active); color: var(--text); }
  .screen { flex: 1; min-height: 0; margin: 0 0 4px 14px; overflow: hidden; background: var(--canvas); color: var(--text); }
</style>
