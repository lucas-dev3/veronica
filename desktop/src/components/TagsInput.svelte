<!-- Labels as chips. Enter or a comma adds one; Backspace on an empty box takes
     the last one back. -->
<script lang="ts">
  import { hueOf, tagsOf } from "../lib/boards";
  import { colors } from "../lib/avatar";
  import Icon from "./Icon.svelte";

  let {
    tags = $bindable(),
    known,
    disabled = false,
    label,
    changed,
  }: { tags: string[]; known: string[]; disabled?: boolean; label: string; changed?: () => void } = $props();

  const id = $props.id();
  let text = $state("");
  let open = $state(false);
  /** The suggestion the arrows are on; -1, what is typed. */
  let at = $state(-1);
  const rest = $derived(known.filter((k) => !tags.some((t) => t.toLowerCase() === k.toLowerCase()) && k.toLowerCase().includes(text.trim().toLowerCase())));
  const listed = $derived(open && !disabled && rest.length > 0);

  /** Typed and not yet a chip: it counts as a change. */
  export const pending = () => !!text.trim();

  function set(next: string[]) {
    if (next.join() === tags.join()) return;
    tags = next;
    changed?.();
  }

  export function commit() {
    if (!text.trim()) return;
    set(tagsOf([...tags, text].join(",")));
    text = "";
  }

  function add(tag: string) {
    text = tag;
    at = -1;
    commit();
  }

  function keys(event: KeyboardEvent) {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      if (!rest.length) return;
      event.preventDefault();
      open = true;
      at = event.key === "ArrowDown" ? (at + 1) % rest.length : (at <= 0 ? rest.length : at) - 1;
    } else if (event.key === "Escape" && listed) {
      event.preventDefault();
      open = false;
    } else if (event.key === "Enter" && !event.ctrlKey && !event.metaKey && (text.trim() || (listed && at >= 0))) {
      event.preventDefault();
      if (listed && rest[at]) add(rest[at]);
      else commit();
    } else if (event.key === ",") {
      event.preventDefault();
      commit();
    } else if (event.key === "Backspace" && !text && tags.length) {
      set(tags.slice(0, -1));
    }
  }
</script>

<div class="combo">
  <div class="box">
    {#each tags as tag (tag)}
      <span class="chip" style:--hue={colors[hueOf(tag, colors.length)]}>
        <span>{tag}</span>
        <button type="button" {disabled} aria-label="Tirar a etiqueta {tag}" onclick={() => set(tags.filter((t) => t !== tag))}><Icon name="close" size={11} /></button>
      </span>
    {/each}
    <input
      role="combobox"
      aria-label={label}
      aria-expanded={listed}
      aria-controls={id}
      aria-activedescendant={listed && at >= 0 ? `${id}-${at}` : undefined}
      bind:value={text}
      {disabled}
      autocomplete="off"
      placeholder={tags.length ? "" : "Adicionar etiqueta"}
      onkeydown={keys}
      oninput={() => ((open = true), (at = -1))}
      onfocus={() => (open = true)}
      onclick={() => (open = true)}
      onblur={() => ((open = false), commit())}
    />
  </div>
  <div {id} class="list" role="listbox" aria-label="Etiquetas do quadro" hidden={!listed}>
    {#each rest as tag, i (tag)}
      <!-- Kept from taking the focus: leaving the box would add what is typed. -->
      <button type="button" id="{id}-{i}" role="option" tabindex="-1" aria-selected={i === at} onmousedown={(e) => e.preventDefault()} onclick={() => add(tag)}>
        <i style:background={colors[hueOf(tag, colors.length)]}></i>{tag}
      </button>
    {/each}
  </div>
</div>

<style>
  .box { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; width: 100%; min-height: 34px; padding: 3px 4px; border: 1px solid var(--line); border-radius: 9px; background: var(--raised); cursor: text; }
  .box:focus-within { border-color: color-mix(in srgb, var(--accent) 55%, transparent); }
  .chip { display: inline-flex; align-items: center; gap: 4px; max-width: 100%; height: 24px; padding: 0 4px 0 9px; border-radius: 7px; background: color-mix(in srgb, var(--hue) 18%, transparent); color: color-mix(in srgb, var(--hue) 45%, var(--text)); font-size: 12px; font-weight: 500; }
  .chip span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chip button { flex: none; display: grid; place-items: center; width: 17px; height: 17px; padding: 0; border: 0; border-radius: 5px; background: none; color: inherit; }
  .chip button:hover:not(:disabled) { background: light-dark(#0000001f, #ffffff1f); }
  .combo { position: relative; width: 100%; }
  .list { position: absolute; z-index: 5; top: calc(100% + 4px); left: 0; right: 0; max-height: 200px; overflow-y: auto; padding: 5px; background: var(--raised); border: 1px solid var(--edge); border-radius: 12px; box-shadow: 0 10px 30px light-dark(#00000026, #0009); }
  [role="option"] { display: flex; align-items: center; gap: 9px; width: 100%; min-height: 30px; padding: 3px 10px; border: 0; border-radius: 8px; background: none; text-align: left; overflow-wrap: anywhere; }
  [role="option"]:hover, [role="option"][aria-selected="true"] { background: var(--active); }
  i { flex: none; width: 8px; height: 8px; border-radius: 3px; }
  input { flex: 1; min-width: 90px; height: 26px; padding: 0 6px; border: 0; background: none; outline: none; caret-color: var(--accent); }
</style>
