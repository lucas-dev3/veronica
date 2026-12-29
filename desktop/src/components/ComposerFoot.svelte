<!-- Under the box one writes in: where the agent works and whether it asks. -->
<script lang="ts">
  import { codeArea } from "../lib/code.svelte";
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import LimitMeter from "./LimitMeter.svelte";
  import type { Agent, AgentDefinition } from "../lib/protocol";
  import { access, accessHint, folderName } from "../lib/view";
  import { inApp, pickFolder } from "../transport";

  let { agent, client, busy = false }: { agent?: Agent; client: Client; busy?: boolean } = $props();

  let open = $state<"folder" | "access" | null>(null);
  let workdir = $state("");
  let error = $state("");
  let saving = $state(false);
  let root: HTMLDivElement;

  // The built-in one has no files and is not edited.
  const editable = $derived(!!agent && !agent.fixed);
  const path = $derived(editable ? agent!.path : "");

  $effect(() => {
    const at = path;
    workdir = error = "";
    open = null;
    if (!at) return;
    client.call<AgentDefinition>("agent.get", { path: at }).then(
      (saved) => at === path && (workdir = saved.workdir),
      (e) => (error = (e as Error).message),
    );
  });

  // Where it works and what it may do belong to the agent: saved in it.
  async function save(changes: Partial<AgentDefinition>) {
    open = null;
    if (saving) return;
    saving = true;
    error = "";
    try {
      await client.call("agent.update", { path, agent: changes });
      workdir = changes.workdir ?? workdir;
      if ("workdir" in changes) codeArea.changed++;
    } catch (e) {
      error = (e as Error).message;
    }
    saving = false;
  }

  async function choose() {
    open = null;
    const picked = await pickFolder();
    if (picked) await save({ workdir: picked });
  }

  const toggle = (menu: "folder" | "access") => (open = open === menu ? null : menu);
  const outside = (event: Event) => open && !root.contains(event.target as Node) && (open = null);
</script>

<svelte:window onpointerdown={outside} />

{#snippet glyph(d: string, size = 14)}
  <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path {d} /></svg>
{/snippet}
{#snippet caret()}
  <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2 4l3 3 3-3" /></svg>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions (Escape closes what is inside) -->
<div class="foot" bind:this={root} onkeydown={(e) => e.key === "Escape" && (open = null)}>
  {#if editable}
    <div class="pick">
      <button type="button" class="chip" aria-expanded={open === "folder"} title={workdir || "A pasta do espaço, ou a sua pasta"} disabled={busy || saving} onclick={() => toggle("folder")}>
        {@render glyph(icons.folder)}<span>{folderName(workdir)}</span>{@render caret()}
      </button>
      {#if open === "folder"}
        <div class="menu">
          {#if inApp}<button type="button" class="option" onclick={choose}>Escolher pasta…</button>{/if}
          {#if workdir}<button type="button" class="option" onclick={() => save({ workdir: "" })}>Usar a pasta padrão</button>{/if}
          <p class="muted">Ao mudar de pasta, o agente começa uma sessão nova.</p>
        </div>
      {/if}
    </div>
  {/if}
  {#if error}<span class="error" role="alert">{error}</span>{/if}
  <span class="spacer"></span>
  {#if agent}<LimitMeter path={agent.path} {client} {busy} />{/if}
  {#if editable}
    <div class="pick">
      <button type="button" class="chip" aria-expanded={open === "access"} title={accessHint(agent)} disabled={busy || saving} onclick={() => toggle("access")}>
        <span class={["dot", agent?.liberado && "free"]}></span><span>{access(agent)}</span>{@render caret()}
      </button>
      {#if open === "access"}
        <div class="menu end">
          <button type="button" class="option" aria-pressed={!agent?.liberado} onclick={() => save({ permissoes: "" })}>Pede permissão<span class="muted">Pergunta antes de comandos e alterações.</span></button>
          <button type="button" class="option" aria-pressed={!!agent?.liberado} onclick={() => save({ permissoes: "liberado" })}>Acesso total<span class="muted">Usa a máquina sem perguntar.</span></button>
        </div>
      {/if}
    </div>
  {:else}
    <span class="chip still" title={accessHint(agent)}><span class={["dot", agent?.liberado && "free"]}></span>{access(agent)}</span>
  {/if}
</div>

<style>
  .foot { display: flex; align-items: center; gap: 8px; min-height: 40px; padding: 2px 8px; font-size: 13px; }
  .spacer { flex: 1; }
  .pick { position: relative; min-width: 0; }
  .chip { display: flex; align-items: center; gap: 7px; height: 30px; padding: 0 9px; border: 0; border-radius: 8px; background: none; color: var(--muted); white-space: nowrap; }
  button.chip:hover:not(:disabled), .chip[aria-expanded="true"] { background: var(--active); color: var(--text); }
  .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ok); }
  .dot.free { background: var(--warn, #e0a33a); }
  .menu { position: absolute; z-index: 5; left: 0; bottom: calc(100% + 6px); width: 270px; padding: 6px; border: 1px solid var(--edge); border-radius: 14px; background: var(--raised); box-shadow: 0 12px 32px light-dark(#00000026, #0009); animation: fade 120ms ease-out; }
  .menu.end { left: auto; right: 0; }
  .option { width: 100%; display: flex; flex-direction: column; padding: 7px 8px; border: 0; border-radius: 9px; background: none; text-align: left; }
  .option:hover, .option[aria-pressed="true"] { background: var(--active); }
  .option .muted { font-size: 12.5px; }
  p { margin: 0; padding: 6px 8px 2px; font-size: 12px; }
  .error { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
