<!-- The call, as a phone shows one: a screen over the chat area (the list, the
     tabs and the status stay in sight), or a small bar while the rest of the
     app is used. "screen" is mounted inside the chat area, "bar" over the app;
     with another screen in front of the chat (`away`) the bar stands for both. -->
<script lang="ts">
  import { cut, hang, hide, mute, phone } from "../lib/phone.svelte";
  import Avatar from "./Avatar.svelte";
  import type { Agent } from "../lib/protocol";

  let { agent, place, away = false }: { agent?: Agent; place: "screen" | "bar"; away?: boolean } = $props();

  const view = $derived(phone.view);
  const said = { ringing: "Chamando…", listening: "Ouvindo", thinking: "Pensando…", speaking: "Falando", waiting: "Esperando você na tela", ended: "Ligação encerrada" };
  const time = $derived(view ? `${String(Math.floor(view.seconds / 60)).padStart(2, "0")}:${String(view.seconds % 60).padStart(2, "0")}` : "");
  /** How tall each bar of the wave is, from how loud it is. */
  const wave = $derived(view?.phase === "speaking" ? 0.7 : Math.min(1, Math.sqrt(view?.level ?? 0) * 2.6));
  // One that needs the screen gets out of its way.
  $effect(() => {
    if (view?.phase === "waiting") phone.minimized = true;
  });
</script>

{#if view}
  {#if place === "bar" && (away || (phone.minimized && view.phase !== "ended"))}
    <div class="bar" role="region" aria-label="Ligação">
      <button type="button" class="open" onclick={() => (phone.minimized = false)}>
        <b>{phone.name}</b> <span class="muted">{#if view.phase === "ended"}{said.ended}{:else}{view.phase === "ringing" ? said.ringing : time} · {view.muted ? "Mudo" : said[view.phase]}{/if}</span>
      </button>
      {#if view.phase === "ended"}
        <button type="button" class="pill" onclick={hide}>Fechar</button>
      {:else}
        <button type="button" class="pill" aria-pressed={view.muted} onclick={mute}>Mudo</button>
        <button type="button" class="pill off" onclick={() => hang()}>Desligar</button>
      {/if}
    </div>
  {:else if place === "screen" && !away && !(phone.minimized && view.phase !== "ended")}
    <div class="screen" role="dialog" aria-label="Ligação com {phone.name}">
      {#if view.phase !== "ended"}
        <button type="button" class="pill small" onclick={() => (phone.minimized = true)}>Minimizar</button>
      {/if}
      <div class={["face", view.phase]}>
        <Avatar path={phone.path} name={phone.name} avatar={agent?.avatar} avatarColor={agent?.avatarCor} size={128} dot={false} />
      </div>
      <h2>{phone.name}</h2>
      <p class="muted" role="status">{view.phase === "ringing" || view.phase === "ended" ? said[view.phase] : `${time} · ${view.muted ? "Mudo" : said[view.phase]}`}</p>
      <div class="wave" aria-hidden="true">
        {#each [0.5, 0.8, 1, 0.7, 0.9, 0.6, 0.4] as part, i (i)}<i style:transform="scaleY({0.1 + 0.9 * wave * part})"></i>{/each}
      </div>
      {#if view.error}<p class="error" role="alert">{view.error}</p>{/if}
      <div class="keys">
        {#if view.phase === "ended"}
          <button type="button" class="pill" onclick={hide}>Fechar</button>
        {:else}
          <button type="button" class="pill" aria-pressed={view.muted} onclick={mute}>{view.muted ? "Voltar a ouvir" : "Mudo"}</button>
          {#if view.phase === "speaking"}<button type="button" class="pill" onclick={cut}>Cortar</button>{/if}
          <button type="button" class="pill off" onclick={() => hang()}>Desligar</button>
        {/if}
      </div>
    </div>
  {/if}
{/if}

<style>
  .screen { position: absolute; inset: 0; z-index: 6; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 14px; background: var(--canvas); }
  .small { position: absolute; top: 16px; right: 24px; }
  h2 { margin: 6px 0 0; font-size: 26px; }
  p { margin: 0; max-width: 420px; text-align: center; font-variant-numeric: tabular-nums; }
  .face { border-radius: 50%; padding: 6px; border: 2px solid transparent; }
  .face.speaking { border-color: var(--accent); }
  .face.ringing { animation: ring 1s ease-in-out infinite; border-color: var(--line); }
  @keyframes ring { 50% { transform: scale(1.06); border-color: var(--accent); } }
  .wave { height: 48px; display: flex; align-items: center; gap: 5px; }
  .wave i { width: 5px; height: 100%; border-radius: 3px; background: var(--accent); transition: transform 90ms linear; }
  .keys { display: flex; gap: 12px; margin-top: 18px; }
  .off { background: #c6362f; border-color: #c6362f; color: #fff; }
  .bar { position: fixed; z-index: 60; right: 20px; bottom: 44px; display: flex; align-items: center; gap: 10px; padding: 8px 10px; border: 1px solid var(--accent); border-radius: 14px; background: var(--canvas); box-shadow: 0 8px 30px rgb(0 0 0 / 0.35); }
  .open { border: 0; background: none; color: var(--text); font-variant-numeric: tabular-nums; }
  @media (prefers-reduced-motion: reduce) { .face.ringing { animation: none; } .wave i { transition: none; } }
</style>
