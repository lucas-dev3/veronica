<!-- What the "@name" or "/name" being typed finds, under the line it is on, or
     above the box when it is at the foot of the window. -->
<script lang="ts">
  import { tick } from "svelte";
  import { mention, mentionAt, search } from "../lib/typed";
  import { menuAction, move } from "../lib/skills";

  /** A name to be mentioned, and what it is. */
  interface Name {
    name: string;
    about: string;
  }

  let {
    box,
    text,
    agents,
    skills,
    write,
    above = false,
    label = "Agentes",
  }: {
    box: HTMLTextAreaElement | undefined;
    text: string;
    agents: Name[];
    /** Read at each "/": one may have been installed meanwhile. */
    /** Without it "/" is left to another menu. */
    skills?: () => Promise<Name[]>;
    write: (text: string) => void;
    above?: boolean;
    label?: string;
  } = $props();

  const id = $props.id();
  let installed = $state.raw<Name[]>([]);
  let caret = $state(0);
  let focused = $state(false);
  /** Closed with Esc: stays so until this mention is left. */
  let dismissed = $state(false);
  let top = $state(0);

  const at = $derived(focused ? mentionAt(text, caret) : null);
  const sign = $derived(at?.sign);
  const found = $derived(at && !dismissed ? search(at.sign === "@" ? agents : installed, at.query).slice(0, 50) : []);
  const query = $derived(at?.query);
  let index = $derived.by(() => {
    void query;
    return 0;
  });

  $effect(() => {
    if (!sign) dismissed = false;
    // Without the list there is no menu, and the text stays as typed.
    if (sign === "/") skills?.().then((read) => (installed = read), () => (installed = []));
  });

  /** Where the line of the caret ends, measured on a copy of the box. */
  function under(field: HTMLTextAreaElement) {
    const copy = document.createElement("div");
    const style = getComputedStyle(field);
    for (const key of ["font", "letterSpacing", "lineHeight", "padding", "boxSizing", "wordBreak", "overflowWrap"] as const) copy.style[key] = style[key];
    copy.style.cssText += `;position:absolute;visibility:hidden;white-space:pre-wrap;width:${field.clientWidth}px`;
    copy.textContent = field.value.slice(0, field.selectionStart);
    const mark = copy.appendChild(document.createElement("span"));
    mark.textContent = "​";
    document.body.append(copy);
    const end = mark.offsetTop + mark.offsetHeight;
    copy.remove();
    return Math.min(end - field.scrollTop, field.clientHeight) + field.offsetTop + 4;
  }

  $effect(() => {
    const field = box;
    if (!field) return;
    const read = () => {
      caret = field.selectionStart;
      focused = document.activeElement === field;
      if (focused) top = under(field);
    };
    const later = () => queueMicrotask(read);
    const keys = (event: KeyboardEvent) => {
      const action = found.length ? menuAction(event) : null;
      if (!action) return;
      event.preventDefault();
      event.stopPropagation();
      if (action === "close") dismissed = true;
      else if (action === "pick") pick(found[index]!);
      else index = move(index, action === "up" ? -1 : 1, found.length);
    };
    const events = ["input", "keyup", "click", "select", "focus", "scroll"];
    for (const name of events) field.addEventListener(name, read);
    field.addEventListener("blur", later);
    field.addEventListener("keydown", keys);
    read();
    return () => {
      for (const name of events) field.removeEventListener(name, read);
      field.removeEventListener("blur", later);
      field.removeEventListener("keydown", keys);
    };
  });

  async function pick(chosen: Name) {
    const done = mention(text, at!, chosen.name);
    write(done.text);
    await tick();
    box?.focus();
    box?.setSelectionRange(done.caret, done.caret);
    caret = done.caret;
  }
</script>

{#if found.length}
  <div class={["menu", above && "above"]} role="listbox" aria-label={sign === "@" ? label : "Skills"} style:top={above ? undefined : `${top}px`}>
    {#each found as item, i (`${item.name} ${item.about}`)}
      <!-- The focus stays in the box: the keys that choose are read there. -->
      <button
        type="button"
        role="option"
        id="{id}-{i}"
        tabindex="-1"
        aria-selected={i === index}
        onmousedown={(e) => e.preventDefault()}
        onmousemove={() => (index = i)}
        onclick={() => pick(item)}
        {@attach (node) => {
          if (i === index) node.scrollIntoView({ block: "nearest" });
        }}
      >
        <b>{sign}{item.name}</b>
        <span class="muted">{item.about}</span>
      </button>
    {/each}
  </div>
{/if}

<style>
  .menu { position: absolute; z-index: 5; left: 16px; width: min(460px, calc(100% - 32px)); max-height: 240px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; padding: 6px; background: var(--canvas); border: 1px solid var(--edge); border-radius: 12px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  .above { left: 0; width: 100%; bottom: calc(100% + 6px); }
  button { flex: none; display: flex; align-items: baseline; gap: 12px; min-height: 34px; padding: 6px 10px; border: 0; border-radius: 9px; background: none; text-align: left; }
  button[aria-selected="true"] { background: var(--active); }
  b { flex: none; font-weight: 600; white-space: nowrap; }
  span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
</style>
