<!-- Calls the agent or the group of the conversation, from its head; there
     only while the internet is. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { dial, phone } from "../lib/phone.svelte";
  import { voice } from "../lib/voice.svelte";

  let { client, target, name, check }: { client: Client; target: { path: string } | { room: string }; name: string; /** The agent that has to be reached: of a group, the lead. */ check: string } = $props();

  let said = $state.raw<{ online: boolean; ready: boolean }>();
  const windows = navigator.userAgent.includes("Windows");
  /** One call at a time. */
  const taken = $derived(!!phone.view && phone.view.phase !== "ended");

  /** Only that there is none: what a call shows changes every second. */
  const quiet = $derived(phone.view === null);

  $effect(() => {
    if (!windows) return;
    const of = check;
    // Again when a call ends and when the settings close.
    void [quiet, voice.setup];
    const ask = () =>
      client.call<{ online: boolean; ready: boolean }>("call.check", { path: of }).then(
        (answer) => (said = answer),
        () => (said = undefined),
      );
    void ask();
    const watch = setInterval(ask, 20_000);
    return () => clearInterval(watch);
  });
</script>

{#if said?.online}
  <button type="button" class="pill" title={taken ? "Já há uma ligação aberta" : `Ligar para ${name}`} disabled={taken || voice.recording} onclick={() => (said?.ready ? dial(client, target, name, check) : (voice.setup = true))}>
    <svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M22 16.9v3a2 2 0 0 1-2.2 2 19.8 19.8 0 0 1-8.6-3.1 19.5 19.5 0 0 1-6-6A19.8 19.8 0 0 1 2.1 4.2 2 2 0 0 1 4.1 2h3a2 2 0 0 1 2 1.7c.1 1 .4 1.9.7 2.8a2 2 0 0 1-.5 2.1L8.1 9.9a16 16 0 0 0 6 6l1.3-1.3a2 2 0 0 1 2.1-.4c.9.3 1.8.6 2.8.7a2 2 0 0 1 1.7 2z" /></svg>
    Ligar
  </button>
{/if}

<style>
  button { flex: none; display: flex; align-items: center; gap: 7px; font-weight: 600; }
</style>
