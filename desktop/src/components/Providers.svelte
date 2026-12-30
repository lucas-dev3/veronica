<!-- Claude, ChatGPT, Muse and Gemini: downloading, logging in and each account. -->
<script lang="ts">
  import { onMount } from "svelte";
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import { logos } from "../lib/logos";
  import type { Account, AccountStatus, Agent, Login, ProviderUpdate } from "../lib/protocol";
  import { newAccount, providers, signIn, stateText, type Provider } from "../lib/providers";
  import { follow, running, seen } from "../lib/running.svelte";
  import { displayName } from "../lib/view";
  import AccountDialog from "./AccountDialog.svelte";
  import Avatar from "./Avatar.svelte";
  import LoginDialog from "./LoginDialog.svelte";

  let { call, agents, downloads, logins }: { call: Client["call"]; agents: Agent[]; downloads: Record<string, string>; logins: Record<string, Login> } = $props();

  /** The account whose window is open. */
  let editing = $state<string | null>(null);
  /** The account waiting for its key: Gemini has no login, only a key. */
  let keying = $state<string | null>(null);
  let keyFailed = $state("");
  let failed = $state("");
  // What the last action said, beside the provider it was about.
  let note = $state<{ id: string; text: string; bad?: boolean } | null>(null);
  /** Logins closed by the person: how they end is no news. */
  let quit = $state<Record<string, boolean>>({});
  let adding = $state<Record<string, boolean>>({});

  const installed = $derived(seen.installed);
  const accounts = $derived(seen.accounts);
  const statuses = $derived(seen.statuses);

  // Keys of the Anthropic come from an older install; the app does not add them.
  const cards = $derived([
    ...providers,
    ...(accounts.some((a) => a.kind === "api") ? [{ kind: "api" as const, name: "Chave da Anthropic", color: "#d4a27f", about: "Paga pelo uso." }] : []),
  ]);

  async function load() {
    const [list, found] = await Promise.all([call<{ kind: string; installed: boolean }[]>("provider.list"), call<Account[]>("account.list")]);
    seen.installed = Object.fromEntries(list.map((p) => [p.kind, p.installed]));
    seen.accounts = found;
  }

  /** The versions newer than the installed ones, by provider; it asks in the background and a failure shows nothing. */
  let newer = $state.raw<Record<string, { version: string; latest: string }>>({});
  let asked = 0;
  async function refreshUpdates() {
    const turn = ++asked;
    try {
      const list = await call<ProviderUpdate[]>("provider.updates");
      if (turn !== asked) return;
      newer = Object.fromEntries((list ?? []).filter((u) => u.installed && u.update && u.version && u.latest).map((u) => [u.kind, { version: u.version!, latest: u.latest! }]));
    } catch {
      if (turn === asked) newer = {};
    }
  }

  async function check(id: string) {
    seen.statuses[id] = undefined;
    try {
      seen.statuses[id] = await call<AccountStatus>("account.check", { id });
    } catch (e) {
      seen.statuses[id] = { state: "erro", detail: (e as Error).message };
    }
  }

  onMount(async () => {
    // Slow, and no news without it: the list does not wait.
    void refreshUpdates();
    try {
      await load();
      await Promise.all(accounts.filter((a) => a.kind !== "api").map((a) => check(a.id)));
    } catch (e) {
      failed = `Não deu para ler os provedores: ${(e as Error).message}`;
    }
  });

  const download = (kind: Provider) =>
    follow(`install ${kind}`, downloads[kind], async () => {
      await call("provider.install", { kind });
      await load();
      void refreshUpdates();
      await Promise.all(accounts.filter((a) => a.kind === kind).map((a) => check(a.id)));
    });

  const ask = (id: string) => ((keyFailed = ""), (keying = id));

  async function keep(id: string, key: string) {
    keyFailed = "";
    try {
      await call("account.key", { id, key });
      keying = null;
      await check(id);
    } catch (e) {
      keyFailed = (e as Error).message;
    }
  }

  function login(id: string) {
    if (accounts.find((a) => a.id === id)?.kind === "gemini") return Promise.resolve(ask(id));
    if (!running.busy[`login ${id}`]) quit[id] = false;
    return follow(`login ${id}`, logins[id], async () => {
      try {
        await signIn(call, id, (s) => (seen.statuses[id] = s));
      } catch (e) {
        if (!quit[id]) throw e;
      }
    });
  }

  // The login whose window is open: one that waits, or one that failed.
  const signing = $derived(accounts.find((a) => (running.busy[`login ${a.id}`] && !quit[a.id]) || running.failed[`login ${a.id}`]));

  function leave(id: string) {
    running.failed[`login ${id}`] = "";
    if (!running.busy[`login ${id}`]) return;
    quit[id] = true;
    cancel("account.cancel", { id }, `login ${id}`);
  }

  /** A new account of the provider, and straight to its login. */
  async function enter(kind: Provider) {
    // A second click, or one with a login of the provider open, adds nothing.
    if (adding[kind] || accounts.some((a) => a.kind === kind && running.busy[`login ${a.id}`])) return;
    adding[kind] = true;
    note = null;
    const made = newAccount(kind, accounts.map((a) => a.id));
    try {
      await call("account.add", { id: made.id, kind, label: made.label });
      await load();
    } catch (e) {
      note = { id: kind, text: (e as Error).message, bad: true };
      adding[kind] = false;
      return;
    }
    const done = login(made.id);
    adding[kind] = false;
    await done;
  }

  /** One change to an account, and the accounts read again. */
  async function change(method: string, params: object) {
    try {
      const result = await call<{ warning?: string } | null>(method, params);
      await load();
      return { warning: result?.warning };
    } catch (e) {
      return { error: (e as Error).message };
    }
  }

  async function cancel(method: string, params: object, key: string) {
    try {
      await call(method, params);
    } catch (e) {
      running.failed[key] = (e as Error).message;
    }
  }

  const using = (a: Account) => a.agents.map((path) => agents.find((g) => g.path === path)).filter((g) => g !== undefined);
</script>

<h1>Provedores</h1>
<p class="muted lead">De onde a sua equipe tira a cabeça. Nesta versão os agentes ainda não respondem.</p>

{#if failed}<p class="error" role="alert">{failed}</p>{/if}
{#if note?.id === "removed"}<p class="note" role="status">{note.text}</p>{/if}

{#if !installed}
  {#if !failed}<p class="muted">Procurando os provedores…</p>{/if}
{:else}
  {#each cards as p (p.kind)}
    {const mine = $derived(accounts.filter((a) => a.kind === p.kind))}
    {const got = $derived(p.kind === "api" || installed![p.kind])}
    {const key = $derived(`install ${p.kind}`)}
    <section class="card" style:--own={p.color}>
      <div class="line">
        <span class={["logo", !got && "asleep"]} aria-hidden="true">
          <svg width="23" height="23" viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd"><path d={logos[p.kind]} /></svg>
        </span>
        <div class="what">
          <h2>{p.name}</h2>
          <span class="muted">{p.about}</span>
        </div>
        {#if !got}
          {#if running.busy[key]}
            <button class="pill" onclick={() => cancel("provider.cancel", { kind: p.kind }, key)}>Cancelar</button>
          {:else}
            <span class="muted state">Ainda não baixado</span>
            <button class="primary" onclick={() => download(p.kind as Provider)}>Baixar</button>
          {/if}
        {:else if !mine.length}
          <button class="primary" onclick={() => enter(p.kind as Provider)}>Entrar</button>
        {:else if p.kind === "claude-code" || p.kind === "codex" || p.kind === "gemini"}
          <button class="pill add" disabled={mine.some((a) => running.busy[`login ${a.id}`])} onclick={() => enter(p.kind as Provider)}>
            <svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d={icons.plus} /></svg>
            Adicionar conta
          </button>
        {/if}
        {#if got && running.busy[key]}
          <button class="pill" onclick={() => cancel("provider.cancel", { kind: p.kind }, key)}>Cancelar</button>
        {:else if got && newer[p.kind]}
          <span class="muted state">{newer[p.kind].version} → {newer[p.kind].latest}</span>
          <button class="primary" aria-label="Atualizar {p.name}" onclick={() => download(p.kind as Provider)}>Atualizar</button>
        {/if}
      </div>

      {#if running.busy[key]}
        <p class="under progress" role="status">
          <span class="spinner" aria-hidden="true"></span>
          {downloads[p.kind] !== running.busy[key]?.before ? downloads[p.kind] : got ? "Atualizando… pode levar alguns minutos." : "Baixando… pode levar alguns minutos."}
        </p>
      {/if}
      {#if running.failed[key]}<p class="under error" role="alert">{running.failed[key]}</p>{/if}
      {#if note?.id === p.kind}<p class="under error" role="alert">{note.text}</p>{/if}

      {#each mine as a (a.id)}
        {const team = $derived(using(a))}
        {const waiting = $derived(running.busy[`login ${a.id}`])}
        {const status = $derived(statuses[a.id])}
        <div class="account">
          <div class="row">
            <button class="whole" aria-haspopup="dialog" aria-label="Editar {a.label}" onclick={() => ((note = null), (editing = a.id))}></button>
            <div class="head">
              <span class="what">
                <b>{a.label}{#if a.default && mine.length > 1} <span class="tag">principal</span>{/if}</b>
                <span class={status && status.state !== "logada" ? "warn" : "muted"}>
                  {a.kind === "api" ? "Chave guardada no WSL; não vem para o Beta" : waiting ? "Entrando…" : stateText(status)}{#if a.models.length}<span class="muted">{" · "}{a.models.filter((m) => m.enabled).length} de {a.models.length} modelos</span>{/if}
                </span>
              </span>
              {#if team.length}
                <span class="crowd" role="img" aria-label="Usada por {team.map((g) => displayName(g.name)).join(", ")}" title={team.map((g) => displayName(g.name)).join(", ")}>
                  {#each team.slice(0, 5) as g (g.path)}
                    <Avatar path={g.path} name={g.name} size={26} avatar={g.avatar} avatarColor={g.avatarCor} />
                  {/each}
                  {#if team.length > 5}<span class="rest">+{team.length - 5}</span>{/if}
                </span>
              {/if}
            </div>
            {#if got && a.kind !== "api"}
              {#if !waiting && status && status.state !== "logada"}
                <button class="primary" onclick={() => login(a.id)}>Entrar</button>
              {/if}
            {/if}
            <button class="edit" aria-hidden="true" tabindex="-1" title="Editar" onclick={() => ((note = null), (editing = a.id))}>
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d={icons.edit} /></svg>
            </button>
          </div>

        </div>
      {/each}
    </section>
  {/each}
{/if}

{#if signing}
  {const id = $derived(signing!.id)}
  {const waiting = $derived(running.busy[`login ${id}`])}
  {#key id}
    <LoginDialog
      account={signing}
      provider={cards.find((c) => c.kind === signing!.kind)!}
      shown={waiting && logins[id] !== waiting.before ? logins[id] : undefined}
      error={running.failed[`login ${id}`]}
      send={(code) => cancel("account.code", { id, code }, `login ${id}`)}
      retry={() => login(id)}
      close={() => leave(id)}
    />
  {/key}
{/if}

{#if keying}
  {const a = $derived(accounts.find((x) => x.id === keying))}
  {#if a}
    <LoginDialog
      account={a}
      provider={cards.find((c) => c.kind === a.kind)!}
      shown={{ url: "https://aistudio.google.com/apikey", code: "", paste: true }}
      error={keyFailed || undefined}
      send={(key) => keep(a.id, key)}
      retry={() => (keyFailed = "")}
      close={() => (keying = null)}
    />
  {/if}
{/if}

{#if editing}
  {const a = $derived(accounts.find((x) => x.id === editing))}
  {#if a}
    <AccountDialog
      account={a}
      provider={cards.find((c) => c.kind === a.kind)!}
      team={using(a)}
      siblings={accounts.filter((x) => x.kind === a.kind).length}
      {change}
      check={() => check(a.id)}
      close={(warning) => {
        editing = null;
        if (warning) note = { id: "removed", text: warning };
      }}
    />
  {/if}
{/if}

<style>
  h1 { margin: 0; font-size: 22px; font-weight: 600; }
  .lead { margin: 2px 0 20px; }
  h2 { margin: 0; font-size: 15px; font-weight: 600; }
  .card { border: 1px solid var(--line); border-radius: 14px; overflow: hidden; margin-bottom: 14px; }
  .line { display: flex; align-items: center; flex-wrap: wrap; gap: 14px; padding: 14px 18px; }
  .account { border-top: 1px solid var(--line); }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
  .what b { font-weight: 600; }
  .state { font-size: 13px; }
  .add { display: inline-flex; align-items: center; gap: 6px; }
  .logo { width: 42px; height: 42px; flex: none; display: grid; place-items: center; border-radius: 12px; background: color-mix(in srgb, var(--own) 14%, var(--raised)); color: var(--own); transition: filter 200ms, opacity 200ms; }
  /* What is not on this computer yet dozes. */
  .logo.asleep { filter: grayscale(0.85); opacity: 0.55; }
  .row { position: relative; display: flex; align-items: center; gap: 10px; padding-right: 18px; }
  .row:hover { background: color-mix(in srgb, var(--own) 9%, transparent); }
  /* Under the other buttons, over the rest: a click anywhere edits. */
  .whole { position: absolute; inset: 0; z-index: 0; border: 0; background: none; }
  .whole:active:not(:disabled) { transform: none; }
  .whole:focus-visible { outline-offset: -2px; }
  .row > button:not(.whole) { position: relative; flex: none; }
  .head { pointer-events: none; }
  .crowd { pointer-events: auto; }
  .edit { width: 32px; height: 32px; display: grid; place-items: center; border: 0; border-radius: 9px; background: none; color: var(--muted); }
  .edit:hover { background: var(--active); color: var(--text); }
  .head { flex: 1; min-width: 0; display: flex; align-items: center; gap: 12px; padding: 12px 0 12px 18px; }
  .tag { margin-left: 6px; color: color-mix(in srgb, var(--own) 55%, light-dark(black, white)); font-size: 12px; font-weight: 500; }
  .warn { color: var(--warn); }
  .crowd { display: flex; align-items: center; flex: none; }
  .crowd :global(span + span) { margin-left: -7px; }
  .crowd .rest { margin-left: 4px; color: var(--muted); font-size: 12px; }
  .under { margin: 0; padding: 0 18px 14px 44px; }
  .progress { display: flex; align-items: center; gap: 8px; color: var(--muted); overflow-wrap: anywhere; }
  .spinner { width: 12px; height: 12px; flex: none; border: 2px solid var(--line); border-top-color: var(--accent); border-radius: 50%; animation: turn 800ms linear infinite; }
  @keyframes turn { to { transform: rotate(360deg); } }
  .note { margin: 0 0 10px; color: var(--ok); }
</style>
