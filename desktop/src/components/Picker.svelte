<!-- A choice among a few, with a drawing beside each: in place of the select of
     the system, which draws none and follows no theme. The list is a popover, so
     it also opens over a dialog. -->
<script lang="ts" generics="T extends string | number | null">
  import { tick, type Snippet } from "svelte";
  import { place } from "../lib/popover";
  import Icon from "./Icon.svelte";

  let {
    label,
    value,
    options,
    pick,
    lead,
    caption,
    disabled = false,
    active = false,
    search = false,
    wide = false,
  }: {
    label: string;
    value: T;
    /** `note` says more beside the label; `group` heads the ones that share it. */
    options: { value: T; label: string; note?: string; group?: string }[];
    /** A box to narrow a long list. */
    search?: boolean;
    pick: (value: T) => void;
    lead?: Snippet<[T]>;
    /** What the button says, when it is not the label of what is chosen. */
    caption?: string;
    disabled?: boolean;
    /** Marks a filter that is narrowing something. */
    active?: boolean;
    /** The button takes the whole line. */
    wide?: boolean;
  } = $props();

  const id = $props.id();
  let button: HTMLButtonElement;
  let list: HTMLDivElement;
  let open = $state(false);
  let where = $state.raw({ left: 0, top: 0, width: 0 });
  const chosen = $derived(options.find((o) => o.value === value));
  const items = () => Array.from(list.querySelectorAll<HTMLButtonElement>('[role="option"]'));

  let box = $state<HTMLInputElement>();
  let query = $state("");
  const plain = (text: string) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
  const shown = $derived(options.filter((o) => plain(`${o.label} ${o.note ?? ""}`).includes(plain(query.trim()))));

  async function toggled(event: ToggleEvent) {
    open = event.newState === "open";
    if (!open) return void (query = "");
    await tick();
    where = place(button, list);
    if (box) return box.focus();
    const at = options.findIndex((o) => o.value === value);
    items()[Math.max(0, at)]?.focus();
  }

  function choose(next: T) {
    list.hidePopover();
    button.focus();
    if (next !== value) pick(next);
  }

  function keys(event: KeyboardEvent) {
    // In the search box, only the keys that leave it or take the first found.
    if (event.target === box && event.key !== "ArrowDown" && event.key !== "Tab") {
      if (event.key !== "Enter") return;
      event.preventDefault();
      if (shown.length) choose(shown[0].value);
      return;
    }
    const all = items();
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    let to: number | undefined;
    if (event.key === "ArrowDown") to = (at + 1) % all.length;
    else if (event.key === "ArrowUp") to = (at - 1 + all.length) % all.length;
    else if (event.key === "Home") to = 0;
    else if (event.key === "End") to = all.length - 1;
    else if (event.key === "Tab") return list.hidePopover();
    else if (event.key.length === 1 && event.key !== " ") {
      // The next one that starts with the letter.
      const letter = event.key.toLowerCase();
      to = [...all.keys()].map((i) => (at + 1 + i) % all.length).find((i) => all[i].textContent!.trim().toLowerCase().startsWith(letter));
    }
    if (to === undefined) return;
    event.preventDefault();
    all[to]?.focus();
  }
</script>

<svelte:window onresize={() => open && list.hidePopover()} />

<button bind:this={button} type="button" class={["picker", active && "active", wide && "wide"]} {disabled} popovertarget={id} aria-haspopup="listbox" aria-expanded={open} aria-label="{label}: {chosen?.label ?? ''}">
  {@render lead?.(value)}
  <span>{caption ?? chosen?.label ?? label}</span>
  <Icon name="chevron" size={14} />
</button>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions (the keys are of the options inside) -->
<div bind:this={list} {id} popover="auto" class="list" role="group" tabindex="-1" ontoggle={toggled} onkeydown={keys} style:left="{where.left}px" style:top="{where.top}px" style:min-width="{where.width}px">
  {#if search}
    <label class="find"><Icon name="search" size={14} /><input bind:this={box} bind:value={query} aria-label="Buscar em {label}" placeholder="Buscar…" autocomplete="off" /></label>
  {/if}
  <div role="listbox" aria-label={label}>
    {#each shown as option, i (option.value)}
      {#if option.group && option.group !== shown[i - 1]?.group}<p class="group" role="presentation">{option.group}</p>{/if}
      <button type="button" role="option" aria-selected={option.value === value} onclick={() => choose(option.value)}>
        {@render lead?.(option.value)}
        <span class="said">{option.label}</span>
        {#if option.note}<span class="note">{option.note}</span>{/if}
        {#if option.value === value}<span class="tick"><Icon name="check" size={14} /></span>{/if}
      </button>
    {:else}
      <p class="group">Nada encontrado</p>
    {/each}
  </div>
</div>

<style>
  .picker { display: inline-flex; align-items: center; gap: 8px; min-width: 0; max-width: 100%; min-height: 34px; padding: 0 9px 0 11px; border: 1px solid var(--line); border-radius: 9px; background: var(--raised); text-align: left; }
  .picker:hover:not(:disabled) { border-color: var(--edge); background: var(--active); }
  .picker.active { border-color: color-mix(in srgb, var(--accent) 55%, transparent); }
  .picker > span { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .picker > :global(svg:last-child) { color: var(--muted); }
  .list { position: fixed; inset: auto; margin: 0; max-width: 320px; max-height: min(320px, calc(100vh - 24px)); overflow-y: auto; padding: 5px; color: var(--text); background: var(--raised); border: 1px solid var(--edge); border-radius: 12px; box-shadow: 0 10px 30px light-dark(#00000026, #0009); }
  .list:popover-open { animation: fade 100ms ease-out; }
  [role="option"] { display: flex; align-items: center; gap: 9px; width: 100%; min-height: 32px; padding: 4px 10px; border: 0; border-radius: 8px; background: none; text-align: left; white-space: nowrap; }
  .said { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; }
  .note { color: var(--muted); font-size: 12px; }
  .group { margin: 0; padding: 8px 10px 3px; color: var(--muted); font-size: 11.5px; font-weight: 600; }
  .find { display: flex; align-items: center; gap: 8px; margin: -5px -5px 5px; padding: 0 12px; height: 38px; border-bottom: 1px solid var(--line); color: var(--muted); }
  .find input { flex: 1; min-width: 0; width: 200px; border: 0; background: none; outline: none; color: var(--text); caret-color: var(--accent); }
  .wide { display: flex; width: 100%; }
  [role="option"]:hover, [role="option"]:focus-visible { background: var(--active); outline: none; }
  [role="option"]:active:not(:disabled) { transform: none; }
  .tick { display: flex; color: var(--accent); }
</style>
