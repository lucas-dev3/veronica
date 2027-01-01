<!-- The call: who hears, who speaks, and what each one needs. -->
<script module lang="ts">
  // By the engine, not by the page: a download goes on while it is closed.
  const running = $state({ on: false, error: "" });
</script>

<script lang="ts">
  import { callPlayer } from "../lib/callAudio";
  import type { Client } from "../lib/client";
  import { INTERRUPT } from "../lib/phone.svelte";
  import { LOCAL_VOICES, voiceLabel, type CallVoiceOption } from "../lib/voices";
  import Confirm from "./Confirm.svelte";

  let { call, progress }: { call: Client["call"]; progress?: { model: string; percent: number } } = $props();

  interface Status {
    speaker: "eleven" | "kokoro";
    ears: "local" | "openai" | "eleven";
    key: boolean;
    login: boolean;
    openaiKey: boolean;
    voice: string;
    localVoice: string;
    /** Empty, a female one chosen by the engine. */
    veronicaVoice: string;
    veronicaLocalVoice: string;
    installed: boolean;
    size: number;
    /** A download goes on, asked here or by Veronica. */
    installing: boolean;
    /** Why what Veronica started last failed. */
    error: string | null;
  }

  let status = $state.raw<Status>();
  let voices = $state.raw<CallVoiceOption[]>([]);
  let keys = $state({ eleven: "", openai: "" });
  let busy = $state(false);
  let other = $state("");
  let failed = $state("");
  let removing = $state(false);
  let interrupt = $state(localStorage.getItem(INTERRUPT) !== "nao");

  async function attempt(run: () => Promise<unknown>) {
    busy = true;
    failed = "";
    try {
      await run();
    } catch (e) {
      failed = (e as Error).message;
    }
    busy = false;
  }

  async function load() {
    status = await call<Status>("call.status");
    if ((status.key || status.login) && !voices.length) voices = (await call<{ voices: typeof voices }>("call.voices")).voices;
  }

  // Again when a download ends, even one started before the page was opened.
  $effect(() => {
    void running.on;
    void attempt(load);
  });

  const choose = (field: string, value: string) =>
    attempt(async () => {
      await call("call.choose", { field, value });
      await load();
    });

  const keep = (service: "eleven" | "openai", key: string) =>
    attempt(async () => {
      await call("call.key", { service, key });
      keys[service] = "";
      voices = [];
      await load();
    });

  const sample = () =>
    attempt(async () => {
      const voice = status!.speaker === "kokoro" ? status!.localVoice || LOCAL_VOICES[0].id : status!.voice;
      const { audio } = await call<{ audio: string }>("call.sample", { voice });
      const player = callPlayer();
      player.play(audio);
      player.close();
    });

  const hers = () =>
    attempt(async () => {
      const { audio, notice } = await call<{ audio: string; notice?: string }>("call.sample", { path: "veronica" });
      const player = callPlayer();
      player.play(audio);
      player.close();
      // The automatic one is chosen and kept now.
      await load();
      failed = notice ?? "";
    });

  /** The login in the browser is waited for. */
  let connecting = $state(false);
  let quit = false;

  // Apart from `attempt`: it may take minutes, and the rest stays usable.
  async function connect() {
    connecting = true;
    quit = false;
    failed = "";
    try {
      await call("app.connect", { id: "elevenlabs", open: true });
      voices = [];
      await load();
    } catch (e) {
      if (!quit) failed = (e as Error).message;
    }
    connecting = false;
  }

  function cancelConnect() {
    quit = true;
    call("app.cancel", { id: "elevenlabs" }).catch(() => {});
  }

  // Nobody here waits for a download Veronica started: it is asked about.
  $effect(() => {
    if (!status?.installing || running.on) return;
    const timer = setInterval(() => void load().catch(() => {}), 1000);
    return () => clearInterval(timer);
  });

  async function download() {
    running.on = true;
    running.error = "";
    try {
      await call("call.install");
    } catch (e) {
      const message = (e as Error).message;
      if (message !== "cancelado") running.error = message;
    }
    running.on = false;
  }

  const percent = $derived(progress?.model === "kokoro" ? progress.percent : 0);
</script>

{#snippet veronica(field: string, chosen: string, options: CallVoiceOption[])}
  <div class="row">
    <span class="what">Voz da Veronica</span>
    <select aria-label="Voz da Veronica" value={chosen} onchange={(e) => choose(field, e.currentTarget.value)}>
      <option value="">Automática (feminina)</option>
      {#each options as v (v.id)}<option value={v.id}>{voiceLabel(v)}</option>{/each}
      {#if chosen && !options.some((v) => v.id === chosen)}<option value={chosen}>{chosen}</option>{/if}
    </select>
    <button class="pill" disabled={busy} onclick={hers}>Ouvir</button>
  </div>
{/snippet}

<h3>Ligação</h3>
<p class="muted">O agente pensa no provedor dele, como no chat. Aqui você escolhe quem ouve e quem fala. Com um serviço online, o áudio ou o texto vai para ele e o uso é cobrado na sua conta.</p>
{#if failed || running.error || status?.error}<p class="error" role="alert">{failed || running.error || status?.error}</p>{/if}
{#if status}
  <div class="card">
    <label class="row">
      <span class="what">Quem ouve você</span>
      <select value={status.ears} onchange={(e) => choose("ears", e.currentTarget.value)}>
        <option value="local">Este computador (o áudio não sai dele)</option>
        <option value="openai">OpenAI</option>
        <option value="eleven">ElevenLabs</option>
      </select>
    </label>
    <label class="row">
      <span class="what">Quem fala</span>
      <select value={status.speaker} onchange={(e) => choose("speaker", e.currentTarget.value)}>
        <option value="eleven">ElevenLabs</option>
        <option value="kokoro">Kokoro, neste computador</option>
      </select>
    </label>

    {#if status.speaker === "kokoro"}
      <div class="row">
        <span class="what">
          Voz local <span class="muted">{Math.round(status.size / 1e6)} MB para baixar. Soa menos natural e demora mais que a ElevenLabs.</span>
        </span>
        {#if running.on || status.installing}
          <span class="muted" role="status">{percent}%</span>
          <button class="pill" onclick={() => call("call.cancel").catch(() => {})}>Cancelar</button>
        {:else if status.installed}
          <button class="pill" onclick={() => (removing = true)}>Remover</button>
        {:else}
          <button class="pill" onclick={download}>Baixar</button>
        {/if}
      </div>
      {#if status.installed}
        <div class="row">
          <span class="what">Voz geral</span>
          <select aria-label="Voz geral" value={status.localVoice || LOCAL_VOICES[0].id} onchange={(e) => choose("localVoice", e.currentTarget.value)}>
            {#each LOCAL_VOICES as v (v.id)}<option value={v.id}>{voiceLabel(v)}</option>{/each}
          </select>
          <button class="pill" disabled={busy} onclick={sample}>Ouvir</button>
        </div>
        {@render veronica("veronicaLocalVoice", status.veronicaLocalVoice ?? "", LOCAL_VOICES)}
      {/if}
    {/if}

    {#if status.speaker === "eleven"}
      <div class="row">
        {#if status.login}
          <span class="what">ElevenLabs conectada<span class="muted">A ligação fala sem chave. Para desconectar, vá em Apps.</span></span>
        {:else if connecting}
          <span class="what" role="status">Esperando você autorizar no navegador…</span>
          <button class="pill" onclick={cancelConnect}>Cancelar</button>
        {:else}
          <span class="what">Conectar a ElevenLabs<span class="muted">Você autoriza no navegador e não precisa de chave.</span></span>
          <button class="pill" onclick={connect}>Conectar</button>
        {/if}
      </div>
    {/if}

    {#if status.speaker === "eleven" || status.ears === "eleven"}
      <div class="row">
        {#if status.key}
          <span class="what">Chave da ElevenLabs guardada</span>
          <button class="pill" disabled={busy} onclick={() => keep("eleven", "")}>Remover</button>
        {:else}
          <input type="password" autocomplete="off" aria-label="Chave da ElevenLabs" placeholder="Chave de API da ElevenLabs" bind:value={keys.eleven} />
          <button class="pill" disabled={busy || !keys.eleven.trim()} onclick={() => keep("eleven", keys.eleven)}>Guardar</button>
        {/if}
      </div>
      {#if (status.key || status.login) && status.speaker === "eleven"}
        <div class="row">
          <span class="what">Voz geral</span>
          <select aria-label="Voz geral" value={status.voice} onchange={(e) => choose("voice", e.currentTarget.value)}>
            {#each voices as v (v.id)}<option value={v.id}>{voiceLabel(v)}</option>{/each}
            {#if status.voice && !voices.some((v) => v.id === status!.voice)}<option value={status.voice}>{status.voice}</option>{/if}
          </select>
          <button class="pill" disabled={busy || !status.voice} onclick={sample}>Ouvir</button>
        </div>
        {@render veronica("veronicaVoice", status.veronicaVoice ?? "", voices)}
      {/if}
      {#if status.login && status.speaker === "eleven"}
        <div class="row">
          <input autocomplete="off" aria-label="ID de outra voz" placeholder="ID de outra voz sua" bind:value={other} />
          <button class="pill" disabled={busy || !other.trim()} onclick={() => choose("voice", other.trim()).then(() => (other = ""))}>Usar</button>
        </div>
      {/if}
    {/if}

    {#if status.ears === "openai"}
      <div class="row">
        {#if status.openaiKey}
          <span class="what">Chave da OpenAI guardada<span class="muted">É a chave da API, cobrada à parte da assinatura do ChatGPT.</span></span>
          <button class="pill" disabled={busy} onclick={() => keep("openai", "")}>Remover</button>
        {:else}
          <input type="password" autocomplete="off" aria-label="Chave da OpenAI" placeholder="Chave de API da OpenAI" bind:value={keys.openai} />
          <button class="pill" disabled={busy || !keys.openai.trim()} onclick={() => keep("openai", keys.openai)}>Guardar</button>
        {/if}
      </div>
    {/if}

    <label class="row">
      <input type="checkbox" bind:checked={interrupt} onchange={() => localStorage.setItem(INTERRUPT, interrupt ? "sim" : "nao")} />
      <span class="what">Cortar o agente falando por cima<span class="muted">Desligue se a voz nas caixas de som se interromper sozinha.</span></span>
    </label>
  </div>
{/if}

{#if removing}
  <Confirm title="Remover a voz local?" text="Os arquivos são apagados. Para usar de novo, é preciso baixar." action="Remover" run={() => void attempt(async () => (await call("call.remove"), await load()))} close={() => (removing = false)} />
{/if}

<style>
  h3 { margin: 0 0 6px; font-size: 14px; }
  p { margin: 0 0 16px; }
  .card { margin-bottom: 24px; padding: 0 18px; border: 1px solid var(--line); border-radius: 14px; }
  .row { display: flex; align-items: center; gap: 16px; padding: 14px 0; }
  .row + .row { border-top: 1px solid var(--line); }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
  input:not([type="checkbox"]) { flex: 1; min-width: 0; }
  select { min-width: 0; max-width: 100%; }
</style>
