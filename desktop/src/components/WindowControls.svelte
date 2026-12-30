<script lang="ts">
  import { onMount } from "svelte";
  import { windowControls as win } from "../transport";

  let maximized = $state(false);

  onMount(() => {
    const stop = win.onMaximized((value) => (maximized = value));
    const untitle = win.onTitleDoubleClick();
    return () => {
      untitle();
      void stop.then((fn) => fn());
    };
  });
</script>

<div class="controls">
  <button aria-label="Minimizar" title="Minimizar" onclick={win.minimize}>
    <svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor"><path d="M2 6h8" /></svg>
  </button>
  <button aria-label={maximized ? "Restaurar" : "Maximizar"} title={maximized ? "Restaurar" : "Maximizar"} onclick={win.toggleMaximize}>
    <svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor">
      {#if maximized}
        <rect x="1.5" y="3.5" width="7" height="7" rx="1" /><path d="M4 3.5V2.5a1 1 0 0 1 1-1h4.5a1 1 0 0 1 1 1V7a1 1 0 0 1-1 1h-1" />
      {:else}
        <rect x="2" y="2" width="8" height="8" rx="1" />
      {/if}
    </svg>
  </button>
  <button class="close" aria-label="Fechar" title="Fechar" onclick={win.close}>
    <svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor"><path d="M2.5 2.5l7 7M9.5 2.5l-7 7" /></svg>
  </button>
</div>

<style>
  .controls { position: fixed; top: 8px; right: 8px; z-index: 10; display: flex; gap: 4px; }
  button { width: 32px; height: 32px; border: 0; border-radius: 10px; background: none; color: var(--muted); display: grid; place-items: center; }
  button:hover { background: var(--active); color: var(--text); }
  .close:hover { background: var(--danger); color: var(--frame); }
</style>
