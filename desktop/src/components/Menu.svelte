<script lang="ts" module>
  /** `line` draws a separator above; `keep` leaves the menu open. */
  export type Item = { label: string; icon: string; run: () => void; line?: boolean; danger?: boolean; keep?: boolean };
</script>

<script lang="ts">
  import { onMount, tick } from "svelte";

  let { x, y, label, items, close }: { x: number; y: number; label: string; items: Item[]; close: () => void } = $props();

  let box: HTMLDivElement;
  let place = $state.raw({ left: 0, top: 0 });
  const buttons = () => Array.from(box.querySelectorAll<HTMLButtonElement>("button"));

  // The first item takes the focus, and the menu stays inside the window.
  const count = $derived(items.map((i) => i.label).join());
  $effect(() => {
    void [count, x, y];
    tick().then(() => {
      place = {
        left: Math.max(8, Math.min(x, innerWidth - box.offsetWidth - 8)),
        top: Math.max(8, Math.min(y, innerHeight - box.offsetHeight - 8)),
      };
      buttons()[0]?.focus();
    });
  });

  // The focus goes back to where it was.
  onMount(() => {
    const before = document.activeElement as HTMLElement | null;
    return () => queueMicrotask(() => document.activeElement === document.body && before?.focus());
  });

  function pick(item: Item) {
    item.run();
    if (!item.keep) close();
  }

  function keys(event: KeyboardEvent) {
    if (event.key === "Escape" || event.key === "Tab") {
      event.preventDefault();
      return close();
    }
    const step = { ArrowUp: -1, ArrowDown: 1 }[event.key];
    if (!step) return;
    event.preventDefault();
    const all = buttons();
    all[(all.indexOf(document.activeElement as HTMLButtonElement) + step + all.length) % all.length]?.focus();
  }

  const outside = (event: Event) => !box.contains(event.target as Node) && close();
</script>

<svelte:window onpointerdowncapture={outside} onblur={close} onresize={close} onwheel={outside} />

<div bind:this={box} class="menu" role="menu" tabindex="-1" aria-label={label} style:left="{place.left}px" style:top="{place.top}px" onkeydown={keys}>
  {#each items as item (item.label)}
    {#if item.line}<hr />{/if}
    <button role="menuitem" class={[item.danger && "error"]} onclick={() => pick(item)}>
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={item.icon} /></svg>
      <span>{item.label}</span>
    </button>
  {/each}
</div>

<style>
  .menu { position: fixed; z-index: 10; min-width: 200px; max-width: 280px; max-height: calc(100vh - 16px); overflow-y: auto; padding: 5px; background: var(--raised); border: 1px solid var(--edge); border-radius: 12px; box-shadow: 0 10px 30px light-dark(#00000026, #0009); animation: fade 100ms ease-out; }
  button { display: flex; align-items: center; gap: 10px; width: 100%; padding: 7px 10px; border: 0; border-radius: 8px; background: none; text-align: left; white-space: nowrap; }
  span { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
  svg { flex: none; color: var(--muted); }
  .error svg { color: inherit; }
  button:hover, button:focus-visible { background: var(--active); outline: none; }
  button:active:not(:disabled) { transform: none; }
  hr { margin: 5px 4px; border: 0; border-top: 1px solid var(--line); }
</style>
