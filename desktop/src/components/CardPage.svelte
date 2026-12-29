<!-- A card on a page of its own, over the board. Its properties change at once;
     title and text are written and saved. A new card is all written first. What
     was typed is not dropped without asking, and outlives leaving the section. -->
<script module lang="ts">
  import type { Draft as Written } from "../lib/boards";
  import type { Revision } from "./Comments.svelte";

  /** What leaving the section interrupted. */
  export interface Kept {
    draft: Written;
    /** What the draft is compared against: as first read, not as it is now. */
    before: Written;
    column: string;
    /** The card's own fields were being written. */
    editing: boolean;
    /** A comment typed and not sent, and one being rewritten. */
    note: string;
    revision: Revision | null;
    /** A comment on its way; `rewritten` says which of the two it is. */
    posting?: { answer: Promise<string>; rewritten: boolean };
    /** A save still on its way, resolving to why it was refused or "": whoever
        comes back waits for it. */
    sending?: Promise<string>;
  }
</script>
<script lang="ts">
  import { onMount, tick, untrack } from "svelte";
  import { colors } from "../lib/avatar";
  import { changes, priorities, USER, type Draft } from "../lib/boards";
  import type { Client } from "../lib/client";
  import type { Agent, Card, Priority, Status, WholeCard } from "../lib/protocol";
  import { displayName } from "../lib/view";
  import Attachments from "./Attachments.svelte";
  import Comments from "./Comments.svelte";
  import Confirm from "./Confirm.svelte";
  import DatePicker from "./DatePicker.svelte";
  import Icon from "./Icon.svelte";
  import Markdown from "./Markdown.svelte";
  import MarkdownEditor from "./MarkdownEditor.svelte";
  import Person from "./Person.svelte";
  import Picker from "./Picker.svelte";
  import PriorityIcon from "./PriorityIcon.svelte";
  import StatusIcon from "./StatusIcon.svelte";
  import TagsInput from "./TagsInput.svelte";

  let {
    client,
    agents,
    id,
    status,
    statuses,
    live,
    known,
    day,
    board,
    kept,
    keep,
    close,
  }: {
    client: Client;
    agents: Agent[];
    /** The card shown; without one, a new card. */
    id?: string;
    /** Where a new card starts. */
    status: string;
    statuses: Status[];
    /** The card as the board has it now. */
    live?: Card;
    /** The labels the board already has. */
    known: string[];
    day: string;
    /** The name of the board, to go back to. */
    board: string;
    kept: () => Kept | undefined;
    /** What is written and not saved, or null when nothing is. */
    keep: (unsaved: Kept | null) => void;
    close: () => void;
  } = $props();

  let page: HTMLElement;
  let back: HTMLButtonElement;
  /** Off the screen, an answer that arrives moves nothing. */
  let alive = true;
  let sending = $state.raw<Promise<string>>();
  let first = $state<HTMLTextAreaElement>();
  let labels = $state<ReturnType<typeof TagsInput>>();
  // svelte-ignore state_referenced_locally (a page is for one card)
  let editing = $state(!id);
  // svelte-ignore state_referenced_locally
  let column = $state(status);
  let title = $state("");
  let description = $state("");
  let priority = $state<Priority>(0);
  let date = $state("");
  let tags = $state<string[]>([]);
  let assignee = $state("");
  let card = $state.raw<WholeCard | null>(null);
  /** What was read, to send only what changed. */
  let before = $state.raw<Draft>({ title: "", description: "", priority: 0, due: "", tags: [], assignee: "" });
  let error = $state("");
  let saving = $state(false);
  let removing = $state(false);
  let discarding = $state<"leave" | "cancel" | "revision" | null>(null);
  let dragging = $state(false);
  let note = $state("");
  let revision = $state<Revision | null>(null);
  let posting = $state.raw<Kept["posting"]>();
  /** Why the last comment was refused: said by its box, not at the top. */
  let refused = $state("");

  const draft = (): Draft => ({ title, description, priority, due: date, tags: [...tags], assignee });
  const empty: Draft = { title: "", description: "", priority: 0, due: "", tags: [], assignee: "" };
  /** Something of the card or a comment would be lost. */
  const dirty = () => written() || !!note.trim() || rewritten();
  const rewritten = () => !!revision && revision.text !== revision.before;
  function written() {
    if (!editing) return false;
    if (!id) return !!labels?.pending() || Object.keys(changes(empty, draft())).length > 0;
    return title !== before.title || description !== before.description;
  }
  const shownStatus = $derived(id ? (live?.status ?? card?.status ?? column) : column);
  const gone = $derived(!!id && !live);
  const locked = $derived(!!id && (!card || gone));
  const people = $derived([
    { value: "", label: "Ninguém" },
    { value: USER, label: "Você" },
    ...agents.map((a) => ({ value: a.path, label: displayName(a.name), note: a.space, group: "Agentes" })),
  ]);
  const columns = $derived(statuses.map((s) => ({ value: s.id, label: s.name })));
  const levels = ([0, 1, 2, 3] as const).map((level) => ({ value: level, label: level ? priorities[level] : "Nenhuma" }));

  /** What is being written is not drawn over; what was not touched follows. */
  function fill(read: WholeCard) {
    card = read;
    ({ priority, due: date, assignee } = read);
    tags = [...read.tags];
    if (!editing) {
      ({ title, description } = read);
      before = draft();
      return;
    }
    if (title === before.title) before = { ...before, title: (title = read.title) };
    if (description === before.description) before = { ...before, description: (description = read.description) };
  }

  /** The last reading asked: an older answer is not drawn. */
  let asked = 0;
  async function read() {
    const mine = ++asked;
    try {
      const got = await client.call<WholeCard>("card.get", { id });
      if (mine === asked) fill(got);
    } catch (e) {
      error = (e as Error).message;
    }
  }

  // Also while open: an agent may change what is being read. Derived, so that
  // only a new date reads again: each picture of the board brings a new `live`,
  // and reading may bring a picture.
  const changedAt = $derived(live?.updated);
  $effect(() => {
    if (id && changedAt) untrack(read);
  });

  onMount(() => {
    const left = kept();
    if (left) {
      note = left.note;
      revision = left.revision && { ...left.revision };
      if (left.editing) {
        ({ title, description, priority, due: date, assignee } = left.draft);
        tags = [...left.draft.tags];
        column = left.column;
        before = left.before;
        editing = true;
      }
      if (left.posting) settle(left.posting);
      if (left.sending) finish(left.sending);
      else if (id) read();
    }
    if (editing) first?.focus();
    else back.focus();
    return () => (alive = false);
  });

  // Kept as it is typed, not on the way out: a component being destroyed reads
  // the values from before.
  $effect(() => {
    const unsaved =
      dirty() || sending || posting
        ? { draft: draft(), before, column, editing, sending, note, revision: revision && { ...revision }, posting }
        : null;
    untrack(() => keep(unsaved));
  });

  function leave() {
    keep(null);
    close();
  }

  /** Back to the board, asking first when there is something to lose. */
  function out() {
    // On its way: neither left nor dropped until the engine answers.
    if (saving || posting) return;
    if (dirty()) return void (discarding = "leave");
    leave();
  }

  async function edit() {
    error = "";
    editing = true;
    await tick();
    first?.focus();
  }

  /** A press on the text starts writing it; not on a link, nor after selecting. */
  function press(event: MouseEvent) {
    if (locked || (event.target as Element).closest("a, button, input, label, summary") || String(getSelection())) return;
    edit();
  }

  /** A new box at the end of the text, the cursor after it. */
  async function checklist() {
    description = `${description.trimEnd()}\n\n- [ ] `.trimStart();
    await edit();
    const box = page.querySelector<HTMLTextAreaElement>(".editor textarea");
    box?.focus();
    box?.setSelectionRange(box.value.length, box.value.length);
  }

  function cancel() {
    if (!id) return out();
    // Only the card: what was typed as a comment stays where it is.
    if (written()) return void (discarding = "cancel");
    revert();
  }

  function revert() {
    editing = false;
    if (card) fill(card);
    error = "";
    read();
  }

  function discard() {
    if (discarding === "revision") revision = null;
    else if (discarding === "cancel" && id) revert();
    else leave();
  }

  /** Why the engine refused, or "". */
  const ask = (method: string, params: object) => client.call(method, params).then(() => "", (e: Error) => e.message);

  async function send(method: string, params: object) {
    error = "";
    error = await ask(method, params);
    return !error;
  }

  function save() {
    if (saving || !editing || gone) return;
    labels?.commit();
    if (!id) return finish(ask("card.create", { status: column, ...draft() }));
    const all = changes(before, draft());
    const text = { ...(all.title !== undefined && { title: all.title }), ...(all.description !== undefined && { description: all.description }) };
    finish(Object.keys(text).length ? ask("card.update", { id, ...text }) : Promise.resolve(""));
  }

  async function finish(answer: Promise<string>) {
    error = "";
    saving = true;
    sending = answer;
    const refusal = await answer;
    if (!alive) return;
    sending = undefined;
    saving = false;
    if (refusal) {
      error = refusal;
      if (id && !card) read();
      return;
    }
    if (!id) return leave();
    // What was saved is no longer a change; the engine's copy follows.
    before = draft();
    editing = false;
    if (card) fill((card = { ...card, title, description }));
    read();
  }

  /** A property of a card that exists goes at once. A refusal shows what is kept. */
  async function change(field: Partial<Draft>) {
    if (!id) return;
    // A reading already asked is older than this.
    asked++;
    await send("card.update", { id, ...field });
    read();
  }

  async function move(next: string) {
    if (!id) return void (column = next);
    asked++;
    await send("card.move", { id, status: next });
    read();
  }

  async function remove() {
    // Left while it was being deleted, the page on screen is another one.
    if ((await send("card.delete", { id })) && alive) leave();
  }

  async function settle(sent: NonNullable<Kept["posting"]>) {
    refused = "";
    posting = sent;
    // A reading already asked is older than this.
    asked++;
    const why = await sent.answer;
    if (!alive) return;
    posting = undefined;
    if (why) refused = why;
    else if (sent.rewritten) revision = null;
    else note = "";
    read();
  }

  function post() {
    if (posting || gone || !note.trim()) return;
    settle({ answer: ask("comment.add", { card: id, text: note }), rewritten: false });
  }

  function amend() {
    if (posting || gone || !revision?.text.trim()) return;
    if (!rewritten()) return void (revision = null);
    settle({ answer: ask("comment.update", { id: revision.id, text: revision.text }), rewritten: true });
  }

  function drop() {
    if (rewritten()) discarding = "revision";
    else revision = null;
  }

  async function erase(method: string, params: object) {
    asked++;
    await send(method, params);
    read();
  }

  function keys(event: KeyboardEvent) {
    // With Settings over the board, the keys are not of this page.
    if (removing || discarding || !page.checkVisibility() || (event.target as Element).closest?.("dialog")) return;
    if (event.key === "Enter" && !event.defaultPrevented && (event.ctrlKey || event.metaKey) && editing) {
      event.preventDefault();
      save();
    } else if (event.key === "Escape" && !event.defaultPrevented && !(event.target as Element).closest?.("[popover]:popover-open, [role=menu]")) {
      event.preventDefault();
      out();
    }
  }
</script>

<svelte:window onkeydown={keys} />

{#snippet statusLead(value: string)}<StatusIcon {statuses} id={value} />{/snippet}
{#snippet personLead(value: string)}<Person who={value} {agents} size={20} />{/snippet}
{#snippet priorityLead(level: Priority)}{#if level}<PriorityIcon {level} />{/if}{/snippet}

<article bind:this={page} class="page" aria-label={id ? (card?.title ?? "Cartão") : "Novo cartão"}>
  <header class="top">
    <button bind:this={back} type="button" class="back" title="Voltar ao quadro (Esc)" disabled={saving || !!posting} onclick={out}><Icon name="back" size={15} /><span>{board}</span></button>
    <span class="muted where">/</span>
    <span class="crumb"><StatusIcon {statuses} id={shownStatus} /><span>{id ? (statuses.find((s) => s.id === shownStatus)?.name ?? "Cartão") : "Novo cartão"}</span></span>
    <span class="spacer"></span>
    {#if editing}
      <span class="muted hint">Ctrl+Enter salva</span>
      <button type="button" class="pill" disabled={saving} onclick={cancel}>Cancelar</button>
      <button type="button" class="primary" disabled={saving || gone} onclick={save}>{id ? "Salvar" : "Criar cartão"}</button>
    {:else}
      <button type="button" class="pill" disabled={locked} onclick={edit}>Editar</button>
    {/if}
    {#if id}
      <button type="button" class="icon danger" title="Apagar cartão" aria-label="Apagar cartão" disabled={locked} onclick={() => (removing = true)}><Icon name="trash" /></button>
    {/if}
    <button type="button" class="icon" title="Fechar (Esc)" aria-label="Fechar o cartão" disabled={saving || !!posting} onclick={out}><Icon name="close" /></button>
  </header>

  {#if gone}<p class="banner error" role="alert">o cartão não existe mais</p>{/if}
  {#if error}<p class="banner error" role="alert">{error}</p>{/if}

  <!-- Nothing typed while it saves: it would not go, and would not be asked about. -->
  <div class="scroll" inert={saving}>
    <div class={["body", id && card && "split"]}>
      <div class="main">
        <div class="sheet">
          {#if editing}
            <textarea bind:this={first} class="title" rows="1" bind:value={title} maxlength="200" aria-label="Título" placeholder="Título do cartão" onkeydown={(e) => e.key === "Enter" && !e.ctrlKey && !e.metaKey && e.preventDefault()}></textarea>
          {:else if card}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions ("Editar" is the way by keyboard) -->
            <h1 onclick={press}>{card.title}</h1>
          {:else if !error}
            <p class="muted">Abrindo o cartão…</p>
          {/if}

          {#if !id || card}
            <div class="fields" role="group" aria-label="Propriedades">
              <div class="prop">
                <span class="label"><Icon name="status" size={15} />Status</span>
                <Picker wide label="Status" value={shownStatus} options={columns} pick={move} lead={statusLead} disabled={gone} />
              </div>
              <div class="prop">
                <span class="label"><Icon name="person" size={15} />Responsável</span>
                <Picker wide search label="Responsável" value={assignee} options={people} lead={personLead} disabled={locked} pick={(v) => ((assignee = v), change({ assignee: v }))} />
              </div>
              <div class="prop">
                <span class="label"><Icon name="calendar" size={15} />Prazo</span>
                <DatePicker value={date} {day} disabled={locked} pick={(v) => ((date = v), change({ due: v }))} />
              </div>
              <div class="prop">
                <span class="label"><Icon name="flag" size={15} />Prioridade</span>
                <Picker wide label="Prioridade" value={priority} options={levels} lead={priorityLead} disabled={locked} pick={(v) => ((priority = v), change({ priority: v }))} />
              </div>
              <div class="prop whole">
                <span class="label"><Icon name="tag" size={15} />Etiquetas</span>
                <TagsInput bind:this={labels} bind:tags {known} label="Etiquetas" disabled={locked} changed={() => change({ tags: [...tags] })} />
              </div>
            </div>
          {/if}

          {#if editing}
            <MarkdownEditor bind:text={description} />
          {:else if card}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions ("Editar" is the way by keyboard) -->
            <section class="about" aria-label="Descrição" onclick={press}>
              {#if card.description.trim()}
                <Markdown text={card.description} />
              {:else}
                <p class="muted">Sem descrição. Escreva o contexto para quem for fazer, você ou um agente.</p>
              {/if}
            </section>
          {/if}

          {#if id && card}
            {#if !editing}
              <div class="adds">
                {#if !card.description.trim()}
                  <button type="button" class="add" disabled={gone} onclick={edit}><Icon name="text" size={16} />Escrever descrição</button>
                {/if}
                {#if !/^\s*[-*] \[[ xX]\]/m.test(card.description)}
                  <button type="button" class="add" disabled={gone} onclick={checklist}><Icon name="checklist" size={16} />Criar checklist</button>
                {/if}
              </div>
            {/if}
            <Attachments {client} card={id} attachments={card.attachments} disabled={gone} bind:dragging remove={(file) => erase("attachment.delete", { id: file })} />
          {/if}
        </div>
      </div>

      {#if id && card}
        <Comments
          comments={card.comments}
          {agents}
          created={{ who: card.createdBy, at: card.created }}
          updated={{ who: card.updatedBy, at: card.updated }}
          bind:note
          bind:revision
          busy={!!posting}
          {refused}
          disabled={gone}
          {post}
          {amend}
          {drop}
          remove={(comment) => erase("comment.delete", { id: comment })}
        />
      {/if}
    </div>
  </div>
  {#if dragging}<div class="drop" aria-hidden="true"><span>Solte para anexar</span></div>{/if}
</article>

{#if removing}
  <Confirm title="Apagar o cartão {card?.title}?" text="Não há como desfazer." action="Apagar" run={remove} close={() => (removing = false)} />
{/if}
{#if discarding}
  <Confirm title="Descartar as mudanças?" text="O que foi digitado neste cartão não foi salvo." action="Descartar" run={discard} close={() => (discarding = null)} />
{/if}

<style>
  .page { position: absolute; z-index: 1; inset: 0; display: flex; flex-direction: column; background: var(--canvas); animation: fade 160ms ease-out; }
  .top { flex: none; display: flex; align-items: center; gap: 8px; height: 52px; padding: 0 10px 0 12px; border-bottom: 1px solid var(--line); }
  .back { display: flex; align-items: center; gap: 7px; min-width: 0; min-height: 32px; padding: 0 10px 0 6px; border: 0; border-radius: 8px; background: none; font-size: 13px; font-weight: 600; }
  .back:hover { background: var(--active); }
  .back span, .crumb span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .crumb { display: flex; align-items: center; gap: 7px; min-width: 0; font-size: 13px; }
  .hint { font-size: 12px; white-space: nowrap; }
  .top .pill, .top .primary { flex: none; }
  .icon { flex: none; width: 32px; height: 32px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .icon:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .icon.danger:hover:not(:disabled) { color: var(--danger); }
  /* Lets the drag through: what is under it is what receives the file. */
  .drop { position: absolute; z-index: 2; inset: 8px; display: grid; place-items: center; border: 2px dashed var(--accent); border-radius: 14px; background: color-mix(in srgb, var(--accent) 8%, light-dark(#ffffffcc, #0c0c0dcc)); pointer-events: none; }
  .drop span { padding: 8px 18px; border-radius: 18px; background: var(--accent); color: var(--on-accent); font-weight: 600; }
  .banner { margin: 0; padding: 10px 24px; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
  .scroll { flex: 1; min-height: 0; display: flex; flex-direction: column; container-type: inline-size; }
  /* The card and what was said of it scroll apart, side by side. */
  .body { flex: 1; min-height: 0; display: grid; grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, 1fr); }
  .split { grid-template-columns: minmax(0, 1fr) clamp(320px, 34%, 430px); }
  .main { min-width: 0; min-height: 0; overflow-y: auto; }
  .sheet { display: flex; flex-direction: column; gap: 22px; max-width: 800px; min-height: 100%; margin: 0 auto; padding: 34px 40px 48px; }
  .sheet > :global(*) { flex-shrink: 0; }
  .sheet > :global(.editor) { flex: 1 0 auto; }
  h1, .title { margin: 0; font-size: 30px; font-weight: 680; line-height: 1.2; letter-spacing: -0.025em; overflow-wrap: anywhere; text-wrap: balance; }
  .title { field-sizing: content; padding: 4px 10px; margin: -4px -10px; border: 0; border-radius: 10px; background: none; resize: none; caret-color: var(--accent); outline: none; }
  .title:hover, .title:focus { background: var(--raised); }
  .fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 4px 32px; padding-bottom: 22px; border-bottom: 1px solid var(--line); }
  .prop { display: grid; grid-template-columns: 112px minmax(0, 1fr); align-items: center; gap: 10px; min-height: 38px; }
  .whole { grid-column: 1 / -1; }
  .label { display: flex; align-items: center; gap: 9px; color: var(--muted); font-size: 13px; }
  /* Values read as text until pointed at: only what is being touched is a control. */
  .fields :global(:is(.picker, .trigger, .combo .box)) { border-color: transparent; background: none; font-size: 13.5px; }
  .fields :global(:is(.picker, .trigger):hover:not(:disabled)), .fields :global(.combo .box:hover) { background: var(--raised); }
  .fields :global(.combo .box:focus-within) { border-color: color-mix(in srgb, var(--accent) 55%, transparent); background: var(--raised); }
  .fields :global(:is(.picker, .trigger) > svg:last-child) { opacity: 0; }
  .fields :global(:is(.picker, .trigger):is(:hover, :focus-visible) > svg:last-child) { opacity: 1; }
  .about { max-width: 70ch; font-size: 15px; line-height: 1.7; }
  .about p { margin: 0; }
  .adds { display: flex; flex-direction: column; align-items: flex-start; gap: 2px; margin: 0 -10px -16px; }
  .adds:empty { display: none; }
  .add { display: flex; align-items: center; gap: 11px; min-height: 36px; padding: 0 10px; border: 0; border-radius: 9px; background: none; font-size: 13.5px; }
  .add:hover:not(:disabled) { background: var(--raised); }
  .add :global(svg) { color: var(--muted); }
  @container (max-width: 820px) {
    .body { display: block; overflow-y: auto; }
    .main { overflow: visible; }
    .sheet { min-height: 0; padding: 22px 16px 28px; }
    h1, .title { font-size: 24px; }
    .fields { grid-template-columns: minmax(0, 1fr); }
  }
  @media (max-width: 640px) {
    .hint, .where, .crumb { display: none; }
  }
</style>
