<!-- The board read as a list: one table for each status, the columns lined up
     from one to the next, to compare and sort what the columns of the board
     only stack. -->
<script lang="ts">
  import { colors } from "../lib/avatar";
  import { dueText, hueOf, overdue, priorities } from "../lib/boards";
  import { nameOf, nextSort, sorted, type Sort, type SortKey } from "../lib/list";
  import type { Agent, Card, Status } from "../lib/protocol";
  import Icon from "./Icon.svelte";
  import Person from "./Person.svelte";
  import PriorityIcon from "./PriorityIcon.svelte";
  import ProgressRing from "./ProgressRing.svelte";
  import StatusIcon from "./StatusIcon.svelte";

  let {
    board,
    statuses,
    cards,
    totals,
    filtering,
    agents,
    day,
    open,
    create,
    move,
    cardMenu,
    statusMenu,
    addStatus,
  }: {
    board: string;
    statuses: Status[];
    /** What passes the filters. */
    cards: Card[];
    /** How many each status has, filtered or not. */
    totals: Record<string, number>;
    filtering: boolean;
    agents: Agent[];
    day: string;
    open: (card: Card) => void;
    create: (status: string) => void;
    /** To the end of another status. */
    move: (card: string, status: string) => void;
    cardMenu: (card: Card, status: Status, x: number, y: number) => void;
    statusMenu: (event: MouseEvent, status: Status, index: number) => void;
    addStatus: () => void;
  } = $props();

  const columns: { key: SortKey | null; label: string; name: string }[] = [
    { key: "title", label: "Tarefa", name: "task" },
    { key: null, label: "Descrição", name: "about" },
    { key: "assignee", label: "Responsável", name: "who" },
    { key: "due", label: "Prazo", name: "due" },
    { key: "priority", label: "Prioridade", name: "priority" },
    { key: "progress", label: "Progresso", name: "progress" },
  ];

  let sort = $state.raw<Sort>(null);

  const key = () => `boards.folded.${board}`;
  const kept = (): string[] => JSON.parse(localStorage.getItem(key()) ?? "[]");
  let folded = $state.raw<string[]>(kept());
  $effect(() => {
    folded = kept();
  });
  function fold(id: string) {
    folded = folded.includes(id) ? folded.filter((f) => f !== id) : [...folded, id];
    localStorage.setItem(key(), JSON.stringify(folded));
  }

  // Dragging changes the status; the order inside one is arranged on the board.
  let dragged = $state.raw<Card | null>(null);
  let over = $state("");
  function hover(event: DragEvent, status: string) {
    if (!dragged || dragged.status === status) return void (over = "");
    event.preventDefault();
    over = status;
  }
  function drop(event: DragEvent, status: string) {
    event.preventDefault();
    if (dragged && dragged.status !== status) move(dragged.id, status);
    dragged = null;
    over = "";
  }
</script>

<div class="list">
  {#each statuses as status, index (status.id)}
    {const mine = $derived(sorted(cards.filter((c) => c.status === status.id), sort, agents))}
    {const shut = $derived(folded.includes(status.id))}
    <!-- svelte-ignore a11y_no_static_element_interactions ("Mover para" is the way without dragging) -->
    <section class={["group", over === status.id && "over"]} aria-label={status.name} ondragover={(e) => hover(e, status.id)} ondrop={(e) => drop(e, status.id)}>
      <header>
        <button type="button" class="fold" aria-expanded={!shut} onclick={() => fold(status.id)}>
          <span class={["chevron", shut && "shut"]}><Icon name="chevron" size={15} /></span>
          <StatusIcon {statuses} id={status.id} />
          <span class="name">{status.name}</span>
          <span class="count">{filtering ? `${mine.length} de ${totals[status.id] ?? 0}` : mine.length}</span>
        </button>
        <span class="spacer"></span>
        <button type="button" class="tool" title="Ações do status" aria-label="Ações do status {status.name}" aria-haspopup="menu" onclick={(e) => statusMenu(e, status, index)}><Icon name="dots" size={16} /></button>
        <button type="button" class="add" aria-label="Novo cartão em {status.name}" onclick={() => create(status.id)}><Icon name="plus" size={14} />Adicionar</button>
      </header>
      {#if !shut}
        <div class="table" role="table" aria-label="Cartões em {status.name}">
          {#if mine.length}
            <div class="row head" role="row">
              {#each columns as column (column.name)}
                <span class={column.name} role="columnheader" aria-sort={column.key && sort?.key === column.key ? (sort.down ? "descending" : "ascending") : undefined}>
                  {#if column.key}
                    <button type="button" class={["by", sort?.key === column.key && "on"]} onclick={() => (sort = nextSort(sort, column.key!))}>
                      {column.label}<Icon name={sort?.key === column.key ? (sort.down ? "down" : "up") : "sort"} size={12} />
                    </button>
                  {:else}{column.label}{/if}
                </span>
              {/each}
            </div>
            {#each mine as card (card.id)}
              <!-- svelte-ignore a11y_click_events_have_key_events (the title is a button) -->
              <div
                class={["row", "item", dragged?.id === card.id && "dragged"]}
                role="row"
                tabindex="-1"
                data-card={card.id}
                draggable="true"
                ondragstart={(e) => {
                  dragged = card;
                  e.dataTransfer!.setData("text/plain", card.id);
                  e.dataTransfer!.effectAllowed = "move";
                }}
                ondragend={() => ((dragged = null), (over = ""))}
                onclick={() => open(card)}
                oncontextmenu={(e) => {
                  e.preventDefault();
                  cardMenu(card, status, e.clientX, e.clientY);
                }}
              >
                <span class="task" role="cell">
                  <StatusIcon {statuses} id={status.id} />
                  <button class="title" title={card.title}>{card.title}</button>
                  {#each card.tags.slice(0, 2) as tag (tag)}<span class="tag" style:--hue={colors[hueOf(tag, colors.length)]}>{tag}</span>{/each}
                  {#if card.tags.length > 2}<span class="more-tags" title={card.tags.slice(2).join(", ")}>+{card.tags.length - 2}</span>{/if}
                </span>
                <span class="about" role="cell">
                  <span class="excerpt">{card.excerpt ?? ""}</span>
                  {#if card.commentCount}<span class="fact" title="Comentários"><Icon name="thread" size={12} />{card.commentCount}</span>{/if}
                  {#if card.attachmentCount}<span class="fact" title="Anexos"><Icon name="clip" size={12} />{card.attachmentCount}</span>{/if}
                </span>
                <span class="who" role="cell">
                  {#if card.assignee}<Person who={card.assignee} {agents} size={22} /><span>{nameOf(card.assignee, agents)}</span>{:else}<span class="none">Ninguém</span>{/if}
                </span>
                <span class={["due", overdue(card, status, day) && "late"]} role="cell">
                  {#if card.due}{#if overdue(card, status, day)}<span class="word">Venceu</span>{/if}{dueText(card.due, day)}{:else}<span class="none">Sem prazo</span>{/if}
                </span>
                <span class="priority" role="cell">
                  {#if card.priority}<PriorityIcon level={card.priority} />{priorities[card.priority]}{:else}<span class="none">Nenhuma</span>{/if}
                </span>
                <span class="progress" role="cell">
                  {#if card.checks}
                    <ProgressRing {...card.checks} />
                    <span title="{card.checks.done} de {card.checks.total} itens">{Math.round((card.checks.done / card.checks.total) * 100)}%</span>
                  {:else}<span class="none" title="Sem caixas de tarefa na descrição">–</span>{/if}
                </span>
              </div>
            {/each}
          {:else}
            <p class="empty">{filtering && totals[status.id] ? "Nada com estes filtros" : "Nenhum cartão neste status"}</p>
          {/if}
        </div>
      {/if}
    </section>
  {/each}
  <button type="button" class="new-status" onclick={addStatus}><Icon name="plus" size={14} />Adicionar status</button>
</div>

<style>
  .list { flex: 1; min-height: 0; overflow-y: auto; display: flex; flex-direction: column; gap: 20px; padding: 16px 16px 24px; container-type: inline-size; }
  .group { flex: none; }
  header { display: flex; align-items: center; gap: 6px; height: 34px; margin-bottom: 8px; }
  .fold { display: flex; align-items: center; gap: 9px; min-width: 0; min-height: 30px; padding: 0 8px 0 2px; border: 0; border-radius: 8px; background: none; font-size: 14px; font-weight: 650; }
  .fold:hover { background: var(--raised); }
  .chevron { display: flex; color: var(--muted); transition: rotate 160ms cubic-bezier(0.16, 1, 0.3, 1); }
  .shut { rotate: -90deg; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .count { color: var(--muted); font-weight: 500; font-variant-numeric: tabular-nums; }
  .add { display: flex; align-items: center; gap: 7px; height: 30px; padding: 0 12px; border: 1px solid var(--line); border-radius: 8px; background: var(--raised); font-size: 12.5px; font-weight: 500; }
  .add:hover { border-color: var(--edge); background: var(--active); }
  .tool :global(svg) { stroke-width: 2.6; }
  .tool { width: 30px; height: 30px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .tool:hover { background: var(--raised); color: var(--text); }
  .table { overflow: hidden; border: 1px solid var(--line); border-radius: 12px; }
  .over .table { border-color: color-mix(in srgb, var(--accent) 55%, transparent); background: color-mix(in srgb, var(--accent) 5%, transparent); }
  .row { display: grid; grid-template-columns: minmax(200px, 1.3fr) minmax(0, 1.5fr) 150px 110px 108px 82px; align-items: center; column-gap: 16px; padding: 0 14px; }
  .row > span { display: flex; align-items: center; gap: 8px; min-width: 0; white-space: nowrap; }
  .head { height: 36px; background: light-dark(#00000008, #ffffff08); color: var(--muted); font-size: 12px; font-weight: 500; }
  .by { display: flex; align-items: center; gap: 5px; padding: 0; border: 0; border-radius: 4px; background: none; color: inherit; font-weight: inherit; }
  .by:hover, .by.on { color: var(--text); }
  .by :global(svg) { opacity: 0.6; }
  .by.on :global(svg) { opacity: 1; }
  .item { height: 44px; border-top: 1px solid var(--line); font-size: 13px; cursor: pointer; }
  .item:hover { background: var(--raised); }
  .dragged { opacity: 0.45; }
  .title { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 0; border: 0; border-radius: 4px; background: none; font-weight: 500; }
  .title:active:not(:disabled) { transform: none; }
  .tag { flex: none; max-width: 90px; overflow: hidden; text-overflow: ellipsis; padding: 0 7px; border-radius: 6px; background: color-mix(in srgb, var(--hue) 18%, transparent); color: color-mix(in srgb, var(--hue) 45%, var(--text)); font-size: 11px; font-weight: 500; line-height: 18px; }
  .more-tags { flex: none; color: var(--muted); font-size: 11px; }
  .excerpt { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; color: var(--muted); }
  .fact { flex: none; display: inline-flex; align-items: center; gap: 4px; color: var(--muted); font-size: 11.5px; }
  .who > span:last-child { overflow: hidden; text-overflow: ellipsis; }
  .due, .progress { font-variant-numeric: tabular-nums; }
  .late { color: var(--danger); font-weight: 600; }
  .word { margin-right: -4px; }
  .none { color: var(--muted); }
  .empty { margin: 0; padding: 14px; color: var(--muted); font-size: 12.5px; }
  .new-status { flex: none; align-self: flex-start; display: flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 14px; border: 1px dashed var(--edge); border-radius: 10px; background: none; color: var(--muted); font-size: 13px; }
  .new-status:hover { background: var(--raised); color: var(--text); }
  /* Narrower, the columns that say least give way first. */
  @container (max-width: 980px) {
    .row { grid-template-columns: minmax(180px, 1fr) 140px 100px 100px 70px; }
    .about { display: none !important; }
  }
  /* Between the two, the title takes what the second tag had. */
  @container (min-width: 701px) and (max-width: 1120px) {
    .row { grid-template-columns: minmax(230px, 1.6fr) minmax(0, 1fr) 118px 104px 92px 58px; column-gap: 12px; }
    .tag ~ .tag { display: none; }
  }
  @container (min-width: 701px) and (max-width: 980px) {
    .row { grid-template-columns: minmax(180px, 1fr) 128px 104px 92px 58px; }
  }
  @container (max-width: 700px) {
    .row { grid-template-columns: minmax(0, 1fr) 24px 76px 14px; column-gap: 10px; }
    .who .none, .word { display: none; }
    .progress, .tag, .more-tags { display: none !important; }
    .who > span:last-child:not(:first-child), .priority { font-size: 0; }
    .head .who, .head .priority { display: none !important; }
    .head { grid-template-columns: minmax(0, 1fr) 76px; }
  }
</style>
