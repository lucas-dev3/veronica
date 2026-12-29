<!-- The work the agent does beside this chat. -->
<script lang="ts">
  import type { TaskSummary } from "../lib/protocol";
  import { taskState } from "../lib/view";

  let {
    tasks,
    open,
    call,
  }: { tasks: TaskSummary[]; open: (id: string) => void; call: (method: string, params?: object) => Promise<boolean> } = $props();

  const working = (t: TaskSummary) => t.state !== "parada";
</script>

<ul class="tasks" aria-label="Tarefas">
  {#each tasks as t (t.id)}
    <li>
      <button type="button" class="name" title="Ver o que foi pedido e respondido" onclick={() => open(t.id)}>
        {#if working(t)}<span class={["dot", { waiting: t.asking }]} aria-hidden="true"></span>{/if}
        <b>{t.title}</b>
        <span class="muted">{taskState(t)}</span>
      </button>
      {#if working(t)}
        <button type="button" class="act" onclick={() => call("task.stop", { id: t.id })}>Parar</button>
      {:else}
        <button type="button" class="act" title="Tirar da lista" onclick={() => call("task.dismiss", { id: t.id })}>Fechar</button>
      {/if}
    </li>
  {/each}
</ul>

<style>
  .tasks { list-style: none; margin: 0 auto; padding: 0 24px 6px; width: 100%; max-width: var(--chat); max-height: 132px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; box-sizing: border-box; flex: none; }
  li { display: flex; align-items: center; gap: 8px; font-size: 12.5px; }
  .name { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; padding: 4px 8px; border: 1px solid var(--line); border-radius: 9px; background: none; text-align: left; }
  .name b { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; font-weight: 600; }
  .name .muted { flex: none; }
  .name:hover { background: var(--raised); }
  .act { flex: none; padding: 3px 10px; border: 1px solid var(--line); border-radius: 12px; background: none; color: var(--muted); }
  .act:hover { background: var(--raised); color: var(--text); }
</style>
