<!-- The commands the agent left running beside this chat, and for how long. -->
<script lang="ts">
  import type { Job } from "../lib/protocol";
  import { elapsed } from "../lib/view";

  let { jobs, call }: { jobs: Job[]; call: (method: string, params?: object) => Promise<boolean> } = $props();

  let now = $state(Date.now());
  $effect(() => {
    const tick = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(tick);
  });
</script>

<ul class="jobs" aria-label="Comandos em segundo plano">
  {#each jobs as j (j.id)}
    <li>
      <div class="name" title={j.command}>
        {#if !j.interrupted}<span class="dot" aria-hidden="true"></span>{/if}
        <code>{j.command}</code>
        <span class="muted">{j.interrupted ? "interrompido: o app fechou" : `há ${elapsed(j.since, now)} · limite ${j.minutes} min`}</span>
      </div>
      {#if j.interrupted}
        <button type="button" class="act" title="Tirar da lista" onclick={() => call("job.dismiss", { id: j.id })}>Fechar</button>
      {:else}
        <button type="button" class="act" onclick={() => call("job.stop", { id: j.id })}>Parar</button>
      {/if}
    </li>
  {/each}
</ul>

<style>
  .jobs { list-style: none; margin: 0 auto; padding: 0 24px 6px; width: 100%; max-width: var(--chat); max-height: 132px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; box-sizing: border-box; flex: none; }
  li { display: flex; align-items: center; gap: 8px; font-size: 12.5px; }
  .name { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; padding: 4px 8px; border: 1px solid var(--line); border-radius: 9px; }
  .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--accent); flex: none; }
  .name code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .name .muted { flex: none; font-variant-numeric: tabular-nums; }
  .act { flex: none; padding: 3px 10px; border: 1px solid var(--line); border-radius: 12px; background: none; color: var(--muted); }
  .act:hover { background: var(--raised); color: var(--text); }
</style>
