<!-- The store of the services the team will reach: finding one, connecting in
     the browser and leaving. -->
<script module lang="ts">
  /** Addresses already sent to the browser: coming back here opens nothing again. */
  const opened = new Set<string>();
</script>

<script lang="ts">
  import { onMount } from "svelte";
  import { about, accounts, byForm, cards, categories, count, label, matching, shelves, tabs, usable, users, type App, type Field, type Tab } from "../lib/apps";
  import type { Client } from "../lib/client";
  import type { Agent, AgentDefinition } from "../lib/protocol";
  import { icons } from "../lib/icons";
  import { follow, running, seen } from "../lib/running.svelte";
  import { openLink } from "../transport";
  import AppAccounts from "./AppAccounts.svelte";
  import AppPage from "./AppPage.svelte";
  import AppLogo from "./AppLogo.svelte";
  import Confirm from "./Confirm.svelte";
  import ConnectDialog from "./ConnectDialog.svelte";
  import NameDialog from "./NameDialog.svelte";
  import ServerDialog from "./ServerDialog.svelte";

  let {
    call,
    logins,
    agents,
    ask,
    configure,
  }: { call: Client["call"]; logins: Record<string, string>; agents: Agent[]; ask: (path: string, text: string) => void; configure: (path: string) => void } = $props();

  /** The app whose page is open; empty on the store. */
  let viewing = $state("");
  const page = $derived(seen.apps?.find((a) => a.id === viewing));

  let failed = $state("");
  let leaving = $state.raw<App | null>(null);
  let search = $state("");
  /** The category chosen; null shows all. */
  let only = $state<string | null>(null);
  let tab = $state<Tab>("all");
  const found = $derived(matching(cards(seen.apps ?? []), search, only));
  const shown = $derived(shelves(found, tab));
  /** An account being added: the engine lists it only once it logs in. */
  let pending = $state.raw<App | null>(null);
  const find = (id: string) => seen.apps?.find((a) => a.id === id) ?? (pending?.id === id ? pending : undefined);
  /** The app or account whose connection window is open. */
  let asked = $state("");
  const asking = $derived(find(asked));
  /** The form open: of an app, or of a new server. */
  let form = $state.raw<{ id: string; title: string; fields: Field[]; own: boolean } | null>(null);

  /** Connecting opens what the app asks for: its form or the browser. */
  function start(id: string) {
    const app = find(id);
    if (app && byForm(app)) edit(app);
    else asked = id;
  }
  const edit = (app: App) => (form = { id: app.id, title: label(app), fields: app.form!, own: !!app.own });

  async function addAccount(app: App, name: string) {
    const added = await call<{ id: string; fields?: Field[] }>("app.account", { id: app.id, name });
    pending = { id: added.id, name: app.name, of: app.id, account: name.trim(), state: "disconnected", reason: "", form: added.fields };
    start(added.id);
  }

  async function rename(id: string, name: string) {
    await call("app.rename", { id, name });
    await load();
  }
  /** The first account being renamed. */
  let renaming = $state.raw<App | null>(null);

  async function add() {
    failed = "";
    try {
      form = { id: "custom", title: "", fields: await call<Field[]>("app.form"), own: true };
    } catch (e) {
      failed = (e as Error).message;
    }
  }

  async function saved(id: string, browser: boolean) {
    form = null;
    await load();
    running.failed[key(id)] = "";
    if (browser) asked = id;
  }

  /** Logins cancelled here: how they end is no news. */
  const quit: Record<string, boolean> = {};

  async function load() {
    try {
      seen.apps = await call<App[]>("app.list");
    } catch (e) {
      failed = `Não deu para ler os apps: ${(e as Error).message}`;
    }
  }

  /** The apps of each agent, by path; null until read. The fixed one has none. */
  let marked = $state.raw<Record<string, string[]> | null>(null);
  async function loadMarked() {
    try {
      const read = agents.filter((a) => !a.fixed).map(async (a) => [a.path, (await call<AgentDefinition>("agent.get", { path: a.path })).mcp ?? []] as const);
      marked = Object.fromEntries(await Promise.all(read));
    } catch (e) {
      failed = `Não deu para ler os agentes: ${(e as Error).message}`;
    }
  }

  onMount(() => {
    void load();
    void loadMarked();
  });

  const key = (id: string) => `app ${id}`;
  /** The address of the login that waits, once the engine gives it. */
  const address = (id: string) => (running.busy[key(id)] && logins[id] !== running.busy[key(id)]!.before ? logins[id] : undefined);

  function open(url: string) {
    openLink(url, false).catch(() => (failed = "Não deu para abrir o navegador. Copie o endereço e abra você."));
  }

  $effect(() => {
    for (const app of [...(seen.apps ?? []), ...(pending ? [pending] : [])]) {
      const url = address(app.id);
      if (url && !opened.has(url)) {
        opened.add(url);
        open(url);
      }
    }
  });

  function connect(id: string) {
    failed = "";
    quit[id] = false;
    return follow(key(id), logins[id], async () => {
      try {
        await call("app.connect", { id });
      } catch (e) {
        if (!quit[id]) throw e;
      } finally {
        await load();
      }
    });
  }

  async function send(method: string, id: string) {
    failed = "";
    quit[id] = true;
    try {
      await call(method, { id });
      running.failed[key(id)] = "";
    } catch (e) {
      failed = (e as Error).message;
    }
    await load();
  }

  /** Leaving the window with a login under way gives it up. */
  function dismiss() {
    if (running.busy[key(asked)]) void send("app.cancel", asked);
    asked = "";
  }
</script>

{#if page}
  {#if failed}<p class="error" role="alert">{failed}</p>{/if}
  <AppPage
    app={page}
    {agents}
    {marked}
    waiting={!!running.busy[key(page.id)]}
    problem={running.failed[key(page.id)] || (page.state === "error" ? page.reason || "não deu para usar o app" : "")}
    back={() => (viewing = "")}
    connect={() => start(page.id)}
    edit={page.form ? () => edit(page) : undefined}
    leave={() => (leaving = page)}
    {configure}
    rename={page.cli || page.own || (page.state === "disconnected" && accounts(seen.apps ?? [], page.id).length === 1) ? undefined : () => (renaming = page)}
    overall={cards(accounts(seen.apps ?? [], page.id))[0].state}
    ready={usable(seen.apps ?? [], page.id)}
    {ask}
  >
    {#if !page.cli && !page.own}
      <AppAccounts
        app={page}
        others={accounts(seen.apps ?? [], page.id).slice(1)}
        {marked}
        busy={(id) => !!running.busy[key(id)]}
        problem={(a) => running.failed[key(a.id)] || (a.state === "error" ? a.reason || "não deu para usar a conta" : "")}
        add={(name) => addAccount(page, name)}
        {rename}
        connect={start}
        {edit}
        leave={(a) => (leaving = a)}
      />
    {/if}
  </AppPage>
{:else}
<header>
  <div class="title">
    <h1>Apps</h1>
    <p class="muted">Os serviços que os seus agentes podem consultar e alterar. Conecte as contas aqui e adicione na página de cada agente.</p>
  </div>
  <div class="find">
    <div class="search">
      <svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d={icons.search} /></svg>
      <input class="field" type="search" aria-label="Pesquisar apps" placeholder="Pesquisar apps" bind:value={search} />
    </div>
    <select class="field" aria-label="Categoria" value={only ?? ""} onchange={(e) => (only = e.currentTarget.value || null)}>
      <option value="">Todas as categorias</option>
      {#each categories as name (name)}<option value={name}>{name}</option>{/each}
    </select>
    <button class="pill" onclick={add}>Adicionar servidor</button>
  </div>
</header>

<div class="tabs" role="group" aria-label="Situação">
  {#each tabs as [id, label] (id)}
    <button aria-pressed={tab === id} onclick={() => (tab = id)}>{label}<span>{count(found, id)}</span></button>
  {/each}
</div>

{#if failed}<p class="error" role="alert">{failed}</p>{/if}

{#if !seen.apps}
  {#if !failed}<p class="muted">Lendo os apps…</p>{/if}
{:else}
  {#each shown as shelf (shelf.title)}
    <section aria-label={shelf.title}>
      <h2>{shelf.title}<span>{shelf.apps.length}</span></h2>
      <ul>
        {#each shelf.apps as app (app.id)}
          {const waiting = $derived(running.busy[key(app.id)])}
          {const problem = $derived(running.failed[key(app.id)] || (app.state === "error" ? app.reason || "não deu para usar o app" : ""))}
          {const used = $derived(users(marked ?? {}, accounts(seen.apps ?? [], app.id).map((a) => a.id)))}
          <!-- The card is as its worst account; reconnecting here is only the first's. -->
          {const broken = $derived(seen.apps?.find((a) => a.id === app.id)?.state === "error")}
          <li>
            <div class="head">
              <AppLogo id={app.id} name={app.name} size={34} />
              <div class="who">
                <h3><button class="open" onclick={() => (viewing = app.id)}>{app.name}</button></h3>
              </div>
              {#if waiting || app.state !== "disconnected"}
                <span class={["state", waiting ? "" : app.state]}>{waiting ? "Aguardando" : app.state === "connected" ? "Conectado" : "Com erro"}</span>
              {/if}
            </div>
            {#if problem && !waiting}
              <p class="about error" role="alert">{problem}</p>
            {:else}
              <p class="about">{waiting ? "Autorize o acesso no navegador para terminar." : about(app.id)}</p>
            {/if}
            <div class="foot">
              <span>{!marked || app.state === "disconnected" ? "" : used === 1 ? "1 agente" : `${used} agentes`}</span>
              {#if waiting}
                <button class="pill" aria-label="Continuar a conexão com {app.name}" onclick={() => (asked = app.id)}>Continuar</button>
              {:else if app.state === "disconnected"}
                <button class="pill" aria-label="Conectar {app.name}" onclick={() => start(app.id)}>Conectar</button>
              {:else}
                {#if broken}
                  <button class="gear" aria-label="Configurar o {app.name}" title="Configurar" onclick={() => (viewing = app.id)}><svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d={icons.gear} /></svg></button>
                  <button class="primary" aria-label="Conectar {app.name} de novo" onclick={() => start(app.id)}>Reconectar</button>
                {:else}
                  <button class="pill" aria-label="Configurar o {app.name}" onclick={() => (viewing = app.id)}>Configurar</button>
                {/if}
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    </section>
  {:else}
    <p class="muted empty">Nenhum app aqui com esses filtros. <button class="pill" onclick={() => ((search = ""), (only = null), (tab = "all"))}>Ver todos</button></p>
  {/each}
{/if}
{/if}

{#if asking}
  <ConnectDialog
    app={{ ...asking, name: label(asking) }}
    waiting={!!running.busy[key(asking.id)]}
    url={address(asking.id)}
    problem={running.failed[key(asking.id)] ?? ""}
    connect={() => connect(asked)}
    {open}
    close={dismiss}
  />
{/if}

{#if form}
  <ServerDialog {...form} {call} {saved} close={() => (form = null)} />
{/if}

{#if renaming}
  <NameDialog title="Renomear a conta" value={renaming.account ?? ""} action="Salvar" max={40} save={(name) => rename(renaming!.id, name)} close={() => (renaming = null)} />
{/if}

{#if leaving}
  <Confirm
    title={leaving.own || leaving.of ? `Remover o ${label(leaving)}?` : `Desconectar o ${label(leaving)}?`}
    text={leaving.of ? "A conta, o login e as permissões dela são apagados deste computador. As outras continuam." : leaving.own ? "O servidor e o que foi guardado dele são apagados deste computador." : "O que foi guardado é apagado deste computador. Para usar de novo, é preciso conectar."}
    action={leaving.own || leaving.of ? "Remover" : "Desconectar"}
    run={() => {
      if (!leaving) return;
      if (leaving.own) viewing = "";
      void send("app.disconnect", leaving.id);
    }}
    close={() => (leaving = null)}
  />
{/if}

<style>
  header { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px 24px; }
  .title { min-width: 0; }
  h1 { margin: 0; font-size: 22px; font-weight: 600; }
  .title p { margin: 2px 0 0; }
  .find { display: flex; flex-wrap: wrap; gap: 8px; }
  .search { position: relative; }
  .search svg { position: absolute; left: 12px; top: 50%; translate: 0 -50%; color: var(--muted); pointer-events: none; }
  .find .field { height: 36px; min-height: 0; padding-block: 0; font-size: 13px; }
  .search .field { width: 240px; padding-left: 34px; }
  .find select { width: auto; }
  .tabs { display: flex; flex-wrap: wrap; gap: 4px 22px; margin-top: 16px; border-bottom: 1px solid var(--line); }
  .tabs button { display: flex; align-items: center; gap: 6px; padding: 8px 0; margin-bottom: -1px; border: 0; border-bottom: 2px solid transparent; background: none; color: var(--muted); }
  .tabs button:hover { color: var(--text); }
  .tabs button[aria-pressed="true"] { border-bottom-color: var(--text); color: var(--text); font-weight: 600; }
  .tabs span, h2 span { min-width: 20px; padding: 1px 6px; border-radius: 8px; background: var(--raised); color: var(--muted); font-size: 11px; font-weight: 500; text-align: center; font-variant-numeric: tabular-nums; }
  section { margin-top: 28px; }
  section:first-of-type { margin-top: 20px; }
  h2 { display: flex; align-items: center; gap: 8px; margin: 0 0 10px; font-size: 14px; font-weight: 600; }
  ul { display: grid; grid-template-columns: repeat(auto-fill, minmax(256px, 1fr)); gap: 12px; margin: 0; padding: 0; list-style: none; }
  li { display: flex; flex-direction: column; min-width: 0; padding: 14px; border: 1px solid var(--line); border-radius: 12px; background: color-mix(in srgb, var(--raised) 55%, var(--canvas)); }
  li { position: relative; }
  li:hover { border-color: var(--edge); }
  /* The whole card opens the app; its buttons stay above. */
  .open { max-width: 100%; overflow: hidden; text-overflow: ellipsis; padding: 0; border: 0; background: none; color: inherit; font: inherit; white-space: nowrap; }
  .open::after { content: ""; position: absolute; inset: 0; border-radius: 12px; }
  .foot button { position: relative; z-index: 1; }
  .head { display: flex; align-items: center; gap: 8px; }
  .who { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  h3 { margin: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 14px; font-weight: 600; }
  .state { flex: none; display: flex; align-items: center; gap: 5px; padding: 2px 6px; border-radius: 8px; background: var(--raised); color: var(--muted); font-size: 11px; white-space: nowrap; }
  .state::before { content: ""; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
  .state.connected { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
  .state.error { background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }
  /* The footers of a row stay level. */
  .about { flex: 1; margin: 10px 0 12px; min-height: 38px; color: var(--muted); font-size: 13px; line-height: 1.45; overflow-wrap: anywhere; }
  .about.error { color: var(--danger); }
  .foot { display: flex; align-items: center; justify-content: flex-end; gap: 6px; padding-top: 10px; border-top: 1px solid var(--line); }
  .foot span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted); font-size: 12px; }
  .gear { width: 30px; flex: none; display: grid; place-items: center; border: 0; border-radius: 9px; background: none; color: var(--muted); }
  .gear:hover { background: var(--active); color: var(--text); }
  .foot button { min-height: 30px; padding-block: 0; font-size: 13px; }
  .empty { margin-top: 20px; }
</style>
