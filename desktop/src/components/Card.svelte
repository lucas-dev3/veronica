<!-- One card in its column. -->
<script lang="ts">
  import { colors } from "../lib/avatar";
  import { dueText, hueOf, overdue, priorities, USER } from "../lib/boards";
  import type { Agent, Card, Status } from "../lib/protocol";
  import { displayName, lastName, shortTime } from "../lib/view";
  import Icon from "./Icon.svelte";
  import Person from "./Person.svelte";
  import PriorityIcon from "./PriorityIcon.svelte";
  import ProgressRing from "./ProgressRing.svelte";

  let {
    card,
    status,
    agents,
    day,
    open,
    menu,
  }: { card: Card; status: Status; agents: Agent[]; day: string; open: () => void; menu: (x: number, y: number) => void } = $props();

  const late = $derived(overdue(card, status, day));
  const nameOf = (who: string) => (who === USER ? "Você" : displayName(lastName(who)));
</script>

<!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events (the title and the menu are buttons) -->
<div
  class={["card", late && "late", status.done && "finished"]}
  onclick={(e) => !(e.target as Element).closest(".more") && open()}
  oncontextmenu={(e) => {
    e.preventDefault();
    menu(e.clientX, e.clientY);
  }}
>
  {#if card.tags.length}
    <div class="tags">
      {#each card.tags as tag (tag)}<span class="tag" style:--hue={colors[hueOf(tag, colors.length)]}>{tag}</span>{/each}
    </div>
  {/if}
  <div class="head">
    <button class="title">{card.title}</button>
    <button
      class="more"
      aria-label="Ações do cartão {card.title}"
      title="Mover e outras ações"
      aria-haspopup="menu"
      onclick={(e) => {
        const box = e.currentTarget.getBoundingClientRect();
        menu(box.left, box.bottom + 4);
      }}
    >
      <Icon name="dots" />
    </button>
  </div>

  <div class="foot">
    <div class="meta">
      {#if card.priority}
        <span class="fact" role="img" aria-label="Prioridade {priorities[card.priority].toLowerCase()}" title="Prioridade {priorities[card.priority].toLowerCase()}"><PriorityIcon level={card.priority} /></span>
      {/if}
      {#if card.due}
        <span class="fact due"><Icon name="calendar" size={13} /><span class="sr">{late ? "Venceu" : "Vence"} </span>{dueText(card.due, day)}</span>
      {/if}
      {#if card.checks}
        {const ticked = $derived(`${card.checks.done} de ${card.checks.total} itens feitos`)}
        <span class="fact" role="img" aria-label={ticked} title={ticked}><ProgressRing {...card.checks} size={13} />{card.checks.done}/{card.checks.total}</span>
      {:else if card.hasDescription}
        <span class="fact"><Icon name="text" size={14} label="Tem descrição" /></span>
      {/if}
      {#if card.commentCount}
        {const said = $derived(card.commentCount === 1 ? "1 comentário" : `${card.commentCount} comentários`)}
        <span class="fact" role="img" aria-label={said} title={said}><Icon name="thread" size={13} />{card.commentCount}</span>
      {/if}
      {#if card.attachmentCount}
        {const held = $derived(card.attachmentCount === 1 ? "1 anexo" : `${card.attachmentCount} anexos`)}
        <span class="fact" role="img" aria-label={held} title={held}><Icon name="clip" size={13} />{card.attachmentCount}</span>
      {/if}
      <span class="by" title="Criado por {nameOf(card.createdBy)}, {shortTime(card.created)}">{nameOf(card.updatedBy)}, {shortTime(card.updated)}</span>
    </div>
    {#if card.assignee}
      <span class="who" role="img" aria-label="Responsável: {nameOf(card.assignee)}" title="Responsável: {nameOf(card.assignee)}"><Person who={card.assignee} {agents} size={22} /></span>
    {/if}
  </div>
</div>

<style>
  .card { padding: 11px 11px 10px 13px; border: 1px solid var(--line); border-radius: 12px; background: var(--raised); box-shadow: 0 1px 2px light-dark(#00000026, #0006); cursor: grab; transition: border-color 120ms, background-color 120ms, box-shadow 120ms; }
  .card:hover { border-color: var(--edge); background: light-dark(#ffffff, #1c1c1f); box-shadow: 0 6px 16px light-dark(#00000026, #0007); }
  .card.late { border-color: color-mix(in srgb, var(--danger) 40%, transparent); }
  .tags { display: flex; flex-wrap: wrap; gap: 5px; margin-bottom: 8px; }
  .tag { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 1px 8px; border-radius: 6px; background: color-mix(in srgb, var(--hue) 18%, transparent); color: color-mix(in srgb, var(--hue) 45%, var(--text)); font-size: 11.5px; font-weight: 500; }
  .head { display: flex; align-items: flex-start; gap: 6px; }
  .title { flex: 1; min-width: 0; padding: 0; border: 0; border-radius: 4px; background: none; text-align: left; overflow-wrap: anywhere; font-weight: 500; line-height: 1.45; cursor: inherit; }
  .finished .title { color: light-dark(#45474d, #c2c3c7); }
  .title:active:not(:disabled) { transform: none; }
  .more { flex: none; width: 24px; height: 24px; margin: -2px -4px 0 0; display: grid; place-items: center; border: 0; border-radius: 6px; background: none; color: var(--muted); opacity: 0; }
  .card:hover .more, .card:focus-within .more { opacity: 1; }
  @media (hover: none) { .more { opacity: 1; } }
  .more:hover { background: light-dark(#00000012, #ffffff14); color: var(--text); }
  .more :global(svg) { stroke-width: 2.4; }
  .foot { display: flex; align-items: flex-end; justify-content: space-between; gap: 8px; margin-top: 10px; color: var(--muted); font-size: 12px; }
  .meta { min-width: 0; display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; min-height: 22px; }
  .fact { display: inline-flex; align-items: center; gap: 5px; }
  .late .due { padding: 1px 7px; border-radius: 6px; background: color-mix(in srgb, var(--danger) 18%, transparent); color: var(--danger); font-weight: 600; }
  .by { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-variant-numeric: tabular-nums; }
  .who { flex: none; display: flex; }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
</style>
