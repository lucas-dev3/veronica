<!-- Which account and model answer this agent, changed from the conversation. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { logos } from "../lib/logos";
  import type { Account, AccountStatus, AgentDefinition, FormOptions } from "../lib/protocol";

  let { path, fallback, fixed = false, client, providers }: { path: string; fallback: string; fixed?: boolean; client: Client; providers?: () => void } = $props();

  const colors = { "claude-code": "#d97757", api: "#d97757", codex: "var(--text)", muse: "#3b8cff", gemini: "#8ab4f8" };
  const efforts: Record<string, string> = { low: "Baixo", medium: "Médio", high: "Alto", xhigh: "Muito alto", max: "Máximo" };

  let open = $state(false);
  let levels = $state(false);
  let data = $state.raw<{ agent: AgentDefinition; options: FormOptions; accounts: Account[] } | null>(null);
  let shown = $state("");
  let search = $state("");
  let failed = $state("");
  let saving = $state(false);
  let emails = $state<Record<string, string>>({});
  let root = $state<HTMLDivElement>();

  async function load() {
    const [agent, options, accounts] = await Promise.all([
      client.call<AgentDefinition>("agent.get", { path }),
      client.call<FormOptions>("form"),
      client.call<Account[]>("account.list"),
    ]);
    data = { agent, options, accounts: accounts.filter((a) => options.models.some((m) => m.provider === a.id)) };
    if (!shown) shown = agent.provider || data.accounts[0]?.id || "";
  }
  const fail = (e: Error) => (failed = e.message);

  // Known from the start, for the button to say what answers.
  $effect(() => void load().catch(fail));

  // Who is logged in takes a while to ask: only of the account on screen.
  $effect(() => {
    const id = shown;
    if (!open || !id || id in emails || data?.accounts.find((a) => a.id === id)?.kind === "api") return;
    emails[id] = "";
    client.call<AccountStatus>("account.check", { id }).then((s) => (emails[id] = s.email ?? ""), () => {});
  });

  const account = $derived(data?.accounts.find((a) => a.id === shown));
  const current = $derived(data?.accounts.find((a) => a.id === data?.agent.provider));
  const named = (provider: string, model: string) => data?.accounts.find((a) => a.id === provider)?.models.find((m) => m.id === model)?.name || model;
  const label = $derived(data?.agent.model ? named(data.agent.provider, data.agent.model) : fallback);
  const list = $derived(
    (data?.options.models ?? []).filter((m) => m.provider === shown && `${named(m.provider, m.model)} ${m.model}`.toLowerCase().includes(search.trim().toLowerCase())),
  );
  // The engine puts first what a new agent starts with.
  const preset = $derived(data?.options.models[0]);

  async function set(provider: string, backend: string, model: string, effort: string) {
    if (saving) return;
    saving = true;
    failed = "";
    try {
      await client.call("model.set", { path, provider, backend, model, effort });
      await load();
    } catch (e) {
      fail(e as Error);
    }
    saving = false;
  }

  function toggle() {
    open = !open;
    levels = false;
    search = failed = "";
    if (open) load().then(() => (shown = data?.agent.provider || shown), fail);
  }
  const outside = (e: PointerEvent) => (open || levels) && !root?.contains(e.target as Node) && (open = levels = false);
  // Claude Code and Codex have an effort to choose.
  const thinks = $derived(!!data && !fixed && ["claude-code", "codex"].includes(data.agent.backend ?? ""));
  const focus = (node: HTMLElement) => node.focus();
</script>

<svelte:window onpointerdown={outside} />

{#snippet logo(kind: Account["kind"], size: number)}
  <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" style:color={colors[kind]}><path d={logos[kind]} /></svg>
{/snippet}

{#snippet caret()}
  <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M2 4l3 3 3-3" /></svg>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions (Escape closes what is inside) -->
<div class="picker" bind:this={root} onkeydown={(e) => e.key === "Escape" && (open = levels = false)}>
  <button type="button" class="current" aria-haspopup="dialog" aria-expanded={open} title="Trocar o modelo ou a conta" onclick={toggle}>
    {#if current}{@render logo(current.kind, 16)}{/if}
    <b>{label || "Modelo"}</b>
    {@render caret()}
  </button>
  {#if thinks}
    <span class="sep" aria-hidden="true"></span>
    <button type="button" class="current" aria-expanded={levels} title="Esforço: quanto o modelo pensa antes de responder" disabled={saving} onclick={() => ((levels = !levels), (open = false))}>
      <span>{data!.agent.effort ? (efforts[data!.agent.effort] ?? data!.agent.effort) : "Padrão"}</span>
      {@render caret()}
    </button>
    {#if levels}
      <div class="levels">
        {#each ["", ...data!.options.efforts] as effort (effort)}
          <button type="button" aria-pressed={data!.agent.effort === effort} onclick={() => ((levels = false), set(data!.agent.provider, data!.agent.backend, data!.agent.model, effort))}>{effort ? (efforts[effort] ?? effort) : "Padrão"}</button>
        {/each}
      </div>
    {/if}
  {/if}
  {#if open}
    <div class="pop" role="dialog" aria-label="Modelo e conta">
      <div class="rail">
        {#each data?.accounts ?? [] as a, i (a.id)}
          <button type="button" aria-label={a.label} title={a.label} aria-pressed={a.id === shown} onclick={() => (shown = a.id)}>
            {@render logo(a.kind, 20)}
            {#if data!.accounts.filter((o) => o.kind === a.kind).length > 1}<small>{data!.accounts.slice(0, i + 1).filter((o) => o.kind === a.kind).length}</small>{/if}
          </button>
        {/each}
        {#if providers}
          <button type="button" class="more" aria-label="Adicionar conta" title="Adicionar conta" onclick={providers}>+</button>
        {/if}
      </div>
      <div class="main">
        {#if account}
          <div class="who">
            <b>{account.label}</b>
            <span>{emails[account.id] || (account.kind === "api" ? `Chave ${account.keyHint ?? "de API"}` : "Claude Code")}</span>
          </div>
        {/if}
        <input class="field" aria-label="Pesquisar modelos" placeholder="Pesquisar modelos" bind:value={search} {@attach focus} />
        <div class="models" role="radiogroup" aria-label="Modelo">
          {#each list as m (m.model)}
            {const on = $derived(data!.agent.provider === m.provider && data!.agent.model === m.model)}
            <button type="button" role="radio" aria-checked={on} disabled={saving} onclick={() => !on && set(m.provider, m.backend, m.model, data!.agent.effort)}>
              <span class="mark">{#if on}<svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-width="2"><path d="M2 5.2l2 2L8 3" /></svg>{/if}</span>
              <span class="name">{named(m.provider, m.model)}</span>
              {#if preset && preset.provider === m.provider && preset.model === m.model}<span class="tag">padrão</span>{/if}
            </button>
          {:else}
            <p>{data ? "Nenhum modelo aqui." : "Carregando…"}</p>
          {/each}
        </div>
        {#if failed}<p class="error" role="alert">{failed}</p>{/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .picker { position: relative; display: flex; align-items: center; gap: 6px; min-width: 0; }
  .current { display: flex; align-items: center; gap: 6px; max-width: 260px; height: 28px; padding: 0 9px; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .current:hover, .current[aria-expanded="true"] { background: var(--active); color: var(--text); }
  .current b { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; color: var(--text); }
  .current svg { flex: none; }
  .pop { position: absolute; z-index: 5; left: 0; bottom: calc(100% + 10px); width: 380px; max-width: calc(100vw - 32px); height: min(460px, 60vh); display: flex; overflow: hidden; border: 1px solid var(--edge); border-radius: 14px; background: var(--raised); box-shadow: 0 14px 40px light-dark(#00000026, #000000a0); color: var(--text); }
  .rail { width: 54px; flex: none; display: flex; flex-direction: column; align-items: center; gap: 4px; padding: 8px 0; border-right: 1px solid var(--line); overflow-y: auto; }
  .rail button { position: relative; width: 38px; height: 38px; flex: none; display: grid; place-items: center; border: 1px solid transparent; border-radius: 10px; background: none; color: var(--muted); }
  .rail button:hover { background: var(--active); }
  .rail button[aria-pressed="true"] { border-color: var(--edge); background: var(--active); }
  .rail small { position: absolute; right: 2px; bottom: 0; font-size: 10px; font-weight: 700; color: var(--text); }
  .more { font-size: 20px; }
  .main { flex: 1; min-width: 0; display: flex; flex-direction: column; padding: 10px 8px 0; }
  .who { display: flex; flex-direction: column; padding: 0 8px 8px; line-height: 1.4; }
  .who b { font-size: 15px; }
  .who span { overflow: hidden; text-overflow: ellipsis; color: var(--muted); font-size: 12.5px; }
  input { min-height: 34px; flex: none; background: var(--active); border: 0; border-radius: 9px; }
  .models { flex: 1; min-height: 0; overflow-y: auto; padding: 6px 0; }
  .models button { width: 100%; display: flex; align-items: center; gap: 10px; min-height: 34px; padding: 0 8px; border: 0; border-radius: 8px; background: none; text-align: left; }
  .models button:hover:not(:disabled) { background: var(--active); }
  .mark { width: 17px; height: 17px; flex: none; display: grid; place-items: center; border: 1.5px solid var(--muted); border-radius: 50%; }
  [aria-checked="true"] .mark { border-color: var(--text); background: var(--text); color: var(--canvas); }
  .name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tag { padding: 0 8px; border-radius: 10px; background: var(--active); color: var(--muted); font-size: 12px; }
  p { margin: 0; padding: 6px 8px; font-size: 13px; }
  .sep { flex: none; width: 1px; height: 16px; background: var(--line); }
  .levels { display: flex; flex-direction: column; position: absolute; z-index: 5; right: 0; bottom: calc(100% + 10px); width: 150px; padding: 6px; border: 1px solid var(--edge); border-radius: 14px; background: var(--raised); box-shadow: 0 12px 32px light-dark(#00000026, #0009); color: var(--text); }
  .levels button { width: 100%; padding: 6px 8px; border: 0; border-radius: 8px; background: none; text-align: left; }
  .levels button:hover, .levels button[aria-pressed="true"] { background: var(--active); }
</style>
