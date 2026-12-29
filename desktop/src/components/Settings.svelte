<script lang="ts">
  import { chooseTheme, codeTheme, THEMES } from "../lib/codeTheme.svelte";
  import { codeArea } from "../lib/code.svelte";
  import { onMount, type ComponentProps } from "svelte";
  import { icons } from "../lib/icons";
  import { prefs, set } from "../lib/prefs.svelte";
  import { hear, tones, type Sound, type Tone } from "../lib/sounds";
  import type { Client } from "../lib/client";
  import type { Agent } from "../lib/protocol";
  import type { Settings } from "../lib/settings";
  import { autostart, appVersion, inApp, places } from "../transport";
  import { installUpdate, lookForUpdate, update } from "../lib/update.svelte";
  import Confirm from "./Confirm.svelte";
  import Providers from "./Providers.svelte";
  import Voice from "./Voice.svelte";

  let {
    engine,
    call,
    agents,
    close,
    at = "",
    progress,
    downloads,
    logins,
  }: { engine: string; call: Client["call"]; agents: Agent[]; close: () => void; at?: string; progress?: { model: string; percent: number } } & Pick<ComponentProps<typeof Providers>, "downloads" | "logins"> = $props();

  type Row = { id: string; title: string; text: string } & (
    | { kind: "choice"; value: string; change: (value: string) => void; options: [string, string][] }
    | { kind: "switch"; on: boolean; change: (on: boolean) => void; disabled?: boolean }
    | { kind: "value"; value: string }
    | { kind: "tone"; value: Tone; change: (tone: Tone) => void }
    | { kind: "number"; value: number; max: number; change: (value: number) => void }
  );
  type Group = { name?: string; rows: Row[] };
  type Section = { name: string; icon: string; groups: Group[] };

  let starts = $state(false);
  let version = $state("");
  let limits = $state({ agents: 3, messages: 20 });
  let failed = $state("");
  let place = $state.raw<{ current: string | null; distros: string[] }>({ current: null, distros: [] });
  /** The place asked for while agents work: it waits for a yes. */
  let moving = $state.raw<{ to: string | null } | null>(null);
  const hasWsl = $derived(place.distros.length > 0 || place.current !== null);
  // svelte-ignore state_referenced_locally (where it opens, not where it goes)
  let current = $state(at);
  let search = $state("");

  async function loadLimits() {
    try {
      limits = await call<typeof limits>("team.limits");
    } catch (e) {
      failed = `Não deu para ler os limites da equipe: ${(e as Error).message}`;
    }
  }

  async function setLimit(changes: Partial<typeof limits>) {
    failed = "";
    try {
      await call("team.set_limits", { ...limits, ...changes });
    } catch (e) {
      failed = `Não deu para mudar o limite: ${(e as Error).message}`;
    }
    // What was kept, not what was typed.
    limits = { ...limits, ...changes };
    await loadLimits();
  }

  async function move(to: string | null) {
    failed = "";
    moving = null;
    try {
      await places.set(to);
    } catch (e) {
      failed = `Não deu para mudar onde a Veronica roda: ${e}`;
    }
  }

  function choosePlace(value: string) {
    const to = value || null;
    if (to === place.current) moving = null;
    else if (agents.some((a) => a.state === "trabalhando")) moving = { to };
    else move(to);
  }

  let code = $state(false);
  async function switchCode(value?: boolean) {
    failed = "";
    try {
      code = ((await call("code.enabled", { value })) as { enabled: boolean }).enabled;
      if (value !== undefined) codeArea.changed++;
    } catch (e) {
      failed = `Não deu para ler ou mudar a área de código: ${(e as Error).message}`;
    }
  }

  onMount(async () => {
    void switchCode();
    loadLimits();
    places.get().then((p) => (place = p), (e) => (failed = `Não deu para listar o WSL: ${e}`));
    version = await appVersion();
    try {
      starts = await autostart.enabled();
    } catch (e) {
      failed = `Não deu para ler a abertura automática: ${e}`;
    }
  });

  /** The row where the sound of one warning is chosen: choosing plays it. */
  const toneRow = (sound: Sound, title: string, text: string): Row => ({
    id: `tone-${sound}`,
    title,
    text,
    kind: "tone",
    value: prefs.tones[sound],
    change: (tone) => {
      set("tones", { ...prefs.tones, [sound]: tone });
      hear(tone);
    },
  });

  async function startWithSystem(on: boolean) {
    failed = "";
    try {
      await autostart.set(on);
    } catch (e) {
      failed = `Não deu para mudar a abertura automática: ${e}`;
    }
    starts = await autostart.enabled();
  }

  const sections = $derived<Section[]>([
    {
      name: "Geral",
      icon: icons.gear,
      groups: [
        { name: "Aparência", rows: [
          { id: "theme", title: "Tema", text: "As cores do app. Sistema acompanha o computador.", kind: "choice", value: prefs.theme, change: (v) => set("theme", v as Settings["theme"]), options: [["dark", "Escuro"], ["light", "Claro"], ["system", "Sistema"]] },
          { id: "sort", title: "Ordenar conversas", text: "Como a barra lateral ordena os agentes dentro de cada grupo.", kind: "choice", value: prefs.sortBy, change: (v) => set("sortBy", v as Settings["sortBy"]), options: [["name", "Por nome"], ["recent", "Atividade recente"]] },
        ] },
        { name: "Desenvolvimento", rows: [
          { id: "code", title: "Área de código", text: "Para quem desenvolve software: ver arquivos, diffs e o que cada resposta mudou, nas pastas que são repositórios git.", kind: "switch", on: code, change: switchCode },
          { id: "codeTheme", title: "Tema do código", text: "As cores do editor e dos diffs. VS Code acompanha o claro ou escuro do app.", kind: "choice", value: codeTheme.name, change: chooseTheme, options: THEMES.map((t): [string, string] => [t.id, t.label]) },
        ] },
        { name: "Janela e inicialização", rows: [
          { id: "close", title: "Quando eu clicar no X da janela", text: "Em segundo plano, os agentes continuam trabalhando.", kind: "choice", value: prefs.closeQuits ? "quit" : "keep", change: (v) => set("closeQuits", v === "quit"), options: [["keep", "Continuar em segundo plano"], ["quit", "Encerrar a Veronica"]] },
          { id: "start", title: "Abrir ao ligar o computador", text: "A Veronica abre sozinha quando você entra na sua conta.", kind: "switch", on: starts, change: startWithSystem, disabled: !inApp },
        ] },
        ...(hasWsl
          ? [{ name: "Ambiente", rows: [
              { id: "place", title: "Onde a Veronica roda", text: "Agentes, conversas, contas, projetos e comandos são do lugar escolhido. O app reabre ao trocar. wsl ubuntu linux windows", kind: "choice" as const, value: place.current ?? "", change: choosePlace, options: [["", "Windows"], ...[...new Set([...place.distros, ...(place.current ? [place.current] : [])])].map((d): [string, string] => [d, `WSL: ${d}`])] as [string, string][] },
            ] }]
          : []),
      ],
    },
    {
      name: "Conversas",
      icon: icons.thread,
      groups: [
        { name: "Escrever", rows: [
          { id: "send", title: "Atalho de envio", text: "As teclas que enviam uma mensagem. Shift+Enter sempre quebra a linha.", kind: "choice", value: prefs.sendWith, change: (v) => set("sendWith", v as Settings["sendWith"]), options: [["enter", "Enter para enviar"], ["ctrlEnter", "Ctrl+Enter para enviar"]] },
          { id: "suggest", title: "Sugerir a próxima mensagem", text: "Mostra na caixa um próximo passo, aceito com Tab, e pensa pedidos para a conversa vazia. Gasta uma chamada curta ao modelo por resposta e por agente aberto.", kind: "switch", on: prefs.suggest, change: (on) => set("suggest", on) },
        ] },
        { name: "Ler", rows: [
          { id: "steps", title: "Mostrar etapas do agente", text: "Já abre as etapas de ferramentas de cada resposta.", kind: "switch", on: prefs.openSteps, change: (on) => set("openSteps", on) },
          { id: "links", title: "Links externos abrem em", text: "Onde abrem os links das conversas. No Linux, a aba vira uma janela à parte.", kind: "choice", value: prefs.openLinks, change: (v) => set("openLinks", v as Settings["openLinks"]), options: [["tab", "Aba da Veronica"], ["browser", "Navegador padrão"]] },
        ] },
      ],
    },
    {
      name: "Equipe",
      icon: icons.spark,
      groups: [
        { rows: [
          { id: "atonce", title: "Agentes trabalhando ao mesmo tempo", text: "Acima disso, o pedido de um colega espera a vez. A sua mensagem começa na hora. De 1 a 10.", kind: "number", value: limits.agents, max: 10, change: (agents) => setLimit({ agents }) },
          { id: "messages", title: "Mensagens entre agentes por pedido seu", text: "Teto do que os agentes trocam a partir de uma mensagem sua. De 1 a 200.", kind: "number", value: limits.messages, max: 200, change: (messages) => setLimit({ messages }) },
        ] },
      ],
    },
    {
      name: "Sons",
      icon: icons.speaker,
      groups: [
        { rows: [
          { id: "sounds", title: "Sons de aviso", text: "Tocam quando um agente termina, falha ou precisa de você.", kind: "switch", on: prefs.sounds, change: (on) => set("sounds", on) },
        ] },
        { name: "Som de cada aviso", rows: [
          toneRow("sucesso", "Som de sucesso", "Quando um agente termina o trabalho."),
          toneRow("erro", "Som de erro", "Quando um trabalho falha ou o motor para."),
          toneRow("precisa", "Som de dúvida", "Quando há uma pergunta ou um pedido de permissão."),
        ] },
      ],
    },
    // Their own components draw these two.
    { name: "Provedores", icon: icons.chip, groups: [] },
    { name: "Voz", icon: icons.speaker, groups: [] },
    {
      name: "Sobre",
      icon: icons.info,
      groups: [
        { rows: [
          { id: "app", title: "Versão do app", text: "A janela que você está usando.", kind: "value", value: version },
          { id: "engine", title: "Versão do motor", text: "O programa que executa os agentes.", kind: "value", value: engine },
        ] },
      ],
    },
  ]);

  /** What a search finds in the sections without rows. */
  const own: Record<string, string> = {
    Provedores: "provedores contas login entrar claude chatgpt codex muse gemini modelo api",
    Voz: "voz microfone áudio gravar falar whisper modelo transcrição",
  };

  // A search looks in every section; without one, the chosen section shows.
  const shown = $derived.by(() => {
    const q = search.trim().toLowerCase();
    if (!q) return sections.filter((s) => s.name === (current || "Geral"));
    return sections
      .map((s) => ({
        ...s,
        groups: s.groups
          .map((g) => ({ ...g, rows: g.rows.filter((r) => `${s.name} ${g.name ?? ""} ${r.title} ${r.text}`.toLowerCase().includes(q)) }))
          .filter((g) => g.rows.length),
      }))
      .filter((s) => s.groups.length || own[s.name]?.includes(q));
  });

  /** The version the user is about to confirm. */
  let installing = $state("");
  let looked = $state(false);
  async function look() {
    await lookForUpdate(true);
    looked = !update.failed;
  }

  const focus = (node: HTMLElement) => node.focus();
  // A window open over the settings takes the Escape for itself.
  const escape = (event: KeyboardEvent) => event.key === "Escape" && !document.querySelector("dialog[open]") && close();
</script>

<svelte:window onkeydown={escape} />

<div class="settings">
  <nav aria-label="Categorias">
    <h2>Suas configurações</h2>
    <input class="field" aria-label="Pesquisar configurações" placeholder="Pesquisar configurações" bind:value={search} {@attach focus} />
    {#each sections as s (s.name)}
      <button
        aria-current={!search.trim() && (current || "Geral") === s.name ? "page" : undefined}
        onclick={() => {
          current = s.name;
          search = "";
        }}
      >
        <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={s.icon} /></svg>
        {s.name}
      </button>
    {/each}
  </nav>
  <div class="content">
    <button class="close" aria-label="Fechar as configurações" title="Fechar (Esc)" onclick={close}>
      <svg aria-hidden="true" width="12" height="12" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
    </button>
    <div class="column">
      {#if failed}<p class="error" role="alert">{failed}</p>{/if}
      {#if moving}
        <p role="alert">Há agentes trabalhando: trocar de lugar interrompe o que estão fazendo.</p>
        <div class="confirm">
          <button class="primary" onclick={() => move(moving!.to)}>Trocar assim mesmo</button>
          <button class="pill" onclick={() => (moving = null)}>Cancelar</button>
        </div>
      {/if}
      {#each shown as s (s.name)}
        <!-- The providers bring their own title. -->
        {#if s.name === "Provedores"}<Providers {call} {agents} {downloads} {logins} />{:else}<h1>{s.name}</h1>{/if}
        {#each s.groups as group (group.name ?? "")}
          {#if group.name}<h3>{group.name}</h3>{/if}
          <div class="card">
            {#each group.rows as row (row.id)}
              <div class="row">
                <div class="what">
                  <b id="set-{row.id}">{row.title}</b>
                  <span class="muted">{row.text}</span>
                </div>
                {#if row.kind === "choice"}
                  <select class="field" aria-labelledby="set-{row.id}" value={row.value} onchange={(e) => row.change(e.currentTarget.value)}>
                    {#each row.options as [value, label] (value)}<option {value}>{label}</option>{/each}
                  </select>
                {:else if row.kind === "number"}
                  <input class="field number" type="number" min="1" max={row.max} aria-labelledby="set-{row.id}" value={row.value} onchange={(e) => row.change(Number(e.currentTarget.value))} />
                {:else if row.kind === "switch"}
                  <input type="checkbox" role="switch" aria-labelledby="set-{row.id}" checked={row.on} disabled={row.disabled} onchange={(e) => row.change(e.currentTarget.checked)} />
                {:else if row.kind === "tone"}
                  <div class="tone">
                    <select class="field" aria-labelledby="set-{row.id}" value={row.value} onchange={(e) => row.change(e.currentTarget.value as Tone)}>
                      {#each Object.entries(tones) as [value, { label }] (value)}<option {value}>{label}</option>{/each}
                    </select>
                    <button class="pill" aria-label="Ouvir: {row.title}" onclick={() => hear(row.value)}>Ouvir</button>
                  </div>
                {:else}
                  <span class="value">{row.value || "—"}</span>
                {/if}
              </div>
            {/each}
          </div>
        {/each}
        {#if s.name === "Voz"}<Voice {call} {progress} />{/if}
        {#if s.name === "Sobre" && inApp}
          <div class="card">
            <div class="row">
              <div class="update">
                <b>{update.found ? `Versão ${update.found.version} disponível` : "Atualização"}</b>
                <span class="muted" role="status">
                  {update.failed || (update.busy ? "Aguarde…" : update.found ? update.found.notes : looked ? "Você está na última versão." : "Procurar se há uma versão mais nova do app.")}
                </span>
              </div>
              {#if update.found}
                <button class="primary" disabled={update.busy} onclick={() => (installing = update.found!.version)}>Atualizar</button>
              {:else}
                <button class="pill" disabled={update.busy} onclick={look}>Procurar</button>
              {/if}
            </div>
          </div>
        {/if}
      {:else}
        <p class="muted">Nenhuma configuração com esse texto.</p>
      {/each}
    </div>
  </div>
</div>

{#if installing}
  <Confirm title="Atualizar para a versão {installing}?" text="O app baixa a versão nova, fecha e abre de novo. Os agentes que estiverem trabalhando serão interrompidos." action="Atualizar" run={() => void installUpdate(installing)} close={() => (installing = "")} />
{/if}

<style>
  .settings { flex: 1; min-width: 0; display: flex; overflow: hidden; }
  nav { width: var(--side, 280px); flex: none; display: flex; flex-direction: column; gap: 2px; padding: 16px 12px; border-right: 1px solid var(--line); background: var(--panel); overflow-y: auto; }
  h2 { margin: 0 8px 12px; font-size: 16px; font-weight: 650; }
  nav input { flex: none; margin-bottom: 10px; }
  nav button { display: flex; align-items: center; gap: 10px; min-height: 34px; padding: 0 10px; border: 0; border-radius: 9px; background: none; text-align: left; }
  nav button:hover { background: var(--raised); }
  nav button[aria-current] { background: var(--active); }
  .content { position: relative; flex: 1; min-width: 0; overflow-y: auto; }
  .close { position: absolute; top: 12px; right: 12px; width: 30px; height: 30px; display: grid; place-items: center; border: 0; border-radius: 9px; background: none; color: var(--muted); }
  .close:hover { background: var(--active); color: var(--text); }
  .column { max-width: 760px; margin: 0 auto; padding: 40px 32px; }
  h1 { margin: 0 0 20px; font-size: 22px; font-weight: 600; }
  /* A search shows several sections: each one after the first keeps its distance. */
  .card ~ h1 { margin-top: 40px; }
  h3 { margin: 0 0 8px; font-size: 13px; font-weight: 600; color: var(--muted); }
  .card { margin-bottom: 24px; padding: 0 18px; border: 1px solid var(--line); border-radius: 14px; }
  .row { display: flex; align-items: center; gap: 24px; padding: 14px 0; }
  .row + .row { border-top: 1px solid var(--line); }
  .update { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; overflow-wrap: anywhere; }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
  b { font-weight: 600; }
  select { width: auto; flex: none; max-width: 45%; }
  .number { width: 96px; flex: none; }
  .tone { flex: none; display: flex; align-items: center; gap: 8px; }
  .tone select { max-width: none; }
  .confirm { display: flex; gap: 12px; margin-bottom: 20px; }
  .value { flex: none; font-variant-numeric: tabular-nums; user-select: text; }
</style>
