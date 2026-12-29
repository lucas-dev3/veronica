<!-- The instructions of an agent: read on a box, written with a preview, over
     what the engine keeps ahead of them. -->
<script lang="ts">
  import { icons } from "../lib/icons";
  import Markdown from "./Markdown.svelte";
  import MentionMenu from "./MentionMenu.svelte";

  let {
    value,
    fresh,
    kept,
    change,
    agents,
    skills,
  }: {
    value: string;
    /** Of an agent not created yet: written straight into it. */
    fresh: boolean;
    /** Reads what the engine keeps. */
    kept: () => Promise<string>;
    /** False is a refusal: the text stays to be fixed. */
    change: (text: string) => Promise<boolean>;
    /** The ones that may be mentioned with "@" and "/". */
    agents: { name: string; about: string }[];
    skills: () => Promise<{ name: string; about: string }[]>;
  } = $props();

  let box = $state<HTMLTextAreaElement>();

  /** The text being rewritten; null while it is only shown. */
  let draft = $state<string | null>(null);
  let preview = $state(false);
  /** What the engine keeps, once asked to show it. */
  let shown = $state<string | null>(null);
  let failed = $state("");
  let saving = $state(false);

  const writing = $derived(fresh || draft !== null);
  const text = $derived(fresh ? value : (draft ?? value));

  function edit() {
    draft = value;
    preview = false;
    shown = null;
  }

  async function toggleKept() {
    failed = "";
    if (shown !== null) return void (shown = null);
    try {
      shown = await kept();
    } catch (e) {
      failed = (e as Error).message;
    }
  }

  function type(typed: string) {
    if (fresh) void change(typed);
    else draft = typed;
  }

  async function save() {
    saving = true;
    if (await change(draft!)) draft = null;
    saving = false;
  }
</script>

{#snippet icon(path: string)}
  <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={path} /></svg>
{/snippet}

<div class="head">
  <h2>Instruções</h2>
  {#if !writing}
    <button class="action filled" onclick={edit}>{@render icon(icons.edit)}Editar</button>
  {:else if !fresh}
    <button class="action" onclick={() => (draft = null)}>{@render icon(icons.close)}Cancelar</button>
  {/if}
</div>

{#if !writing}
  <div class="card read">
    {#if value}<Markdown text={value} />{:else}<span class="muted">Nenhuma instrução ainda.</span>{/if}
  </div>
{:else}
  <p class="muted about">Diga como este agente deve trabalhar. O texto se soma às instruções que a Veronica mantém. Use <b>@</b> para citar um agente e <b>/</b> para uma skill. Compatível com Markdown.</p>
  {#if !fresh}
    <div class="card keeper">
      <div class="keeper-head">
        <b>Mantido pela Veronica</b>
        <span class="muted">Atualiza a cada versão do app. Você não pode editar, e o seu texto nunca é sobrescrito.</span>
        <button class="action" aria-expanded={shown !== null} onclick={toggleKept}>{shown === null ? "Mostrar" : "Ocultar"}</button>
      </div>
      {#if shown !== null}<div class="kept"><Markdown text={shown} /></div>{/if}
      {#if failed}<p class="error" role="alert">{failed}</p>{/if}
    </div>
  {/if}
  <div class="card">
    <div class="bar">
      <b>Instruções do agente</b>
      <div class="modes" role="group" aria-label="Modo">
        <button aria-pressed={!preview} onclick={() => (preview = false)}>Escrever</button>
        <button aria-pressed={preview} onclick={() => (preview = true)}>Pré-visualizar</button>
      </div>
      <span class="spacer"></span>
      <span class="muted count">{[...text].length} caracteres</span>
    </div>
    {#if preview}
      <div class="preview">
        {#if text}<Markdown {text} />{:else}<span class="muted">Nada para mostrar.</span>{/if}
      </div>
    {:else}
      <div class="writing">
        <textarea bind:this={box} aria-label="Instruções" placeholder="Como este agente deve trabalhar" value={text} oninput={(e) => type(e.currentTarget.value)}></textarea>
        <MentionMenu {box} {text} {agents} {skills} write={type} />
      </div>
    {/if}
    {#if !fresh}
      <div class="foot">
        <button class="save" disabled={saving || text === value} onclick={save}>{@render icon(icons.save)}Salvar</button>
      </div>
    {/if}
  </div>
{/if}

<style>
  .head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 8px; }
  h2 { margin: 0; font-size: 15px; font-weight: 650; }
  .action { display: flex; flex: none; align-items: center; gap: 6px; padding: 4px 10px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-size: 13px; }
  .action:hover { background: var(--active); color: var(--text); }
  .filled { background: var(--raised); color: var(--text); }
  .card { border: 1px solid var(--line); border-radius: 12px; }
  .read, .preview { padding: 14px 16px; overflow-wrap: anywhere; user-select: text; }
  .about { margin: 0 0 12px; max-width: 70ch; line-height: 1.7; }
  .keeper { margin-bottom: 16px; background: color-mix(in srgb, var(--raised) 55%, transparent); }
  .keeper-head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; padding: 12px 14px; }
  .keeper-head span { flex: 1; min-width: 200px; font-size: 13px; }
  .kept { max-height: 320px; overflow-y: auto; padding: 12px 16px; border-top: 1px solid var(--line); font-size: 13px; user-select: text; }
  .keeper p { margin: 0; padding: 0 14px 12px; }
  .bar { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; padding: 8px 14px; border-bottom: 1px solid var(--line); }
  .modes { display: flex; gap: 2px; padding: 2px; border-radius: 9px; background: var(--raised); }
  .modes button { padding: 3px 12px; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  .modes button[aria-pressed="true"] { background: var(--canvas); color: var(--text); box-shadow: 0 1px 3px light-dark(#0000001a, #0006); }
  .count { font-size: 13px; font-variant-numeric: tabular-nums; }
  .writing { position: relative; }
  textarea { display: block; width: 100%; height: min(60vh, 560px); min-height: 200px; padding: 16px 20px; border: 0; background: none; resize: vertical; outline: none; font: 13px/1.6 ui-monospace, monospace; }
  .card:focus-within { border-color: var(--edge); }
  .preview { min-height: min(60vh, 560px); }
  .foot { display: flex; justify-content: flex-end; padding: 12px 14px; border-top: 1px solid var(--line); }
  .save { display: flex; align-items: center; gap: 6px; min-height: 32px; padding: 0 14px; border: 0; border-radius: 9px; background: var(--text); color: var(--canvas); font-weight: 600; }
</style>
