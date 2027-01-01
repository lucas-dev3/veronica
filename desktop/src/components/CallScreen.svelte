<!-- The call, as a phone shows one: a screen over the chat area (the list, the
     tabs and the status stay in sight), or a small bar while the rest of the
     app is used. "screen" is mounted inside the chat area, "bar" over the app;
     with another screen in front of the chat (`away`) the bar stands for both.
     A group is the same stage with one face for each member. -->
<script lang="ts">
  import { cut, hang, hide, mute, phone } from "../lib/phone.svelte";
  import { displayName, lastName } from "../lib/view";
  import Avatar from "./Avatar.svelte";
  import type { Agent, Channel } from "../lib/protocol";

  let { agents, channel, place, away = false }: { agents: Agent[]; channel?: Channel; place: "screen" | "bar"; away?: boolean } = $props();

  const view = $derived(phone.view);
  const said = { ringing: "Chamando…", listening: "Ouvindo", thinking: "Pensando…", speaking: "Falando", waiting: "Esperando você na tela", ended: "Ligação encerrada" };
  const time = $derived(view ? `${String(Math.floor(view.seconds / 60)).padStart(2, "0")}:${String(view.seconds % 60).padStart(2, "0")}` : "");
  /** How tall each bar of the wave is, from how loud it is. */
  const wave = $derived(view?.phase === "speaking" ? 0.7 : Math.min(1, Math.sqrt(view?.level ?? 0) * 2.6));

  const group = $derived(!!phone.room);
  const faces = $derived(group ? (channel?.members ?? []) : [phone.path]);
  /** The more there are, the smaller each one. */
  const size = $derived(!group ? 144 : faces.length <= 4 ? 112 : faces.length <= 9 ? 88 : 68);
  const known = $derived(new Map(agents.map((a) => [a.path, a])));
  const called = (path: string) => (group ? displayName(lastName(path)) : phone.name);
  const speaking = (path: string) => (group ? view?.who === path && (view.phase === "speaking" || view.phase === "waiting") : view?.phase === "speaking");
  const waits = $derived(Object.keys(view?.members ?? {}).find((m) => view!.members[m] === "waiting"));

  /** How one of a group is, in words: the ring alone would say nothing to many. */
  function doing(path: string) {
    if (!view || view.phase === "ringing" || view.phase === "ended") return "";
    if (view.members[path] === "waiting") return "espera você";
    if (speaking(path)) return "falando";
    return view.members[path] === "working" ? "pensando" : "ouvindo";
  }

  /** What is going on in the call, in one line. */
  const now = $derived.by(() => {
    if (!view) return "";
    if (view.phase === "ringing" || view.phase === "ended") return said[view.phase];
    if (group && view.phase === "waiting" && waits) return `${called(waits)} espera você na tela`;
    if (view.muted) return "Mudo";
    if (group && view.phase === "speaking" && view.who) return `${called(view.who)} está falando`;
    return said[view.phase];
  });
  /** The engine names a member by its path; here it goes by its name. */
  const notice = $derived.by(() => {
    const told = view?.notice ?? "";
    const path = faces.find((p) => told.startsWith(`${p}: `));
    return path ? called(path) + told.slice(path.length) : told;
  });

  // One that needs the screen gets out of its way.
  $effect(() => {
    if (view?.phase === "waiting") phone.minimized = true;
  });

  // With many, whoever speaks may be out of sight.
  let stage = $state<HTMLElement>();
  $effect(() => {
    const who = view?.who;
    if (who) stage?.querySelector(`[data-path="${CSS.escape(who)}"]`)?.scrollIntoView({ block: "nearest" });
  });
</script>

{#if view}
  {#if place === "bar" && (away || (phone.minimized && view.phase !== "ended"))}
    <div class="bar" role="region" aria-label="Ligação">
      <button type="button" class="open" onclick={() => (phone.minimized = false)}>
        <b>{phone.name}</b>
        <span class="muted">{view.phase === "ringing" || view.phase === "ended" ? now : `${time} · ${now}`}</span>
      </button>
      {#if view.phase === "ended"}
        <button type="button" class="pill" onclick={hide}>Fechar</button>
      {:else}
        <button type="button" class="pill mute" aria-pressed={view.muted} onclick={mute}>Mudo</button>
        <button type="button" class="pill off" onclick={() => hang()}>Desligar</button>
      {/if}
    </div>
  {:else if place === "screen" && !away && !(phone.minimized && view.phase !== "ended")}
    <div class="screen" role="dialog" aria-label="Ligação com {phone.name}">
      <header>
        {#if view.phase !== "ended"}
          <button type="button" class="pill small" onclick={() => (phone.minimized = true)}>Minimizar</button>
        {/if}
        <h2>{phone.name}</h2>
        <p class="muted time">{view.phase === "ringing" || view.phase === "ended" ? "\u00a0" : time}</p>
      </header>
      <div class="stage" bind:this={stage}>
        <ul class={{ faces: true, group }} style:--face="{size}px">
          {#each faces as path (path)}
            <li data-path={path} class={{ speaking: speaking(path), waiting: view.members[path] === "waiting", ringing: !group && view.phase === "ringing" }}>
              <span class="face"><Avatar {path} name={called(path)} avatar={known.get(path)?.avatar} avatarColor={known.get(path)?.avatarCor} {size} dot={false} /></span>
              {#if group}
                <span class="name">{called(path)}</span>
                <span class="doing">{doing(path)}</span>
              {/if}
            </li>
          {/each}
        </ul>
      </div>
      <footer>
        <div class="wave" aria-hidden="true">
          {#each [0.5, 0.8, 1, 0.7, 0.9, 0.6, 0.4] as part, i (i)}<i style:transform="scaleY({0.1 + 0.9 * wave * part})"></i>{/each}
        </div>
        <p class="now" role="status">{now}</p>
        {#if notice}<p class="notice muted" role="status">{notice}</p>{/if}
        {#if view.error}<p class="notice error" role="alert">{view.error}</p>{/if}
        <div class="keys">
          {#if view.phase === "ended"}
            <button type="button" class="pill" onclick={hide}>Fechar</button>
          {:else}
            <button type="button" class="pill mute" aria-pressed={view.muted} onclick={mute}>{view.muted ? "Voltar a ouvir" : "Mudo"}</button>
            {#if view.phase === "speaking"}<button type="button" class="pill" onclick={cut}>Cortar</button>{/if}
            <button type="button" class="pill off" onclick={() => hang()}>Desligar</button>
          {/if}
        </div>
      </footer>
    </div>
  {/if}
{/if}

<style>
  .screen { position: absolute; inset: 0; z-index: 6; display: flex; flex-direction: column; background: var(--canvas); text-align: center; }
  header { flex: none; padding: 20px 120px 0; }
  .small { position: absolute; top: 16px; right: 24px; }
  h2 { margin: 0; font-size: 24px; font-weight: 650; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  p { margin: 0; }
  .time { font-variant-numeric: tabular-nums; }
  /* The faces scroll; what ends the call never leaves. */
  .stage { flex: 1; min-height: 0; overflow-y: auto; display: flex; padding: 12px 16px; }
  .faces { display: flex; flex-wrap: wrap; justify-content: center; align-items: flex-start; gap: 14px 8px; width: 100%; max-width: 760px; margin: auto; padding: 0; list-style: none; }
  li { display: flex; flex-direction: column; align-items: center; min-width: 0; }
  .group li { width: calc(var(--face) + 28px); }
  /* The one change that moves: who speaks comes forward. */
  .face { display: grid; padding: 4px; border: 2px solid transparent; border-radius: 50%; transition: transform 240ms cubic-bezier(0.22, 1, 0.36, 1), border-color 160ms; }
  .group .face { transform: scale(0.82); }
  .group .speaking .face { transform: scale(1); }
  .speaking .face { border-color: var(--accent); }
  .waiting .face { border-color: var(--warn); }
  .name { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; font-weight: 600; }
  .doing { min-height: 18px; font-size: 12px; color: var(--muted); }
  .speaking .doing { color: var(--accent); font-weight: 600; }
  .waiting .doing { color: var(--warn); font-weight: 600; }
  .ringing .face { border-color: var(--line); animation: ring 1s ease-in-out infinite; }
  @keyframes ring { 50% { transform: scale(1.06); border-color: var(--accent); } }
  footer { flex: none; display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 8px 16px 28px; }
  .wave { height: 32px; display: flex; align-items: center; gap: 5px; }
  .wave i { width: 5px; height: 100%; border-radius: 3px; background: var(--accent); transition: transform 90ms linear; }
  .now { font-weight: 600; }
  .notice { max-width: 420px; max-height: 63px; overflow-y: auto; font-size: 13px; overflow-wrap: anywhere; }
  .keys { display: flex; flex-wrap: wrap; justify-content: center; gap: 12px; margin-top: 10px; }
  .keys .pill { min-height: 40px; min-width: 104px; border-radius: 20px; }
  .mute[aria-pressed="true"] { background: var(--active); }
  .pill.off { background: var(--danger); border-color: var(--danger); color: var(--canvas); font-weight: 600; }
  .pill.off:hover { background: color-mix(in srgb, var(--danger) 85%, var(--text)); }
  /* In the strip of the status, at the foot: nothing of the app is under it. */
  .bar { position: fixed; z-index: 60; left: 50%; bottom: 2px; transform: translateX(-50%); max-width: calc(100% - 32px); display: flex; align-items: center; gap: 6px; padding: 1px 2px 1px 8px; border: 1px solid var(--accent); border-radius: 18px; background: var(--canvas); white-space: nowrap; font-size: 13px; }
  .bar .pill { flex: none; min-height: 28px; }
  .open { min-width: 0; overflow: hidden; text-overflow: ellipsis; border: 0; background: none; color: var(--text); font-variant-numeric: tabular-nums; }
  @media (prefers-reduced-motion: reduce) { .face, .wave i { transition: none; } .ringing .face { animation: none; } }
</style>
