<!-- The skills of the library: installing from a folder or GitHub, and removing. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { learn } from "../lib/skillNames.svelte";
  import type { Client } from "../lib/client";
  import { plain, plainLine } from "../lib/plain";
  import { icons } from "../lib/icons";
  import { sourceOf, type Skill } from "../lib/skills";
  import { inApp, pickFolder } from "../transport";
  import Confirm from "./Confirm.svelte";

  let { call }: { call: Client["call"] } = $props();

  /** What the engine read and holds until the person says yes. */
  interface Preview {
    token: string;
    name: string;
    description: string;
    files: string[];
    exists: boolean;
  }
  type Choice = { path: string; source: string };

  let skills = $state.raw<Skill[] | null>(null);
  let omitted = $state(0);
  /** The one box: what is searched for, or the link or folder to read. */
  let query = $state("");
  /** What is under way; one thing at a time. */
  let busy = $state<"" | "reading" | "installing">("");
  let preview = $state.raw<Preview | null>(null);
  let choices = $state.raw<Choice[]>([]);
  let failed = $state("");
  let done = $state("");
  let removing = $state.raw<string[] | null>(null);
  /** The card shown whole. */
  let open = $state("");
  let selected = $state.raw<string[]>([]);

  const source = $derived(sourceOf(query));
  const shown = $derived.by(() => {
    const q = source ? "" : query.trim().toLowerCase().replace(/^\//, "");
    if (!q) return skills ?? [];
    return (skills ?? []).filter((s) => `${s.name} ${s.description}`.toLowerCase().includes(q));
  });
  const groups = $derived(
    [
      { title: "Suas skills", list: shown.filter((s) => !s.problem) },
      { title: "Os agentes não recebem", list: shown.filter((s) => s.problem) },
    ].filter((g) => g.list.length),
  );
  /** Only what is on screen is ever removed: the search does not hide a choice into it. */
  const chosen = (list: Skill[]) => list.filter((s) => selected.includes(s.name)).map((s) => s.name);
  const pick = (name: string) => (selected = selected.includes(name) ? selected.filter((n) => n !== name) : [...selected, name]);
  function pickAll(list: Skill[]) {
    const names = list.map((s) => s.name);
    const rest = selected.filter((n) => !names.includes(n));
    selected = chosen(list).length === names.length ? rest : [...rest, ...names];
  }
  /** The colour of a skill's tile, the same for the same name. */
  const hue = (name: string) => [...name].reduce((h, c) => (h * 31 + c.codePointAt(0)!) % 360, 7);

  async function load() {
    try {
      const found = await call<{ skills: Skill[]; omitted: number }>("skill.list", {});
      skills = found.skills;
      learn(found.skills);
      omitted = found.omitted;
    } catch (e) {
      failed = `Não deu para ler as skills: ${(e as Error).message}`;
    }
  }

  onMount(() => void load());

  async function inspect(from: string) {
    busy = "reading";
    failed = done = "";
    preview = null;
    try {
      const found = await call<{ skill?: Preview; choices?: Choice[] }>("skill.inspect", { source: from });
      if (found.skill) preview = found.skill;
      else choices = found.choices ?? [];
    } catch (e) {
      failed = (e as Error).message;
    }
    busy = "";
  }

  function read(from: string | null) {
    if (!from || busy) return;
    choices = [];
    inspect(from);
  }

  async function browse() {
    failed = "";
    try {
      const folder = await pickFolder();
      if (folder) read((query = folder));
    } catch (e) {
      failed = `Não deu para escolher a pasta: ${e}`;
    }
  }
  async function install(found: Preview) {
    busy = "installing";
    failed = "";
    try {
      const { name } = await call<{ name: string }>("skill.install", { token: found.token, replace: found.exists });
      preview = null;
      query = "";
      done = `Skill ${name} instalada. Vale a partir do próximo turno de cada agente.`;
      await load();
    } catch (e) {
      failed = (e as Error).message;
    }
    busy = "";
  }

  async function remove(names: string[]) {
    failed = done = "";
    for (const name of names) {
      try {
        await call("skill.remove", { name });
      } catch (e) {
        failed = (e as Error).message;
        break;
      }
    }
    selected = selected.filter((n) => !names.includes(n));
    await load();
  }
</script>

{#snippet icon(d: string, size = 16)}
  <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path {d} /></svg>
{/snippet}

<h1>Skills</h1>
<p class="muted lead">Procedimentos que a equipe toda usa. Chame com <code>/nome</code> no começo da mensagem, ou deixe o agente escolher pela descrição.</p>

<form class="bar" onsubmit={(e) => (e.preventDefault(), read(source))}>
  <label class="box">
    {@render icon(source ? icons.link : icons.search)}
    <input aria-label="Procurar skill, ou link do GitHub" placeholder="Procure, ou cole um link do GitHub ou o caminho de uma pasta" spellcheck="false" bind:value={query} />
  </label>
  {#if source}
    <button type="submit" class="primary add" disabled={!!busy}>Ler</button>
  {:else}
    <button type="button" class="add" title="Instalar a skill de uma pasta" disabled={!inApp || !!busy} onclick={browse}>{@render icon(icons.plus)}Adicionar pasta</button>
  {/if}
</form>
<p class="muted hint">Nada é instalado antes de você conferir. Também dá para pedir a um agente, na conversa.</p>

{#if busy === "reading"}<p class="status muted" role="status"><span class="spinner" aria-hidden="true"></span>Lendo a origem…</p>{/if}
{#if failed}<p class="notice error" role="alert">{@render icon(icons.info)}<span>{failed}</span></p>{/if}
{#if done}<p class="notice done" role="status">{@render icon(icons.check)}<span>{done}</span></p>{/if}

{#if preview}
  <section class="panel preview" aria-label="Antes de instalar">
    <h2 class="name"><i aria-hidden="true">/</i>{plain(preview.name)}</h2>
    <p class="about">{plainLine(preview.description)}</p>
    <h3 class="muted">{preview.files.length === 1 ? "1 arquivo" : `${preview.files.length} arquivos`}</h3>
    <ul aria-label="Arquivos">
      {#each preview.files as file (file)}<li>{@render icon(icons.text, 14)}<span>{plain(file)}</span></li>{/each}
    </ul>
    <p class="muted">Uma skill é uma instrução que os agentes vão seguir. Confira os arquivos antes de instalar.</p>
    {#if preview.exists}<p class="notice warn" role="alert">{@render icon(icons.info)}<span>Já existe uma skill com esse nome. Instalar substitui a que está lá.</span></p>{/if}
    <div class="actions">
      <button class="pill" disabled={busy === "installing"} onclick={() => (preview = null)}>Cancelar</button>
      <button class="primary" disabled={!!busy} onclick={() => install(preview!)}>
        {busy === "installing" ? "Instalando…" : preview.exists ? "Substituir" : "Instalar"}
      </button>
    </div>
  </section>
{:else if choices.length}
  <section class="panel choices" aria-label="Skills nesse link">
    <p class="muted">Há várias skills nesse link. Escolha uma.</p>
    {#each choices as choice (choice.source)}
      <button class="choice" aria-label="Ver {plain(choice.path)}" disabled={!!busy} onclick={() => inspect(choice.source)}>
        <span>{plain(choice.path)}</span>{@render icon(icons.forward)}
      </button>
    {/each}
  </section>
{/if}

{#if omitted}
  <p class="notice warn" role="status">
    {@render icon(icons.info)}
    <span>{omitted === 1 ? "1 skill ficou" : `${omitted} skills ficaram`} fora da lista que o modelo recebe, que leva as 100 primeiras em ordem alfabética. Com /nome ainda dá para chamar.</span>
  </p>
{/if}
{#if !skills}
  {#if !failed}
    <div class="skeleton grid" role="status" aria-label="Procurando as skills…"><span></span><span></span><span></span><span></span></div>
  {/if}
{:else if !skills.length}
  <div class="empty">
    {@render icon(icons.book, 28)}
    <b>Nenhuma skill instalada</b>
    <p class="muted">Cole acima o link de uma skill no GitHub, ou escreva na conversa com um agente: <code>instale a skill &lt;link&gt;</code></p>
  </div>
{:else if !shown.length}
  <p class="muted none" role="status">Nenhuma skill com “{query.trim()}”.</p>
{:else}
  {#each groups as group (group.title)}
    {const picked = $derived(chosen(group.list))}
    <section aria-label={group.title}>
      <div class="head">
        <h2>{group.title}</h2>
        <span class="count muted">{group.list.length}</span>
        {#if picked.length}
          <label class="all">
            <input type="checkbox" checked={picked.length === group.list.length} indeterminate={picked.length < group.list.length} onchange={() => pickAll(group.list)} />
            Selecionar tudo
          </label>
          <button class="erase" onclick={() => (removing = picked)}>{@render icon(icons.trash, 14)}Excluir {picked.length}</button>
        {/if}
      </div>
      <ul class={["grid", picked.length > 0 && "picking"]}>
        {#each group.list as s (s.name)}
          {const whole = $derived(open === s.name)}
          <li class={["card", whole && "whole", selected.includes(s.name) && "picked"]}>
            <button class="face" aria-expanded={whole} onclick={() => (open = whole ? "" : s.name)}>
              <span class="tile" style="--hue: {hue(s.name)}" aria-hidden="true">{[...plain(s.name)][0]?.toUpperCase()}</span>
              <span class="what">
                <span class="name"><i aria-hidden="true">/</i>{plain(s.name)}</span>
                {#if s.problem}
                  <span class="line problem">{plain(s.problem)}</span>
                {:else}
                  <span class="line muted">{plainLine(s.description)}</span>
                {/if}
              </span>
            </button>
            <input class="check" type="checkbox" aria-label="Selecionar {plain(s.name)}" checked={selected.includes(s.name)} onchange={() => pick(s.name)} />
            {#if whole}
              <div class="more">
                {#if s.problem}
                  <p class="problem">Os agentes não recebem: {plain(s.problem)}</p>
                {:else}
                  <p>{plainLine(s.description)}</p>
                {/if}
                <div class="foot">
                  {#if !s.problem}<span class="muted">Chame com <code>/{plain(s.name)}</code></span>{/if}
                  <span class="spacer"></span>
                  <button class="erase" onclick={() => (removing = [s.name])}>{@render icon(icons.trash, 14)}Remover</button>
                </div>
              </div>
            {/if}
          </li>
        {/each}
      </ul>
    </section>
  {/each}
{/if}

{#if removing}
  {const names = $derived(removing!)}
  <Confirm
    title={names.length === 1 ? `Remover a skill ${plain(names[0])}?` : `Remover ${names.length} skills?`}
    text={names.length === 1 ? "A pasta dela é apagada da Veronica e nenhum agente a usa mais." : `As pastas de ${names.map(plain).join(", ")} são apagadas da Veronica e nenhum agente as usa mais.`}
    action="Remover"
    run={() => remove(names)}
    close={() => (removing = null)}
  />
{/if}

<style>
  h1 { margin: 0; font-size: 22px; font-weight: 600; letter-spacing: -0.01em; }
  h2 { margin: 0; font-size: 15px; font-weight: 600; }
  h3 { margin: 16px 0 6px; font-size: 12.5px; font-weight: 500; }
  p { margin: 0; overflow-wrap: anywhere; }
  ul { margin: 0; padding: 0; list-style: none; }
  code { padding: 1px 6px; border-radius: 6px; background: var(--raised); color: var(--text); font-size: 0.92em; }
  .lead { max-width: 64ch; margin: 4px 0 24px; text-wrap: pretty; }

  .bar { display: flex; flex-wrap: wrap; gap: 8px; }
  .box { flex: 1 1 260px; display: flex; align-items: center; gap: 10px; min-width: 0; padding: 0 14px; border: 1px solid var(--line); border-radius: 12px; background: var(--raised); color: var(--muted); }
  .box:focus-within { border-color: color-mix(in srgb, var(--accent) 55%, transparent); }
  .box :global(svg) { flex: none; }
  .box input { flex: 1; min-width: 0; height: 40px; border: 0; background: none; color: var(--text); outline: none; text-overflow: ellipsis; caret-color: var(--accent); }
  .add { display: flex; flex: none; align-items: center; justify-content: center; gap: 8px; min-height: 42px; padding: 0 16px; border-radius: 12px; font-weight: 600; }
  .add:not(.primary) { border: 1px solid var(--line); background: var(--raised); }
  .add:not(.primary):hover:not(:disabled) { background: var(--active); }
  .hint { margin: 8px 2px 0; font-size: 12.5px; }

  .status, .notice { display: flex; align-items: flex-start; gap: 10px; margin-top: 14px; }
  .status { align-items: center; }
  .notice { padding: 10px 14px; border: 1px solid color-mix(in srgb, currentColor 28%, transparent); border-radius: 12px; background: color-mix(in srgb, currentColor 8%, transparent); }
  .notice :global(svg), .problem :global(svg) { flex: none; margin-top: 2.5px; }
  .done { color: var(--ok); }
  .warn { color: var(--warn); }
  .spinner { width: 13px; height: 13px; border: 2px solid var(--line); border-top-color: var(--accent); border-radius: 50%; animation: turn 800ms linear infinite; }
  @keyframes turn { to { transform: rotate(360deg); } }

  .panel { margin-top: 14px; border: 1px solid var(--edge); border-radius: 16px; background: var(--raised); animation: rise 180ms cubic-bezier(0.22, 1, 0.36, 1); }
  .preview { padding: 18px 20px; }
  .preview .name { font-size: 18px; }
  .preview .about { max-width: 68ch; margin-top: 4px; }
  .preview ul { max-height: 200px; overflow-y: auto; margin-bottom: 14px; padding: 6px 0; border-radius: 10px; background: var(--canvas); font-size: 12.5px; user-select: text; }
  .preview li { display: flex; gap: 8px; padding: 3px 12px; overflow-wrap: anywhere; }
  .preview li :global(svg) { flex: none; margin-top: 2px; color: var(--muted); }
  .actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 16px; }
  .choices { padding: 6px; }
  .choices p { padding: 8px 12px; }
  .choice { display: flex; align-items: center; justify-content: space-between; gap: 12px; width: 100%; padding: 10px 12px; border: 0; border-radius: 10px; background: none; text-align: left; overflow-wrap: anywhere; }
  .choice:hover:not(:disabled) { background: var(--active); }
  .choice :global(svg) { flex: none; color: var(--muted); }

  .head { display: flex; align-items: center; gap: 10px; min-height: 34px; margin: 28px 0 8px; padding-top: 20px; border-top: 1px solid var(--line); }
  .count { font-size: 13px; font-variant-numeric: tabular-nums; }
  .all { display: flex; align-items: center; gap: 8px; margin-left: auto; font-size: 13px; }
  input[type="checkbox"] { width: 16px; height: 16px; margin: 0; accent-color: var(--accent); }
  .erase { display: flex; align-items: center; gap: 6px; height: 30px; padding: 0 10px; border: 0; border-radius: 9px; background: none; color: var(--danger); font-size: 13px; }
  .erase:hover { background: color-mix(in srgb, var(--danger) 14%, transparent); }

  /* Two columns where they fit; the card opened takes a whole row, in its turn. */
  .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(290px, 1fr)); gap: 6px 12px; margin: 0 -10px; }
  .card { position: relative; min-width: 0; border: 1px solid transparent; border-radius: 14px; transition: background-color 120ms, border-color 120ms; }
  .card:hover { background: var(--raised); }
  .card.picked { border-color: color-mix(in srgb, var(--accent) 45%, transparent); }
  .card.whole { grid-column: 1 / -1; border-color: var(--edge); background: var(--raised); }
  .face { display: flex; align-items: center; gap: 12px; width: 100%; padding: 9px 40px 9px 9px; border: 0; border-radius: 13px; background: none; text-align: left; }
  .face:active:not(:disabled) { transform: none; }
  .tile { display: grid; flex: none; place-items: center; width: 42px; height: 42px; border-radius: 12px; background: hsl(var(--hue) 70% 65% / 0.14); color: hsl(var(--hue) 75% 76%); font-size: 17px; font-weight: 650; }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .name, .line { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .name { font-weight: 600; }
  .name i { margin-right: 1px; color: var(--muted); font-style: normal; }
  .line { font-size: 13px; }
  .problem { color: var(--warn); }
  .whole .line { visibility: hidden; height: 0; }
  .check { position: absolute; top: 22px; right: 14px; opacity: 0.45; }
  .card:hover .check, .check:focus-visible, .check:checked, .picking .check { opacity: 1; }
  .more { padding: 0 14px 10px 63px; animation: rise 180ms cubic-bezier(0.22, 1, 0.36, 1); }
  .more p { max-width: 68ch; }
  .foot { display: flex; align-items: center; gap: 10px; margin-top: 10px; font-size: 13px; }
  .foot code { background: var(--canvas); }

  .empty { display: flex; flex-direction: column; align-items: center; gap: 6px; padding: 40px 24px; text-align: center; color: var(--muted); }
  .empty b { margin-top: 6px; color: var(--text); font-weight: 600; }
  .empty p { max-width: 46ch; text-wrap: balance; }
  .none { padding: 16px 2px; }
  .skeleton { margin-top: 28px; }
  .skeleton span { height: 60px; border-radius: 10px; background: var(--raised); animation: breathe 1.2s ease-in-out infinite alternate; }
  @keyframes breathe { to { opacity: 0.45; } }
  @keyframes rise { from { opacity: 0; transform: translateY(6px); } }
</style>
