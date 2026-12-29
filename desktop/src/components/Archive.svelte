<!-- The conversations that were put away: to read, not to go on with. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import type { Person } from "../lib/mentions";
  import type { Agent, Entry, Mark, Past } from "../lib/protocol";
  import { anchor } from "../lib/threads";
  import { blocks } from "../lib/view";
  import Avatar from "./Avatar.svelte";
  import Me from "./Me.svelte";
  import Message from "./Message.svelte";
  import Tools from "./Tools.svelte";
  import Turn from "./Turn.svelte";

  let { path, name, agent, people, marks, client }: { path: string; name: string; agent?: Agent; people: Person[]; marks: Mark[]; client: Client } = $props();

  let list = $state.raw<Past[] | null>(null);
  let open = $state.raw<{ past: Past; entries: Entry[] } | null>(null);
  let failed = $state("");

  const fail = (e: Error) => (failed = e.message);
  $effect(() => void client.call<Past[]>("archive.list", { path }).then((l) => (list = l), fail));
  const read = (past: Past) =>
    client.call<Entry[]>("archive.read", { path, id: past.id }).then((entries) => ((failed = ""), (open = { past, entries })), fail);

  const day = (at: string) => new Date(at).toLocaleDateString("pt-BR", { day: "numeric", month: "long", year: "numeric" });

  const clock = (at: string) => new Date(at).toLocaleTimeString("pt-BR", { hour: "2-digit", minute: "2-digit" });

  const shown = $derived(blocks(open?.entries ?? []));
  // What was removed or edited stays so.
  const stamped = $derived(anchor(shown.map((b) => (b.kind === "tools" ? null : b.entry)), marks));
  const who = (kind: string) => (kind === "user" ? "me" : kind === "info" || kind === "error" ? "" : path);
</script>

{#if failed}<p class="error" role="alert">{failed}</p>{/if}
{#if open}
  <div class="top">
    <button type="button" onclick={() => (open = null)}>Voltar à lista</button>
    <span>Encerrada em {day(open.past.at)} às {clock(open.past.at)}. Só para leitura.</span>
  </div>
  <div class="scroll">
    <div class="column">
      {#each shown as block, i (i)}
        {const entry = $derived(block.kind === "tools" ? block.items[0] : block.entry)}
        {const speaker = $derived(who(entry.kind))}
        {const before = $derived(i ? shown[i - 1] : null)}
        {const head = $derived(!!speaker && (!before || who((before.kind === "tools" ? before.items[0] : before.entry).kind) !== speaker))}
        {const mark = $derived(stamped.get(i))}
        {#snippet face()}
          {#if speaker === "me"}<Me />{:else}<Avatar {path} {name} size={34} avatar={agent?.avatar} avatarColor={agent?.avatarCor} />{/if}
        {/snippet}
        <Turn {head} at={entry.at} name={speaker === "me" ? "Você" : name} {face}>
          {#if block.kind === "tools"}
            <Tools items={block.items} />
          {:else if mark?.removedAt}
            <p class="removed">Você removeu esta mensagem.</p>
          {:else}
            <Message entry={mark?.edited ? { ...block.entry, text: mark.edited } : block.entry} {people} />
          {/if}
        </Turn>
      {/each}
    </div>
  </div>
{:else}
  <div class="list">
    {#each list ?? [] as past (past.id)}
      <button type="button" class="row" onclick={() => read(past)}>
        <span><b>{day(past.at)}</b><time>{clock(past.at)}</time><time>{past.messages} {past.messages === 1 ? "mensagem" : "mensagens"}</time></span>
        <span class="text">{past.preview || "Sem mensagens suas"}</span>
      </button>
    {:else}
      {#if list}<p class="empty">Nada guardado ainda. Quando você começar uma nova conversa, a atual vem para cá.</p>{/if}
    {/each}
  </div>
{/if}

<style>
  p { margin: 0; }
  .error { padding: 12px 24px; }
  .top { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; padding: 8px 24px; border-bottom: 1px solid var(--line); color: var(--muted); font-size: 12.5px; }
  .top button { padding: 4px 10px; border: 1px solid var(--line); border-radius: 8px; background: none; color: var(--text); font-size: 12.5px; }
  .top button:hover { background: var(--raised); }
  .scroll, .list { flex: 1; min-height: 0; overflow-y: auto; }
  .column { display: flex; flex-direction: column; gap: 6px; padding: 18px 24px; max-width: var(--chat); margin: 0 auto; }
  .list { padding: 12px 24px; }
  .row { width: 100%; display: flex; flex-direction: column; gap: 3px; padding: 12px 8px; border: 0; border-bottom: 1px solid var(--line); background: none; text-align: left; }
  .row:hover { background: light-dark(#00000008, #ffffff06); }
  b { font-weight: 650; }
  time { margin-left: 10px; color: var(--muted); font-size: 12.5px; font-variant-numeric: tabular-nums; }
  .text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted); }
  .removed { color: var(--muted); font-size: 13px; font-style: italic; }
  .empty { margin: 12vh auto 0; max-width: 40ch; text-align: center; color: var(--muted); }
</style>
