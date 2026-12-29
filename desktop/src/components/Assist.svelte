<!-- What helps with the message being written: Alt+H offers a better one over
     the box, and the next one is suggested in the empty box. -->
<script module lang="ts">
  // Kept while the app runs: going back to a conversation asks nothing again.
  const asked = new Map<string, { stamp: string; text: Promise<string> }>();
</script>

<script lang="ts">
  import { untrack } from "svelte";
  import type { Client } from "../lib/client";
  import { accepts, isRefine } from "../lib/draft";
  import { prefs } from "../lib/prefs.svelte";

  let {
    client,
    box,
    draft = $bindable(),
    suggestion = $bindable(""),
    path,
    thread = "",
    due,
  }: {
    client: Client;
    box: HTMLTextAreaElement | undefined;
    draft: string;
    /** What the empty box shows. */
    suggestion?: string;
    path: string;
    thread?: string;
    /** Names the answer to follow with a suggestion; empty: none is due. */
    due: string;
  } = $props();

  let failed = $state("");
  let refining = $state(false);
  /** The better message, waiting for the user to take it or not. */
  let proposal = $state("");
  /** Counts the requests: the answer to a cancelled one is dropped. */
  let run = 0;

  const where = $derived(thread ? `${path} ${thread}` : path);

  $effect(() => {
    const at = where;
    const after = prefs.suggest ? due : "";
    suggestion = "";
    if (!after) return;
    let current = true;
    let entry = untrack(() => asked.get(at));
    if (entry?.stamp !== after) {
      const text = client.call<{ text: string }>("draft.suggest", { path, thread }).then(
        (r) => r?.text ?? "",
        // A suggestion that fails is none: nothing was asked for.
        () => (asked.delete(at), ""),
      );
      asked.set(at, (entry = { stamp: after, text }));
    }
    // One asked before may still be on its way.
    entry.text.then((text) => current && (suggestion = text));
    return () => (current = false);
  });

  // Sent or erased: what was asked about it goes too.
  $effect(() => {
    if (!draft) untrack(dismiss);
  });

  function dismiss() {
    run++;
    refining = false;
    proposal = failed = "";
  }

  // Leaving the conversation drops what was asked.
  $effect(() => () => void run++);

  async function refine() {
    const original = draft;
    if (!original.trim() || refining) return;
    dismiss();
    const mine = run;
    refining = true;
    try {
      const { text } = await client.call<{ text: string }>("draft.refine", { path, thread, text: original });
      if (mine !== run) return;
      proposal = text;
    } catch (e) {
      if (mine !== run) return;
      failed = (e as Error).message;
    }
    refining = false;
  }

  /** The box only changes here, when the user says so. */
  function replace() {
    const text = proposal;
    if (!text || !box || box.readOnly) return;
    proposal = "";
    box.focus();
    box.select();
    // Written as typing would be: Ctrl+Z brings the original back.
    if (!document.execCommand("insertText", false, text)) draft = text;
  }

  /** Whether the key was taken here; the box does nothing more with it then. */
  export function key(event: KeyboardEvent): boolean {
    const plain = !event.shiftKey && !event.ctrlKey && !event.metaKey && !event.altKey;
    if (isRefine(event)) refine();
    else if (event.key === "Escape" && (refining || proposal)) dismiss();
    else if (event.key === "Tab" && plain && proposal) replace();
    else if (accepts(event, draft, suggestion)) draft = suggestion;
    else return false;
    event.preventDefault();
    event.stopPropagation();
    return true;
  }
</script>

{#if refining || proposal}
  <section class="proposal" aria-label="Prompt refinado">
    {#if refining}
      <p class="loading" role="status"><span class="spinner" aria-hidden="true"></span> Refinando o prompt…</p>
    {:else}
      <header>Prompt refinado</header>
      <p class="text">{proposal}</p>
    {/if}
    <footer>
      <button type="button" onclick={() => (dismiss(), box?.focus())}>{refining ? "Cancelar" : "Descartar"} <kbd>Esc</kbd></button>
      {#if proposal}<button type="button" class="take" onclick={replace}>Substituir <kbd>Tab</kbd></button>{/if}
    </footer>
  </section>
{:else if failed}
  <p class="error hint" role="alert">{failed}</p>
{/if}

<style>
  .hint { margin: 0; padding: 0 8px 2px; font-size: 11.5px; text-align: right; }
  kbd { font: inherit; font-size: 11px; font-weight: 650; opacity: 0.7; }
  /* Over the box, as the menu of the skills. */
  .proposal { position: absolute; z-index: 4; left: 0; right: 0; bottom: calc(100% + 6px); display: flex; flex-direction: column; gap: 8px; padding: 10px 12px; background: var(--canvas); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); text-align: left; white-space: normal; }
  .loading { display: flex; align-items: center; gap: 8px; margin: 0; }
  .spinner { width: 13px; height: 13px; flex: none; border: 2px solid var(--line); border-top-color: var(--accent); border-radius: 50%; animation: turn 800ms linear infinite; }
  @keyframes turn { to { transform: rotate(360deg); } }
  header { font-size: 12px; font-weight: 650; color: var(--accent); }
  .text { margin: 0; max-height: min(260px, 35vh); overflow-y: auto; white-space: pre-wrap; overflow-wrap: anywhere; }
  footer { display: flex; justify-content: flex-end; gap: 8px; }
  button { height: 30px; padding: 0 12px; border: 1px solid var(--edge); border-radius: 9px; background: none; font-size: 13px; }
  button:hover { background: var(--active); }
  .take { border-color: var(--accent); background: var(--accent); color: var(--on-accent); font-weight: 600; }
  .take:hover { background: var(--accent); filter: brightness(1.08); }
</style>
