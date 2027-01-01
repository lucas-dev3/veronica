<!-- The skills found by the "/name" being typed, over the box one writes in; and the chip
     of each "/name" that is a skill: drawn behind the box, whose text stays as typed. -->
<script lang="ts">
  import { tick } from "svelte";
  import type { Client } from "../lib/client";
  import { learn, skillNames } from "../lib/skillNames.svelte";
  import { chipsIn, complete, matches, menuAction, move, slashAt, snap, takes, type Chip, type Skill } from "../lib/skills";

  let {
    client,
    box,
    draft = $bindable(),
    commands = [],
  }: {
    client: Client;
    box: HTMLTextAreaElement | undefined;
    draft: string;
    /** What the box itself does, offered at the start of the message. */
    commands?: Skill[];
  } = $props();

  const id = $props.id();
  let skills = $state.raw<Skill[]>([]);
  let caret = $state(0);
  let focused = $state(false);
  /** Closed with Esc: stays so until this "/name" is left. */
  let dismissed = $state(false);

  const slash = $derived(slashAt(draft, caret));
  const typing = $derived(!!slash);
  // A command wins over a skill of the same name.
  const offered = $derived(slash?.start === 0 ? [...commands, ...skills.filter((s) => !commands.some((c) => c.name === s.name))] : skills);
  const found = $derived(focused && slash && !dismissed ? matches(offered, slash.query) : []);
  // Back to the first when what is typed changes.
  const query = $derived(slash?.query);
  let index = $derived.by(() => {
    void query;
    return 0;
  });

  const chips = $derived(chipsIn(draft, skillNames()));

  function load() {
    // Without the list there is no menu, and the message goes as it is.
    return client.call<{ skills: Skill[] }>("skill.list", {}).then(
      (r) => (learn((skills = r?.skills ?? [])), undefined),
      () => (skills = []),
    );
  }

  // Read again at each "/": one may have been installed meanwhile.
  $effect(() => {
    if (!typing) {
      dismissed = false;
      return;
    }
    void load();
  });

  // A draft that comes back with "/name"s: the chips need to know which are skills.
  let asked = false;
  $effect(() => {
    if (asked || skillNames().size || !/(^|\s)\/\S/.test(draft)) return;
    asked = true;
    void load();
  });

  // The mirror: the same text as the box, with the chips drawn; the box keeps the caret.
  let mirror: HTMLDivElement | undefined;
  $effect(() => {
    const field = box;
    if (!field) return;
    const div = document.createElement("div");
    div.className = "chip-mirror";
    div.setAttribute("aria-hidden", "true");
    field.before(div);
    mirror = div;
    const place = () => {
      const look = getComputedStyle(field);
      for (const p of ["font", "letterSpacing", "lineHeight", "paddingTop", "paddingRight", "paddingBottom", "paddingLeft", "wordSpacing", "tabSize", "textIndent"] as const) div.style[p] = look[p];
      Object.assign(div.style, { top: `${field.offsetTop}px`, left: `${field.offsetLeft}px`, width: `${field.clientWidth}px`, height: `${field.clientHeight}px` });
      div.scrollTop = field.scrollTop;
    };
    const watch = typeof ResizeObserver === "function" ? new ResizeObserver(place) : undefined;
    watch?.observe(field);
    field.addEventListener("scroll", place);
    place();
    const redraw = place;
    mirrorPlace = redraw;
    return () => {
      watch?.disconnect();
      field.removeEventListener("scroll", place);
      field.classList.remove("chipped");
      div.remove();
      mirror = undefined;
    };
  });
  let mirrorPlace = () => {};

  $effect(() => {
    const text = draft;
    const found = chips;
    if (!mirror || !box) return;
    mirror.replaceChildren();
    let at = 0;
    for (const c of found) {
      mirror.append(text.slice(at, c.start));
      const chip = document.createElement("span");
      chip.className = "sk";
      const slash = document.createElement("span");
      slash.className = "sl";
      slash.textContent = "/";
      chip.append(slash, c.name);
      mirror.append(chip);
      at = c.end;
    }
    // The text, then a mark so that a last line break takes its line.
    mirror.append(text.slice(at), "\u200b");
    box.classList.toggle("chipped", found.length > 0);
    mirrorPlace();
  });

  $effect(() => {
    const field = box;
    if (!field) return;
    const read = () => {
      let at = field.selectionStart;
      // The caret does not stay inside a chip: it goes to the edge it was heading to.
      if (at === field.selectionEnd) {
        const edge = snap(at, caret, chips);
        if (edge !== at) field.setSelectionRange((at = edge), edge);
      }
      caret = at;
      focused = document.activeElement === field;
    };
    // A box taken off the screen loses the focus in the middle of the update,
    // when Svelte lets no state change: a blur is read just after.
    const later = () => queueMicrotask(read);
    const events = ["input", "keyup", "click", "select", "focus"];
    for (const name of events) field.addEventListener(name, read);
    field.addEventListener("blur", later);
    read();
    return () => {
      for (const name of events) field.removeEventListener(name, read);
      field.removeEventListener("blur", later);
    };
  });

  // The text also changes without a key: sent, or a member called.
  $effect(() => {
    void draft;
    if (box) caret = box.selectionStart;
  });

  $effect(() => {
    if (found.length) box?.setAttribute("aria-activedescendant", `${id}-${index}`);
    else box?.removeAttribute("aria-activedescendant");
  });

  async function pick(skill: Skill) {
    if (box?.readOnly) return;
    const done = complete(draft, slash!, skill.name);
    draft = done.text;
    await tick();
    box?.focus();
    box?.setSelectionRange(done.caret, done.caret);
    caret = done.caret;
  }

  /** A chip goes whole: the text of "/name" out, as one step the box can undo. */
  function remove(chip: Chip) {
    const field = box!;
    field.setSelectionRange(chip.start, chip.end);
    const text = field.value;
    let done = false;
    try {
      done = document.execCommand("delete");
    } catch {
      done = false;
    }
    if (done && field.value !== text) return;
    draft = text.slice(0, chip.start) + text.slice(chip.end);
    field.value = draft;
    field.setSelectionRange(chip.start, chip.start);
    caret = chip.start;
  }

  /** Whether the menu took the key; the box does nothing more with it then. */
  export function key(event: KeyboardEvent): boolean {
    if ((event.key === "Backspace" || event.key === "Delete") && box && !box.readOnly && !event.shiftKey && !event.ctrlKey && !event.metaKey && !event.altKey && !event.isComposing && box.selectionStart === box.selectionEnd) {
      const chip = takes(event.key, box.selectionStart, chips);
      if (chip) {
        event.preventDefault();
        remove(chip);
        return true;
      }
    }
    const action = found.length ? menuAction(event) : null;
    if (!action) return false;
    event.preventDefault();
    event.stopPropagation();
    if (action === "close") dismissed = true;
    else if (action === "pick") pick(found[index]);
    else index = move(index, action === "up" ? -1 : 1, found.length);
    return true;
  }
</script>

{#if found.length}
  <div class="menu" role="listbox" aria-label="Skills">
    {#each found as s, i (s.name)}
      <!-- The focus stays in the box: the keys that choose are read there. -->
      <button
        type="button"
        role="option"
        id="{id}-{i}"
        tabindex="-1"
        aria-selected={i === index}
        onmousedown={(e) => e.preventDefault()}
        onmousemove={() => (index = i)}
        onclick={() => pick(s)}
        {@attach (node) => {
          if (i === index) node.scrollIntoView({ block: "nearest" });
        }}
      >
        <b>/{s.name}</b>
        <span class="muted">{s.description}</span>
      </button>
    {/each}
  </div>
{/if}

<style>
  /* Not scoped: the mirror and the box belong to the screen that writes. */
  :global(textarea.chipped) { position: relative; color: transparent; }
  :global(.chip-mirror) { position: absolute; box-sizing: border-box; overflow: hidden; border: 0; pointer-events: none; white-space: pre-wrap; overflow-wrap: break-word; }
  :global(.chip-mirror .sk) { --tint: color-mix(in srgb, var(--accent) 18%, transparent); background: var(--tint); box-shadow: 0 0 0 2px var(--tint), -0.5em 0 0 var(--tint); border-radius: 999px; color: color-mix(in srgb, var(--accent) 70%, var(--text)); font-weight: 600; }
  /* The slash of the text, replaced by the mark of a skill, with the width of the slash. */
  :global(.chip-mirror .sl) { position: relative; color: transparent; }
  :global(.chip-mirror .sl)::before { content: ""; position: absolute; left: -0.5em; right: 0; top: 0.15em; bottom: 0.15em; background: currentColor; background: color-mix(in srgb, var(--accent) 70%, var(--text)); mask: var(--skill-icon) center / contain no-repeat; }
  .menu { position: absolute; z-index: 5; left: 0; right: 0; bottom: calc(100% + 6px); max-height: 260px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; padding: 6px; background: var(--canvas); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); text-align: left; }
  button { flex: none; display: flex; align-items: baseline; gap: 12px; min-height: 34px; padding: 6px 10px; border: 0; border-radius: 9px; background: none; text-align: left; }
  button[aria-selected="true"] { background: var(--active); }
  b { flex: none; font-weight: 600; white-space: nowrap; }
  span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
</style>
