<!-- Starts a conversation from the empty window: who, with which model and
     tools, and the first message. -->
<script lang="ts">
  import { prefs } from "../lib/prefs.svelte";
  import { sends } from "../lib/settings";
  import { onMount } from "svelte";
  import type { Client } from "../lib/client";
  import type { Agent, AgentDefinition, FormOptions } from "../lib/protocol";
  import { displayName, preview, starters, startAgent, type Visit } from "../lib/view";
  import Assist from "./Assist.svelte";
  import Attach, { pending, taking } from "./Attach.svelte";
  import Icon from "./Icon.svelte";
  import Avatar from "./Avatar.svelte";
  import ComposerFoot from "./ComposerFoot.svelte";
  import Mic from "./Mic.svelte";
  import SlashMenu from "./SlashMenu.svelte";
  import Suggestions from "./Suggestions.svelte";
  import Welcome from "./Welcome.svelte";
  import type { Viewed } from "../lib/tabs";

  let {
    agents,
    favorites,
    client,
    send,
    drafts,
    visit,
    view,
  }: { agents: Agent[]; favorites: string[]; client: Client; send: (path: string, text: string, files: File[]) => Promise<string>; drafts: Map<string, string>; visit: (where: Visit) => void; view: (agent: string, file: Viewed) => void } = $props();

  const toolNames: Record<string, string> = {
    read_file: "Ler arquivos", write_file: "Escrever arquivos", edit_file: "Editar arquivos", shell: "Comandos", fetch_url: "Internet",
  };

  let chosen = $state(localStorage.getItem("starter.agent"));
  // With a favorite, the window is theirs: the choice is only among favorites.
  const offered = $derived(starters(agents, favorites));
  const favored = $derived(offered.some((a) => favorites.includes(a.path)));
  const agent = $derived(startAgent(offered, chosen)!);
  const alone = $derived(favored && offered.length === 1);
  // Kept under a path no agent has, so it is there when the user comes back.
  // svelte-ignore state_referenced_locally (the map is one for the whole app)
  let text = $state(drafts.get("") ?? "");
  $effect(() => void drafts.set("", text));
  let open = $state<"agent" | "model" | "tools" | null>(null);
  let search = $state("");
  let options = $state.raw<FormOptions | null>(null);
  let definition = $state.raw<AgentDefinition | null>(null);
  let busy = $state(false);
  let attach = $state<Attach>();
  const files = $derived(pending[""] ?? []);
  /** Held while speech is being written into the box. */
  let locked = $state(false);
  let error = $state("");

  const found = $derived(offered.filter((a) => a.path.toLowerCase().includes(search.trim().toLowerCase())));
  const tools = $derived(definition?.tools ?? []);

  onMount(async () => {
    try {
      options = await client.call<FormOptions>("form");
    } catch (e) {
      error = (e as Error).message;
    }
  });

  // What the chosen agent is set up with. The built-in one is not edited.
  $effect(() => {
    const { path, fixed } = agent;
    definition = null;
    if (fixed) return;
    client.call<AgentDefinition>("agent.get", { path }).then(
      (saved) => path === agent.path && (definition = saved),
      (e) => (error = (e as Error).message),
    );
  });

  function choose(path: string) {
    chosen = path;
    localStorage.setItem("starter.agent", path);
    open = null;
    search = "";
    error = "";
  }

  // Model and tools belong to the agent: changing them here saves them in it.
  async function change(changes: Partial<AgentDefinition>) {
    if (!definition || busy) return;
    busy = true;
    error = "";
    const before = definition;
    definition = { ...definition, ...changes };
    try {
      await client.call("agent.update", { path: agent.path, agent: changes });
    } catch (e) {
      definition = before;
      error = (e as Error).message;
    }
    busy = false;
  }

  async function submit() {
    if ((!text.trim() && !files.length) || taking[""] || busy || locked) return;
    busy = true;
    error = await send(agent.path, text.trim(), files);
    if (!error) {
      text = "";
      delete pending[""];
      drafts.set("", "");
    }
    busy = false;
  }

  let box = $state<HTMLTextAreaElement>();
  let menu = $state<SlashMenu>();
  let assist = $state<Assist>();

  function pick(request: string) {
    if (locked) return;
    text = request;
    box?.focus();
  }

  function key(event: KeyboardEvent) {
    if (menu?.key(event) || assist?.key(event)) return;
    if (!sends(event, prefs.sendWith)) return;
    event.preventDefault();
    submit();
  }

  const toggle = (menu: typeof open) => (open = open === menu ? null : menu);
  const outside = (event: Event) => open && !(event.target as Element).closest(".pick") && (open = null);
  const focus = (node: HTMLElement) => node.focus();
</script>

<svelte:window onpointerdown={outside} onkeydown={(e) => e.key === "Escape" && (open = null)} />

{#snippet caret()}
  <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2 4l3 3 3-3" /></svg>
{/snippet}
{#snippet check(on: boolean)}
  <svg class={["check", on && "on"]} aria-hidden="true" width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7.5l3 3 5-6" /></svg>
{/snippet}

<Welcome path={agent.path} name={displayName(agent.name)} avatar={agent.avatar} avatarColor={agent.avatarCor} />

<form class="composer docked roomy" onsubmit={(e) => (e.preventDefault(), submit())}>
  <SlashMenu bind:this={menu} bind:draft={text} {box} {client} />
  <div class="box">
  <Attach bind:this={attach} path="" disabled={busy} view={(file) => view(agent.path, file)} />
  <textarea bind:this={box} rows={Math.min(6, Math.max(3, text.split("\n").length))} aria-label="Primeira mensagem" placeholder="Peça algo para {displayName(agent.name)}" bind:value={text} readonly={locked} onkeydown={(e) => locked || key(e)} {@attach focus}></textarea>
  <!-- Nothing is suggested here: there is no conversation to follow. -->
  <Assist bind:this={assist} bind:draft={text} {box} {client} path={agent.path} due="" />
  <div class={["bar", locked && "speaking"]}>
    {#if alone}
      <span class="chip who still">
        <Avatar path={agent.path} name={agent.name} size={20} avatar={agent.avatar} avatarColor={agent.avatarCor} state={agent.state} />
        <span>{displayName(agent.name)}</span>
      </span>
    {:else}
      <div class="pick">
        <button type="button" class="chip who" aria-expanded={open === "agent"} onclick={() => toggle("agent")}>
          <Avatar path={agent.path} name={agent.name} size={20} avatar={agent.avatar} avatarColor={agent.avatarCor} state={agent.state} />
          <span>{displayName(agent.name)}</span>
          {@render caret()}
        </button>
        {#if open === "agent"}
          <div class="menu wide">
            <input class="field" aria-label="Buscar agente para conversar" placeholder="Buscar agente" bind:value={search} {@attach focus} onkeydown={(e) => e.key === "Enter" && (e.preventDefault(), found[0] && choose(found[0].path))} />
            <div class="options">
              {#each found as a (a.path)}
                <button type="button" class="option" aria-pressed={a.path === agent.path} onclick={() => choose(a.path)}>
                  <Avatar path={a.path} name={a.name} size={28} avatar={a.avatar} avatarColor={a.avatarCor} state={a.state} />
                  <span class="text"><b>{displayName(a.name)}</b><span class="muted">{a.responsabilidade || preview(a).text}</span></span>
                  {@render check(a.path === agent.path)}
                </button>
              {:else}
                <p class="muted">Nenhum agente com esse nome.</p>
              {/each}
            </div>
          </div>
        {/if}
      </div>
    {/if}

    {#if definition && options}
      <div class="pick">
        <button type="button" class="chip" aria-expanded={open === "model"} onclick={() => toggle("model")}>
          <span>{definition.model === "padrao" ? "modelo padrão" : definition.model || "Modelo"}</span>
          {@render caret()}
        </button>
        {#if open === "model"}
          <div class="menu">
            <div class="options">
              {#each options.models as m (m.provider + m.backend + m.model)}
                {const on = $derived(m.model === definition!.model && m.provider === definition!.provider && m.backend === definition!.backend)}
                <button type="button" class="option" aria-pressed={on} disabled={busy} onclick={() => (change({ provider: m.provider, backend: m.backend, model: m.model }), (open = null))}>
                  <span class="text"><b>{m.label}</b></span>
                  {@render check(on)}
                </button>
              {/each}
            </div>
            <p class="muted">Fica salvo no agente.</p>
          </div>
        {/if}
      </div>

      <div class="pick">
        <button type="button" class="chip" aria-expanded={open === "tools"} onclick={() => toggle("tools")}>
          <span>{tools.length ? `${tools.length} ferramenta${tools.length > 1 ? "s" : ""}` : "Ferramentas padrão"}</span>
          {@render caret()}
        </button>
        {#if open === "tools"}
          <div class="menu">
            <div class="options">
              {#each options.tools as tool (tool)}
                {const on = $derived(tools.includes(tool))}
                <button type="button" class="option" aria-pressed={on} disabled={busy} onclick={() => change({ tools: on ? tools.filter((t) => t !== tool) : [...tools, tool] })}>
                  <span class="text"><b>{toolNames[tool] ?? tool}</b></span>
                  {@render check(on)}
                </button>
              {/each}
            </div>
            <p class="muted">Fica salvo no agente. Nenhuma marcada usa o padrão dele.</p>
          </div>
        {/if}
      </div>
    {:else if agent.model}
      <span class="chip still" title="O modelo da Veronica se troca no terminal">{agent.model}</span>
    {/if}

    <span class="spacer"></span>
    <button type="button" class="clip" aria-label="Anexar arquivo" title="Anexar arquivo" disabled={busy} onclick={() => attach?.choose()}><Icon name="clip" size={16} /></button>
    <Mic {client} bind:draft={text} bind:locked />
    <button type="submit" class="round" aria-label="Enviar" title="Enviar" disabled={(!text.trim() && !files.length) || !!taking[""] || busy || locked}>
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 13V3M3.5 7.5L8 3l4.5 4.5" /></svg>
      <span class="label">Enviar</span>
    </button>
  </div>
  </div>
  <ComposerFoot {agent} {client} {busy} />
</form>
{#if error}
  <p class="error" role="alert">{error}</p>
{/if}
<Suggestions {client} path={agent.path} {pick} />
<p class="caveat muted">{displayName(agent.name)} pode errar. Confira as respostas importantes.</p>

<style>
  .composer .bar { flex-wrap: wrap; gap: 4px; overflow: visible; }
  .pick { position: relative; }
  .chip { height: 34px; display: flex; align-items: center; gap: 7px; padding: 0 10px; border: 0; border-radius: 10px; background: none; color: var(--muted); font-size: 13px; white-space: nowrap; }
  button.chip:hover, .chip[aria-expanded="true"] { background: var(--active); color: var(--text); }
  .who { padding-left: 6px; color: var(--text); font-weight: 600; }
  .still { line-height: 34px; }
  .spacer { flex: 1; }
  /* Speaking, the room is for the wave. */
  .speaking > :is(.pick, .chip, .spacer) { display: none; }
  .speaking { justify-content: flex-end; }
  .menu { position: absolute; bottom: calc(100% + 6px); left: 0; z-index: 5; width: 250px; padding: 6px; border: 1px solid var(--edge); border-radius: 14px; background: var(--raised); box-shadow: 0 12px 32px light-dark(#00000026, #0009); animation: fade 120ms ease-out; }
  .wide { width: 320px; }
  .menu .field { background: var(--canvas); margin-bottom: 4px; min-height: 36px; }
  .options { max-height: min(232px, 25vh); overflow-y: auto; }
  .option { width: 100%; display: flex; align-items: center; gap: 10px; padding: 7px 8px; border: 0; border-radius: 9px; background: none; text-align: left; }
  .option:hover { background: var(--active); }
  .text { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .text b { font-weight: 500; }
  .text .muted { font-size: 12.5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .check { flex: none; color: var(--accent); opacity: 0; }
  .check.on { opacity: 1; }
  .menu p { margin: 0; padding: 6px 8px 2px; font-size: 12px; }
  .error { margin: -6px 0 8px; text-align: center; }
</style>
