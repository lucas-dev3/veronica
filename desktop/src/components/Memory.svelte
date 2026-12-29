<!-- The notes the agent keeps beyond the conversation. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import type { Note } from "../lib/protocol";
  import Confirm from "./Confirm.svelte";

  // `count` changes when the agent keeps or forgets one: read again.
  let { path, name, count, client }: { path: string; name: string; count: number; client: Client } = $props();

  let list = $state.raw<Note[] | null>(null);
  let gone = $state.raw<Note | null>(null);
  let failed = $state("");

  const show = (r: { notes: Note[] }) => ((list = r.notes), (failed = ""));
  const fail = (e: Error) => (failed = e.message);
  $effect(() => {
    void count;
    client.call<{ notes: Note[] }>("memory.list", { path }).then(show, fail);
  });
  const forget = (note: Note) => client.call<{ notes: Note[] }>("memory.forget", { path, id: note.id }).then(show, fail);

  const day = (at: string) => (at ? new Date(at).toLocaleDateString("pt-BR") : "sem data");
</script>

<div class="memory">
  {#if failed}<p class="error" role="alert">{failed}</p>{/if}
  {#if list && !list.length}
    <p class="muted">{name} ainda não guardou nenhuma nota.</p>
  {/if}
  <ul aria-label="Notas de {name}">
    {#each list ?? [] as note (note.id)}
      <li>
        <p>{note.text}</p>
        <div>
          <span class="muted">{note.id} · {day(note.at)}{note.essential ? " · essencial: lida em toda conversa" : ""}</span>
          <button type="button" onclick={() => (gone = note)}>Apagar</button>
        </div>
      </li>
    {/each}
  </ul>
</div>
{#if gone}
  <Confirm title="Apagar a nota {gone.id}?" text={gone.text} action="Apagar" run={() => gone && forget(gone)} close={() => (gone = null)} />
{/if}

<style>
  .memory { flex: 1; min-height: 0; overflow-y: auto; width: 100%; max-width: 860px; margin: 0 auto; padding: 18px 24px; box-sizing: border-box; }
  ul { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 10px; }
  li { border: 1px solid var(--line); border-radius: 10px; padding: 10px 14px; }
  li p { margin: 0 0 6px; white-space: pre-wrap; overflow-wrap: anywhere; }
  li div { display: flex; align-items: center; justify-content: space-between; gap: 10px; font-size: 12.5px; }
  button { flex: none; padding: 3px 10px; border: 1px solid var(--line); border-radius: 12px; background: none; color: var(--muted); }
  button:hover { background: var(--raised); color: var(--text); }
</style>
