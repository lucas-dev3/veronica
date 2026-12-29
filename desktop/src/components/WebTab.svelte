<!-- A link's tab: the bar with the address, and the room where the view of the
     page is laid (src-tauri/src/web.rs). -->
<script lang="ts">
  import { onMount } from "svelte";
  import Icon from "./Icon.svelte";
  import { placer, tabbable, typed, type Area } from "../lib/web";
  import { openLink, web } from "../transport";

  let { id, url, moved }: { id: number; url: string; moved: (url: string) => void } = $props();

  let room: HTMLDivElement;
  let failed = $state("");

  // The box shows the address of the page on screen, save while being typed in:
  // what was asked for and has not arrived must not pass for where one is.
  let box: HTMLInputElement;
  let draft = $state<string | null>(null);
  let loading = $state(false);
  let slow: ReturnType<typeof setTimeout>;
  $effect(() => {
    void url;
    loading = false;
  });
  function wait(on: boolean) {
    clearTimeout(slow);
    loading = on;
    // A page that lands back where it was never changes the address.
    if (on) slow = setTimeout(() => (loading = false), 10000);
  }

  function go(event: SubmitEvent) {
    event.preventDefault();
    const to = typed(draft ?? url);
    if (!to) return;
    failed = "";
    // An address of this computer has no tab: the browser takes it.
    const inside = tabbable(to);
    box.blur();
    wait(inside);
    (inside ? web.load(id, to) : openLink(to, false)).catch((e) => {
      wait(false);
      failed = String(e);
    });
  }

  function keys(event: KeyboardEvent) {
    if (event.key === "Escape") box.blur();
  }

  const meets = (a: DOMRect, b: DOMRect) => b.width > 0 && b.height > 0 && a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

  // The view is drawn over everything of the app: it leaves while a dialog is
  // open, or a menu or notice lies over its room.
  function area(): Area | null {
    const at = room.getBoundingClientRect();
    if (!at.width || !at.height || document.querySelector("dialog[open]")) return null;
    const over = document.querySelectorAll('[role="menu"], [role="dialog"], [popover]:popover-open, .newer');
    if (Array.from(over).some((e) => meets(at, e.getBoundingClientRect()))) return null;
    return { x: at.x, y: at.y, width: at.width, height: at.height };
  }

  onMount(() => {
    const view = placer({ show: (area) => web.show(id, url, area), hide: () => web.hide(id), close: () => web.close(id) });
    // Each frame: the list sliding, the window resized, a menu opening.
    let frame = requestAnimationFrame(function look() {
      view.place(area()).then(
        () => {},
        (e) => (failed = String(e)),
      );
      frame = requestAnimationFrame(look);
    });
    const follow = setInterval(async () => {
      if (!room.getBoundingClientRect().width) return;
      const now = await web.address(id);
      if (now && now !== url) moved(now);
    }, 1000);
    return () => {
      clearInterval(follow);
      cancelAnimationFrame(frame);
      void view.close();
    };
  });
</script>

<div class="bar">
  <button aria-label="Voltar" title="Voltar" onclick={() => web.go(id, "back")}>←</button>
  <button aria-label="Avançar" title="Avançar" onclick={() => web.go(id, "forward")}>→</button>
  <button aria-label="Recarregar" title="Recarregar" onclick={() => web.go(id, "reload")}>↻</button>
  <form onsubmit={go}>
    <input
      bind:this={box}
      aria-label="Endereço"
      spellcheck="false"
      autocomplete="off"
      value={draft ?? url}
      oninput={() => (draft = box.value)}
      onfocus={() => {
        draft = null;
        box.value = url;
        box.select();
      }}
      onblur={() => (draft = null)}
      onkeydown={keys}
    />
  </form>
  {#if loading}<span class="loading" role="status">Abrindo…</span>{/if}
  <button aria-label="Abrir no navegador" title="Abrir no navegador" onclick={() => openLink(url, false).catch((e) => (failed = String(e)))}><Icon name="external" /></button>
</div>
<div class="room" bind:this={room}>
  {#if failed}<p class="notice error" role="alert">Não deu para abrir a página: {failed}</p>{/if}
</div>

<style>
  .bar { flex: none; display: flex; align-items: center; gap: 4px; padding: 6px 10px; border-bottom: 1px solid var(--edge); }
  button { display: grid; place-items: center; flex: none; height: 30px; min-width: 30px; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  button:hover { background: var(--raised); color: var(--text); }
  form { flex: 1; min-width: 0; margin: 0 6px; }
  input { width: 100%; height: 30px; padding: 0 10px; border: 1px solid var(--edge); border-radius: 8px; background: none; color: var(--muted); font: inherit; }
  input:focus { color: var(--text); }
  .loading { flex: none; color: var(--muted); }
  .room { flex: 1; min-height: 0; }
</style>
