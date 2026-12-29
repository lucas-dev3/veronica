<!-- Markdown being written, a card's description or a document: what is most
     used a click away and a look at how it reads. -->
<script lang="ts">
  import { tick } from "svelte";
  import { continueList, format, type Edit, type Mark } from "../lib/editor";
  import type { icons } from "../lib/icons";
  import Icon from "./Icon.svelte";
  import Markdown from "./Markdown.svelte";

  const CARD = "## Objetivo\n\n\n## Contexto\n\n\n## Critérios de pronto\n\n- [ ] ";
  // What is not said is the description of a card.
  let {
    text = $bindable(),
    disabled = false,
    max = 10000,
    label = "Descrição",
    placeholder = "O que precisa ser feito, por quê, e como saber que ficou pronto. Aceita Markdown.",
    starter = CARD,
  }: { text: string; disabled?: boolean; max?: number | null; label?: string; placeholder?: string; starter?: string } = $props();
  const id = $props.id();
  let box = $state<HTMLTextAreaElement>();
  let reading = $state(false);

  const tools: { kind: Mark; icon: keyof typeof icons; label: string; key?: string }[] = [
    { kind: "heading", icon: "heading", label: "Título" },
    { kind: "bold", icon: "bold", label: "Negrito", key: "b" },
    { kind: "italic", icon: "italic", label: "Itálico", key: "i" },
    { kind: "list", icon: "bullets", label: "Lista" },
    { kind: "check", icon: "checklist", label: "Lista de tarefas" },
    { kind: "code", icon: "code", label: "Código" },
    { kind: "link", icon: "link", label: "Link", key: "k" },
  ];

  async function apply(edit: Edit) {
    const area = box!;
    area.focus();
    area.setSelectionRange(edit.from, edit.to);
    // Typed by the browser, so that Ctrl+Z still takes it back.
    const typed = edit.insert ? document.execCommand("insertText", false, edit.insert) : document.execCommand("delete");
    if (!typed) area.setRangeText(edit.insert, edit.from, edit.to);
    text = area.value;
    await tick();
    area.setSelectionRange(edit.start, edit.end);
  }

  const mark = (kind: Mark) => apply(format(box!.value, box!.selectionStart, box!.selectionEnd, kind));

  function keys(event: KeyboardEvent) {
    const tool = (event.ctrlKey || event.metaKey) && tools.find((t) => t.key === event.key.toLowerCase());
    if (tool) {
      event.preventDefault();
      return void mark(tool.kind);
    }
    if (event.key !== "Enter" || event.shiftKey || event.ctrlKey || event.metaKey || box!.selectionStart !== box!.selectionEnd) return;
    const edit = continueList(box!.value, box!.selectionStart);
    if (!edit) return;
    event.preventDefault();
    apply(edit);
  }

  async function template() {
    text = starter;
    await tick();
    // Under the first heading, where the writing starts.
    const at = starter.indexOf("\n") + 1;
    box!.focus();
    box!.setSelectionRange(at, at);
  }
</script>

<div class="editor">
  <div class="bar">
    <div class="tabs" role="tablist" aria-label={label}>
      <button type="button" role="tab" id="{id}-write" aria-selected={!reading} aria-controls="{id}-panel" onclick={() => (reading = false)}>Escrever</button>
      <button type="button" role="tab" id="{id}-read" aria-selected={reading} aria-controls="{id}-panel" onclick={() => (reading = true)}>Visualizar</button>
    </div>
    <span class="spacer"></span>
    {#if !reading}
      {#each tools as tool (tool.kind)}
        <button type="button" class="tool" {disabled} aria-label={tool.label} title={tool.key ? `${tool.label} (Ctrl+${tool.key.toUpperCase()})` : tool.label} onclick={() => mark(tool.kind)}>
          <Icon name={tool.icon} size={15} />
        </button>
      {/each}
    {/if}
  </div>
  <div id="{id}-panel" class="panel" role="tabpanel" aria-labelledby={reading ? `${id}-read` : `${id}-write`}>
    {#if reading}
      <div class="read">
        {#if text.trim()}<Markdown {text} />{:else}<p class="muted">Nada para mostrar ainda.</p>{/if}
      </div>
    {:else}
      <textarea bind:this={box} bind:value={text} {disabled} maxlength={max ?? undefined} aria-label={label} onkeydown={keys} {placeholder}></textarea>
      {#if !text && !disabled && starter}
        <button type="button" class="pill template" onclick={template}>Usar modelo de contexto</button>
      {/if}
    {/if}
  </div>
  {#if max && text.length > max * 0.9}<p class="muted left">{max - text.length} caracteres restantes</p>{/if}
</div>

<style>
  .editor { flex: 1; min-height: 240px; display: flex; flex-direction: column; border: 1px solid var(--line); border-radius: 12px; background: var(--raised); }
  .editor:focus-within { border-color: color-mix(in srgb, var(--accent) 55%, transparent); }
  .bar { display: flex; flex-wrap: wrap; align-items: center; gap: 2px; padding: 5px 6px; border-bottom: 1px solid var(--line); }
  .tabs { display: flex; gap: 2px; }
  .tabs button, .tool { height: 28px; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  .tabs button { padding: 0 10px; font-size: 13px; font-weight: 600; }
  .tabs button[aria-selected="true"] { background: var(--active); color: var(--text); }
  .tool { width: 28px; display: grid; place-items: center; }
  .tool:hover:not(:disabled), .tabs button:hover { background: var(--active); color: var(--text); }
  .panel { position: relative; flex: 1; display: flex; flex-direction: column; }
  textarea { flex: 1; width: 100%; min-height: 200px; field-sizing: content; padding: 12px 14px; border: 0; background: none; outline: none; resize: none; line-height: 1.65; caret-color: var(--accent); }
  .read { flex: 1; padding: 12px 14px; }
  .read p { margin: 0; }
  .template { position: absolute; left: 12px; bottom: 12px; font-size: 13px; }
  .left { margin: 0; padding: 0 14px 8px; font-size: 12px; font-variant-numeric: tabular-nums; }
</style>
