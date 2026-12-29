<!-- The branch in use: switch, make one, send and bring commits. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import type { Branches } from "../lib/code";
  import Icon from "./Icon.svelte";

  let { client, path, round, changed }: { client: Client; path: string; /** Raised to read again. */ round: unknown; /** git changed something. */ changed: () => void } = $props();

  let said = $state.raw<Branches | null>(null);
  let open = $state(false);
  let query = $state("");
  let busy = $state("");
  let failed = $state("");
  let asked = 0;

  function load() {
    const mine = ++asked;
    client.call<Branches>("code.branches", { path }).then(
      (now) => mine === asked && (said = now),
      (e) => mine === asked && (failed = (e as Error).message),
    );
  }

  $effect(() => {
    void [round, path];
    load();
  });

  // A remote branch with a local one of its name is that one.
  const choices = $derived.by(() => {
    if (!said) return [];
    const local = new Set(said.local);
    const all = [...said.local, ...said.remotes.filter((r) => !local.has(r.slice(r.indexOf("/") + 1)))];
    return all.filter((b) => b.toLowerCase().includes(query.trim().toLowerCase()));
  });
  const fresh = $derived(query.trim() && !said?.local.includes(query.trim()) ? query.trim() : "");

  async function act(label: string, method: string, params: Record<string, string> = {}) {
    if (busy) return;
    [busy, failed] = [label, ""];
    try {
      await client.call(method, { path, ...params });
      [open, query] = [false, ""];
    } catch (e) {
      failed = (e as Error).message;
    }
    busy = "";
    load();
    changed();
  }
</script>

{#if said}
  <div class="bar">
    <button class="current" aria-label="Trocar de branch" aria-expanded={open} title="Branch atual: {said.current}. Clique para trocar." onclick={() => (open = !open)}>
      <Icon name="source" size={13} />
      <span>{said.current}</span>
      <Icon name="chevron" size={11} />
    </button>
    {#if busy}
      <span class="muted">{busy}…</span>
    {:else}
      {#if said.behind}<button class="send" title="Trazer {said.behind} do remoto" onclick={() => act("Puxando", "code.pull")}>Pull ↓{said.behind}</button>{/if}
      {#if said.upstream && said.ahead}<button class="send main" title="Enviar {said.ahead} para {said.upstream}" onclick={() => act("Enviando", "code.push")}>Push ↑{said.ahead}</button>{/if}
      {#if !said.upstream && said.remote_exists}<button class="send main" title="Enviar a branch para o remoto" onclick={() => act("Enviando", "code.push")}>Publicar</button>{/if}
    {/if}
  </div>
  {#if open}
    <div class="branches">
      <input class="field" placeholder="Buscar ou criar branch" aria-label="Buscar ou criar branch" bind:value={query} />
      <ul>
        {#if fresh}
          <li><button class="choice" onclick={() => act("Criando", "code.branch", { branch: fresh })}>Criar a branch {fresh}</button></li>
        {/if}
        {#each choices as branch (branch)}
          <li>
            <button class="choice" aria-current={branch === said.current} disabled={branch === said.current} onclick={() => act("Trocando", "code.switch", { branch })}>{branch}</button>
          </li>
        {/each}
      </ul>
    </div>
  {/if}
{/if}
{#if failed}<p class="error" role="alert">{failed}</p>{/if}

<style>
  .bar { display: flex; align-items: center; gap: 6px; padding: 6px 8px; border-bottom: 1px solid var(--line); font-size: 12px; }
  button { border: 0; background: none; color: inherit; }
  .current { flex: 1; min-width: 0; display: flex; align-items: center; gap: 6px; height: 26px; padding: 0 6px; border-radius: 6px; font-weight: 600; text-align: left; }
  .current span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .current:hover, .current[aria-expanded="true"] { background: var(--raised); }
  .send { height: 26px; flex: none; padding: 0 9px; border: 1px solid var(--edge); border-radius: 6px; font-weight: 600; font-variant-numeric: tabular-nums; }
  .send.main { border-color: transparent; background: var(--accent); color: var(--on-accent); }
  .branches { display: grid; gap: 6px; padding: 8px; border-bottom: 1px solid var(--line); }
  .branches input { min-height: 0; height: 30px; font-size: 12.5px; }
  ul { max-height: 220px; overflow: auto; margin: 0; padding: 0; list-style: none; scrollbar-width: thin; }
  .choice { width: 100%; padding: 4px 8px; border-radius: 6px; overflow: hidden; text-align: left; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
  .choice:hover:not(:disabled) { background: var(--raised); }
  .choice[aria-current="true"] { background: var(--active); font-weight: 600; }
  .error { margin: 0; padding: 6px 12px; max-height: 140px; overflow: auto; font-size: 12px; white-space: pre-wrap; }
</style>
