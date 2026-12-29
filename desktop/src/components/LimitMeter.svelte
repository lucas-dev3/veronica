<!-- How much of the limit of the account that answers is gone. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { ago, meterOf, refreshLimit, resetText, short, usesCap, windowOf, type Limit } from "../lib/usage";

  let { path, client, busy = false }: { path: string; client: Client; busy?: boolean } = $props();

  let limit = $state.raw<Limit | null>(null);
  let now = $state(Date.now());
  let open = $state(false);
  let millions = $state<number | null>(null);
  let failed = $state("");
  let root = $state<HTMLDivElement>();

  async function read() {
    const at = path;
    const show = (got: Limit | null) => {
      if (at !== path) return;
      limit = got;
      now = Date.now();
    };
    // The conversation goes on without the meter.
    await refreshLimit(client, at, show).catch(() => show(null));
  }
  // Again when a turn starts or ends, and while one goes on.
  $effect(() => {
    void path;
    void busy;
    void read();
    const tick = setInterval(read, 10_000);
    return () => clearInterval(tick);
  });

  const manual = $derived(!!limit && usesCap(limit, now));
  const meter = $derived(limit && meterOf(limit, now));
  const rows = $derived(limit ? ([["5 horas", limit.five], ["Semana", limit.week]] as const).flatMap(([name, w]) => (w ? [{ name, shown: windowOf(w, now), resets: w.resets }] : [])) : []);
  const seen = $derived(Math.max(0, limit?.five?.seen ?? 0, limit?.week?.seen ?? 0));

  function show() {
    if (open) return;
    open = true;
    failed = "";
    millions = limit?.cap ? limit.cap.limit / 1_000_000 : null;
    void read();
  }
  // What is being typed is not lost by the pointer leaving.
  const leave = () => !root?.querySelector("input:focus") && (open = false);

  async function save(tokens: number) {
    failed = "";
    try {
      await client.call("account.limit", { id: limit!.account, tokens });
      if (!tokens) millions = null;
      await read();
    } catch (e) {
      failed = (e as Error).message;
    }
  }
</script>

<svelte:window onpointerdown={(e) => open && !root?.contains(e.target as Node) && (open = false)} />

{#if limit}
  <!-- svelte-ignore a11y_no_static_element_interactions (the button inside opens it too) -->
  <div class="meter" bind:this={root} onpointerenter={show} onpointerleave={leave} onkeydown={(e) => e.key === "Escape" && (open = false)}>
    <button type="button" class="chip" aria-expanded={open} aria-label={meter ? `Limite da conta: ${meter.percent}% usado` : "Limite da conta"} onclick={show} onfocus={show}>
      {#if meter}
        <span class="track"><span class={["fill", meter.level]} style:width="{Math.min(100, meter.percent)}%"></span></span>
        <span>{meter.percent}%</span>
      {:else}
        <span class="track"></span><span>{manual ? "Definir limite" : "Limite"}</span>
      {/if}
    </button>
    {#if open}
      <div class="drop">
        <div class="menu">
          <b>{limit.label}</b>
          {#each rows as row (row.name)}
            <div class="row">
              <span>{row.name}</span>
              {#if row.shown}
                <span class="track wide"><span class={["fill", row.shown.level]} style:width="{Math.min(100, row.shown.percent)}%"></span></span>
                <span class="figure">{row.shown.percent}%</span>
                <span class="muted when">{resetText(row.resets, now)}</span>
              {:else}
                <span class="muted when">zerou; aguardando nova leitura</span>
              {/if}
            </div>
          {/each}
          {#if manual && limit.cap}
            <div class="row">
              <span>Semana</span>
              <span class="track wide"><span class={["fill", meter?.level]} style:width="{Math.min(100, meter?.percent ?? 0)}%"></span></span>
              <span class="figure">{meter?.percent ?? 0}%</span>
              <span class="muted when">{short(limit.cap.used)} de {short(limit.cap.limit)} · {resetText(limit.cap.resets, now)}</span>
            </div>
            <p class="muted">Estimativa: conta os tokens gastos pela Veronica contra o teto que você informou.</p>
          {/if}
          {#if manual}
            <form onsubmit={(e) => (e.preventDefault(), save(Math.round((millions ?? 0) * 1_000_000)))}>
              <label>Teto por semana, em milhões de tokens
                <input class="field" type="number" min="0.001" step="any" required bind:value={millions} />
              </label>
              <button class="pill">Salvar</button>
              {#if limit.cap}<button type="button" class="pill" onclick={() => save(0)}>Tirar</button>{/if}
            </form>
          {:else if seen}
            <p class="muted">{ago(seen, now)}</p>
          {:else}
            <p class="muted">Ainda sem leitura do limite.</p>
          {/if}
          {#if failed}<p class="error" role="alert">{failed}</p>{/if}
        </div>
      </div>
    {/if}
  </div>
{/if}

<style>
  .meter { position: relative; }
  .chip { display: flex; align-items: center; gap: 7px; height: 30px; padding: 0 9px; border: 0; border-radius: 8px; background: none; color: var(--muted); white-space: nowrap; }
  .chip:hover, .chip[aria-expanded="true"] { background: var(--active); color: var(--text); }
  .track { display: block; width: 56px; height: 6px; border-radius: 3px; overflow: hidden; background: light-dark(#00000018, #ffffff1f); }
  .track.wide { width: auto; }
  .fill { display: block; height: 100%; background: var(--ok); }
  .fill.warn { background: var(--warn, #e0a33a); }
  .fill.danger { background: var(--danger, #e5534b); }
  /* The padding keeps the pointer inside on its way up. */
  .drop { position: absolute; z-index: 5; right: 0; bottom: 100%; padding-bottom: 6px; }
  .menu { width: 300px; display: flex; flex-direction: column; gap: 8px; padding: 12px; border: 1px solid var(--edge); border-radius: 14px; background: var(--raised); box-shadow: 0 12px 32px light-dark(#00000026, #0009); animation: fade 120ms ease-out; }
  .row { display: grid; grid-template-columns: 56px 1fr 40px; align-items: center; gap: 2px 8px; }
  .figure { text-align: right; }
  .when { grid-column: 2 / -1; font-size: 12px; }
  p { margin: 0; font-size: 12px; }
  form { display: flex; flex-wrap: wrap; align-items: end; gap: 6px; }
  label { flex-basis: 100%; display: flex; flex-direction: column; gap: 4px; font-size: 12px; }
</style>
