<!-- A due date chosen on a calendar. In place of the date box of the system,
     which follows no theme and reads a date typed by halves as none. -->
<script lang="ts">
  import { tick } from "svelte";
  import { dueText, later, monthDays, shiftDay, shiftMonth } from "../lib/boards";
  import { place } from "../lib/popover";
  import Icon from "./Icon.svelte";

  let { value, day, pick, disabled = false }: { value: string; day: string; pick: (date: string) => void; disabled?: boolean } = $props();

  const months = ["Janeiro", "Fevereiro", "Março", "Abril", "Maio", "Junho", "Julho", "Agosto", "Setembro", "Outubro", "Novembro", "Dezembro"];
  const id = $props.id();
  let button: HTMLButtonElement;
  let panel: HTMLDivElement;
  let open = $state(false);
  let where = $state.raw({ left: 0, top: 0 });
  /** The day the keyboard is on: its month is the one drawn. */
  let at = $state("");
  const month = $derived(at.slice(0, 7));
  const days = $derived(month ? monthDays(month) : []);
  const title = $derived(month ? `${months[Number(month.slice(5)) - 1]} de ${month.slice(0, 4)}` : "");
  const full = (date: string) => `${Number(date.slice(8))} de ${months[Number(date.slice(5, 7)) - 1].toLowerCase()} de ${date.slice(0, 4)}`;

  const focus = () => panel.querySelector<HTMLButtonElement>(`[data-day="${at}"]`)?.focus();

  async function toggled(event: ToggleEvent) {
    open = event.newState === "open";
    if (!open) return;
    at = value || day;
    await tick();
    where = place(button, panel);
    focus();
  }

  function choose(date: string) {
    panel.hidePopover();
    button.focus();
    if (date !== value) pick(date);
  }

  async function keys(event: KeyboardEvent) {
    if (!(event.target as HTMLElement).dataset.day) return;
    const steps: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };
    let next: string;
    if (event.key in steps) next = shiftDay(at, steps[event.key]);
    else if (event.key === "PageUp") next = shiftMonth(at, -1);
    else if (event.key === "PageDown") next = shiftMonth(at, 1);
    else return;
    event.preventDefault();
    at = next;
    await tick();
    focus();
  }
</script>

<svelte:window onresize={() => open && panel.hidePopover()} />

<button bind:this={button} type="button" class={["trigger", !value && "unset"]} {disabled} popovertarget={id} aria-haspopup="dialog" aria-expanded={open} aria-label="Prazo: {value ? full(value) : 'sem prazo'}">
  <Icon name="calendar" size={15} />
  <span>{value ? dueText(value, day) : "Sem prazo"}</span>
  <Icon name="chevron" size={14} />
</button>

<div bind:this={panel} {id} popover="auto" class="panel" role="dialog" tabindex="-1" aria-label="Escolher o prazo" ontoggle={toggled} onkeydown={keys} style:left="{where.left}px" style:top="{where.top}px">
  <div class="quick">
    {#each [["Hoje", 0], ["Amanhã", 1], ["Em 7 dias", 7]] as const as [name, ahead] (name)}
      <button type="button" aria-pressed={value === later(ahead)} onclick={() => choose(later(ahead))}>{name}</button>
    {/each}
  </div>
  <div class="month">
    <button type="button" class="step back" aria-label="Mês anterior" onclick={() => (at = shiftMonth(at, -1))}><Icon name="chevron" size={15} /></button>
    <b aria-live="polite">{title}</b>
    <button type="button" class="step forward" aria-label="Mês seguinte" onclick={() => (at = shiftMonth(at, 1))}><Icon name="chevron" size={15} /></button>
  </div>
  <div class="grid">
    {#each ["D", "S", "T", "Q", "Q", "S", "S"] as name, i (i)}<span aria-hidden="true">{name}</span>{/each}
    {#each days as date (date)}
      <button type="button" data-day={date} tabindex={date === at ? 0 : -1} class={[date.slice(0, 7) !== month && "outside", date === day && "today"]} aria-label={full(date)} aria-pressed={date === value} onclick={() => choose(date)}>{Number(date.slice(8))}</button>
    {/each}
  </div>
  {#if value}<button type="button" class="clear" onclick={() => choose("")}>Tirar o prazo</button>{/if}
</div>

<style>
  .trigger { display: flex; align-items: center; gap: 8px; width: 100%; min-height: 34px; padding: 0 9px 0 11px; border: 1px solid var(--line); border-radius: 9px; background: var(--raised); text-align: left; font-variant-numeric: tabular-nums; }
  .trigger:hover:not(:disabled) { border-color: var(--edge); background: var(--active); }
  .trigger span { flex: 1; }
  .trigger > :global(svg) { color: var(--muted); }
  .unset { color: var(--muted); }
  .panel { position: fixed; inset: auto; width: 264px; margin: 0; padding: 10px; color: var(--text); background: var(--raised); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 10px 30px light-dark(#00000026, #0009); }
  .panel:popover-open { animation: fade 100ms ease-out; }
  .panel button { border: 0; border-radius: 8px; background: none; }
  .panel button:hover { background: var(--active); }
  .quick { display: flex; gap: 4px; padding-bottom: 8px; border-bottom: 1px solid var(--line); }
  .quick button { flex: 1; min-height: 28px; font-size: 12.5px; }
  .quick button[aria-pressed="true"] { background: var(--active); font-weight: 600; }
  .month { display: flex; align-items: center; justify-content: space-between; padding: 8px 0 4px; font-size: 13px; }
  .step { width: 28px; height: 28px; display: grid; place-items: center; color: var(--muted); }
  .back { rotate: 90deg; }
  .forward { rotate: -90deg; }
  .grid { display: grid; grid-template-columns: repeat(7, 1fr); gap: 2px; text-align: center; font-variant-numeric: tabular-nums; }
  .grid span { color: var(--muted); font-size: 11px; line-height: 24px; }
  .grid button { height: 32px; padding: 0; font-size: 12.5px; }
  .grid .outside { color: var(--muted); }
  .grid .today { box-shadow: inset 0 0 0 1px var(--edge); font-weight: 700; color: var(--accent); }
  .grid button[aria-pressed="true"] { background: var(--accent); color: var(--on-accent); font-weight: 700; }
  .clear { width: 100%; min-height: 30px; margin-top: 8px; color: var(--muted); font-size: 12.5px; }
</style>
