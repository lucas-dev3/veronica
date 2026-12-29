<!-- One account: its name, which models it offers, and taking it out. -->
<script lang="ts">
  import { modal } from "../lib/dialog";
  import { onMount } from "svelte";
  import { icons } from "../lib/icons";
  import { logos } from "../lib/logos";
  import type { Account, Agent } from "../lib/protocol";
  import { modelName, stateText } from "../lib/providers";
  import { seen } from "../lib/running.svelte";
  import { displayName } from "../lib/view";
  import Avatar from "./Avatar.svelte";

  let {
    account,
    provider,
    team,
    siblings,
    change,
    check,
    close,
  }: {
    account: Account;
    provider: { name: string; color: string };
    team: Agent[];
    /** How many accounts the provider has. */
    siblings: number;
    /** Runs one change; says why when it did not happen. */
    change: (method: string, params: object) => Promise<{ warning?: string; error?: string }>;
    check: () => void;
    close: (removed?: string) => void;
  } = $props();

  let dialog: HTMLDialogElement;
  // svelte-ignore state_referenced_locally (the name being typed)
  let name = $state(account.label);
  let note = $state<{ text: string; bad?: boolean } | null>(null);
  let removing = $state(false);
  let busy = $state(false);
  let gone: string | undefined;

  onMount(() => dialog.showModal());

  const status = $derived(seen.statuses[account.id]);
  const groups = $derived(
    [
      { title: "Versões", models: account.models.filter((m) => !modelName(m).alias) },
      { title: "Atalhos", models: account.models.filter((m) => modelName(m).alias) },
    ].filter((g) => g.models.length),
  );
  // Who goes elsewhere when this account is gone.
  const moving = $derived(account.agents.length === 1 ? "1 agente" : account.agents.length ? `${account.agents.length} agentes` : "");
  const active = $derived(account.models.filter((m) => m.enabled).length);

  async function run(method: string, params: object, done = "") {
    note = null;
    const result = await change(method, { id: account.id, ...params });
    if (result.error) note = { text: result.error, bad: true };
    else if (done) note = { text: done };
    return result;
  }

  async function toggle(id: string, input: HTMLInputElement) {
    const on = input.checked;
    if ((await run("account.models", { enabled: { [id]: on } })).error) input.checked = !on;
  }

  async function rename(event: SubmitEvent) {
    event.preventDefault();
    await run("account.rename", { label: name }, "Nome salvo.");
  }

  async function remove() {
    busy = true;
    const result = await run("account.remove", {});
    busy = false;
    if (result.error) return;
    gone = result.warning;
    dialog.close();
  }
</script>

<dialog bind:this={dialog} {@attach modal} onclose={() => close(gone)} aria-labelledby="account-title" style:--own={provider.color}>
  <header>
    <span class="logo" aria-hidden="true">
      <svg width="22" height="22" viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd"><path d={logos[account.kind]} /></svg>
    </span>
    <div class="who">
      <h2 id="account-title">{account.label}</h2>
      <span class={status && status.state !== "logada" ? "warn" : "muted"}>
        {provider.name} · {account.kind === "api" ? "chave guardada no WSL" : stateText(status)}
      </span>
    </div>
    <button type="button" class="x" aria-label="Fechar janela" onclick={() => dialog.close()}>
      <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M6 6l12 12M18 6L6 18" /></svg>
    </button>
  </header>

  <div class="body">
    <form onsubmit={rename}>
      <label>Nome da conta <input class="field" required maxlength="80" bind:value={name} /></label>
      <button class="save" aria-label="Salvar nome" title="Salvar nome" disabled={!name.trim() || name.trim() === account.label}>
        <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d={icons.save} /></svg>
      </button>
    </form>

    <section aria-labelledby="models-title">
      <div class="subhead">
        <h3 id="models-title">Modelos</h3>
        {#if account.models.length}<span class="muted count">{active} de {account.models.length} ativos</span>{/if}
      </div>
      {#if account.models.length}
        <p class="muted">Só os ativos aparecem na hora de escolher o modelo de um agente.</p>
        {#each groups as g (g.title)}
          <h4>{g.title}</h4>
          <ul>
            {#each g.models as m (m.id)}
              {const shown = $derived(modelName(m))}
              <li>
                <label>
                  <span class="model"><b id="model-{m.id}">{shown.name}</b>{#if shown.detail}<span class="muted">{shown.detail}</span>{/if}</span>
                  <input type="checkbox" role="switch" aria-labelledby="model-{m.id}" checked={m.enabled} onchange={(e) => toggle(m.id, e.currentTarget)} />
                </label>
              </li>
            {/each}
          </ul>
        {/each}
        {#if !active}<p class="warn" role="status">Sem modelo ativo, nenhum agente pode escolher um modelo desta conta.</p>{/if}
      {:else}
        <p class="muted">Ainda não há lista de modelos para o {provider.name}. Ela chega quando os agentes passarem a responder por ele.</p>
      {/if}
    </section>

    <section aria-labelledby="team-title">
      <h3 id="team-title">Quem usa esta conta</h3>
      {#if team.length}
        <div class="team">
          {#each team as g (g.path)}
            <span class="member"><Avatar path={g.path} name={g.name} size={22} avatar={g.avatar} avatarColor={g.avatarCor} />{displayName(g.name)}</span>
          {/each}
        </div>
      {:else}
        <p class="muted">Nenhum agente ainda.</p>
      {/if}
      {#if siblings > 1}
        {#if account.default}
          <p class="muted">É a conta principal: quem não escolhe uma conta trabalha nesta.</p>
        {:else}
          <button type="button" class="pill" onclick={() => run("account.default", {}, "Agora é a principal.")}>Tornar principal</button>
        {/if}
      {/if}
    </section>
  </div>

  <footer>
    {#if note}<p class={["note", note.bad && "error"]} role="status">{note.text}</p>{/if}
    {#if removing}
      <span class="muted ask">
        Remover {account.label} da Veronica?
        {#if moving}
          {account.agents.length === 1 ? (siblings > 1 ? "1 agente passa para a conta principal." : "1 agente fica sem conta até você adicionar outra.") : siblings > 1 ? `${moving} passam para a conta principal.` : `${moving} ficam sem conta até você adicionar outra.`}
        {/if}
      </span>
      <button type="button" class="pill" onclick={() => (removing = false)}>Manter</button>
      <button type="button" class="pill danger" disabled={busy} onclick={remove}>Remover mesmo</button>
    {:else}
      <button type="button" class="pill danger" onclick={() => (removing = true)}>Remover conta</button>
      <span class="spacer"></span>
      {#if account.kind !== "api"}<button type="button" class="pill" disabled={!status} onclick={check}>Conferir de novo</button>{/if}
      <button type="button" class="primary" onclick={() => dialog.close()}>Pronto</button>
    {/if}
  </footer>
</dialog>

<style>
  dialog { width: min(620px, calc(100vw - 32px)); height: fit-content; max-height: calc(100vh - 64px); padding: 0; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); overflow: hidden; }
  dialog[open] { display: flex; flex-direction: column; }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  header { display: flex; align-items: center; gap: 12px; padding: 16px 18px; border-bottom: 1px solid var(--line); }
  .logo { width: 40px; height: 40px; flex: none; display: grid; place-items: center; border-radius: 12px; background: color-mix(in srgb, var(--own) 14%, var(--raised)); color: var(--own); }
  .who { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .who span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; }
  h2 { margin: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 16px; font-weight: 650; }
  .x { width: 32px; height: 32px; flex: none; display: grid; place-items: center; border: 0; border-radius: 9px; background: none; color: var(--muted); }
  .x:hover { background: var(--active); color: var(--text); }
  .body { min-height: 0; overflow-y: auto; padding: 18px; display: flex; flex-direction: column; gap: 26px; }
  form { display: flex; align-items: flex-end; gap: 10px; }
  form label { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 4px; color: var(--muted); font-size: 12px; }
  form .field { color: var(--text); font-size: 14px; }
  .save { width: 40px; height: 40px; flex: none; display: grid; place-items: center; border: 1px solid var(--line); border-radius: 12px; background: none; }
  .save:hover:not(:disabled) { background: var(--raised); }
  .subhead { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
  h3 { margin: 0 0 4px; font-size: 14px; font-weight: 650; }
  h4 { margin: 14px 0 2px; color: var(--muted); font-size: 12px; font-weight: 600; }
  p { margin: 0 0 8px; max-width: 65ch; font-size: 13px; }
  .count { font-size: 12px; font-variant-numeric: tabular-nums; }
  ul { list-style: none; margin: 0; padding: 0; }
  li + li { border-top: 1px solid var(--line); }
  li label { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 8px 0; cursor: pointer; }
  .model { min-width: 0; display: flex; flex-direction: column; line-height: 1.35; }
  .model b { font-weight: 600; }
  .model span { overflow-wrap: anywhere; font-size: 12px; }
  .team { display: flex; flex-wrap: wrap; gap: 8px; margin: 4px 0 10px; }
  .member { display: flex; align-items: center; gap: 6px; padding: 3px 10px 3px 4px; border: 1px solid var(--line); border-radius: 16px; font-size: 13px; }
  footer { display: flex; align-items: center; justify-content: flex-end; flex-wrap: wrap; gap: 10px; padding: 12px 18px; border-top: 1px solid var(--line); }
  .ask { flex: 1; min-width: 0; font-size: 13px; }
  .note { width: 100%; margin: 0; }
  .note:not(.error) { color: var(--ok); }
  .warn { color: var(--warn); }
  .danger { color: var(--danger); }
</style>
