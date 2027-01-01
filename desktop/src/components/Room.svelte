<script lang="ts">
  import { prefs } from "../lib/prefs.svelte";
  import { colorOf } from "../lib/avatar";
  import type { Client } from "../lib/client";
  import { changer, reveal } from "../lib/marks";
  import type { Agent, Channel, Mark } from "../lib/protocol";
  import { asks } from "../lib/reactions";
  import { sends } from "../lib/settings";
  import type { OpenRoom } from "../lib/state";
  import { anchor } from "../lib/threads";
  import { displayName, lastName } from "../lib/view";
  import Avatar from "./Avatar.svelte";
  import CallButton from "./CallButton.svelte";
  import Me from "./Me.svelte";
  import Mic from "./Mic.svelte";
  import Permit from "./Permit.svelte";
  import Pinned from "./Pinned.svelte";
  import Post from "./Post.svelte";
  import SlashMenu from "./SlashMenu.svelte";

  let {
    room,
    channel,
    agents,
    call,
    drafts,
    marks,
    client,
  }: {
    room: OpenRoom;
    channel?: Channel;
    agents: Agent[];
    call: (method: string, params?: object) => Promise<boolean>;
    drafts: Map<string, string>;
    marks: Mark[];
    client: Client;
  } = $props();

  // Apart from the agents' drafts: a group may have an agent's name.
  const key = () => "#" + room.name;
  // svelte-ignore state_referenced_locally (the parent keys this by group)
  let draft = $state(drafts.get(key()) ?? "");
  $effect(() => void drafts.set(key(), draft));
  let sending = $state(false);
  let locked = $state(false);
  let scroller = $state<HTMLDivElement>();
  let box = $state<HTMLTextAreaElement>();
  let menu = $state<SlashMenu>();
  let follow = true;

  const chosen = (path: string) => agents.find((a) => a.path === path);
  const people = $derived(agents.map((a) => ({ path: a.path, name: a.name, color: colorOf(a.path, a.avatar, a.avatarCor) })));
  const voice = (m: { kind: string; author?: string }) => (m.kind === "agent" ? (m.author ?? "") : m.kind === "user" ? "me" : "");
  const members = $derived(channel?.members ?? []);
  /** The head names a few; the others are counted, so the button stays in sight. */
  const SHOWN = 6;
  const more = $derived(members.length > SHOWN ? members.slice(SHOWN - 1) : []);
  /** Whose provider a call of the group needs. */
  const leads = $derived(channel?.lead || members[0] || "");
  const working = $derived(room.routing || room.tasks.length > 0);
  const status = $derived([
    ...(room.routing ? ["Escolhendo quem responde…"] : []),
    ...room.tasks.map((t) => `${displayName(lastName(t.owner))}: ${room.permits.some((p) => p.member === t.owner) ? "esperando a sua permissão" : t.state}`),
  ]);

  const entry = (m: { kind: string; text: string; at?: string }) => ({ kind: m.kind === "user" ? ("user" as const) : m.kind === "agent" ? ("text" as const) : ("info" as const), text: m.text, at: m.at });
  const stamped = $derived(anchor(room.messages.map(entry), marks));
  const pins = $derived(marks.filter((m) => m.pinned));
  /** Several may ask at once: each waits until the user says something. */
  const lastMine = $derived(room.messages.map((m) => m.kind).lastIndexOf("user"));
  let view = $state<"messages" | "pinned">("messages");
  /** Who said a pinned message of the group. */
  function who(mark: Mark) {
    const i = [...stamped].find(([, m]) => m.id === mark.id)?.[0];
    return i === undefined ? "Agente" : displayName(lastName(room.messages[i].author ?? ""));
  }
  let refused = $state("");
  // svelte-ignore state_referenced_locally (the parent keys this by group)
  const change = changer(client, key(), (e) => (refused = e));
  function go(id: string) {
    view = "messages";
    follow = false;
    reveal(() => scroller, id);
  }

  $effect(() => {
    void room.messages;
    void status;
    void room.permits;
    if (follow && scroller) scroller.scrollTop = scroller.scrollHeight;
  });

  async function send() {
    const text = draft.trim();
    if (!text || sending || locked) return;
    sending = true;
    follow = true;
    if (await call("channel.post", { name: room.name, text })) draft = "";
    sending = false;
  }

  /** Who a message calls is named at its start. */
  function mention(name: string) {
    const tag = `@${name} `;
    if (locked) return;
    if (!draft.includes(tag)) draft = tag + draft;
    box?.focus();
  }

  const focus = (node: HTMLTextAreaElement) => node.focus();

  function keys(event: KeyboardEvent) {
    if (menu?.key(event)) return;
    if (!sends(event, prefs.sendWith)) return;
    event.preventDefault();
    send();
  }
</script>

<header class="chat-head">
  <b>{displayName(room.name)}</b>
  {#if channel?.description}<span class="muted about">{channel.description}</span>{/if}
  <span class="spacer"></span>
  <span class="faces">
    {#each more.length ? members.slice(0, SHOWN - 1) : members as m (m)}
      <span title={m === channel?.lead ? `${m} (escolhe quem responde)` : m}><Avatar path={m} name={lastName(m)} size={26} avatar={chosen(m)?.avatar} avatarColor={chosen(m)?.avatarCor} /></span>
    {/each}
    {#if more.length}<span class="rest muted" title={more.join(", ")}>+{more.length}</span>{/if}
  </span>
  {#if leads}
    <CallButton {client} target={{ room: room.name }} name={displayName(room.name)} check={leads} />
  {/if}
</header>
<div class="views" role="tablist" aria-label="O que ver">
  <button role="tab" aria-selected={view === "messages"} onclick={() => (view = "messages")}>Mensagens</button>
  <button role="tab" aria-selected={view === "pinned"} onclick={() => (view = "pinned")}>Fixadas{#if pins.length}<span class="muted">{pins.length}</span>{/if}</button>
</div>
{#if view === "pinned"}
  <Pinned marks={pins} {who} {go} {change} />
{/if}
<div class="scroll" hidden={view !== "messages"} bind:this={scroller} onscroll={() => (follow = scroller!.scrollHeight - scroller!.scrollTop - scroller!.clientHeight < 40)}>
  <div class="column">
    {#if room.loaded && !room.messages.length}
      <p class="muted empty">Escreva a primeira mensagem. Use @nome para chamar alguém, ou @todos.</p>
    {/if}
    {#each room.messages as m, i (m.id)}
      {const who = $derived(voice(m))}
      {#snippet face()}
        {#if who === "me"}
          <Me />
        {:else}
          <Avatar path={who} name={lastName(who)} size={34} avatar={chosen(who)?.avatar} avatarColor={chosen(who)?.avatarCor} />
        {/if}
      {/snippet}
      {#snippet whose(path: string)}
        <Avatar {path} name={lastName(path)} size={18} avatar={chosen(path)?.avatar} avatarColor={chosen(path)?.avatarCor} />
      {/snippet}
      <Post
        entry={entry(m)}
        mark={stamped.get(i)}
        head={!!who && who !== (i ? voice(room.messages[i - 1]) : "")}
        at={m.at}
        name={who === "me" ? "Você" : displayName(lastName(who))}
        to={m.to?.map((t) => displayName(lastName(t))).join(", ") ?? ""}
        {people}
        {face}
        {change}
        conv={key()}
        asks={i > lastMine && m.kind === "agent" && asks(m.text)}
        answers={m.answers}
        {whose}
      />
    {/each}
    {#each room.permits as p (p.path + p.id)}
      <p class="muted status">{displayName(lastName(p.member))} pede a sua permissão</p>
      <Permit permit={p} answer={(said) => call("permit", { path: p.path, id: p.id, answer: said })} />
    {/each}
    {#if refused}<p class="error" role="alert">{refused}</p>{/if}
    {#each status as line (line)}
      <p class="muted status" role="status">{line}</p>
    {/each}
  </div>
</div>
<form class="composer" onsubmit={(e) => (e.preventDefault(), send())}>
  <SlashMenu bind:this={menu} bind:draft {box} {client} />
  <textarea bind:this={box} rows={Math.min(6, Math.max(1, draft.split("\n").length))} aria-label="Mensagem" placeholder="Mensagem para {displayName(room.name)}" bind:value={draft} readonly={locked} onkeydown={(e) => locked || keys(e)} {@attach focus}></textarea>
  <div class="bar">
    <span class="chips">
      {#each members as m (m)}
        <button type="button" class="chip" onclick={() => mention(lastName(m))}>@{lastName(m)}</button>
      {/each}
      {#if members.length > 1}<button type="button" class="chip" onclick={() => mention("todos")}>@todos</button>{/if}
    </span>
    <span class="spacer"></span>
    <Mic {client} bind:draft bind:locked />
    {#if working}
      <button type="button" class="round" aria-label="Parar o grupo" title="Parar" onclick={() => call("channel.stop", { name: room.name })}><svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="currentColor"><rect width="12" height="12" rx="2" /></svg></button>
    {/if}
    {#if !working || draft.trim()}
      <button type="submit" class="round" aria-label="Enviar" title="Enviar" disabled={!draft.trim() || sending || locked}><svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 13V3M3.5 7.5L8 3l4.5 4.5" /></svg></button>
    {/if}
  </div>
</form>

<style>
  .about { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .faces { display: flex; align-items: center; gap: 4px; flex: none; }
  .rest { padding: 0 4px; font-size: 12px; font-variant-numeric: tabular-nums; }
  .scroll { flex: 1; overflow-y: auto; }
  .scroll[hidden] { display: none; }
  .status { padding-left: 48px; }
  .column { display: flex; flex-direction: column; gap: 6px; padding: 18px 24px; max-width: var(--chat); margin: 0 auto; }
  p { margin: 0; overflow-wrap: anywhere; }
  .empty { text-align: center; margin-top: 12vh; }
  .chips { display: flex; gap: 6px; overflow-x: auto; min-width: 0; scrollbar-width: none; }
  .chip { flex: none; padding: 3px 10px; border: 1px solid var(--line); border-radius: 12px; background: none; color: var(--muted); font-size: 12.5px; }
  .chip:hover { background: var(--raised); color: var(--text); }
</style>
