<!-- One app of the store: what to ask it, the login and who uses it. -->
<script lang="ts">
  import { onMount, type Snippet } from "svelte";
  import { marks } from "../lib/app-marks";
  import { about, byForm, examples, label, type App } from "../lib/apps";
  import { icons } from "../lib/icons";
  import type { Agent } from "../lib/protocol";
  import AppLogo from "./AppLogo.svelte";
  import Avatar from "./Avatar.svelte";

  let {
    app,
    agents,
    marked,
    waiting,
    problem,
    back,
    connect,
    edit,
    leave,
    configure,
    rename,
    overall,
    ready,
    ask,
    children,
  }: {
    app: App;
    agents: Agent[];
    /** The apps of each agent, by path; null until read. */
    marked: Record<string, string[]> | null;
    /** A login is under way. */
    waiting: boolean;
    problem: string;
    back: () => void;
    connect: () => void;
    /** Opens the form, of who has one. */
    edit?: () => void;
    leave: () => void;
    /** Opens the page of an agent, where its apps are chosen. */
    configure: (path: string) => void;
    /** How the app is, all its accounts taken together. */
    overall: App["state"];
    /** The accounts that are connected. */
    ready: string[];
    /** Names the first account, where the app takes more than one. */
    rename?: () => void;
    /** The other accounts. */
    children?: Snippet;
    /** Takes a request to the message box of an agent. */
    ask: (path: string, text: string) => void;
  } = $props();

  let heading: HTMLHeadingElement;
  onMount(() => heading.focus());

  const all = $derived(agents.filter((a) => marked && a.path in marked));
  const users = $derived(all.filter((a) => marked![a.path].includes(app.id)));
  let picked = $state(localStorage.getItem("starter.agent") ?? "");
  /** Who may be asked has any connected account, not only the first. */
  const askable = $derived(all.filter((a) => ready.some((id) => marked![a.path].includes(id))));
  const asked = $derived(askable.find((a) => a.path === picked) ?? askable[0]);
  const served = $derived(ready.length > 0);
  const connected = $derived(app.state === "connected");

  const mark = $derived(marks[app.id]);
  const tint = $derived(mark && "path" in mark ? mark.back : "var(--accent)");

  /** A request goes to who may use the app; before that, it leads to what is missing. */
  function send(text: string) {
    if (!served) connect();
    else if (asked) ask(asked.path, text);
  }
</script>

<div class="page-of">
  <button class="back" onclick={back}><svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d={icons.back} /></svg>Apps</button>

  <header>
    <AppLogo id={app.id} name={app.name} size={48} />
    <div class="who">
      <div class="name">
        <h1 bind:this={heading} tabindex="-1">{app.name}</h1>
        <span class={["state", overall]}>{waiting ? "Aguardando" : overall === "connected" ? "Conectado" : overall === "error" ? "Com erro" : "Não conectado"}</span>
      </div>
      <p class="muted">{about(app.id)}</p>
    </div>
  </header>

  {#if examples(app.id).length}
  <section class="try" aria-label="Exemplos de pedidos" style:--tint={tint}>
    <ul>
      {#each examples(app.id) as text (text)}
        <li>
          <button disabled={served && !asked} onclick={() => send(text)}>
            <span class="text"><span class="tag"><AppLogo id={app.id} name={app.name} size={16} />{app.name}</span> {text}</span>
            <span class="go"><svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d={icons.forward} /></svg></span>
          </button>
        </li>
      {/each}
    </ul>
    <p class="hint">
      {#if !served}
        {app.state === "error" ? "Reconecte" : "Conecte"} o {app.name} para pedir isto a um agente.
      {:else if !asked}
        Adicione o {app.name} a um agente, na página dele, para pedir isto.
      {:else}
        O pedido vai para a caixa de mensagem de
        {#if askable.length > 1}
          <select aria-label="Agente que recebe o pedido" value={asked.path} onchange={(e) => (picked = e.currentTarget.value)}>
            {#each askable as agent (agent.path)}<option value={agent.path}>{agent.name}</option>{/each}
          </select>
        {:else}
          <b>{asked.name}</b>
        {/if}
        e só sai quando você enviar.
      {/if}
    </p>
  </section>
  {/if}

  <h2>Conexão</h2>
  <div class="box row">
    <AppLogo id={app.id} name={app.name} size={32} />
    <div class="what">
      <b>{byForm(app) ? "Configuração" : app.cli ? "Login do programa" : app.state === "disconnected" ? "Nenhuma conta" : app.account || "Sua conta"}</b>
      {#if waiting}
        <span class="muted">Autorize o acesso no navegador…</span>
      {:else if problem}
        <span class="error" role="alert">{problem}</span>
      {:else}
        <span class="muted">{connected ? "Conectado" : byForm(app) ? "Informe o endereço e as chaves para conectar" : app.cli ? `Usa o login do ${app.id}; sem ele, você autoriza no navegador` : "Entre pelo navegador para conectar"}</span>
      {/if}
    </div>
    {#if waiting}
      <button class="pill" onclick={connect}>Continuar</button>
    {:else}
      <!-- One saved and not logged in can still be fixed or forgotten. -->
      {#if app.state !== "disconnected" || app.own || app.browser}<button class="leave" onclick={leave}>{app.own ? "Remover" : "Desconectar"}</button>{/if}
      {#if rename}<button class="leave" onclick={rename}>Renomear</button>{/if}
      {#if edit && (app.own || app.browser || app.state !== "disconnected")}<button class="pill" onclick={edit}>Editar</button>{/if}
      {#if app.state === "disconnected"}
        <button class="primary" onclick={connect}>Conectar</button>
      {:else if app.state === "error"}
        <button class="primary" onclick={connect}>Reconectar</button>
      {/if}
    {/if}
  </div>

  {@render children?.()}

  <h2>Agentes</h2>
  <div class="box row">
    <b class="what">Agentes que usam o {label(app)}</b>
    {#if !marked}
      <span class="muted">Lendo…</span>
    {:else}
      <span class="who-uses">
        {#each users as agent (agent.path)}
          <button class="pill" aria-label="Abrir a página de {agent.name}" onclick={() => configure(agent.path)}><Avatar path={agent.path} name={agent.name} size={20} avatar={agent.avatar} avatarColor={agent.avatarCor} />{agent.name}</button>
        {:else}
          <span class="muted">Nenhum. Adicione na página do agente.</span>
        {/each}
      </span>
    {/if}
  </div>

  <h2>Detalhes</h2>
  <div class="box details">
    <p>Os agentes que usam recebem {app.cli ? `ferramentas que rodam o ${app.id} na pasta de trabalho deles, com as mesmas permissões do login dele.` : `as ferramentas que o próprio ${app.name} oferece, com as mesmas permissões da conta que você conectar.`}</p>
    <p>Consultar é livre. O que o serviço não marca como leitura pede a sua permissão antes, mesmo para um agente liberado, até você escolher “Sempre permitir”.{app.cli ? " Os outros comandos (executar) pedem a cada vez." : ""}</p>
    <p>{byForm(app) ? "As chaves ficam guardadas só neste computador." : app.cli ? `O login continua com o ${app.id}; a Veronica não o copia.` : "Você entra pelo navegador e o login fica guardado só neste computador."} A Veronica, a agente fixa, não usa apps.</p>
  </div>
</div>

<style>
  .back { display: flex; align-items: center; gap: 6px; margin: 0 0 16px -6px; padding: 4px 6px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-size: 13px; }
  .back:hover { background: var(--raised); color: var(--text); }
  header { display: flex; align-items: center; gap: 14px; }
  .who { min-width: 0; }
  .name { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
  h1 { margin: 0; font-size: 20px; font-weight: 600; }
  h1:focus:not(:focus-visible) { outline: none; }
  header p { margin: 1px 0 0; }
  .state { display: flex; align-items: center; gap: 5px; padding: 2px 8px; border-radius: 9px; background: var(--raised); color: var(--muted); font-size: 12px; }
  .state::before { content: ""; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
  .state.connected { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
  .state.error { background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }

  /* The one spot of colour: the service's own. */
  .try { margin-top: 20px; padding: 22px 16px 14px; border-radius: 16px; background: radial-gradient(120% 140% at 0% 0%, color-mix(in srgb, var(--tint) 46%, var(--canvas)), transparent 70%), radial-gradient(120% 140% at 100% 100%, color-mix(in srgb, var(--accent) 26%, var(--canvas)), transparent 70%), color-mix(in srgb, var(--tint) 16%, var(--raised)); }
  .try ul { display: flex; flex-direction: column; gap: 8px; max-width: 540px; margin: 0 auto; padding: 0; list-style: none; }
  .try li button { display: flex; align-items: center; gap: 14px; width: 100%; padding: 12px 12px 12px 14px; border: 1px solid var(--line); border-radius: 12px; background: var(--canvas); color: var(--text); text-align: left; line-height: 1.6; }
  .try li button:hover:not(:disabled) { border-color: var(--muted); background: var(--raised); }
  .text { flex: 1; min-width: 0; }
  .tag { display: inline-flex; align-items: center; gap: 5px; margin-right: 2px; padding: 0 7px 0 4px; border-radius: 6px; background: var(--active); font-size: 12px; font-weight: 600; vertical-align: 1px; }
  .go { width: 30px; height: 30px; flex: none; display: grid; place-items: center; border-radius: 50%; background: var(--raised); color: var(--muted); }
  .try li button:hover:not(:disabled) .go { background: var(--accent); color: var(--on-accent); }
  .hint { margin: 12px 0 0; color: var(--text); font-size: 12px; text-align: center; }
  .hint select { padding: 1px 4px; border: 1px solid var(--edge); border-radius: 6px; background: var(--canvas); color: var(--text); font-size: 12px; }

  h2 { margin: 28px 0 8px; font-size: 14px; font-weight: 600; }
  .box { border-radius: 12px; background: var(--raised); }
  .row { display: flex; align-items: center; gap: 12px; min-height: 62px; padding: 10px 14px; }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; overflow-wrap: anywhere; }
  .what b, b.what { font-weight: 600; }
  .what span { font-size: 13px; }
  .row button { flex: none; }
  .row .pill { background: var(--active); }
  .leave { padding: 6px 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .leave:hover { background: var(--active); color: var(--danger); }
  .who-uses { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
  .who-uses button { display: flex; align-items: center; gap: 6px; }
  .details { padding: 14px 16px; line-height: 1.6; }
  .details p { max-width: 70ch; margin: 0; }
  .details p + p { margin-top: 10px; }
</style>
