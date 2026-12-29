<!-- What happened on a card and what was said on it, oldest first, by day, and
     the box to say more. What is being written and what is being sent belong to the card page, which keeps
     them across leaving. -->
<script module lang="ts">
  /** A comment of the user's being rewritten; `before` is what it said. */
  export interface Revision {
    id: string;
    text: string;
    before: string;
  }
</script>

<script lang="ts">
  import { tick } from "svelte";
  import { USER } from "../lib/boards";
  import { MAX_TEXT } from "../lib/notes";
  import type { Agent, Comment } from "../lib/protocol";
  import { displayName, lastName, shortTime } from "../lib/view";
  import Confirm from "./Confirm.svelte";
  import Icon from "./Icon.svelte";
  import Markdown from "./Markdown.svelte";
  import Person from "./Person.svelte";

  let {
    comments,
    agents,
    created,
    updated,
    note = $bindable(),
    revision = $bindable(),
    busy,
    refused,
    disabled,
    post,
    amend,
    drop,
    remove,
  }: {
    comments: Comment[];
    agents: Agent[];
    created: { who: string; at: string };
    /** The last change to the card itself. */
    updated: { who: string; at: string };
    note: string;
    revision: Revision | null;
    /** One is on its way. */
    busy: boolean;
    /** Why the engine refused the last one, or "". */
    refused: string;
    disabled: boolean;
    post: () => void;
    amend: () => void;
    /** Gives up on the rewriting, asking first if something changed. */
    drop: () => void;
    remove: (id: string) => void;
  } = $props();

  let list = $state<HTMLOListElement>();
  let feed = $state<HTMLDivElement>();
  let removing = $state("");
  const nameOf = (who: string) => (who === USER ? "Você" : displayName(lastName(who)));
  const when = (iso: string) => new Date(iso).toLocaleString("pt-BR");
  const rewriting = $derived(!!revision && revision.text !== revision.before);

  const rewrite = () => list?.querySelector<HTMLTextAreaElement>("textarea");

  async function edit(comment: Comment) {
    revision = { id: comment.id, text: comment.text, before: comment.text };
    await tick();
    rewrite()?.focus();
  }

  /** Ctrl+Enter is of the box it is typed in, not of the card. */
  function keys(event: KeyboardEvent, send: () => void, leave?: () => void) {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      send();
    } else if (event.key === "Escape" && leave) {
      event.preventDefault();
      leave();
    }
  }

  type Entry = { key: string; at: string; comment?: Comment; who?: string; did?: string };
  const day = (iso: string) => new Date(iso).toLocaleDateString("pt-BR", { weekday: "long", day: "numeric", month: "long" });
  const days = $derived.by(() => {
    const entries: Entry[] = [{ key: "made", at: created.at, who: created.who, did: "criou o cartão" }, ...comments.map((c) => ({ key: c.id, at: c.created, comment: c }))];
    if (updated.at !== created.at) entries.push({ key: "changed", at: updated.at, who: updated.who, did: "fez a última mudança no cartão" });
    const out: { name: string; entries: Entry[] }[] = [];
    for (const entry of entries.sort((a, b) => Date.parse(a.at) - Date.parse(b.at))) {
      const name = day(entry.at);
      if (out.at(-1)?.name !== name) out.push({ name, entries: [] });
      out.at(-1)!.entries.push(entry);
    }
    return out;
  });

  // The newest is in sight: on opening, and when one more is said.
  $effect(() => {
    void comments.length;
    if (feed) feed.scrollTop = feed.scrollHeight;
  });

  // Counted as the engine counts: an emoji is one, not the two of `length`.
  const size = $derived([...note].length);
</script>

<section aria-label="Comentários">
  <h2>Comentários {#if comments.length}<span class="count">{comments.length}</span>{/if}</h2>

  <div class="feed" bind:this={feed}>
    <ol bind:this={list}>
      {#each days as group (group.name)}
        <li class="day"><span>{group.name}</span></li>
        {#each group.entries as entry (entry.key)}
          {#if entry.comment}
            {const comment = $derived(entry.comment!)}
        <li class="comment">
          <span class="face"><Person who={comment.author} {agents} size={28} /></span>
          <div class="said">
            <div class="head">
              <b>{nameOf(comment.author)}</b>
              <time class="muted" datetime={comment.created} title={when(comment.created)}>{shortTime(comment.created)}</time>
              {#if comment.edited}<span class="muted" title="Editado em {when(comment.edited)}">editado</span>{/if}
              <span class="spacer"></span>
              {#if revision?.id !== comment.id}
                {#if comment.author === USER}
                  <button type="button" class="tool" title="Editar comentário" aria-label="Editar comentário" disabled={disabled || busy || rewriting} onclick={() => edit(comment)}><Icon name="edit" size={14} /></button>
                {/if}
                <button type="button" class="tool danger" title="Apagar comentário" aria-label="Apagar comentário de {nameOf(comment.author)}" disabled={disabled || busy} onclick={() => (removing = comment.id)}><Icon name="trash" size={14} /></button>
              {/if}
            </div>
            {#if revision?.id === comment.id}
              <div class="box">
                <textarea bind:value={revision.text} rows="2" readonly={busy || disabled} aria-label="Editar comentário" onkeydown={(e) => keys(e, amend, drop)}></textarea>
                <div class="bar">
                  <span class="spacer"></span>
                  <button type="button" class="pill" disabled={busy} onclick={drop}>Cancelar</button>
                  <button type="button" class="pill strong" disabled={busy || disabled || !revision.text.trim()} onclick={amend}>Salvar comentário</button>
                </div>
              </div>
            {:else}
              <Markdown text={comment.text} />
            {/if}
          </div>
        </li>
          {:else}
            <li class="event">
              <span><b>{nameOf(entry.who!)}</b> {entry.did}</span>
              <time class="muted" datetime={entry.at} title={when(entry.at)}>{shortTime(entry.at)}</time>
            </li>
          {/if}
        {/each}
      {/each}
    </ol>
  </div>

  <div class="composer-area">
  {#if refused}<p class="error refused" role="alert">{refused}</p>{/if}

  <div class="box">
    <textarea bind:value={note} rows="2" readonly={busy || disabled} aria-label="Novo comentário" placeholder="Deixe um comentário para você ou para os agentes. Aceita Markdown." onkeydown={(e) => keys(e, post)}></textarea>
    <div class="bar">
      <!-- Nothing is cut: what passes the limit is refused by the engine, which keeps it here. -->
      {#if size > MAX_TEXT}<span class="muted left">{size - MAX_TEXT} caracteres a mais</span>
      {:else if size > MAX_TEXT - 500}<span class="muted left">{MAX_TEXT - size} caracteres restantes</span>{/if}
      <span class="spacer"></span>
      <span class="muted hint">Ctrl+Enter envia</span>
      <button type="button" class="pill strong" disabled={busy || disabled || !note.trim()} onclick={post}>{busy ? "Enviando…" : "Comentar"}</button>
    </div>
  </div>
  </div>
</section>

{#if removing}
  <Confirm title="Apagar o comentário?" text="Não há como desfazer." action="Apagar" run={() => remove(removing)} close={() => (removing = "")} />
{/if}

<style>
  section { display: flex; flex-direction: column; min-width: 0; min-height: 0; border-left: 1px solid var(--line); background: light-dark(#f7f7f9, #0f0f11); }
  h2 { flex: none; display: flex; align-items: center; gap: 8px; height: 46px; margin: 0; padding: 0 18px; border-bottom: 1px solid var(--line); font-size: 14px; font-weight: 650; }
  .feed { flex: 1; min-height: 0; overflow-y: auto; }
  .composer-area { flex: none; display: flex; flex-direction: column; gap: 8px; padding: 10px 12px 12px; }
  .day { display: flex; align-items: center; gap: 10px; color: var(--muted); font-size: 11.5px; font-weight: 600; }
  .day::before, .day::after { content: ""; flex: 1; height: 1px; background: var(--line); }
  .event { justify-content: space-between; align-items: baseline; color: var(--muted); font-size: 12.5px; }
  .event b { font-weight: 600; }
  .event time { flex: none; font-size: 11.5px; font-variant-numeric: tabular-nums; }
  .count { color: var(--muted); font-size: 12px; font-weight: 500; font-variant-numeric: tabular-nums; }
  ol { margin: 0; padding: 16px 18px; list-style: none; display: flex; flex-direction: column; gap: 14px; }
  li { display: flex; gap: 10px; }
  .face { flex: none; display: flex; }
  .said { flex: 1; min-width: 0; }
  .head { display: flex; align-items: center; gap: 8px; min-height: 28px; font-size: 12.5px; }
  .head b { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; }
  time, .head .muted { flex: none; font-variant-numeric: tabular-nums; }
  .tool { flex: none; width: 28px; height: 28px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); opacity: 0; }
  li:hover .tool:not(:disabled), li:focus-within .tool:not(:disabled) { opacity: 1; }
  @media (hover: none) { .tool:not(:disabled) { opacity: 1; } }
  .tool:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .tool.danger:hover:not(:disabled) { color: var(--danger); }
  .box { border: 1px solid var(--line); border-radius: 12px; background: var(--raised); }
  .box:focus-within { border-color: color-mix(in srgb, var(--accent) 55%, transparent); }
  .said .box { margin-top: 2px; }
  textarea { display: block; width: 100%; field-sizing: content; max-height: 320px; padding: 10px 14px; border: 0; background: none; outline: none; resize: none; line-height: 1.65; caret-color: var(--accent); }
  .bar { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 0 8px 8px 14px; }
  .hint, .left { font-size: 12px; font-variant-numeric: tabular-nums; }
  .strong { font-weight: 600; }
  .strong:not(:disabled) { border-color: var(--accent); background: var(--accent); color: var(--on-accent); }
  .strong:hover:not(:disabled) { background: color-mix(in srgb, var(--accent) 85%, white); }
  .refused { margin: 0; overflow-wrap: anywhere; }
  @media (max-width: 640px) { .hint { display: none; } }
  @container (max-width: 820px) {
    section { border-left: 0; border-top: 1px solid var(--line); }
    .feed { flex: none; overflow: visible; }
  }
</style>
