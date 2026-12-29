<script lang="ts">
  import type { Agent, Channel, Space } from "../lib/protocol";
  import { colors, colorOf } from "../lib/avatar";
  import { icons } from "../lib/icons";
  import { busy, displayName, groups, lastName, moveSpace, preview, shortTime, starred, unseen, type Seen } from "../lib/view";
  import Avatar from "./Avatar.svelte";

  let {
    agents,
    spaces,
    problems,
    selected,
    select,
    create,
    favorites,
    menu,
    edit,
    channels,
    channel,
    openChannel,
    width,
    seen,
  }: {
    agents: Agent[];
    spaces: Space[];
    problems: string[];
    selected: string | null;
    select: (path: string) => void;
    create: (kind: "pick" | "group") => void;
    channels: Channel[];
    /** The group in front, if one is. */
    channel: string | null;
    openChannel: (name: string) => void;
    width: number;
    seen: Seen;
    favorites: string[];
    menu: (agent: Agent, x: number, y: number) => void;
    /** The menu of a space or of a group. */
    edit: (kind: "space" | "group", id: string, x: number, y: number) => void;
  } = $props();

  let search = $state("");
  // Who is under the pointer wakes up.
  let list = $state<HTMLDivElement>();
  let box = $state<HTMLInputElement>();
  const GROUPS = "#grupos"; // no space can have these names
  const AGENTS = "#agentes";

  // How the user keeps the spaces, remembered between runs.
  const saved = (key: string): string[] => JSON.parse(localStorage.getItem(key) ?? "[]");
  let collapsed = $state.raw(saved("spaces.collapsed"));
  let order = $state.raw(saved("spaces.order"));
  let dragged = $state<string | null>(null);
  let over = $state<string | null>(null);

  // What needs watching, at the foot of the list.
  const running = $derived(agents.filter((a) => a.waiting || busy(a.state)));
  let showRunning = $state(false);

  const pinned = $derived(starred(agents, search, favorites));
  // At the top, in a card: the favourites, or else the agent that comes with veronica.
  const hosts = $derived(favorites.length || search ? pinned : agents.filter((a) => a.fixed));
  const carded = $derived([...favorites, ...hosts.map((a) => a.path)]);
  const shown = $derived(groups(agents, spaces, search, order, carded));
  const rooms = $derived(channels.filter((c) => `${c.name} ${c.description ?? ""}`.toLowerCase().includes(search.trim().toLowerCase())));
  const roomsOpen = $derived(!!search || !collapsed.includes(GROUPS));
  // Each room its own colour: by place in the list of names, so no two neighbours repeat.
  const spaceNames = $derived([...new Set([...spaces.map((s) => s.path), ...agents.map((a) => a.space ?? "")])].filter(Boolean).sort());
  const hue = (space: string) => colors[Math.max(0, spaceNames.indexOf(space)) % colors.length];
  // The loose agents come first: with no line of their own, under one they would look part of it.
  const loose = $derived(shown.find((g) => g.space === ""));
  const spaced = $derived(shown.filter((g) => g.space !== ""));

  const agentsOpen = $derived(!!search || !collapsed.includes(AGENTS));
  // Everyone under "Agentes", to tell what is going on while it is closed.
  const members = $derived(shown.flatMap((g) => g.agents));

  // The arrows walk the list, from the search box and back to it.
  function walk(event: KeyboardEvent) {
    const rows = Array.from(list!.querySelectorAll<HTMLButtonElement>(".agent, .host"));
    const at = rows.indexOf(document.activeElement as HTMLButtonElement);
    if (event.target === box) {
      if (event.key === "Enter" && search) rows[0]?.click();
      if (event.key === "Escape") search = "";
    }
    const step = { ArrowUp: -1, ArrowDown: 1 }[event.key];
    if (!step || event.altKey || (event.target !== box && at < 0)) return;
    event.preventDefault();
    if (at + step < 0) box!.focus();
    else rows[Math.min(at + step, rows.length - 1)]?.focus();
  }

  function toggle(space: string) {
    collapsed = collapsed.includes(space) ? collapsed.filter((s) => s !== space) : [...collapsed, space];
    localStorage.setItem("spaces.collapsed", JSON.stringify(collapsed));
  }

  function move(from: string, to: string) {
    order = moveSpace(groups(agents, spaces, "", order).map((g) => g.space), from, to);
    localStorage.setItem("spaces.order", JSON.stringify(order));
  }

  // The keyboard's way of dragging.
  function arrows(event: KeyboardEvent, space: string) {
    const step = { ArrowUp: -1, ArrowDown: 1 }[event.key];
    if (!event.altKey || !step) return;
    event.preventDefault();
    const next = shown[shown.findIndex((g) => g.space === space) + step];
    if (next) move(space, next.space);
  }
</script>

{#snippet status(waiting: unknown, working: boolean)}
  {#if waiting}
    <span class="dot waiting" role="img" aria-label="esperando você"></span>
  {:else if working}
    <span class="dot" role="img" aria-label="trabalhando"></span>
  {/if}
{/snippet}

{#snippet face(a: Agent, size: number)}
  <Avatar path={a.path} name={a.name} {size} avatar={a.avatar} avatarColor={a.avatarCor} state={a.state} happy={unseen(a, seen)} dot={false} />
{/snippet}

{#snippet row(a: Agent)}
  {const p = $derived(preview(a))}
  {const news = $derived(unseen(a, seen))}
  <button
    class={["agent", news && "news"]}
    style:--own={colorOf(a.path, a.avatar, a.avatarCor)}
    aria-current={a.path === selected ? "true" : undefined}
    onclick={() => select(a.path)}
    oncontextmenu={(e) => {
      e.preventDefault();
      menu(a, e.clientX, e.clientY);
    }}
    title={[a.responsabilidade, a.waiting ? `Esperando ${a.waiting}` : p.text].filter(Boolean).join(" · ")}
  >
    <span class="tile">
      {@render face(a, 40)}
      {@render status(a.waiting, a.state === "trabalhando")}
    </span>
    <span class="words">
      <span class="line">
        <b>{displayName(a.name)}</b>
        {#if news}<span class="unread" role="img" aria-label="novidade"></span>{/if}
        <time>{shortTime(a.lastAt)}</time>
      </span>
      <span class={["about", p.attention && "attention"]}>{p.text}</span>
    </span>
  </button>
{/snippet}

{#snippet card(a: Agent)}
  {const p = $derived(preview(a))}
  <button
    class="host"
    style:--own={colorOf(a.path, a.avatar, a.avatarCor)}
    aria-current={a.path === selected ? "true" : undefined}
    onclick={() => select(a.path)}
    oncontextmenu={(e) => {
      e.preventDefault();
      menu(a, e.clientX, e.clientY);
    }}
    title={[a.responsabilidade, p.text].filter(Boolean).join(" · ")}
  >
    <span class="tile big">
      {@render face(a, 52)}
      {@render status(a.waiting, a.state === "trabalhando")}
    </span>
    <b>{displayName(a.name)}</b>
    <span class={["about", p.attention && "attention"]}>{p.text}</span>
  </button>
{/snippet}

{#snippet chevron()}
  <svg class="chevron" aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3 2l3 3-3 3" /></svg>
{/snippet}

{#snippet glyph(path: string)}
  <svg class="glyph" aria-hidden="true" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={path} /></svg>
{/snippet}

<aside aria-label="Agentes" style:width="{width}px">
  <header><h2 class="section">Conversas</h2></header>
  <!-- svelte-ignore a11y_no_static_element_interactions (the arrows of the box and of the rows) -->
  <div class="search" onkeydown={walk}>
    <span class="lens">
      <svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM16 16l4 4" /></svg>
      <input class="field" bind:this={box} aria-label="Buscar agente" placeholder="Quem você procura?" bind:value={search} />
    </span>
  </div>
  <!-- svelte-ignore a11y_no_static_element_interactions (the arrows of the rows) -->
  <div class="list" bind:this={list} onkeydown={walk}>
    {#if hosts.length}
      <section class={["hosts", hosts.length > 1 && "pair"]} aria-label={favorites.length ? "Favoritos" : "Anfitrião"}>
        {#each hosts as a (a.path)}
          {@render card(a)}
        {/each}
      </section>
    {/if}

    {#if rooms.length || !search}
      <section aria-label="Grupos">
        <h2>
          <button class="label" aria-expanded={roomsOpen} onclick={() => toggle(GROUPS)}>
            Grupos
            {@render chevron()}
            {#if !roomsOpen && rooms.some((c) => c.working)}<span class="says">conversando</span>{/if}
          </button>
          <button class="plus" aria-label="Novo grupo" title="Novo grupo" onclick={() => create("group")}>{@render glyph("M12 5v14M5 12h14")}</button>
        </h2>
        {#if roomsOpen}
          {#each rooms as c (c.name)}
            <button class="agent room" aria-current={c.name === channel ? "true" : undefined} onclick={() => openChannel(c.name)} oncontextmenu={(e) => {
              e.preventDefault();
              edit("group", c.name, e.clientX, e.clientY);
            }} title={c.description || c.members.map((m) => displayName(lastName(m))).join(", ")}>
              <span class="tile">
                <span class="stack">
                  {#each c.members.slice(0, 2) as m (m)}
                    {const who = $derived(agents.find((a) => a.path === m))}
                    <Avatar path={m} name={lastName(m)} size={20} avatar={who?.avatar} avatarColor={who?.avatarCor} />
                  {/each}
                </span>
                {@render status(c.asking, !!c.working)}
              </span>
              <span class="words">
                <span class="line"><b>{displayName(c.name)}</b></span>
                <span class="about">{c.asking ? "Esperando você" : c.working ? "Conversando agora" : c.description || `${c.members.length} na sala`}</span>
              </span>
            </button>
          {:else}
            <p class="muted empty">Nenhum grupo ainda.</p>
          {/each}
        {/if}
      </section>
    {/if}

    {#if shown.length || !search}
      <section aria-label="Agentes">
        <h2>
          <button class="label" aria-expanded={agentsOpen} onclick={() => toggle(AGENTS)}>
            Agentes
            {@render chevron()}
            {#if !agentsOpen}
              {#if members.some((a) => a.waiting)}
                <span class="says warn">precisa de você</span>
              {:else if members.some((a) => unseen(a, seen))}
                <span class="says">novidades</span>
              {/if}
            {/if}
          </button>
          <button class="plus" aria-label="Novo agente ou espaço" title="Novo agente ou espaço" onclick={() => create("pick")}>{@render glyph("M12 5v14M5 12h14")}</button>
        </h2>
        {#if agentsOpen}
          {#each loose?.agents ?? [] as a (a.path)}
            {@render row(a)}
          {/each}
      {#each spaced as group (group.space)}
        {const open = $derived(!!search || !collapsed.includes(group.space))}
        {const fresh = $derived(group.agents.filter((a) => unseen(a, seen)).length)}
        <section class="space" aria-label={group.space}>
          <h3>
            <button
              class={["folder", over === group.space && dragged !== group.space && "over"]}
              style:--own={hue(group.space)}
              aria-expanded={open}
              title="Clique para recolher, arraste para mudar de lugar (Alt+setas)"
              draggable="true"
              onclick={() => toggle(group.space)}
              oncontextmenu={(e) => {
                e.preventDefault();
                edit("space", group.space, e.clientX, e.clientY);
              }}
              onkeydown={(e) => arrows(e, group.space)}
              ondragstart={(e) => {
                dragged = group.space;
                e.dataTransfer!.setData("text/plain", group.space);
              }}
              ondragover={(e) => {
                if (dragged === null) return;
                e.preventDefault();
                over = group.space;
              }}
              ondrop={(e) => {
                e.preventDefault();
                if (dragged !== null) move(dragged, group.space);
              }}
              ondragend={() => (dragged = over = null)}
            >
              {@render glyph(icons.folder)}
              <span class="title">{group.space.split("/").map(displayName).join(" / ")}</span>
              {@render chevron()}
              <span class="end">
                {#if !open}
                  {#if group.agents.some((a) => a.waiting)}
                    <span class="says warn">precisa de você</span>
                  {:else if fresh}
                    <span class="says">{fresh} {fresh > 1 ? "novidades" : "novidade"}</span>
                  {/if}
                  <span class="crowd" role="img" aria-label="{group.agents.length} agentes">
                    {#each group.agents.slice(0, 5) as a (a.path)}
                      <Avatar path={a.path} name={a.name} size={20} avatar={a.avatar} avatarColor={a.avatarCor} state={a.state} happy={unseen(a, seen)} />
                    {/each}
                    {#if group.agents.length > 5}<span class="more">+{group.agents.length - 5}</span>{/if}
                  </span>
                {:else}
                  <span class="count">{group.agents.length}</span>
                {/if}
              </span>
            </button>
          </h3>
          {#if open}
            <div class="inside">
              {#each group.agents as a (a.path)}
                {@render row(a)}
              {:else}
                <p class="muted empty">Sala vazia.</p>
              {/each}
            </div>
          {/if}
        </section>
      {/each}
        {/if}
      </section>
    {/if}

    {#if !hosts.length && !shown.length && !rooms.length}
      <p class="muted">{search ? "Nada com esse nome." : "Ainda não há agentes. Crie o primeiro no botão +."}</p>
    {/if}
    {#if problems.length}
      <details>
        <summary class="error">{problems.length === 1 ? "1 arquivo não carregou" : `${problems.length} arquivos não carregaram`}</summary>
        {#each problems as problem}<p class="muted">{problem}</p>{/each}
      </details>
    {/if}
  </div>
  <div class="running">
    {#if showRunning}
      {#each running as a (a.path)}
        <button class="item" onclick={() => select(a.path)}>
          {@render status(a.waiting, true)}<span>{displayName(a.name)}</span>
        </button>
      {/each}
    {/if}
    <div class="foot">
      {#if running.length}
        <button class="active" aria-expanded={showRunning} onclick={() => (showRunning = !showRunning)}>
          <span class="crowd">
            {#each running.slice(0, 4) as a (a.path)}
              <Avatar path={a.path} name={a.name} size={22} avatar={a.avatar} avatarColor={a.avatarCor} state={a.state} />
            {/each}
          </span>
          <span>{running.length} na ativa</span>
          {@render chevron()}
        </button>
      {:else}
        <span class="rest muted">Todos descansando</span>
      {/if}
    </div>
  </div>
</aside>

<style>
  aside { flex: none; display: flex; flex-direction: column; min-height: 0; min-width: 0; padding: 0 8px 8px; border-right: 1px solid var(--line); background: var(--panel); }
  header { display: flex; align-items: center; flex: none; height: 58px; padding: 0 8px; }
  /* Over the headings of the parts, which are h2 too. */
  header .section { position: static; padding: 0; font-size: 16px; font-weight: 650; }
  .search { display: flex; padding-bottom: 8px; }
  .lens { position: relative; flex: 1; min-width: 0; }
  .lens svg { position: absolute; left: 11px; top: 50%; translate: 0 -50%; color: var(--muted); pointer-events: none; }
  .search input { min-height: 36px; padding-left: 34px; border-radius: 10px; border: 0; }
  .list { flex: 1; overflow-y: auto; padding-bottom: 12px; scrollbar-width: none; }

  /* Who is at home: a card on top of the list. */
  .hosts { display: grid; gap: 6px; }
  .hosts.pair { grid-template-columns: 1fr 1fr; }
  .host { min-width: 0; display: flex; flex-direction: column; align-items: center; gap: 2px; padding: 16px 10px 14px; border: 1px solid var(--line); border-radius: 12px; background: var(--raised); text-align: center; }
  .host:hover { border-color: var(--edge); background: var(--active); }
  .host[aria-current] { border-color: color-mix(in srgb, var(--own) 45%, transparent); background: color-mix(in srgb, var(--own) 12%, var(--raised)); }
  .host b { max-width: 100%; margin-top: 8px; }
  .host .about { max-width: 100%; }

  /* One row for every conversation: agent or group. */
  .agent { width: 100%; display: flex; align-items: center; gap: 12px; padding: 8px; border: 0; border-radius: 12px; background: none; text-align: left; }
  .agent:hover { background: var(--raised); }
  .agent[aria-current] { background: var(--active); }
  .agent:focus-visible, .host:focus-visible, .label:focus-visible { outline-offset: -2px; }
  /* The place of the face: the avatar is its own circle, with nothing behind it. */
  .tile { position: relative; flex: none; width: 40px; height: 40px; display: grid; place-items: center; }
  .tile.big { width: 52px; height: 52px; }
  .words { flex: 1; min-width: 0; display: flex; flex-direction: column; line-height: 1.4; }
  .line { display: flex; align-items: center; gap: 8px; }
  b { min-width: 0; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .news b { font-weight: 750; }
  time { margin-left: auto; flex: none; color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; }
  .unread { width: 7px; height: 7px; flex: none; margin-left: auto; border-radius: 50%; background: var(--own, var(--accent)); }
  .unread + time { margin-left: 0; }
  .about { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted); font-size: 13px; }
  .about.attention { color: var(--warn); }

  /* What is going on sits on the tile, the same place everywhere. */
  .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--accent); flex: none; }
  .dot.waiting { background: var(--warn); }
  .tile .dot { position: absolute; right: -2px; bottom: -2px; width: 10px; height: 10px; border: 2px solid var(--panel); }
  /* A group: two members, one over the other. */
  .stack { width: 30px; height: 30px; display: grid; }
  .stack > :global(span) { grid-area: 1 / 1; }
  .stack > :global(span:first-child) { align-self: start; justify-self: start; }
  .stack > :global(span:nth-child(2)) { align-self: end; justify-self: end; }

  /* The heading of a part of the list: it stays at the top while its rows scroll under it. */
  /* The spaces are parts of "Agentes": set in from it. */
  .space { padding-left: 10px; }
  h3 { position: sticky; top: 44px; z-index: 1; margin: 0; padding: 6px 0 2px; background: var(--panel); font-size: 13px; }
  h2 { position: sticky; top: 0; z-index: 2; display: flex; align-items: center; gap: 4px; margin: 0; padding: 12px 0 4px; background: var(--panel); font-size: 13px; }
  .label { display: flex; align-items: center; gap: 6px; min-height: 28px; padding: 0 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-weight: 500; }
  button.label:hover { color: var(--text); }
  .plus { width: 28px; height: 28px; flex: none; margin-left: auto; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .plus:hover { background: var(--raised); color: var(--text); }
  .folder { --own: var(--accent); position: relative; width: 100%; min-height: 28px; display: flex; align-items: center; gap: 8px; padding: 0 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-weight: 500; text-align: left; }
  .folder:hover { background: var(--raised); color: var(--text); }
  /* Where the dragged folder will land. */
  .folder.over::before { content: ""; position: absolute; inset: -4px 10px auto; height: 2px; border-radius: 1px; background: var(--accent); }
  .glyph { flex: none; }
  .folder .glyph { width: 15px; color: var(--own); }
  .chevron { flex: none; color: var(--muted); transition: transform 120ms; }
  [aria-expanded="true"] .chevron { transform: rotate(90deg); }
  .title { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .count { font-weight: 400; font-size: 12px; font-variant-numeric: tabular-nums; }
  .end { margin-left: auto; min-width: 0; display: flex; align-items: center; gap: 8px; }
  .says { color: color-mix(in srgb, var(--own, var(--accent)) 55%, light-dark(black, white)); font-size: 12px; font-weight: 500; white-space: nowrap; overflow: hidden; }
  .says.warn { color: var(--warn); }
  /* Who lives in the room, shoulder to shoulder. */
  .crowd { display: flex; align-items: center; flex: none; }
  .crowd :global(span + span) { margin-left: -6px; }
  .crowd .more { margin-left: 4px; color: var(--muted); font-size: 12px; font-weight: 500; }
  .empty { padding: 4px 8px; font-size: 13px; }

  .running { flex: none; padding: 6px 0 0; border-top: 1px solid var(--line); }
  .running button { display: flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 8px; border: 0; border-radius: 9px; background: none; color: var(--muted); text-align: left; }
  .running button:hover { background: var(--raised); color: var(--text); }
  .running .item { width: 100%; }
  .foot { display: flex; align-items: center; gap: 4px; }
  .running .active, .rest { flex: 1; min-width: 0; }
  .rest { padding: 0 8px; font-size: 13px; }
  .crowd:empty { display: none; }

  p, details { margin: 0; padding: 4px 8px; overflow-wrap: anywhere; }
</style>
