<!-- The pinned messages of a conversation. -->
<script lang="ts">
  import { render } from "../lib/markdown";
  import type { Change, Mark, Quote } from "../lib/protocol";
  import { shortTime } from "../lib/view";

  let { marks, who, go, change }: { marks: Mark[]; who: (m: Mark) => string; go: (id: string) => void; change: (id: string, root: Quote, c: Change) => void } = $props();

  // The words without the markup; the parsed document never runs anything.
  const plain = (text: string) => new DOMParser().parseFromString(render(text), "text/html").body.textContent ?? "";
</script>

<div class="list">
  {#each marks as m (m.id)}
    <div class="row">
      <button type="button" class="open" onclick={() => go(m.id)}>
        <span><b>{m.root.kind === "user" ? "Você" : who(m)}</b><time>{shortTime(m.root.at)}</time></span>
        <span class="text">{plain(m.edited ?? m.root.text)}</span>
      </button>
      <button type="button" class="off" onclick={() => change(m.id, m.root, { pin: false })}>Desafixar</button>
    </div>
  {:else}
    <p>Nada fixado. Passe o mouse numa mensagem e clique no alfinete para deixá-la à mão aqui.</p>
  {/each}
</div>

<style>
  .list { flex: 1; min-height: 0; overflow-y: auto; padding: 12px 24px; }
  .row { display: flex; align-items: center; gap: 12px; border-bottom: 1px solid var(--line); }
  .open { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; padding: 12px 8px; border: 0; background: none; text-align: left; }
  .open:hover { background: light-dark(#00000008, #ffffff06); }
  b { font-weight: 650; }
  time { margin-left: 8px; color: var(--muted); font-size: 12.5px; font-variant-numeric: tabular-nums; }
  .text { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow: hidden; overflow-wrap: anywhere; color: var(--muted); }
  .off { flex: none; padding: 4px 10px; border: 1px solid var(--line); border-radius: 8px; background: none; color: var(--muted); font-size: 12.5px; }
  .off:hover { background: var(--raised); color: var(--text); }
  p { margin: 12vh auto 0; max-width: 40ch; text-align: center; color: var(--muted); }
</style>
