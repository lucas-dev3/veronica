<!-- Speaking into a box one writes in: the words arrive as they are said. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { LONGEST, Recorder, type View } from "../lib/recorder";
  import { voice } from "../lib/voice.svelte";

  let { client, draft = $bindable(), locked = $bindable(false) }: { client: Client; draft: string; locked?: boolean } = $props();

  let view = $state.raw<View>({ phase: "idle", seconds: 0, error: "" });
  let here = $state<HTMLElement>();
  /** The last five seconds of sound, the newest at the end. */
  let wave = $state.raw<number[]>([]);
  const recorder = new Recorder({
    call: (method, params) => client.call(method, params),
    typed: () => draft,
    write: (text) => (draft = text),
    setup: () => (voice.setup = true),
    changed: (next) => {
      // The box is held from the first moment: what is typed now would be lost.
      if ((view.phase === "idle") !== (next.phase === "idle")) locked = voice.recording = next.phase !== "idle";
      if (next.phase === "starting") wave = Array(100).fill(0);
      view = next;
    },
    // The root brings a low voice closer to a loud one.
    level: (loud) => (wave = [...wave.slice(1), Math.min(1, Math.sqrt(loud) * 2.6)]),
  });

  /** False under a screen that covers the box, as the settings. */
  const seen = () => here?.checkVisibility() ?? false;

  // A box out of sight does not go on listening.
  $effect(() => {
    if (view.phase !== "starting" && view.phase !== "recording") return;
    const watch = setInterval(() => !seen() && (view.phase === "recording" ? void recorder.stop() : recorder.cancel()), 500);
    return () => clearInterval(watch);
  });

  // Before whatever else Esc closes, as the thread.
  function escape(event: KeyboardEvent) {
    if (event.key !== "Escape" || view.phase === "idle" || !seen()) return;
    event.preventDefault();
    event.stopPropagation();
    recorder.cancel();
  }

  $effect(() => () => recorder.dispose());

  const left = $derived(LONGEST - view.seconds);
  const windows = navigator.userAgent.includes("Windows");
</script>

<svelte:window onkeydowncapture={escape} />

{#if windows}
  <span bind:this={here}></span>
  {#if view.error}<span class="error" role="alert" title={view.error}>{view.error}</span>{/if}
  {#if view.phase === "recording"}
    {#if left <= 30}<span class="muted left">Para em {left} s</span>{/if}
    <span class="wave" role="img" aria-label="Gravando">
      {#each wave as level, i (i)}<i style:transform="scaleY({0.12 + 0.88 * level})"></i>{/each}
    </span>
    <button type="button" class="pill" onclick={() => recorder.cancel()}>Cancelar</button>
    <button type="button" class="pill" onclick={() => recorder.stop()}>Parar</button>
  {:else if view.phase !== "idle"}
    <span class="muted" role="status">{view.phase === "starting" ? "Abrindo o microfone…" : "Transcrevendo…"}</span>
    <button type="button" class="pill" onclick={() => recorder.cancel()}>Cancelar</button>
  {:else}
    <button type="button" class="mic" aria-label="Gravar áudio" title="Gravar áudio" disabled={voice.recording} onclick={() => recorder.start()}>
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a3 3 0 0 0-3 3v5a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3zM5 11a7 7 0 0 0 14 0M12 18v3" /></svg>
    </button>
  {/if}
{/if}

<style>
  .mic { flex: none; width: 30px; height: 30px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .mic:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .mic:disabled { opacity: 0.4; }
  .wave { flex: 1 1 48px; min-width: 48px; max-width: 498px; height: 28px; display: flex; align-items: center; justify-content: flex-end; gap: 2px; overflow: hidden; }
  .wave i { flex: none; width: 3px; height: 100%; border-radius: 2px; background: var(--accent); transition: transform 60ms linear; }
  .left { font-size: 13px; white-space: nowrap; font-variant-numeric: tabular-nums; }
  @media (prefers-reduced-motion: reduce) { .wave i { transition: none; } }
  .error { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
</style>
