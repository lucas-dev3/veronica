<!-- The kanban: the board chosen, seen as a list or as columns. -->
<script module lang="ts">
  import type { Kept } from "./CardPage.svelte";

  /** A card left half written when the section was left. */
  let interrupted: { board: string; page: { id?: string; status: string }; kept: Kept } | null = null;

  const keptFor = (page: object) => (interrupted?.page === page ? interrupted.kept : undefined);
</script>

<script lang="ts">
  import { onDestroy, tick, untrack } from "svelte";
  import { dropIndex, filterCards, noFilter, priorities, tagsOf, today, USER, type Filter } from "../lib/boards";
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import { displayName, lastName } from "../lib/view";
  import type { Agent, BoardSummary, BoardView, Card as BoardCard, Status } from "../lib/protocol";
  import BoardList from "./BoardList.svelte";
  import Card from "./Card.svelte";
  import CardPage from "./CardPage.svelte";
  import Confirm from "./Confirm.svelte";
  import Icon from "./Icon.svelte";
  import Menu, { type Item } from "./Menu.svelte";
  import NameDialog from "./NameDialog.svelte";
  import Person from "./Person.svelte";
  import Picker from "./Picker.svelte";
  import PriorityIcon from "./PriorityIcon.svelte";
  import StatusDialog from "./StatusDialog.svelte";
  import StatusIcon from "./StatusIcon.svelte";

  let {
    boards,
    board,
    agents,
    client,
    closed,
  }: {
    boards: BoardSummary[];
    /** What the engine sends of the open one. */
    board: BoardView | null;
    agents: Agent[];
    client: Client;
    /** The section left the screen: what it showed gets old. */
    closed: () => void;
  } = $props();

  const LAST = "boards.last";
  let wanted = $state(localStorage.getItem(LAST) ?? "");
  const current = $derived(boards.find((b) => b.id === wanted) ?? boards[0]);
  const currentId = $derived(current?.id);
  const shownId = $derived(board?.id);
  const shown = $derived(shownId === currentId ? board : null);

  let notice = $state("");
  async function call(method: string, params: object) {
    notice = "";
    try {
      await client.call(method, params);
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  // Also after the engine restarts: it forgets which board was open.
  $effect(() => {
    const id = currentId;
    if (!id || shownId === id) return;
    localStorage.setItem(LAST, id);
    untrack(() => call("board.open", { id }));
  });

  onDestroy(() => {
    client.call("board.close").catch(() => {});
    closed();
  });

  const VIEW = "boards.view";
  let mode = $state(localStorage.getItem(VIEW) === "board" ? "board" : "list");
  function see(next: "list" | "board") {
    mode = next;
    localStorage.setItem(VIEW, next);
  }

  const totals = $derived(Object.fromEntries((shown?.statuses ?? []).map((s) => [s.id, shown!.cards.filter((c) => c.status === s.id).length])));

  let filter = $state.raw<Filter>(noFilter);
  const narrow = (more: Partial<Filter>) => (filter = { ...filter, ...more });
  const filtering = $derived(!!filter.text.trim() || !!filter.tag || filter.priority !== null || filter.assignee !== null);
  const found = $derived(shown ? filterCards(shown.cards, filter) : []);
  // What can be asked for is what the cards have, plus what is already asked.
  const tags = $derived(tagsOf([...(shown?.cards.flatMap((c) => c.tags) ?? []), filter.tag].join(",")));
  const people = $derived([...new Set([...(shown?.cards.map((c) => c.assignee) ?? []), filter.assignee ?? ""])].filter((a) => a && a !== USER));

  function choose(id: string) {
    notice = "";
    filter = noFilter;
    wanted = id;
    localStorage.setItem(LAST, id);
  }

  let naming = $state.raw<{ title: string; value?: string; action: string; max: number; save: (name: string) => Promise<unknown> } | null>(null);
  let asking = $state.raw<{ title: string; text: string; action: string; run: () => void } | null>(null);
  let menu = $state.raw<{ x: number; y: number; label: string; items: Item[] } | null>(null);

  const create = () =>
    (naming = {
      title: "Novo quadro",
      action: "Criar",
      max: 60,
      save: async (name) => choose((await client.call<{ id: string }>("board.create", { name })).id),
    });

  /** The status being deleted, by id: it may change while the dialog is up. */
  let deleting = $state("");
  const doomed = $derived(shown?.statuses.find((s) => s.id === deleting));

  const addStatus = (board: string) =>
    (naming = { title: "Novo status", action: "Adicionar", max: 40, save: (name) => client.call("status.add", { board, name }) });

  function statusItems({ id, name, done }: Status, index: number, count: number): Item[] {
    const list: Item[] = [
      { label: "Renomear status", icon: icons.edit, run: () => (naming = { title: "Renomear status", value: name, action: "Salvar", max: 40, save: (name) => client.call("status.update", { id, name }) }) },
      { label: done ? "Desmarcar conclusão" : "Marcar como conclusão", icon: icons.check, run: () => call("status.update", { id, done: !done }) },
    ];
    if (index > 0) list.push({ label: "Mover para a esquerda", icon: icons.back, line: true, run: () => call("status.move", { id, index: index - 1 }) });
    if (index < count - 1) list.push({ label: "Mover para a direita", icon: icons.forward, line: index === 0, run: () => call("status.move", { id, index: index + 1 }) });
    list.push({ label: "Apagar status", icon: icons.trash, line: true, danger: true, run: () => (deleting = id) });
    return list;
  }

  // The day turns with the section open.
  let day = $state(today());
  const clock = setInterval(() => (day = today()), 60_000);
  onDestroy(() => clearInterval(clock));

  async function move(id: string, status: string, index?: number) {
    await call("card.move", { id, status, index });
    await tick();
    // The card is drawn again in its new place: the keyboard goes with it.
    if (document.activeElement === document.body) document.querySelector<HTMLElement>(`[data-card="${id}"] button`)?.focus();
  }

  /** The card on its page: an existing one, or a new one of a column. */
  let editing = $state.raw<{ id?: string; status: string } | null>(null);

  // Back to what was being written, once its board is on screen.
  $effect(() => {
    if (!interrupted || interrupted.board !== shownId) return;
    editing = interrupted.page;
  });

  async function closeCard() {
    const id = editing?.id;
    editing = null;
    await tick();
    if (id) document.querySelector<HTMLElement>(`[data-card="${id}"] button`)?.focus();
  }
  const finished = $derived(shown ? shown.cards.filter((c) => shown!.statuses.some((s) => s.id === c.status && s.done)).length : 0);

  const cardItems = (card: BoardCard, status: Status, statuses: Status[]): Item[] => [
    { label: "Abrir cartão", icon: icons.edit, run: () => (editing = { id: card.id, status: status.id }) },
    ...statuses.filter((s) => s.id !== status.id).map((s, i) => ({ label: `Mover para ${s.name}`, icon: icons.forward, line: i === 0, run: () => move(card.id, s.id) })),
  ];

  // Dragging: the card in the hand, and where it would fall.
  let dragged = $state("");
  let over = $state.raw<{ status: string; card: string | null; after: boolean } | null>(null);

  function hover(event: DragEvent, status: string, card: string | null) {
    if (!dragged) return;
    event.preventDefault();
    event.stopPropagation();
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    over = { status, card, after: event.clientY > box.top + box.height / 2 };
  }

  function drop(event: DragEvent) {
    event.preventDefault();
    if (dragged && over && shown) {
      const column = shown.cards.filter((c) => c.status === over!.status).map((c) => c.id);
      const index = dropIndex(column, dragged, over.card, over.after);
      if (index !== null) move(dragged, over.status, index);
    }
    dragged = "";
    over = null;
  }

  /** A menu under the button that opened it. */
  function under(event: MouseEvent, label: string, items: Item[]) {
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    menu = { x: box.left, y: box.bottom + 4, label, items };
  }

  function boardItems({ id, name, cards }: BoardSummary): Item[] {
    return [
      { label: "Renomear quadro", icon: icons.edit, run: () => (naming = { title: "Renomear quadro", value: name, action: "Salvar", max: 60, save: (name) => client.call("board.rename", { id, name }) }) },
      {
        label: "Apagar quadro",
        icon: icons.trash,
        line: true,
        danger: true,
        run: () =>
          (asking = {
            title: `Apagar ${name}?`,
            text: `O quadro, os status e ${cards === 0 ? "nenhum cartão (está vazio)" : cards === 1 ? "1 cartão" : `os ${cards} cartões`} são apagados. Não há como desfazer.`,
            action: "Apagar",
            run: () => call("board.delete", { id }),
          }),
      },
    ];
  }
</script>

{#snippet icon(path: string, size: number)}
  <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={path} /></svg>
{/snippet}

{#if menu}<Menu {...menu} close={() => (menu = null)} />{/if}
{#if naming}<NameDialog {...naming} close={() => (naming = null)} />{/if}
{#if asking}<Confirm {...asking} close={() => (asking = null)} />{/if}
{#if doomed && shown}
  <StatusDialog
    status={doomed}
    cards={shown.cards.filter((c) => c.status === doomed.id).length}
    others={shown.statuses.filter((s) => s.id !== doomed.id)}
    remove={(moveTo) => client.call("status.delete", { id: doomed.id, moveTo })}
    close={() => (deleting = "")}
  />
{/if}

<section class="boards" aria-label="Quadros">
  {#if editing && shown}
    {const page = $derived(editing!)}
    {#key editing}
      <CardPage
        {...page}
        board={current.name}
        statuses={shown.statuses}
        live={shown.cards.find((c) => c.id === page.id)}
        known={tags.filter(Boolean)}
        kept={() => keptFor(page)}
        keep={(kept) => (interrupted = kept && { board: currentId!, page, kept })}
        {day}
        {client}
        {agents}
        close={closeCard}
      />
    {/key}
  {/if}
  <!-- The board stays drawn under the page, to come back where it was. -->
  <div class="board" inert={!!editing}>
  {#if !current}
    <div class="empty">
      <h1>Nenhum quadro ainda</h1>
      <p class="muted">Um quadro acompanha cartões por etapa, os seus e os dos agentes. Ele começa com A fazer, Fazendo e Feito, e você muda como quiser.</p>
      <button class="primary" onclick={create}>Criar o primeiro quadro</button>
    </div>
  {:else}
    <header class="chat-head">
      <select class="picker" aria-label="Quadro" value={current.id} onchange={(e) => choose(e.currentTarget.value)}>
        {#each boards as b (b.id)}<option value={b.id}>{b.name}</option>{/each}
      </select>
      <button class="act" aria-label="Ações do quadro" title="Ações do quadro" aria-haspopup="menu" onclick={(e) => under(e, `Ações de ${current.name}`, boardItems(current))}>{@render icon(icons.dots, 18)}</button>
      {#if shown?.cards.length}
        <span class="muted total">{shown.cards.length} {shown.cards.length === 1 ? "cartão" : "cartões"}, {finished} {finished === 1 ? "concluído" : "concluídos"}</span>
      {/if}
      <span class="spacer"></span>
      <button class="pill" onclick={create}>Novo quadro</button>
      {#if shown}
        <button class="primary" onclick={() => (editing = { status: shown.statuses[0].id })}>Novo cartão</button>
      {/if}
    </header>
    {#if notice}<p class="notice error" role="alert">{notice}</p>{/if}
    {#if shown}
      <div class="toolbar">
      <div class="views" role="group" aria-label="Visão do quadro">
        <button type="button" aria-pressed={mode === "list"} onclick={() => see("list")}><Icon name="rows" size={15} />Lista</button>
        <button type="button" aria-pressed={mode === "board"} onclick={() => see("board")}><Icon name="columns" size={15} />Quadro</button>
      </div>
      <span class="spacer"></span>
      <div class="filters" role="search" aria-label="Filtrar cartões">
        <label class="search">
          <Icon name="search" size={15} />
          <input aria-label="Buscar cartão" placeholder="Buscar cartão" value={filter.text} oninput={(e) => narrow({ text: e.currentTarget.value })} />
        </label>
        <Picker label="Etiqueta" value={filter.tag} active={!!filter.tag} options={[{ value: "", label: "Qualquer etiqueta" }, ...tags.filter(Boolean).map((t) => ({ value: t, label: t }))]} pick={(tag) => narrow({ tag })} />
        <Picker label="Prioridade" value={filter.priority} active={filter.priority !== null} options={[{ value: null, label: "Qualquer prioridade" }, ...([3, 2, 1, 0] as const).map((level) => ({ value: level, label: priorities[level] }))]} pick={(priority) => narrow({ priority })}>
          {#snippet lead(level)}{#if level}<PriorityIcon {level} />{/if}{/snippet}
        </Picker>
        <Picker label="Responsável" value={filter.assignee} active={filter.assignee !== null} options={[{ value: null, label: "Qualquer responsável" }, { value: "", label: "Ninguém" }, { value: USER, label: "Você" }, ...people.map((path) => ({ value: path, label: displayName(lastName(path)) }))]} pick={(assignee) => narrow({ assignee })}>
          {#snippet lead(who)}{#if who !== null}<Person {who} {agents} size={18} />{/if}{/snippet}
        </Picker>
        {#if filtering}
          <button class="pill" onclick={() => (filter = noFilter)}>Limpar filtros</button>
          <span class="muted" role="status">{found.length} de {shown.cards.length} {shown.cards.length === 1 ? "cartão" : "cartões"}</span>
        {/if}
      </div>
      </div>
      {#if mode === "list"}
        <BoardList
          board={shown.id}
          statuses={shown.statuses}
          cards={found}
          {totals}
          {filtering}
          {agents}
          {day}
          open={(card) => (editing = { id: card.id, status: card.status })}
          create={(status) => (editing = { status })}
          {move}
          cardMenu={(card, status, x, y) => (menu = { x, y, label: `Ações de ${card.title}`, items: cardItems(card, status, shown.statuses) })}
          statusMenu={(e, status, index) => under(e, `Ações de ${status.name}`, statusItems(status, index, shown.statuses.length))}
          addStatus={() => addStatus(shown.id)}
        />
      {:else}
      <div class="columns">
        {#each shown.statuses as status, index (status.id)}
          {const all = $derived(shown.cards.filter((c) => c.status === status.id))}
          {const cards = $derived(found.filter((c) => c.status === status.id))}
          <!-- svelte-ignore a11y_no_static_element_interactions ("Mover para" is the way without dragging) -->
          <section
            class={["column", over?.status === status.id && "over"]}
            aria-label={status.name}
            ondragover={(e) => hover(e, status.id, null)}
            ondrop={drop}
          >
            <header>
              <span class="glyph" role={status.done ? "img" : undefined} aria-label={status.done ? "Conclui" : undefined} title={status.done ? "Cartões aqui estão concluídos" : undefined}><StatusIcon statuses={shown.statuses} id={status.id} /></span>
              <h2>{status.name}</h2>
              <span class="count">{filtering ? `${cards.length} de ${all.length}` : all.length}</span>
              <span class="spacer"></span>
              <button class="tool" aria-label="Ações do status {status.name}" title="Ações do status" aria-haspopup="menu" onclick={(e) => under(e, `Ações de ${status.name}`, statusItems(status, index, shown.statuses.length))}>{@render icon(icons.dots, 16)}</button>
            </header>
            <ul>
              {#if !cards.length}
                <li class="none">{filtering && all.length ? "Nada com estes filtros" : dragged ? "Solte aqui" : "Nenhum cartão"}</li>
              {/if}
              {#each cards as card (card.id)}
                <li
                  data-card={card.id}
                  class={[dragged === card.id && "dragged", over?.card === card.id && dragged !== card.id && (over.after ? "after" : "before")]}
                  draggable="true"
                  ondragstart={(e) => {
                    dragged = card.id;
                    e.dataTransfer!.setData("text/plain", card.id);
                    e.dataTransfer!.effectAllowed = "move";
                  }}
                  ondragover={(e) => hover(e, status.id, card.id)}
                  ondragend={() => ((dragged = ""), (over = null))}
                >
                  <Card
                    {card}
                    {status}
                    {agents}
                    {day}
                    open={() => (editing = { id: card.id, status: status.id })}
                    menu={(x, y) => (menu = { x, y, label: `Ações de ${card.title}`, items: cardItems(card, status, shown.statuses) })}
                  />
                </li>
              {/each}
            </ul>
            <button class="new" aria-label="Novo cartão em {status.name}" onclick={() => (editing = { status: status.id })}>{@render icon(icons.plus, 15)} Novo cartão</button>
          </section>
        {/each}
        <button class="add" onclick={() => addStatus(shown.id)}>{@render icon(icons.plus, 15)} Adicionar status</button>
      </div>
      {/if}
    {:else}
      <p class="muted loading">Abrindo o quadro…</p>
    {/if}
  {/if}
  </div>
</section>

<style>
  .boards { position: relative; flex: 1; min-width: 0; min-height: 0; display: flex; flex-direction: column; }
  .board { flex: 1; min-height: 0; display: flex; flex-direction: column; }
  .empty { margin: auto; max-width: 420px; padding: 24px; text-align: center; }
  h1 { margin: 0 0 8px; font-size: 22px; font-weight: 500; letter-spacing: -0.01em; }
  .empty p { margin: 0 0 20px; text-wrap: balance; }
  .chat-head { padding-left: 16px; gap: 6px; }
  .picker { min-width: 0; max-width: 360px; min-height: 36px; padding: 0 6px; border: 1px solid transparent; border-radius: 9px; background: var(--canvas); font-size: 16px; font-weight: 650; text-overflow: ellipsis; cursor: pointer; }
  .picker:hover { border-color: var(--line); background: var(--raised); }
  option { background: var(--raised); font-size: 14px; font-weight: 400; }
  .act { flex: none; }
  .notice { margin: 0; padding: 10px 16px; border-bottom: 1px solid var(--line); }
  .loading { margin: auto; }
  .total { font-size: 12.5px; white-space: nowrap; font-variant-numeric: tabular-nums; }
  .toolbar { flex: none; display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 10px 16px; border-bottom: 1px solid var(--line); }
  .views { display: flex; gap: 2px; height: auto; padding: 3px; border: 1px solid var(--line); border-radius: 11px; }
  .views button { display: flex; align-items: center; gap: 7px; height: 28px; margin: 0; padding: 0 12px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-size: 13px; font-weight: 600; }
  .views button:hover { color: var(--text); }
  .views button[aria-pressed="true"] { background: var(--active); color: var(--text); }
  .filters { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; font-size: 13px; }
  .search { display: flex; align-items: center; gap: 8px; width: 220px; height: 34px; padding: 0 10px; border: 1px solid var(--line); border-radius: 9px; color: var(--muted); }
  .search:focus-within { border-color: color-mix(in srgb, var(--accent) 55%, transparent); }
  .search input { flex: 1; min-width: 0; border: 0; background: none; outline: none; color: var(--text); }
  .columns { flex: 1; min-height: 0; display: flex; gap: 12px; padding: 12px; overflow-x: auto; }
  .column { flex: 0 0 292px; min-height: 0; display: flex; flex-direction: column; border-radius: 14px; background: light-dark(#f0f0f2, #121214); border: 1px solid transparent; }
  .column > header { display: flex; align-items: center; gap: 8px; min-height: 44px; padding: 6px 6px 6px 12px; }
  h2 { min-width: 0; margin: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; font-weight: 650; }
  .glyph { display: flex; }
  .none { padding: 18px 8px; border: 1px dashed var(--line); border-radius: 12px; color: var(--muted); font-size: 12.5px; text-align: center; }
  .count { color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; }
  .new { flex: none; display: flex; align-items: center; gap: 8px; min-height: 36px; margin: 0 8px 8px; padding: 0 8px; border: 0; border-radius: 9px; background: none; color: var(--muted); text-align: left; }
  .new:hover { background: var(--raised); color: var(--text); }
  .tool { flex: none; width: 28px; height: 28px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .tool:hover { background: var(--raised); color: var(--text); }
  .add { flex: none; align-self: flex-start; display: flex; align-items: center; gap: 8px; min-height: 44px; padding: 0 14px; border: 1px dashed var(--edge); border-radius: 12px; background: none; color: var(--muted); }
  .add:hover { background: var(--raised); color: var(--text); }
  .column.over { border-color: color-mix(in srgb, var(--accent) 45%, transparent); background: color-mix(in srgb, var(--accent) 5%, light-dark(#f0f0f2, #121214)); }
  li { position: relative; flex: none; }
  li.dragged { opacity: 0.45; }
  /* Where the dragged card will fall. */
  li.before::before, li.after::after { content: ""; position: absolute; left: 0; right: 0; height: 2px; border-radius: 1px; background: var(--accent); }
  li.before::before { top: -4px; }
  li.after::after { bottom: -4px; }
  ul { flex: 0 1 auto; min-height: 0; overflow-y: auto; margin: 0; padding: 4px 8px 8px; list-style: none; display: flex; flex-direction: column; gap: 8px; }
</style>
