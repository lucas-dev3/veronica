<!-- The voice in the settings: the models, downloaded, chosen and removed. -->
<script module lang="ts">
  // By the engine, not by the page: a download goes on while it is closed.
  const running = $state({ model: "", error: "" });
</script>

<script lang="ts">
  import type { Client } from "../lib/client";
  import Confirm from "./Confirm.svelte";
  import CallVoice from "./CallVoice.svelte";

  let { call, progress }: { call: Client["call"]; progress?: { model: string; percent: number } } = $props();

  interface Model {
    id: string;
    size: number;
    downloaded: boolean;
    selected: boolean;
  }

  const about: Record<string, [string, string]> = {
    parakeet: ["Parakeet", "Recomendado: acompanha a fala e erra pouco em português. Da NVIDIA."],
    base: ["Whisper Base", "O menor. Rápido, mas é o que mais erra."],
    small: ["Whisper Small", "Mais preciso que o Base. Em computador comum o texto chega atrasado."],
    turbo: ["Whisper Large v3 Turbo", "O maior do Whisper. Lento sem um computador potente."],
  };

  let models = $state.raw<Model[]>([]);
  let failed = $state("");
  let removing = $state("");

  async function load() {
    try {
      models = (await call<{ models: Model[] }>("voice.status")).models;
    } catch (e) {
      failed = (e as Error).message;
    }
  }

  async function change(method: string, params: object) {
    failed = "";
    try {
      await call(method, params);
    } catch (e) {
      failed = (e as Error).message;
    }
    await load();
  }

  async function download(model: string) {
    running.model = model;
    running.error = "";
    try {
      await call("voice.install", { model });
    } catch (e) {
      const message = (e as Error).message;
      if (message !== "cancelado") running.error = message;
    }
    running.model = "";
  }

  // Again when a download ends, even one started before the page was opened.
  $effect(() => {
    void running.model;
    load();
  });

  const percent = $derived(progress?.model === running.model ? progress.percent : 0);
</script>

<p class="muted">A fala vira texto neste computador: o áudio não sai dele. Na primeira vez, o programa também é baixado (cerca de 10 MB).</p>
{#if failed || running.error}<p class="error" role="alert">{failed || running.error}</p>{/if}
<div class="card">
  {#each models as m (m.id)}
    <div class="row">
      {#if m.downloaded}
        <input type="radio" name="voice-model" aria-label="Usar {about[m.id]?.[0] ?? m.id}" checked={m.selected} onchange={() => change("voice.select", { model: m.id })} />
      {/if}
      <div class="what">
        <b>{about[m.id]?.[0] ?? m.id} <span class="muted">{Math.round(m.size / 1e6)} MB</span></b>
        <span class="muted">{about[m.id]?.[1]}</span>
      </div>
      {#if running.model === m.id}
        <span class="muted" role="status">{percent}%</span>
        <button class="pill" onclick={() => call("voice.cancel", { what: "install" }).catch(() => {})}>Cancelar</button>
      {:else if m.downloaded}
        <button class="pill" onclick={() => (removing = m.id)}>Remover</button>
      {:else}
        <button class="pill" disabled={!!running.model} onclick={() => download(m.id)}>Baixar</button>
      {/if}
    </div>
  {/each}
</div>

<CallVoice {call} {progress} />

{#if removing}
  <Confirm title="Remover o modelo {about[removing]?.[0] ?? removing}?" text="O arquivo é apagado. Para usar de novo, é preciso baixar." action="Remover" run={() => void change("voice.remove", { model: removing })} close={() => (removing = "")} />
{/if}

<style>
  p { margin: 0 0 16px; }
  .card { margin-bottom: 24px; padding: 0 18px; border: 1px solid var(--line); border-radius: 14px; }
  .row { display: flex; align-items: center; gap: 16px; padding: 14px 0; }
  .row + .row { border-top: 1px solid var(--line); }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
  b { font-weight: 600; }
  b span { font-weight: 400; font-size: 12.5px; }
</style>
