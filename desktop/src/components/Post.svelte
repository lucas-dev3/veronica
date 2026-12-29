<!-- A message and what can be done to it: like, react, thread, pin, edit, remove. -->
<script lang="ts">
  import type { Snippet } from "svelte";
  import type { Person } from "../lib/mentions";
  import type { Answer, Change, Entry, Mark, Quote } from "../lib/protocol";
  import { keyOf, meanings, NO, states, WAIT, YES } from "../lib/reactions";
  import { pending } from "../lib/reactions.svelte";
  import { quote } from "../lib/threads";
  import { displayName, lastName, shortTime } from "../lib/view";
  import Message from "./Message.svelte";
  import Turn from "./Turn.svelte";

  let {
    entry,
    mark,
    head = false,
    name,
    at,
    to = "",
    people,
    current = false,
    threaded = false,
    face,
    change,
    conv,
    asks = false,
    answers = [],
    whose,
    thread,
    after,
  }: {
    entry: Entry;
    mark?: Mark;
    head?: boolean;
    name: string;
    at?: string;
    to?: string;
    people: Person[];
    /** Its thread is the one open. */
    current?: boolean;
    threaded?: boolean;
    face: Snippet;
    change: (id: string, root: Quote, c: Change) => void;
    /** The conversation it is in, as its marks are kept. */
    conv: string;
    /** It is the question a yes answers at once. */
    asks?: boolean;
    /** What the agents did with it. */
    answers?: Answer[];
    /** The face of one of them, where there is more than one. */
    whose?: Snippet<[string]>;
    /** Opens its thread; absent where there are none. */
    thread?: () => void;
    after?: Snippet;
  } = $props();

  // Notes and notices of failure are not messages: nothing is done to them.
  const root = $derived(mark?.root ?? quote(entry));
  const removed = $derived(!!mark?.removedAt);
  const reactions = $derived(mark?.reactions ?? []);
  const shown = $derived(mark?.edited ? { ...entry, text: mark.edited } : entry);
  const apply = (c: Change) => root && change(mark?.id ?? "", root, c);

  let picking = $state(false);
  let editing = $state<string | null>(null);
  /** What was missing, being written. */
  let missing = $state<string | null>(null);
  const key = $derived(root ? keyOf(conv, root) : "");
  const waiting = $derived(pending.get(key));

  function later(c: Change & { react: string }) {
    const [id, said, send] = [mark?.id ?? "", root!, change];
    pending.add(key, c.react, () => send(id, said, { ...c, act: true }));
  }
  function react(r: string) {
    picking = false;
    if (waiting) return;
    if (reactions.includes(r)) apply({ react: r });
    else if (r === NO) missing = "";
    else if (r === YES && asks) later({ react: r });
    else apply({ react: r });
  }
  function refuse() {
    const reason = missing?.trim();
    if (!reason) return;
    later({ react: NO, reason });
    missing = null;
  }
  function reasonKeys(event: KeyboardEvent) {
    if (event.key === "Escape") missing = null;
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      refuse();
    }
  }
  function save() {
    const text = editing?.trim();
    if (text) apply({ edit: text });
    editing = null;
  }
  function keys(event: KeyboardEvent) {
    if (event.key === "Escape") editing = null;
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      save();
    }
  }
  /** Under the last message there may be no room to see it. */
  const seen = (node: HTMLElement) => node.scrollIntoView?.({ block: "nearest" });
  const focus = (node: HTMLTextAreaElement) => {
    node.focus();
    node.setSelectionRange(node.value.length, node.value.length);
  };
</script>

{#snippet icon(d: string, filled = false)}
  <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill={filled ? "currentColor" : "none"} stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path {d} /></svg>
{/snippet}

{#snippet tool(label: string, d: string, onclick: () => void, on = false, filled = false)}
  <button type="button" class={["tool", on && "on"]} aria-label={label} title={label} {onclick}>{@render icon(d, filled && on)}</button>
{/snippet}

{#snippet actions()}
  <div class="bar" role="toolbar" aria-label="Ações da mensagem" tabindex="-1" onmouseleave={() => (picking = false)}>
    {#if picking}
      {#each Object.entries(meanings) as [r, says] (r)}
        <button type="button" class={["tool emoji", reactions.includes(r) && "on"]} aria-label="{r} {says}" title={says} onclick={() => react(r)}>{r}</button>
      {/each}
      {@render tool("Voltar", "M6 6l12 12M18 6L6 18", () => (picking = false))}
    {:else}
      <!-- A reaction speaks to the agent: only what it said takes one. -->
      {#if entry.kind === "text"}
        <button type="button" class={["tool emoji", reactions.includes(YES) && "on"]} aria-label="{YES} {meanings[YES]}" title={reactions.includes(YES) ? "Tirar a reação" : meanings[YES]} onclick={() => react(YES)}>{YES}</button>
        {@render tool("Reagir", "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM8 14s1.4 2 4 2 4-2 4-2M9 9.5v.5M15 9.5v.5", () => (picking = true))}
      {/if}
      {#if thread}
        {@render tool(threaded ? "Abrir a thread" : "Responder em thread", "M4 5h16v11H10l-5 4v-4H4zM8 9h8M8 12h5", thread)}
      {/if}
      {@render tool(mark?.pinned ? "Desafixar" : "Fixar", "M9 4h6l-1 6 3 3v2H7v-2l3-3zM12 15v6", () => apply({ pin: !mark?.pinned }), !!mark?.pinned, true)}
      {#if entry.kind === "user"}
        {@render tool("Editar", "M4 20l1-4L16 5l3 3L8 19zM14 7l3 3", () => (editing = shown.text ?? ""))}
      {/if}
      {@render tool("Apagar", "M5 7h14M10 7V5h4v2M7 7l1 13h8l1-13M10 11v5M14 11v5", () => apply({ remove: true }))}
    {/if}
  </div>
{/snippet}

<Turn {head} {name} {at} {to} marked={current} {face} action={root && !removed && editing === null ? actions : undefined}>
  <div class="post" data-mark={mark?.id}>
    {#if mark?.pinned}<p class="flag">{@render icon("M9 4h6l-1 6 3 3v2H7v-2l3-3zM12 15v6")}Fixada</p>{/if}
    {#if removed}
      <p class="removed">
        Você removeu esta mensagem às {shortTime(mark!.removedAt)}
        <button type="button" onclick={() => apply({ remove: false })}>Desfazer</button>
      </p>
    {:else if editing !== null}
      <textarea rows={Math.min(8, editing.split("\n").length)} aria-label="Editar mensagem" bind:value={editing} onkeydown={keys} {@attach focus}></textarea>
      <p class="hint">
        <button type="button" onclick={save} disabled={!editing.trim()}>Salvar</button>
        <button type="button" onclick={() => (editing = null)}>Cancelar</button>
        <span>O agente já leu a versão anterior.</span>
      </p>
    {:else}
      <Message entry={shown} {people} />
      {#if mark?.edited}<span class="edited">editada</span>{/if}
    {/if}
    {#if missing !== null}
      <textarea rows="2" aria-label="O que faltou?" placeholder="O que faltou?" maxlength="2000" bind:value={missing} onkeydown={reasonKeys} {@attach focus}></textarea>
      <p class="hint" {@attach seen}>
        <button type="button" onclick={refuse} disabled={!missing.trim()}>Enviar</button>
        <button type="button" onclick={() => (missing = null)}>Cancelar</button>
      </p>
    {/if}
    {#if waiting}
      <p class="sending" role="status" {@attach seen}>
        <span class="glyph">{waiting.react}</span>
        <span>Enviando em</span>
        {#key waiting.due}<span class="count" style:animation-delay="{waiting.due - Date.now() - WAIT}ms"></span>{/key}
        <button type="button" onclick={() => pending.undo(key)}>Desfazer</button>
      </p>
    {/if}
    {#if reactions.length && !removed}
      <div class="marks">
        {#each reactions as r (r)}
          <button type="button" class="chip mine" aria-label="Tirar a reação {r}" title="{meanings[r] ? `${meanings[r]}. ` : ""}Clique para tirar" onclick={() => apply({ react: r })}>{r}</button>
        {/each}
      </div>
    {/if}
    {#if answers.length && !removed}
      <p class="marks answers">
        <!-- By what it says too: a new state arrives as a new chip. -->
        {#each answers as a (`${a.agent ?? ""} ${a.emoji}`)}
          {const said = $derived(`${a.agent ? `${displayName(lastName(a.agent))}: ` : ""}${states[a.emoji] ?? ""}`)}
          <span class="chip" role="img" aria-label={said} title={said}>{#if a.agent}{@render whose?.(a.agent)}{/if}{a.emoji}</span>
        {/each}
      </p>
    {/if}
  </div>
  {@render after?.()}
</Turn>

<style>
  .post { display: flex; flex-direction: column; gap: 4px; }
  p { margin: 0; }
  .flag { display: flex; align-items: center; gap: 5px; color: var(--accent); font-size: 11.5px; font-weight: 600; }
  .flag svg { width: 12px; height: 12px; }
  .edited { color: var(--muted); font-size: 11.5px; }
  .removed { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px; color: var(--muted); font-size: 13px; font-style: italic; }
  /* What is said about a message stands off its text, each thing in a chip of its own. */
  .marks { display: flex; flex-wrap: wrap; gap: 6px; margin: 4px 0 6px; }
  .chip, .sending { display: inline-flex; align-items: center; height: 28px; border: 1px solid var(--line); border-radius: 14px; background: var(--raised); animation: land 220ms cubic-bezier(0.16, 1, 0.3, 1); }
  .chip { justify-content: center; gap: 6px; min-width: 40px; padding: 0 9px; font-size: 15px; line-height: 1; cursor: default; }
  .mine { border-color: color-mix(in srgb, var(--accent) 45%, transparent); background: color-mix(in srgb, var(--accent) 14%, var(--canvas)); cursor: pointer; }
  .mine:hover { border-color: var(--accent); background: color-mix(in srgb, var(--accent) 22%, var(--canvas)); }
  @keyframes land { from { opacity: 0; transform: scale(0.8); } }
  .sending { align-self: flex-start; scroll-margin-bottom: 12px; gap: 6px; margin: 4px 0 6px; padding: 0 12px 0 9px; color: var(--muted); font-size: 12.5px; }
  .glyph { font-size: 15px; line-height: 1; }
  .sending button { margin-left: 4px; font-weight: 600; }
  .count::before { content: "5"; animation: count 5s steps(1) both; animation-delay: inherit; font-variant-numeric: tabular-nums; }
  @keyframes count { 0% { content: "5 s"; } 20% { content: "4 s"; } 40% { content: "3 s"; } 60% { content: "2 s"; } 80%, 100% { content: "1 s"; } }
  .removed button, .sending button, .hint button { padding: 0; border: 0; background: none; color: var(--accent); font-size: 12.5px; font-style: normal; }
  .removed button:hover, .sending button:hover, .hint button:hover { text-decoration: underline; }
  .hint { display: flex; flex-wrap: wrap; gap: 12px; color: var(--muted); font-size: 12px; }
  .hint button:disabled { opacity: 0.4; }
  textarea { width: 100%; resize: vertical; padding: 8px 10px; border: 1px solid var(--line); border-radius: 10px; background: var(--raised); line-height: 1.6; }
  .bar { display: flex; gap: 1px; padding: 2px; border: 1px solid var(--line); border-radius: 10px; background: var(--raised); box-shadow: 0 4px 14px light-dark(#00000026, #00000066); }
  .tool { width: 28px; height: 26px; display: grid; place-items: center; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  .tool:hover { background: var(--active); color: var(--text); }
  .tool.on { color: var(--accent); }
  .emoji { font-size: 15px; }
  .emoji.on { background: color-mix(in srgb, var(--accent) 16%, transparent); }
</style>
