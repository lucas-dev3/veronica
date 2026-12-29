<!-- What was spent: the limits of the Claude accounts and the tokens. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import type { Agent } from "../lib/protocol";
  import Avatar from "./Avatar.svelte";
  import { ago, ceiling, dayLabel, meterOf, modelLabel, paceOf, refreshAccounts, resetText, short, usd, usesCap, when, windowOf, type Spent, type Usage, type Window } from "../lib/usage";
  import { displayName } from "../lib/view";

  let { client, agents }: { client: Client; agents: Agent[] } = $props();

  let usage = $state.raw<Usage | null>(null);
  let failed = $state("");
  let weekly = $state(false);
  let inTokens = $state(false);
  let now = $state(Date.now());

  async function read() {
    try {
      usage = await client.call<Usage>("usage.get");
      failed = "";
    } catch (e) {
      failed = `Não deu para ler o consumo: ${(e as Error).message}`;
    }
    now = Date.now();
  }
  // Turns go on while the screen is open.
  $effect(() => {
    void read();
    refreshAccounts(client).then(read, () => {});
    const tick = setInterval(read, 10_000);
    return () => clearInterval(tick);
  });

  const bars = $derived((weekly ? usage?.weeks : usage?.days) ?? []);
  const tokens = (s: Spent) => s.input + s.output;
  const of = (s: Spent) => (inTokens ? tokens(s) : (s.cost ?? 0));
  const figure = (n: number) => (inTokens ? short(n) : usd(n));
  const top = $derived(ceiling(Math.max(0, ...bars.map(of))));
  const period = $derived(bars.reduce((n, b) => n + of(b), 0));
  const unpriced = $derived(bars.some((b) => b.partial));
  const models = $derived(usage?.models ?? []);
  // The models are told apart by their place, the dearest first.
  const tone = (model: string) => Math.min(3, models.findIndex((m) => m.model === model) + 1 || 4) - 1;
  const parts = (b: { models: Record<string, number> }) => Object.entries(b.models).sort((a, b) => tone(b[0]) - tone(a[0]));
  const legend = $derived([
    ...models.slice(0, 3).filter((m) => m.cost !== null).map((m) => ({ tone: tone(m.model), name: modelLabel(m.model) })),
    ...(bars.some((b) => Object.keys(b.models).some((m) => tone(m) === 3)) ? [{ tone: 3, name: "Outros" }] : []),
  ]);
  // Without any price, the models are compared by tokens.
  const priced = $derived(models.reduce((n, m) => n + (m.cost ?? 0), 0));
  const weight = (s: Spent) => (priced ? (s.cost ?? 0) : tokens(s));
  const weighed = $derived(models.reduce((n, m) => n + weight(m), 0));
  const most = $derived(Math.max(0, ...(usage?.agents ?? []).map(weight)));
  const share = (n: number, of: number) => (of ? (n / of) * 100 : 0);
  const percent = (n: number) => {
    if (!n) return "";
    const p = Math.round(share(n, weighed));
    return p ? `${p}%` : "<1%";
  };
  const nameOf = (path: string) => displayName(agentAt(path)?.name ?? path.slice(path.lastIndexOf("/") + 1));
  const agentAt = (path: string) => agents.find((a) => a.path === path);
  const spaceOf = (path: string) => path.split("/").slice(0, -1).join("/");
  const newest = (...windows: (Window | null)[]) => Math.max(0, ...windows.map((w) => w?.seen ?? 0));
</script>

<div class="usage">
  <div class="chat-head"><b>Consumo</b></div>
  <div class="scroll">
    <div class="column">
      {#if failed}<p class="error" role="alert">{failed}</p>{/if}
      {#if usage}
        {#each usage.limits as account (account.account)}
          <section aria-label="Limites de {account.label}">
            <header class="over">
              <h2>{account.label}</h2>
              {#if account.cap && usesCap(account, now)}<span class="muted">teto informado por você</span>{/if}
              {#if newest(account.five, account.week)}<span class="muted">{ago(newest(account.five, account.week), now)}</span>{/if}
            </header>
            <div class="card limits">
              {#if account.cap && usesCap(account, now)}
                {const cap = $derived(account.cap)}
                {const shown = $derived(meterOf(account, now))}
                <div class="limit">
                  <span class="name">Tokens da semana</span>
                  <div class="figures">
                    <span><b>{shown?.percent ?? 0}%</b> <span class="muted">usado</span></span>
                    <span class="muted">{short(cap.used)} de {short(cap.limit)} · {resetText(cap.resets, now)}</span>
                  </div>
                </div>
              {:else}
              {#each [["Limite de 5 horas", account.five, false], ["Limite da semana", account.week, true]] as const as [label, w, weekWindow] (label)}
                {const shown = $derived(w && windowOf(w, now))}
                {const pace = $derived(w && weekWindow ? paceOf(w, now) : null)}
                <div class="limit">
                  <span class="name">{label}</span>
                  <div class="figures">
                    {#if shown}
                      <span><b>{shown.percent}%</b> <span class="muted">usado</span></span>
                      <span class="muted">{resetText(w!.resets, now)}</span>
                    {:else}
                      <span class="muted">{w ? "zerou; sem leitura nova" : "ainda não lido"}</span>
                    {/if}
                  </div>
                  <div class="track" role="meter" aria-label="{account.label}, {label}" aria-valuemin="0" aria-valuemax="100" aria-valuenow={shown?.percent ?? 0}>
                    {#if shown}<div class={["fill", shown.level]} style:width="{Math.min(100, shown.percent)}%"></div>{/if}
                  </div>
                  {#if pace}
                    <p class={["pace", "out" in pace ? "short" : "muted"]}>
                      {"out" in pace ? `Nesse ritmo, o limite acaba ${when(pace.out, now)}` : `Nesse ritmo, chega a ${pace.percent}% até zerar`}
                    </p>
                  {/if}
                </div>
              {/each}
              {/if}
            </div>
          </section>
        {/each}

        <div class="pair">
          <section class="card panel">
            <header>
              <div>
                <h2>{inTokens ? "Tokens" : "Custo"} por {weekly ? "semana" : "dia"}</h2>
                <span class="muted">{figure(period)} em {bars.length} {weekly ? "semanas" : "dias"}{!inTokens && unpriced ? ", sem contar o que não tem preço" : ""}</span>
              </div>
              <div class="switches">
              <div class="switch" role="group" aria-label="Medida">
                <button type="button" aria-pressed={!inTokens} onclick={() => (inTokens = false)}>US$</button>
                <button type="button" aria-pressed={inTokens} onclick={() => (inTokens = true)}>Tokens</button>
              </div>
              <div class="switch" role="group" aria-label="Agrupar por">
                <button type="button" aria-pressed={!weekly} onclick={() => (weekly = false)}>Dia</button>
                <button type="button" aria-pressed={weekly} onclick={() => (weekly = true)}>Semana</button>
              </div>
              </div>
            </header>
            <div class="inner">
              <div class="plot">
                <div class="axis muted" aria-hidden="true">
                  {#if top}<span>{inTokens ? short(top) : `US$ ${top.toLocaleString("pt-BR")}`}</span><span>{inTokens ? short(top / 2) : `US$ ${(top / 2).toLocaleString("pt-BR")}`}</span>{/if}<span class="zero">0</span>
                </div>
                <ol class="chart">
                  {#each bars as b, i (b.date)}
                    {const said = $derived(`${weekly ? "Semana de " : ""}${dayLabel(b.date)}: ${b.cost === null && !tokens(b) ? usd(0) : usd(b.cost)}, ${short(b.input)} de entrada, ${short(b.output)} de saída${parts(b).map(([m, c]) => `\n${modelLabel(m)}: ${usd(c)}`).join("")}`)}
                    <li class={[i === bars.length - 1 && "current"]} title={said} aria-label={said}>
                      <div class="slot">
                        {#if of(b)}
                          <div class="bar" style:height="{share(of(b), top)}%">
                            {#if inTokens}
                              <div class="out" style:flex-grow={share(b.output, tokens(b))}></div>
                              <div class="tone-0" style:flex-grow={share(b.input, tokens(b))}></div>
                            {:else}
                              {#each parts(b) as [model, cost] (model)}<div class="tone-{tone(model)}" style:flex-grow={share(cost, of(b))}></div>{/each}
                            {/if}
                          </div>
                        {/if}
                      </div>
                      <span>{dayLabel(b.date).slice(0, weekly ? 5 : 2)}</span>
                    </li>
                  {/each}
                </ol>
              </div>
              <div class="legend muted">
                {#if inTokens}
                  <span><i class="tone-0"></i>Entrada</span><span><i class="out"></i>Saída</span>
                {:else}
                  {#each legend as l (l.name)}<span><i class="tone-{l.tone}"></i>{l.name}</span>{/each}
                {/if}
              </div>
            </div>
          </section>

          <section class="card panel">
            <header>
              <div><h2>Por modelo</h2><span class="muted">últimos 7 dias</span></div>
              {#if priced}<b>{usd(priced)}</b>{/if}
            </header>
            <div class="inner">
              {#if models.length}
                <div class="split" aria-hidden="true">
                  {#each models.filter(weight) as m (m.model)}<div class="tone-{tone(m.model)}" style:flex-grow={share(weight(m), weighed)}></div>{/each}
                </div>
                <ul>
                  {#each models as m (m.model)}
                    <li>
                      <i class="tone-{tone(m.model)}"></i><span title={m.model}>{modelLabel(m.model)}</span><b>{usd(m.cost)}</b><span class="muted">{percent(weight(m))}</span>
                      <small class="muted">{short(m.input)} entrada · {short(m.output)} saída · {short(m.cache)} do cache</small>
                    </li>
                  {/each}
                </ul>
                <p class="note muted">Dólar pelo preço de API que o provedor informa. Numa assinatura, não é cobrança.</p>
              {:else}
                <p class="muted">Sem gasto nos últimos 7 dias.</p>
              {/if}
            </div>
          </section>
        </div>

        <section class="card panel">
          <header>
            <div><h2>Por agente</h2><span class="muted">últimos 7 dias</span></div>
          </header>
          <div class="inner flush">
            {#if usage.agents.length}
              <table>
                <thead><tr><th>Agente</th><th class="detail">Entrada</th><th class="detail">Saída</th><th class="total">Custo</th></tr></thead>
                <tbody>
                  {#each usage.agents as a (a.path)}
                    {const agent = $derived(agentAt(a.path))}
                    <tr>
                      <td title={a.path}>
                        <div class="who">
                          <Avatar path={a.path} name={nameOf(a.path)} size={30} avatar={agent?.avatar} avatarColor={agent?.avatarCor} />
                          <div>
                            <span>{nameOf(a.path)}</span>
                            {#if spaceOf(a.path)}<span class="muted">{displayName(spaceOf(a.path))}</span>{/if}
                          </div>
                        </div>
                      </td>
                      <td class="detail">{short(a.input)}</td>
                      <td class="detail">{short(a.output)}</td>
                      <td class="total">
                        <div>
                          <span class="track" aria-hidden="true"><span class="fill" style:width="{share(weight(a), most)}%"></span></span>
                          <span title={a.partial ? "Parte sem preço informado" : undefined}>{usd(a.cost)}{a.partial && a.cost !== null ? " +" : ""}</span>
                        </div>
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            {:else}
              <p class="muted">Nada gasto ainda. A contagem começa na primeira resposta.</p>
            {/if}
          </div>
        </section>
      {:else if !failed}
        <div class="card skeleton" style:height="108px"></div>
        <div class="card skeleton" style:height="260px"></div>
        <span class="sr" role="status">Lendo o consumo…</span>
      {/if}
    </div>
  </div>
</div>

<style>
  .usage { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .scroll { flex: 1; min-height: 0; overflow-y: auto; }
  .column { container-type: inline-size; max-width: 1040px; margin: 0 auto; padding: 20px 24px 40px; display: flex; flex-direction: column; gap: 16px; font-variant-numeric: tabular-nums; }
  h2 { margin: 0; font-size: 14px; font-weight: 600; }
  p { margin: 0; }
  header { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
  header.over { justify-content: flex-start; align-items: baseline; margin-bottom: 8px; }
  header.over .muted { font-size: 12px; }

  /* A panel is a head on a quieter ground and what it shows set inside it. */
  .card { border: 1px solid var(--line); border-radius: 14px; background: color-mix(in srgb, var(--raised) 55%, var(--canvas)); }
  .panel { display: flex; flex-direction: column; min-width: 0; }
  .panel > header { padding: 12px 14px; }
  .panel > header .muted { display: block; font-size: 12px; }
  .inner { flex: 1; margin: 0 -1px -1px; padding: 16px; border: 1px solid var(--line); border-radius: 14px; background: var(--canvas); }
  .inner.flush { padding: 0 16px; }
  .inner.flush > p { padding: 16px 0; }

  .limits { display: grid; grid-template-columns: 1fr 1fr; }
  .limit { display: flex; flex-direction: column; gap: 8px; padding: 14px 16px; }
  .limit + .limit { border-left: 1px solid var(--line); }
  .limit:only-child { grid-column: 1 / -1; }
  .name { font-weight: 500; }
  .figures { display: flex; align-items: baseline; justify-content: space-between; flex-wrap: wrap; gap: 0 12px; min-height: 30px; font-size: 13px; }
  .figures b { font-size: 20px; font-weight: 650; }
  .pace { font-size: 12px; }
  .pace.short { color: var(--warn); }
  .track { display: block; height: 6px; border-radius: 3px; background: var(--active); overflow: hidden; }
  .fill { display: block; height: 100%; border-radius: 3px; background: var(--accent); }
  .fill.warn { background: var(--warn); }
  .fill.danger { background: var(--danger); }

  .pair { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 1fr); gap: 16px; }
  .switches { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
  .switch { display: flex; padding: 2px; gap: 2px; border: 1px solid var(--line); border-radius: 10px; background: var(--canvas); }
  .switch button { min-height: 26px; padding: 0 10px; border: 0; border-radius: 7px; background: none; color: var(--muted); font-size: 13px; }
  .switch button:hover { color: var(--text); }
  .switch [aria-pressed="true"] { background: var(--active); color: var(--text); }

  .plot { display: flex; gap: 10px; }
  .axis { position: relative; width: 44px; white-space: nowrap; height: 148px; font-size: 11px; text-align: right; }
  .axis span { position: absolute; right: 0; top: -8px; }
  .axis span:nth-child(2):not(.zero) { top: 66px; }
  .axis .zero { top: 140px; }
  .chart { flex: 1; min-width: 0; list-style: none; margin: 0; padding: 0; display: flex; background: linear-gradient(var(--line) 1px, transparent 1px) 0 0 / 100% 74px no-repeat, linear-gradient(var(--line) 1px, transparent 1px) 0 74px / 100% 1px no-repeat; }
  .chart li { flex: 1; min-width: 0; text-align: center; font-size: 11px; color: var(--muted); }
  .chart li.current { color: var(--text); font-weight: 650; }
  .slot { height: 148px; margin-bottom: 4px; display: flex; align-items: flex-end; justify-content: center; border-bottom: 1px solid var(--line); border-radius: 6px 6px 0 0; }
  .chart li:hover .slot { background: var(--raised); }
  .bar { width: min(18px, 70%); min-height: 3px; display: flex; flex-direction: column; border-radius: 5px 5px 0 0; overflow: hidden; }
  .bar div { flex-basis: 0; }
  .out { background: color-mix(in srgb, var(--accent) 40%, var(--canvas)); }
  .legend { min-height: 18px; flex-wrap: wrap; display: flex; justify-content: flex-end; gap: 14px; margin-top: 10px; font-size: 12px; }
  i { display: inline-block; flex: none; width: 9px; height: 9px; border-radius: 3px; }
  .legend i { margin-right: 6px; }

  .split { display: flex; gap: 3px; height: 10px; margin-bottom: 14px; }
  .split div { min-width: 4px; border-radius: 4px; }
  .tone-0 { background: var(--accent); }
  .tone-1 { background: color-mix(in srgb, var(--accent) 55%, var(--canvas)); }
  .tone-2 { background: color-mix(in srgb, var(--accent) 30%, var(--canvas)); }
  .tone-3 { background: var(--active); }
  ul { list-style: none; margin: 0; padding: 0; }
  ul li { display: grid; grid-template-columns: 9px minmax(0, 1fr) auto 34px; align-items: center; column-gap: 8px; padding: 5px 0; }
  ul li small { grid-column: 2 / -1; font-size: 12px; text-align: left; }
  .note { margin-top: 10px; font-size: 12px; }
  ul li > span:first-of-type { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  ul li b { font-weight: 600; }
  ul li .muted { text-align: right; font-size: 12px; }

  table { width: 100%; border-collapse: collapse; }
  th { font-size: 12px; font-weight: 500; color: var(--muted); }
  th, td { padding: 9px 0 9px 16px; text-align: right; border-bottom: 1px solid var(--line); }
  th:first-child, td:first-child { width: 100%; max-width: 0; padding-left: 0; text-align: left; }
  tbody tr:last-child td { border-bottom: 0; }
  .detail { min-width: 84px; white-space: nowrap; }
  th.total { padding-left: 32px; text-align: left; }
  .who { display: flex; align-items: center; gap: 10px; min-width: 0; }
  .who > div { min-width: 0; line-height: 1.3; }
  .who span { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .who span.muted { font-size: 12px; }
  .total { padding-left: 32px; }
  .total div { display: flex; align-items: center; gap: 10px; }
  .total .track { width: 110px; flex: none; }
  .total div > span:last-child { min-width: 84px; white-space: nowrap; }

  .skeleton { animation: pulse 1.2s ease-in-out infinite alternate; }
  @keyframes pulse { to { opacity: 0.45; } }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }

  @container (max-width: 700px) {
    .pair { grid-template-columns: minmax(0, 1fr); }
  }
  @container (max-width: 520px) {
    .limits { grid-template-columns: 1fr; }
    .limit + .limit { border-left: 0; border-top: 1px solid var(--line); }
    .detail { display: none; }
    .total .track { width: 56px; }
    .chart li:nth-child(even) > span { visibility: hidden; }
  }
</style>
