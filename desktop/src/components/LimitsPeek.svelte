<!-- The rail's button of the usage: hovering shows what is left of each
     account's limits, clicking goes to the page. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import { logos } from "../lib/logos";
  import { providers } from "../lib/providers";
  import { ago, refreshAccounts, short, untilText, usesCap, windowOf, type Limit, type Usage } from "../lib/usage";
  import RailIcon from "./RailIcon.svelte";

  let { client, current, go }: { client: Client; current: boolean; go: () => void } = $props();

  const FIVE_HOURS = 5 * 3600;
  const WEEK = 7 * 86400;

  let limits = $state.raw<Limit[] | null>(null);
  let failed = $state("");
  let now = $state(Date.now());
  let at = $state<{ left: number; bottom: number } | null>(null);
  let root: HTMLDivElement;
  let closing: ReturnType<typeof setTimeout>;

  async function read() {
    try {
      limits = (await client.call<Usage>("usage.get")).limits;
      failed = "";
    } catch (e) {
      failed = `Não deu para ler os limites: ${(e as Error).message}`;
    }
    now = Date.now();
  }

  // Fixed on the screen: the rail scrolls, and would clip it.
  function show() {
    clearTimeout(closing);
    if (at) return;
    const box = root.getBoundingClientRect();
    at = { left: box.right, bottom: Math.max(8, innerHeight - box.bottom - 4) };
    void read();
    // What is kept shows at once, then what the providers say now.
    refreshAccounts(client).then(read, () => {});
  }

  function hide() {
    clearTimeout(closing);
    at = null;
  }
  // A moment to cross from the button to the panel.
  const leave = () => (closing = setTimeout(hide, 180));
  $effect(() => () => clearTimeout(closing));

  const brand = (kind: Limit["kind"]) => providers.find((p) => p.kind === kind);
  const seen = $derived(Math.max(0, ...(limits ?? []).flatMap((l) => [l.five?.seen ?? 0, l.week?.seen ?? 0])));
</script>

{#snippet meter(account: string, name: string, percent: number, resets: number, span: number)}
  {const left = $derived(Math.max(0, 100 - percent))}
  <div class="window">
    <div class="figures">
      <span>{name}</span>
      <b>{left}% rest.</b>
      <span class="muted">Reinicia {untilText(resets, now)}</span>
    </div>
    <div class="track" role="meter" aria-label="{account}, {name}: restante" aria-valuemin="0" aria-valuemax="100" aria-valuenow={left}>
      <div class={["fill", percent >= 90 ? "danger" : percent >= 70 && "warn"]} style:width="{left}%"></div>
      <!-- Where the time left stands: a bar short of it is being spent too fast. -->
      <i style:left="{Math.min(100, Math.max(0, ((resets - now / 1000) / span) * 100))}%"></i>
    </div>
  </div>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions (the button inside opens it too) -->
<div
  class="peek"
  bind:this={root}
  onpointerenter={show}
  onpointerleave={leave}
  onfocusin={show}
  onfocusout={(e) => !root.contains(e.relatedTarget as Node) && hide()}
  onkeydown={(e) => e.key === "Escape" && hide()}
>
  <button class="rail-button" aria-label="Consumo" aria-current={current ? "page" : undefined} onclick={() => (hide(), go())}>
    <RailIcon name="usage" />
  </button>
  {#if at}
    <div class="drop" style:left="{at.left}px" style:bottom="{at.bottom}px">
      <section class="panel" aria-label="Limites das contas">
        <header>
          <h2>Limites das contas</h2>
          {#if limits}<span class="muted">{limits.length} {limits.length === 1 ? "conta" : "contas"}</span>{/if}
        </header>
        <div class="accounts">
          {#if failed}<p class="error" role="alert">{failed}</p>{/if}
          {#each limits ?? [] as account (account.account)}
            {const provider = $derived(brand(account.kind))}
            <div class="account">
              <div class="who">
                <svg aria-hidden="true" width="17" height="17" viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" style:color={provider?.color}><path d={logos[account.kind]} /></svg>
                <b>{provider?.name ?? "API"}</b>
                <span class="muted">· {account.label}</span>
              </div>
              {#if account.cap && usesCap(account, now)}
                {@render meter(account.label, "Semanal (teto seu)", Math.round((account.cap.used / account.cap.limit) * 100), account.cap.resets, WEEK)}
                <p class="muted">{short(account.cap.used)} de {short(account.cap.limit)} tokens</p>
              {:else}
                {#each [["Sessão de 5 horas", account.five, FIVE_HOURS], ["Semanal", account.week, WEEK]] as const as [name, w, span] (name)}
                  {const shown = $derived(w && windowOf(w, now))}
                  {#if shown}
                    {@render meter(account.label, name, shown.percent, w!.resets, span)}
                  {:else}
                    <div class="figures"><span>{name}</span><span class="muted">{w ? "zerou; sem leitura nova" : "ainda não lido"}</span></div>
                  {/if}
                {/each}
              {/if}
            </div>
          {:else}
            {#if !failed}<p class="muted" role="status">{limits ? "Nenhuma conta ainda." : "Lendo os limites…"}</p>{/if}
          {/each}
        </div>
        <footer>
          <span class="muted">{seen ? ago(seen, now).replace("atualizado", "Sincronizado") : "Sem leitura ainda"}</span>
          <button onclick={() => (hide(), go())}>
            Ver consumo
            <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={icons.forward} /></svg>
          </button>
        </footer>
      </section>
    </div>
  {/if}
</div>

<style>
  .peek { flex: none; }
  .rail-button { width: 34px; height: 34px; border: 0; border-radius: 10px; background: none; color: var(--muted); display: grid; place-items: center; }
  .rail-button:hover, .rail-button[aria-current] { background: var(--on-frame); color: var(--text); }
  .rail-button:focus-visible { outline-offset: -2px; }
  /* The padding keeps the pointer inside on its way across. */
  .drop { position: fixed; z-index: 15; padding-left: 10px; text-align: left; }
  .panel { width: min(440px, calc(100vw - 80px)); max-height: calc(100vh - 64px); display: flex; flex-direction: column; border: 1px solid var(--edge); border-radius: 14px; background: var(--canvas); box-shadow: 0 16px 48px light-dark(#00000026, #000a); animation: fade 120ms ease-out; }
  header, footer { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 16px; }
  header { border-bottom: 1px solid var(--line); }
  footer { border-top: 1px solid var(--line); padding-block: 8px; font-size: 13px; }
  h2 { margin: 0; font-size: 15px; font-weight: 650; }
  header span { font-size: 13px; }
  .accounts { overflow-y: auto; }
  .accounts > p { margin: 0; padding: 14px 16px; }
  .account { display: flex; flex-direction: column; gap: 10px; padding: 12px 16px 14px; }
  .account + .account { border-top: 1px solid var(--line); }
  .account p { margin: 0 0 0 26px; font-size: 12px; }
  .who { display: flex; align-items: center; gap: 9px; min-width: 0; white-space: nowrap; }
  .who svg { flex: none; }
  .who span { overflow: hidden; text-overflow: ellipsis; }
  .window, .account > .figures { margin-left: 26px; }
  .figures { display: flex; align-items: baseline; gap: 8px; white-space: nowrap; font-variant-numeric: tabular-nums; }
  .figures > :first-child { margin-right: auto; }
  .figures .muted { font-size: 13px; }
  .track { position: relative; height: 5px; margin-top: 7px; border-radius: 3px; background: light-dark(#00000018, #ffffff1f); }
  .fill { height: 100%; border-radius: 3px; background: var(--muted); }
  .fill.warn { background: var(--warn); }
  .fill.danger { background: var(--danger); }
  i { position: absolute; top: -2px; width: 2px; height: 9px; margin-left: -1px; border-radius: 1px; background: var(--text); opacity: 0.45; }
  footer button { display: flex; align-items: center; gap: 4px; height: 28px; padding: 0 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  footer button:hover { background: var(--raised); color: var(--text); }
</style>
