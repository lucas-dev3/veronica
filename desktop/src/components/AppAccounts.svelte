<!-- The accounts added to one app, besides the first: adding, naming, fixing,
     and taking away. -->
<script lang="ts">
  import { byForm, label, type App } from "../lib/apps";
  import NameDialog from "./NameDialog.svelte";

  let {
    app,
    others,
    marked,
    busy,
    problem,
    add,
    rename,
    connect,
    edit,
    leave,
  }: {
    /** The first account of the app. */
    app: App;
    others: App[];
    /** The apps of each agent, by path; null until read. */
    marked: Record<string, string[]> | null;
    busy: (id: string) => boolean;
    problem: (account: App) => string;
    /** Both refuse a name by throwing why. */
    add: (name: string) => Promise<unknown>;
    rename: (id: string, name: string) => Promise<unknown>;
    connect: (id: string) => void;
    edit: (account: App) => void;
    leave: (account: App) => void;
  } = $props();

  /** The name being asked: of a new account, or of the one with this id. */
  let naming = $state.raw<{ id?: string; value: string } | null>(null);

  const users = (id: string) => Object.values(marked ?? {}).filter((apps) => apps.includes(id)).length;
</script>

{#if app.state === "connected" || others.length}
  <h2>Outras contas</h2>
  <ul class="box">
    {#each others as account (account.id)}
      {const waiting = $derived(busy(account.id))}
      {const why = $derived(problem(account))}
      {const used = $derived(users(account.id))}
      <li>
        <div class="what">
          <b>{account.account}</b>
          {#if waiting}
            <span class="muted">Autorize o acesso no navegador…</span>
          {:else if why}
            <span class="error" role="alert">{why}</span>
          {:else}
            <span class="muted">{account.state === "connected" ? "Conectado" : "Desconectado"}</span>
          {/if}
        </div>
        {#if waiting}
          <button class="pill" aria-label="Continuar a conexão de {label(account)}" onclick={() => connect(account.id)}>Continuar</button>
        {:else}
          <button class="quiet danger" aria-label="Remover {label(account)}" onclick={() => leave(account)}>Remover</button>
          {#if app.id !== "elevenlabs"}<button class="quiet" aria-label="Renomear {label(account)}" onclick={() => (naming = { id: account.id, value: account.account ?? "" })}>Renomear</button>{/if}
          {#if account.form}<button class="pill" aria-label="Editar {label(account)}" onclick={() => edit(account)}>Editar</button>{/if}
          {#if account.state !== "connected" && !byForm(account)}
            <button class="primary" aria-label="Reconectar {label(account)}" onclick={() => connect(account.id)}>Reconectar</button>
          {/if}
          {#if marked}
            <span class="muted">{used === 1 ? "1 agente" : `${used} agentes`}</span>
          {/if}
        {/if}
      </li>
    {/each}
    <!-- The call speaks with one login of ElevenLabs. -->
    {#if app.state === "connected" && app.id !== "elevenlabs"}
      <li>
        <span class="what muted">{others.length ? "Cada conta é adicionada à parte nos agentes." : `Use mais de uma conta do ${app.name}, como trabalho e pessoal.`}</span>
        <button class="pill" onclick={() => (naming = { value: "" })}>Adicionar conta</button>
      </li>
    {/if}
  </ul>
{/if}

{#if naming}
  {const id = $derived(naming?.id)}
  <NameDialog
    title={id ? "Renomear a conta" : `Outra conta do ${app.name}`}
    value={naming.value}
    action={id ? "Salvar" : "Continuar"}
    max={40}
    save={(name) => (id ? rename(id, name) : add(name))}
    close={() => (naming = null)}
  />
{/if}

<style>
  h2 { margin: 28px 0 8px; font-size: 14px; font-weight: 600; }
  .box { margin: 0; padding: 0; list-style: none; border-radius: 12px; background: var(--raised); }
  li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; min-height: 62px; padding: 10px 14px; }
  li + li { border-top: 1px solid var(--line); }
  .what { flex: 1; min-width: 160px; display: flex; flex-direction: column; overflow-wrap: anywhere; }
  .what b { font-weight: 600; }
  .what span, span.what { font-size: 13px; }
  button { flex: none; }
  .pill { background: var(--active); }
  .quiet { padding: 6px 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .quiet:hover { background: var(--active); color: var(--text); }
  .quiet.danger:hover { color: var(--danger); }
</style>
