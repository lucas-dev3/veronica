<!-- What one task was asked and answered, beside the conversation. -->
<script lang="ts">
  import type { TaskView } from "../lib/protocol";
  import { taskState } from "../lib/view";

  let { view, close }: { view: TaskView; close: () => void } = $props();

  const who = { brief: "Pedido", followup: "Complemento", answer: "Resposta", note: "Aviso" };
</script>

<svelte:window onkeydown={(e) => e.key === "Escape" && close()} />

<aside class="panel" aria-label="Tarefa">
  <header>
    <b>{view.title}</b>
    <span class="muted">{taskState(view)}</span>
    <span class="spacer"></span>
    <button aria-label="Fechar o painel" title="Fechar (Esc)" onclick={close}>
      <svg aria-hidden="true" width="12" height="12" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
    </button>
  </header>
  <div class="scroll">
    {#each view.entries as e, i (i)}
      <section>
        <span class="muted">{who[e.kind]}</span>
        <p>{e.text}</p>
      </section>
    {/each}
  </div>
</aside>

<style>
  .panel { width: min(400px, 45%); flex: none; display: flex; flex-direction: column; min-height: 0; border-left: 1px solid var(--line); background: var(--canvas); }
  header { display: flex; align-items: center; gap: 8px; height: var(--subhead); flex: none; padding: 0 10px 0 18px; border-bottom: 1px solid var(--line); }
  header b { font-size: 15px; font-weight: 650; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  header .muted { font-size: 12.5px; flex: none; }
  header button { flex: none; width: 28px; height: 28px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  header button:hover { background: var(--active); color: var(--text); }
  .scroll { flex: 1; overflow-y: auto; display: flex; flex-direction: column; gap: 14px; padding: 16px; }
  section .muted { font-size: 12.5px; }
  p { margin: 2px 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
