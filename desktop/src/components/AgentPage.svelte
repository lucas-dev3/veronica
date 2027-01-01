<!-- An agent on one page: who it is, what it is doing, what it follows and what
     it uses, with its properties beside. An existing one is saved change by
     change; a new one is kept here until it is created. -->
<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { label, ruleName, together, type App } from "../lib/apps";
  import { avatarId, colors, newSeeds, seedOf } from "../lib/avatar";
  import { callPlayer } from "../lib/callAudio";
  import { RpcError, type Client } from "../lib/client";
  import type { Agent, AgentDefinition, FieldError, FormOptions, Space, TaskSummary } from "../lib/protocol";
  import type { Skill } from "../lib/skills";
  import { busy } from "../lib/view";
  import { LOCAL_VOICES, voiceLabel, type CallVoiceOption } from "../lib/voices";
  import { inApp, pickFolder } from "../transport";
  import AppLogo from "./AppLogo.svelte";
  import Avatar from "./Avatar.svelte";
  import Instructions from "./Instructions.svelte";

  let {
    client,
    path,
    agent: live,
    spaces,
    tasks,
    agents,
    active = true,
    cancel,
    done,
    openApps,
  }: {
    client: Client;
    /** Null while the agent is new. */
    path: string | null;
    /** How it is right now; none while new. */
    agent?: Agent;
    spaces: Space[];
    tasks: TaskSummary[];
    /** The team, to be mentioned in the instructions. */
    agents: Agent[];
    /** It is in front: read again, it may have changed elsewhere. */
    active?: boolean;
    cancel: () => void;
    done: (path: string) => void;
    /** Goes to where accounts are connected. */
    openApps: () => void;
  } = $props();

  const blank: AgentDefinition = {
    name: "", space: "", description: "", responsabilidade: "", instructions: "", provider: "", backend: "",
    model: "", effort: "", workdir: "", mcp: null, falaComAgentes: null, confereTermino: null,
    maxChamadas: 0, gerenciaAgentes: false, apagaAgentesSemUsuario: false, gerenciaSemUsuario: false,
    avatar: "", avatarCor: "", permissoes: "",
  };

  let def = $state<AgentDefinition | null>(null);
  let options = $state.raw<FormOptions>({ models: [], efforts: [] });
  let apps = $state.raw<App[]>([]);
  let errors = $state.raw<FieldError[]>([]);
  let failed = $state("");
  let saving = $state(false);
  let adding = $state(false);
  let picking = $state(false);

  const marked = $derived(def?.mcp ?? []);
  const listed = $derived(together(apps));
  /** The accounts on the agent; one no longer listed still shows, to be taken off. */
  const used = $derived(marked.map((id) => listed.find((a) => a.id === id) ?? { id, name: id, state: "disconnected" as const, reason: "" }));
  const offered = $derived(listed.filter((a) => a.state === "connected" && !marked.includes(a.id)));

  let seeds = $state.raw(newSeeds(12));
  /** The chosen one stays in the grid after new ones are drawn. */
  let kept = $state<string | null>(null);
  const grid = $derived(kept ? [kept, ...seeds.slice(0, 11)] : seeds);
  function others() {
    kept = seedOf(def?.avatar);
    seeds = newSeeds(12);
  }

  const id = (m: { provider: string; backend: string; model: string }) => JSON.stringify([m.provider, m.backend, m.model]);
  const pick = (m: { provider: string; backend: string; model: string }) => ({ provider: m.provider, backend: m.backend, model: m.model });
  const model = $derived(def && (def.model || def.provider) ? id(def) : "");
  const of = (field: string) => errors.filter((e) => e.field === field).map((e) => e.message).join(" ");
  const shownFields = ["name", "space", "description", "responsabilidade", "provider", "model", "effort", "mcp", "instructions", "workdir", "permissoes", "vozGenero"];
  const title = $derived(def?.name || "Novo agente");

  const recent = $derived(tasks.filter((t) => t.agent === path));
  const working = $derived(!!live && busy(live.state));

  const colleagues = $derived(agents.filter((a) => a.path !== path).map((a) => ({ name: a.path, about: a.responsabilidade || a.description || "" })));
  const skills = () =>
    client.call<{ skills: Skill[] }>("skill.list").then((r) => r.skills.filter((s) => !s.problem).map((s) => ({ name: s.name, about: s.description })));

  async function read() {
    const [form, saved] = await Promise.all([
      client.call<FormOptions>("form"),
      path ? client.call<AgentDefinition>("agent.get", { path }) : null,
    ]);
    options = form;
    // Without the list the rest of the page still works.
    client.call<App[]>("app.list").then((found) => (apps = found)).catch((e) => (failed = `Não deu para ler os apps: ${(e as Error).message}`));
    return { form, saved };
  }

  /** Who speaks in the calls, and the voices it has to choose from. */
  let speech = $state.raw<{ local: boolean; ready: boolean; voices: CallVoiceOption[] }>();
  /** Where the voice is kept depends on who speaks. */
  const voiceKey = $derived(speech?.local ? "vozLocal" : "voz");
  const voice = $derived(def?.[voiceKey] ?? "");
  let hearing = $state(false);
  let heard = $state("");

  async function readVoices() {
    // Without them the gender can still be chosen.
    try {
      const status = await client.call<{ speaker: string; key: boolean; login: boolean; installed: boolean }>("call.status");
      const local = status.speaker === "kokoro";
      const ready = local ? status.installed : status.key || status.login;
      const voices = local ? LOCAL_VOICES : ready ? (await client.call<{ voices: CallVoiceOption[] }>("call.voices")).voices : [];
      speech = { local, ready, voices };
    } catch (e) {
      heard = `Não deu para ler as vozes: ${(e as Error).message}`;
    }
  }

  /** Another gender takes the chosen voices along, as the engine does. */
  async function gender(value: string) {
    const before = { voz: def!.voz, vozLocal: def!.vozLocal };
    const saved = change({ vozGenero: value });
    Object.assign(def!, { voz: "", vozLocal: "" });
    if (!(await saved)) Object.assign(def!, before);
  }

  async function listen() {
    hearing = true;
    heard = "";
    try {
      await queue;
      const said = await client.call<{ audio: string; notice?: string }>("call.sample", path ? { path } : { voice });
      const player = callPlayer();
      player.play(said.audio);
      player.close();
      heard = said.notice ?? "";
      // One with none yet got its voice now: sending the empty one back would erase it.
      if (path) {
        const saved = await client.call<AgentDefinition>("agent.get", { path });
        Object.assign(def!, { voz: saved.voz ?? "", vozLocal: saved.vozLocal ?? "" });
      }
    } catch (e) {
      heard = (e as Error).message;
    }
    hearing = false;
  }

  onMount(async () => {
    void readVoices();
    try {
      const { form, saved } = await read();
      if (!saved && !form.models.length) {
        failed = "Não há modelos disponíveis. Adicione uma conta no terminal (/providers).";
        return;
      }
      def = { ...blank, ...(saved ?? {}), ...(saved ? {} : pick(form.models[0]!)) };
    } catch (e) {
      failed = (e as Error).message;
    }
  });

  let away = false;
  $effect(() => {
    if (!active) return void (away = true);
    if (!away || !untrack(() => path && def)) return;
    away = false;
    untrack(() => void readVoices());
    untrack(() => read().then(({ saved }) => saved && (def = { ...blank, ...saved }), (e) => (failed = (e as Error).message)));
  });

  function refuse(e: unknown) {
    errors = e instanceof RpcError ? e.fields : [];
    // What belongs to no field on the screen is said at the top.
    failed = errors.length && errors.every((f) => shownFields.includes(f.field)) ? "" : (e as Error).message;
  }

  /** Changes are saved one after the other, so a later one is never undone. */
  let queue: Promise<unknown> = Promise.resolve();
  function change(patch: Partial<AgentDefinition>): Promise<boolean> {
    if (!path) {
      Object.assign(def!, patch);
      return Promise.resolve(true);
    }
    const before = $state.snapshot(def!) as AgentDefinition;
    // Shown at once, so a second change starts from the first.
    Object.assign(def!, patch);
    const done = queue.then(async () => {
      errors = [];
      failed = "";
      try {
        await client.call("agent.update", { path, agent: patch });
        return true;
      } catch (e) {
        for (const key of Object.keys(patch) as (keyof AgentDefinition)[]) Object.assign(def!, { [key]: before[key] });
        refuse(e);
        return false;
      }
    });
    queue = done;
    return done;
  }

  /** The handler of a box: saves what it holds; a refusal gives back what was there. */
  const field = (key: "name" | "space" | "description" | "responsabilidade" | "effort" | "workdir" | "permissoes") => async (e: Event) => {
    const box = e.currentTarget as HTMLInputElement;
    if (!(await change({ [key]: box.value }))) box.value = def![key];
  };

  function chooseModel(e: Event) {
    const m = options.models.find((m) => id(m) === (e.currentTarget as HTMLSelectElement).value);
    if (m) void change(pick(m));
  }

  const addApp = (app: string) => change({ mcp: [...marked, app] });
  const removeApp = (app: string) => change({ mcp: marked.filter((a) => a !== app) });

  /** How a rule of "always" reads. */
  function said(rule: { kind: string; value: string }) {
    if (rule.kind === "files") return `Alterar arquivos em ${rule.value}`;
    return rule.kind === "app" ? ruleName(rule.value, apps) : rule.value;
  }

  async function chooseFolder() {
    failed = "";
    try {
      const folder = await pickFolder();
      if (folder) await change({ workdir: folder });
    } catch (e) {
      failed = String(e);
    }
  }

  async function unallow(rule: { kind: string; value: string }) {
    failed = "";
    try {
      await client.call("permit.remove", { path, ...rule });
      def!.liberados = def!.liberados?.filter((r) => r.kind !== rule.kind || r.value !== rule.value);
    } catch (e) {
      failed = (e as Error).message;
    }
  }

  async function create() {
    if (!def || saving) return;
    saving = true;
    errors = [];
    failed = "";
    try {
      const sent = $state.snapshot(def);
      await client.call("agent.create", { agent: sent });
      done(sent.space ? `${sent.space}/${sent.name}` : sent.name);
    } catch (e) {
      refuse(e);
    }
    saving = false;
  }
</script>

{#snippet error(name: string)}
  {#if of(name)}<span class="error">{of(name)}</span>{/if}
{/snippet}

<div class="agent-page">
  {#if def}
    <header class="top">
      <span class="muted">Agentes ›</span>
      <b>{title}</b>
      <span class="spacer"></span>
      {#if !path}
        <button class="pill" onclick={cancel}>Cancelar</button>
        <button class="primary" disabled={saving} onclick={create}>Criar agente</button>
      {/if}
    </header>
    {#if failed}<p class="error banner" role="alert">{failed}</p>{/if}

    <div class="columns">
      <div class="main">
        <div class="identity">
          <button class="face-button" aria-label="Trocar o avatar" aria-expanded={picking} onclick={() => (picking = !picking)}>
            <Avatar path={path ?? def.name} name={def.name} size={60} avatar={def.avatar} avatarColor={def.avatarCor} state={live?.state} />
          </button>
          <div class="who">
            {#if path}
              <h1>{def.name}</h1>
            {:else}
              <input class="bare name" aria-label="Nome" placeholder="nome-do-agente" autocomplete="off" value={def.name} oninput={field("name")} />
              {@render error("name")}
            {/if}
            <input class="bare" aria-label="Responsabilidade" placeholder="Responsabilidade em uma linha" value={def.responsabilidade} onchange={field("responsabilidade")} />
            {@render error("responsabilidade")}
            <textarea class="bare muted" aria-label="Descrição" placeholder="Descrição" rows="2" value={def.description} onchange={field("description")}></textarea>
            {@render error("description")}
          </div>
        </div>

        {#if picking}
          <div class="panel">
            <div class="chips">
              <button class="chip" aria-pressed={!seedOf(def.avatar)} onclick={() => change({ avatar: "" })}>Automático</button>
              {#each grid as seed, i (seed)}
                <button class="face" aria-pressed={seedOf(def.avatar) === seed} aria-label="Personagem {i + 1}" onclick={() => change({ avatar: avatarId(seed) })}>
                  <Avatar path={seed} name="" size={48} avatar={avatarId(seed)} avatarColor={def.avatarCor} />
                </button>
              {/each}
              <button class="chip" onclick={others}>Gerar outros</button>
            </div>
            <div class="chips">
              <button class="chip" aria-pressed={!def.avatarCor} onclick={() => change({ avatarCor: "" })}>Cor automática</button>
              {#each colors as hex}
                <button class="swatch" aria-pressed={def.avatarCor === hex} aria-label="Cor {hex}" style:background={hex} onclick={() => change({ avatarCor: hex })}></button>
              {/each}
            </div>
          </div>
        {/if}

        {#if path}
          <section>
            <h2>Agora</h2>
            {#if working}
              <p>{live!.task || live!.state}{#if live!.lastTool} <span class="muted">· {live!.lastTool}</span>{/if}</p>
            {:else}
              <p class="muted">{live?.waiting || "Este agente não está executando nada no momento."}</p>
            {/if}
          </section>

          <section>
            <h2>Trabalho recente {#if recent.length}<span class="count">{recent.length}</span>{/if}</h2>
            {#if recent.length}
              <ul class="list">
                {#each recent as task (task.id)}
                  <li><span class="what">{task.title}</span><span class="muted">{task.outcome || task.state}</span></li>
                {/each}
              </ul>
            {:else}
              <p class="muted">Nenhuma tarefa em paralelo por aqui.</p>
            {/if}
          </section>
        {/if}

        <section>
          <Instructions
            value={def.instructions}
            fresh={!path}
            kept={() => client.call<{ text: string }>("agent.kept", { path }).then((k) => k.text)}
            change={(instructions) => change({ instructions })}
            agents={colleagues}
            {skills}
          />
          <p class="muted small">Para tirar ferramentas: Restrições: ler, escrever, terminal, internet</p>
          {@render error("instructions")}
        </section>

        <section>
          <h2>Voz na ligação</h2>
          <ul class="list voice">
            <li>
              <span class="what">Gênero da voz</span>
              <select aria-label="Gênero da voz" value={def.vozGenero ?? ""} onchange={(e) => gender(e.currentTarget.value)}>
                <option value="">Não definido</option>
                <option value="f">Feminina</option>
                <option value="m">Masculina</option>
              </select>
            </li>
            <li>
              <span class="what">Voz</span>
              <select aria-label="Voz" value={voice} onchange={(e) => change({ [voiceKey]: e.currentTarget.value })}>
                <option value="">{def.vozGenero ? "Automática" : "A de Configurações"}</option>
                {#each speech?.voices ?? [] as v (v.id)}<option value={v.id}>{voiceLabel(v)}</option>{/each}
                {#if voice && !speech?.voices.some((v) => v.id === voice)}<option value={voice}>{voice}</option>{/if}
              </select>
              <button class="pill" disabled={hearing || !speech?.ready || (!path && !voice)} onclick={listen}>Ouvir</button>
            </li>
          </ul>
          <p class="muted small">
            {#if speech && !speech.ready}Para escolher e ouvir, configure a voz em Configurações, Voz.{:else if def.vozGenero}Automática é uma voz desse gênero que poucos agentes usam, sempre a mesma.{:else}Marque o gênero para este agente ter uma voz própria.{/if}
          </p>
          {#if heard}<p class="muted small" role="status">{heard}</p>{/if}
          {@render error("vozGenero")}
        </section>

        <section>
          <div class="section-head">
            <h2>Apps <span class="count">{marked.length}</span></h2>
            <button class="quiet" onclick={openApps}>Gerenciar</button>
            <button class="quiet" aria-label="Adicionar app" aria-expanded={adding} onclick={() => (adding = !adding)}>+ Adicionar</button>
          </div>
          {#if adding}
            <div class="panel">
              {#if offered.length}
                <div class="chips">
                  {#each offered as app (app.id)}
                    <button class="chip" aria-label="Adicionar {label(app)}" onclick={() => addApp(app.id)}><AppLogo id={app.id} name={app.name} size={18} />{label(app)}</button>
                  {/each}
                </div>
              {:else}
                <span class="muted">Não há outra conta conectada para adicionar.</span>
              {/if}
              <button class="quiet start" onclick={openApps}>Conectar uma conta em Apps</button>
            </div>
          {/if}
          {#if used.length}
            <ul class="list">
              {#each used as app (app.id)}
                <li>
                  <AppLogo id={app.id} name={app.name} size={24} />
                  <span class="what">{label(app)}</span>
                  {#if app.state !== "connected"}<span class="muted">{app.state === "error" ? "Com erro" : "Desconectado"}</span>{/if}
                  <button class="quiet" aria-label="Remover {label(app)}" onclick={() => removeApp(app.id)}>Remover</button>
                </li>
              {/each}
            </ul>
            <p class="muted small">O agente lê sem perguntar e pede permissão antes de alterar algo no serviço.</p>
          {:else}
            <p class="empty muted">Este agente ainda não usa nenhum app.</p>
          {/if}
          {@render error("mcp")}
        </section>
      </div>

      <aside aria-label="Propriedades">
        <h2>Propriedades</h2>
        <dl>
          {#if live}
            <dt>Status</dt>
            <dd>{live.state}</dd>
          {/if}
          <dt>Espaço</dt>
          <dd>
            {#if path}
              {def.space || "Nenhum"}
            {:else}
              <select aria-label="Espaço" value={def.space} onchange={field("space")}>
                <option value="">Nenhum</option>
                {#each spaces as s}<option value={s.path}>{s.path}</option>{/each}
              </select>
              {@render error("space")}
            {/if}
          </dd>
          {#if live?.account}
            <dt>Conta</dt>
            <dd>{live.account}</dd>
          {/if}
          <dt>Modelo</dt>
          <dd>
            <select aria-label="Modelo" value={model} onchange={chooseModel}>
              {#if model && !options.models.some((m) => id(m) === model)}
                <option value={model}>{def.model || def.provider} (atual)</option>
              {/if}
              {#each options.models as m}<option value={id(m)}>{m.label}</option>{/each}
            </select>
            {@render error("model")}{@render error("provider")}
          </dd>
          <dt>Raciocínio</dt>
          <dd>
            <select aria-label="Raciocínio" value={def.effort} onchange={field("effort")}>
              <option value="">Padrão</option>
              {#each options.efforts as effort}<option value={effort}>{effort}</option>{/each}
            </select>
            {@render error("effort")}
          </dd>
          <dt>Permissões</dt>
          <dd>
            <select aria-label="Permissões" value={def.permissoes} onchange={field("permissoes")} title={def.permissoes === "liberado" ? "Executa comandos e altera arquivos sem perguntar." : "Pergunta antes de executar um comando ou alterar um arquivo."}>
              <option value="">Perguntar antes</option>
              <option value="liberado">Liberado</option>
            </select>
            {@render error("permissoes")}
          </dd>
          <dt>Pasta</dt>
          <dd>
            <input class="bare" aria-label="Pasta de trabalho" placeholder="Pasta padrão" value={def.workdir} onchange={field("workdir")} />
            {#if inApp}<button class="quiet start" onclick={chooseFolder}>Escolher pasta</button>{/if}
            {@render error("workdir")}
          </dd>
        </dl>

        <details>
          <summary>Todas as configurações</summary>
          <h3>Término</h3>
          <label><input type="checkbox" checked={def.confereTermino !== false} onchange={(e) => change({ confereTermino: e.currentTarget.checked })} />Conferir se o pedido foi terminado</label>
          <p class="muted small">Se parar no meio, o agente continua sozinho. Cada resposta custa uma chamada a mais ao modelo.</p>
          {#if def.liberados?.length}
            <h3>Sempre permitido</h3>
            {#each def.liberados as rule (rule.kind + rule.value)}
              <div class="rule">
                <code>{said(rule)}</code>
                <button class="quiet" onclick={() => unallow(rule)}>Remover</button>
              </div>
            {/each}
          {/if}
        </details>
      </aside>
    </div>
  {:else if failed}
    <p class="error banner" role="alert">{failed}</p>
    <button class="pill back" onclick={cancel}>Voltar</button>
  {:else}
    <p class="muted banner">Carregando…</p>
  {/if}
</div>

<style>
  .agent-page { flex: 1; min-height: 0; overflow-y: auto; container-type: inline-size; display: flex; flex-direction: column; }
  .top { display: flex; align-items: center; gap: 8px; min-height: 50px; padding: 6px 16px 6px 24px; border-bottom: 1px solid var(--line); }
  .banner { margin: 0; padding: 12px 24px; }
  .back { margin: 0 24px; }
  .columns { flex: 1 0 auto; display: grid; grid-template-columns: minmax(0, 1fr) 300px; align-items: start; }
  .main { width: 100%; max-width: 760px; margin: 0 auto; padding: 32px 24px; }
  aside { padding: 20px; border-left: 1px solid var(--line); align-self: stretch; }
  @container (max-width: 720px) {
    .columns { grid-template-columns: minmax(0, 1fr); }
    aside { border-left: 0; border-top: 1px solid var(--line); }
  }
  .identity { display: flex; gap: 14px; align-items: flex-start; }
  .face-button { flex: none; padding: 0; border: 0; border-radius: 50%; background: none; }
  .who { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  h1 { margin: 0; padding: 0 6px; font-size: 22px; font-weight: 600; overflow-wrap: anywhere; }
  .bare { width: 100%; min-width: 0; padding: 2px 6px; border: 1px solid transparent; border-radius: 8px; background: none; resize: vertical; }
  .bare:hover { border-color: var(--line); }
  .bare:focus { border-color: var(--edge); }
  textarea.bare { resize: none; field-sizing: content; }
  .name { font-size: 22px; font-weight: 600; }
  section { margin-top: 36px; }
  .section-head { display: flex; align-items: center; gap: 6px; }
  .section-head h2 { flex: 1; }
  h2 { margin: 0 0 8px; font-size: 15px; font-weight: 650; }
  h3 { margin: 16px 0 6px; font-size: 13px; font-weight: 600; }
  .count { margin-left: 4px; color: var(--muted); font-size: 12px; font-weight: 500; }
  p { margin: 0; }
  .small { font-size: 12px; margin-top: 6px; }
  .empty { padding: 14px 16px; border: 1px dashed var(--edge); border-radius: 12px; }
  .list { margin: 0; padding: 0; list-style: none; border: 1px solid var(--line); border-radius: 12px; }
  .list li { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 6px 12px; }
  .list li + li { border-top: 1px solid var(--line); }
  .what { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .voice select { width: min(260px, 55%); border-color: var(--line); }
  .quiet { padding: 4px 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-size: 13px; }
  .quiet:hover { background: var(--active); color: var(--text); }
  .start { align-self: flex-start; }
  .panel { display: flex; flex-direction: column; gap: 10px; margin: 10px 0; padding: 12px; border-radius: 12px; background: var(--raised); }
  .chips { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
  .chip { display: flex; align-items: center; gap: 6px; min-height: 32px; padding: 0 12px; border: 1px solid var(--line); border-radius: 16px; background: none; }
  .chip:hover { background: var(--active); }
  .chip[aria-pressed="true"] { outline: 2px solid currentColor; }
  .face { padding: 2px; border: 0; border-radius: 18px; background: none; }
  .face[aria-pressed="true"] { outline: 2px solid currentColor; }
  .swatch { width: 24px; height: 24px; border-radius: 50%; border: 0; padding: 0; }
  .swatch[aria-pressed="true"] { outline: 2px solid currentColor; outline-offset: 2px; }
  dl { display: grid; grid-template-columns: 92px minmax(0, 1fr); gap: 10px 8px; align-items: center; margin: 0; font-size: 13px; }
  dt { color: var(--muted); }
  dd { display: flex; flex-direction: column; margin: 0; min-width: 0; overflow-wrap: anywhere; }
  select { width: 100%; text-overflow: ellipsis; padding: 3px 4px; border: 1px solid transparent; border-radius: 8px; background: var(--canvas); }
  select:hover { border-color: var(--line); }
  details { margin-top: 20px; padding-top: 14px; border-top: 1px solid var(--line); }
  summary { cursor: pointer; font-weight: 600; }
  label { display: flex; align-items: center; gap: 8px; min-height: 28px; accent-color: var(--accent); }
  .rule { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .rule code { min-width: 0; overflow-wrap: anywhere; }
</style>
