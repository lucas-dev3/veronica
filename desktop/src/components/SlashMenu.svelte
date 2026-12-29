<!-- The skills found by the "/name" being typed, over the box one writes in. -->
<script lang="ts">
  import { tick } from "svelte";
  import type { Client } from "../lib/client";
  import { complete, matches, menuAction, move, slashAt, type Skill } from "../lib/skills";

  let { client, box, draft = $bindable() }: { client: Client; box: HTMLTextAreaElement | undefined; draft: string } = $props();

  const id = $props.id();
  let skills = $state.raw<Skill[]>([]);
  let caret = $state(0);
  let focused = $state(false);
  /** Closed with Esc: stays so until this "/name" is left. */
  let dismissed = $state(false);

  const slash = $derived(slashAt(draft, caret));
  const typing = $derived(!!slash);
  const found = $derived(focused && slash && !dismissed ? matches(skills, slash.query) : []);
  // Back to the first when what is typed changes.
  const query = $derived(slash?.query);
  let index = $derived.by(() => {
    void query;
    return 0;
  });

  // Read again at each "/": one may have been installed meanwhile.
  $effect(() => {
    if (!typing) {
      dismissed = false;
      return;
    }
    // Without the list there is no menu, and the message goes as it is.
    client.call<{ skills: Skill[] }>("skill.list", {}).then(
      (r) => (skills = r?.skills ?? []),
      () => (skills = []),
    );
  });

  $effect(() => {
    const field = box;
    if (!field) return;
    const read = () => {
      caret = field.selectionStart;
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

  /** Whether the menu took the key; the box does nothing more with it then. */
  export function key(event: KeyboardEvent): boolean {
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
  .menu { position: absolute; z-index: 5; left: 0; right: 0; bottom: calc(100% + 6px); max-height: 260px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; padding: 6px; background: var(--canvas); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); text-align: left; }
  button { flex: none; display: flex; align-items: baseline; gap: 12px; min-height: 34px; padding: 6px 10px; border: 0; border-radius: 9px; background: none; text-align: left; }
  button[aria-selected="true"] { background: var(--active); }
  b { flex: none; font-weight: 600; white-space: nowrap; }
  span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
</style>
