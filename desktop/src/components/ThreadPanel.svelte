<!-- The thread of one message, beside the conversation. -->
<script lang="ts">
  import { untrack } from "svelte";
  import type { Client } from "../lib/client";
  import type { Person } from "../lib/mentions";
  import { prefs } from "../lib/prefs.svelte";
  import { changer } from "../lib/marks";
  import type { Agent, Answer, Mark, Quote, ThreadView } from "../lib/protocol";
  import { answerable } from "../lib/reactions";
  import { sends } from "../lib/settings";
  import { anchor, MIN_WIDTH, narrow, replies, savedWidth, WIDTH, widest, width } from "../lib/threads";
  import { access, accessHint } from "../lib/view";
  import { stamp } from "../lib/draft";
  import Assist from "./Assist.svelte";
  import Avatar from "./Avatar.svelte";
  import Me from "./Me.svelte";
  import Mic from "./Mic.svelte";
  import Permit from "./Permit.svelte";
  import Post from "./Post.svelte";
  import Resizer from "./Resizer.svelte";
  import SlashMenu from "./SlashMenu.svelte";

  let {
    id,
    root,
    context,
    view,
    marks,
    path,
    name,
    agent,
    people,
    client,
    drafts,
    area,
    opened,
    close,
  }: {
    /** null: not created yet, it is at the first message. */
    id: string | null;
    root: Quote;
    context: Quote[];
    view: ThreadView | null;
    marks: Record<string, Mark[]>;
    path: string;
    name: string;
    agent?: Agent;
    people: Person[];
    client: Client;
    drafts: Map<string, string>;
    /** The width of the chat area, which the thread shares with the conversation. */
    area: number;
    opened: (id: string) => void;
    close: () => void;
  } = $props();

  const messages = $derived(id && view?.id === id ? view.messages : []);
  const working = $derived(!!id && view?.id === id && !!view.working);
  const permit = $derived(id && view?.id === id ? view.permit : undefined);

  let wanted = $state(savedWidth(localStorage.getItem("thread.width")));
  const shown = $derived(width(wanted, area));
  /** Over the whole chat area, until closed or put back beside. */
  let full = $state(false);
  const beside = $derived(!narrow(area) && !full);
  function resize(next: number) {
    wanted = next;
    localStorage.setItem("thread.width", String(next));
  }

  // The root is a message of the chat; the replies are marked by their thread.
  const rootMark = $derived((marks[path] ?? []).find((m) => m.root.kind === root.kind && m.root.text === root.text));
  const stamped = $derived(
    anchor(
      messages.map((m) => (m.kind === "error" ? null : { kind: m.kind === "user" ? ("user" as const) : ("text" as const), text: m.text, at: m.at })),
      id ? (marks[`thread:${id}`] ?? []) : [],
    ),
  );
  const open = $derived(answerable(messages.map((m) => ({ kind: m.kind === "agent" ? "text" : m.kind, text: m.text })), !working && !permit));
  let refused = $state("");
  const say = (e: string) => (refused = e);

  const draftKey = untrack(() => `thread ${id ?? `${path} ${root.text.slice(0, 80)}`}`);
  // svelte-ignore state_referenced_locally (the map is one for the whole app)
  let draft = $state(drafts.get(draftKey) ?? "");
  $effect(() => void drafts.set(draftKey, draft));
  let sending = $state(false);
  let locked = $state(false);
  let failed = $state("");
  let scroller = $state<HTMLDivElement>();

  $effect(() => {
    void messages.length;
    void working;
    void permit;
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  });

  async function send() {
    const text = draft.trim();
    if (!text || sending || locked || working) return;
    sending = true;
    failed = "";
    try {
      if (id) await client.call("thread.post", { id, text });
      else opened((await client.call<{ id: string }>("thread.create", { path, root, context, text })).id);
      draft = "";
    } catch (e) {
      failed = (e as Error).message;
    }
    sending = false;
  }

  let box = $state<HTMLTextAreaElement>();
  let menu = $state<SlashMenu>();
  let assist = $state<Assist>();
  let suggestion = $state("");
  const due = $derived(!id || working || permit ? "" : stamp(messages));

  function key(event: KeyboardEvent) {
    // With the menu open, Esc closes it and the thread stays.
    if (menu?.key(event) || assist?.key(event)) return;
    if (event.key === "Escape") return close();
    if (!sends(event, prefs.sendWith)) return;
    event.preventDefault();
    send();
  }

  const focus = (node: HTMLElement) => node.focus();
</script>

{#snippet said(mine: boolean, at: string | undefined, text: string, mark: Mark | undefined, conv: string, asks = false, answers: Answer[] = [])}
  {#snippet face()}
    {#if mine}<Me />{:else}<Avatar {path} {name} size={34} avatar={agent?.avatar} avatarColor={agent?.avatarCor} />{/if}
  {/snippet}
  <Post head {at} name={mine ? "Você" : name} entry={{ kind: mine ? "user" : "text", text, at }} {mark} {people} {face} change={changer(client, conv, say)} {conv} {asks} {answers} />
{/snippet}

{#if beside}
  <Resizer width={shown} min={MIN_WIDTH} max={widest(area)} initial={WIDTH} {resize} mirrored label="Largura da thread" />
{:else if !narrow(area)}
  <!-- Keeps the place beside: the conversation under the full page does not reflow, nor lose its scroll. -->
  <div class="place" style:width="{shown}px"></div>
{/if}
<aside class={["panel", full && !narrow(area) && "full"]} style:width={beside ? `${shown}px` : undefined} aria-label="Thread">
  <header>
    <b>Thread</b>
    <span class="muted">com {name}</span>
    <span class="spacer"></span>
    {#if !narrow(area)}
      <button aria-label={full ? "Voltar para o lado" : "Página total"} title={full ? "Voltar para o lado" : "Página total"} onclick={() => (full = !full)}>
        <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d={full ? "M6 2v4H2M10 14v-4h4M14 6h-4V2M2 10h4v4" : "M2 6V2h4M14 10v4h-4M10 2h4v4M6 14H2v-4"} /></svg>
      </button>
    {/if}
    <button aria-label="Fechar a thread" title="Fechar (Esc)" onclick={close}>
      <svg aria-hidden="true" width="12" height="12" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
    </button>
  </header>
  <div class="scroll" bind:this={scroller}>
    {@render said(root.kind === "user", root.at, root.text, rootMark, path)}
    <p class="count muted">{messages.length ? replies(messages.length) : "Nenhuma resposta ainda"}</p>
    {#each messages as m, i (i)}
      {#if m.kind === "error"}
        <p class="error" role="alert">{m.text}</p>
      {:else}
        {@render said(m.kind === "user", m.at, m.text, stamped.get(i), `thread:${id}`, i === open, m.answers)}
      {/if}
    {/each}
    {#if permit}
      {#key permit.id}
        <Permit {permit} answer={async (said) => { try { await client.call("permit", { path: permit.path, id: permit.id, answer: said }); return true; } catch (e) { say((e as Error).message); return false; } }} />
      {/key}
    {:else if working}
      <p class="muted status" role="status">{name} está respondendo…</p>
    {/if}
  </div>
  {#if failed || refused}<p class="error failed" role="alert">{failed || refused}</p>{/if}
  <form class="composer" onsubmit={(e) => (e.preventDefault(), send())}>
    <SlashMenu bind:this={menu} bind:draft {box} {client} />
    <textarea bind:this={box} rows={Math.min(6, Math.max(suggestion && !draft ? 2 : 1, draft.split("\n").length))} aria-label="Resposta na thread" placeholder={suggestion || "Responder nesta thread"} bind:value={draft} readonly={locked} onkeydown={(e) => locked || key(e)} {@attach focus}></textarea>
    <!-- A thread not created yet is refined by what the chat said. -->
    <Assist bind:this={assist} bind:draft bind:suggestion {box} {client} {path} thread={id ?? ""} {due} />
    <div class="bar">
      <span class="access" title={accessHint(agent)}>{access(agent)}</span>
      <span class="spacer"></span>
      <Mic {client} bind:draft bind:locked />
      {#if working}
        <button type="button" class="round" aria-label="Parar a resposta" title="Parar" onclick={() => client.call("thread.stop", { id })}>
          <svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="currentColor"><rect width="12" height="12" rx="2" /></svg>
        </button>
      {:else}
        <button type="submit" class="round" aria-label="Enviar" title="Enviar" disabled={!draft.trim() || sending || locked}>
          <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 13V3M3.5 7.5L8 3l4.5 4.5" /></svg>
        </button>
      {/if}
    </div>
  </form>
</aside>

<style>
  .place { flex: none; }
  .panel { flex: none; display: flex; flex-direction: column; min-height: 0; border-left: 1px solid var(--line); background: var(--canvas); }
  header { display: flex; align-items: center; gap: 8px; height: var(--subhead); flex: none; padding: 0 10px 0 18px; border-bottom: 1px solid var(--line); }
  header b { font-size: 15px; font-weight: 650; }
  header .muted { font-size: 12.5px; }
  header button { width: 28px; height: 28px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  header button:hover { background: var(--active); color: var(--text); }
  .scroll { flex: 1; overflow-y: auto; display: flex; flex-direction: column; gap: 6px; padding: 16px; }
  .scroll > :global(.turn.head) { margin-top: 8px; }
  p { margin: 0; overflow-wrap: anywhere; }
  /* Where the root ends and the thread begins. */
  .count { display: flex; align-items: center; gap: 10px; margin: 8px 0 0; font-size: 12.5px; }
  .count::after { content: ""; flex: 1; border-top: 1px solid var(--line); }
  .status { padding-left: 48px; }
  .failed { padding: 0 16px 8px; }
  /* Full page: over the conversation, in the column of a conversation. */
  .panel.full { position: absolute; inset: 0; border-left: 0; }
  .full .scroll { padding-inline: max(16px, calc((100% - var(--chat)) / 2)); }
  .full .composer, .full .failed { width: calc(100% - 32px); max-width: var(--chat); margin-inline: auto; }
  /* No room for both: the thread covers the conversation. */
  @container (max-width: 680px) {
    .panel { position: absolute; inset: 0; width: auto; border-left: 0; }
  }
</style>
