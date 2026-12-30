<!-- Calls the agent of the conversation; there only while the internet is. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { dial, phone } from "../lib/phone.svelte";
  import { voice } from "../lib/voice.svelte";

  let { client, path, name }: { client: Client; path: string; name: string } = $props();

  let said = $state.raw<{ online: boolean; ready: boolean }>();
  const windows = navigator.userAgent.includes("Windows");

  $effect(() => {
    if (!windows) return;
    const of = path;
    // Again when a call ends and when the settings close.
    void [phone.view === null, voice.setup];
    const check = () =>
      client.call<{ online: boolean; ready: boolean }>("call.check", { path: of }).then(
        (answer) => (said = answer),
        () => (said = undefined),
      );
    void check();
    const watch = setInterval(check, 20_000);
    return () => clearInterval(watch);
  });
</script>

{#if said?.online}
  <button type="button" aria-label="Ligar" title="Ligar para {name}" disabled={voice.recording} onclick={() => (said?.ready ? dial(client, path, name) : (voice.setup = true))}>
    <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M22 16.9v3a2 2 0 0 1-2.2 2 19.8 19.8 0 0 1-8.6-3.1 19.5 19.5 0 0 1-6-6A19.8 19.8 0 0 1 2.1 4.2 2 2 0 0 1 4.1 2h3a2 2 0 0 1 2 1.7c.1 1 .4 1.9.7 2.8a2 2 0 0 1-.5 2.1L8.1 9.9a16 16 0 0 0 6 6l1.3-1.3a2 2 0 0 1 2.1-.4c.9.3 1.8.6 2.8.7a2 2 0 0 1 1.7 2z" /></svg>
  </button>
{/if}

<style>
  button { flex: none; width: 30px; height: 30px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  button:hover:not(:disabled) { background: var(--active); color: var(--text); }
  button:disabled { opacity: 0.4; }
</style>
