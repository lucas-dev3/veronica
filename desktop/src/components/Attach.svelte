<!-- The files of the message being written: chosen, pasted or dropped on the
     conversation. -->
<script module lang="ts">
  // By conversation, and outside the page: they wait there like the text does.
  export const pending = $state<Record<string, File[]>>({});
  /** How many takes are still being made ready: nothing is sent meanwhile. */
  export const taking = $state<Record<string, number>>({});
</script>

<script lang="ts">
  import { add, shrink } from "../lib/files";
  import { imageType, sizeText } from "../lib/notes";
  import type { Viewed } from "../lib/tabs";
  import Icon from "./Icon.svelte";

  let { path, disabled = false, view }: { path: string; disabled?: boolean; view: (file: Viewed) => void } = $props();

  let root: HTMLDivElement;
  let chooser: HTMLInputElement;
  let errors = $state<string[]>([]);
  let dragging = $state(false);
  const files = $derived(pending[path] ?? []);

  export const choose = () => chooser.click();

  /** Draws the image of a file, and lets go of it with the element. */
  const preview = (file: File) => (node: HTMLImageElement) => {
    const url = URL.createObjectURL(file);
    node.src = url;
    return () => URL.revokeObjectURL(url);
  };

  async function take(given: File[]) {
    const to = path;
    taking[to] = (taking[to] ?? 0) + 1;
    const ready = await Promise.all(given.map(shrink)).finally(() => taking[to]--);
    const next = add(pending[to] ?? [], ready);
    pending[to] = next.files;
    errors = next.errors;
  }

  /** Over this conversation: its page, not a panel beside it nor a dialog. */
  function here(event: Event) {
    const page = root.closest("form")!.parentElement!;
    const at = event.target as Node;
    const element = at instanceof Element ? at : at.parentElement;
    return !disabled && page.checkVisibility() && !element?.closest("dialog") && (page.contains(at) || at === document.body);
  }

  function over(event: DragEvent) {
    if (!event.dataTransfer?.types.includes("Files")) return;
    dragging = here(event);
    if (!dragging) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
  }

  function drop(event: DragEvent) {
    dragging = false;
    if (!event.dataTransfer?.types.includes("Files") || !here(event)) return;
    event.preventDefault();
    take(Array.from(event.dataTransfer.files));
  }

  function paste(event: ClipboardEvent) {
    const data = event.clipboardData;
    if (!data?.files.length || !here(event)) return;
    // Text copied with a picture of it beside: the text is what is meant.
    if (data.types.includes("text/plain")) return;
    event.preventDefault();
    take(Array.from(data.files));
  }

  function chosen() {
    take(Array.from(chooser.files!));
    chooser.value = "";
  }

  function remove(at: number) {
    pending[path] = files.filter((_, i) => i !== at);
    errors = [];
  }
</script>

<svelte:window ondragover={over} ondragleave={(e) => !e.relatedTarget && (dragging = false)} ondrop={drop} onpaste={paste} />

<div bind:this={root} class={["attach", dragging && "dragging"]}>
  <input bind:this={chooser} type="file" multiple hidden onchange={chosen} />
  {#if dragging}<p class="muted">Solte para anexar</p>{/if}
  {#if files.length}
    <ul aria-label="Anexos da mensagem">
      {#each files as file, i (file)}
        <li>
          <button type="button" class="open" aria-label="Abrir {file.name}" title="Abrir em uma aba" onclick={() => view({ name: file.name, blob: file })}>
            {#if imageType(file.name)}<img {@attach preview(file)} alt="" />{:else}<Icon name="file" size={14} />{/if}
            <span class="name">{file.name}</span>
            <span class="muted">{sizeText(file.size)}</span>
          </button>
          <button type="button" aria-label="Remover {file.name}" title="Remover" {disabled} onclick={() => remove(i)}>×</button>
        </li>
      {/each}
    </ul>
  {/if}
  {#each errors as error (error)}<p class="error" role="alert">{error}</p>{/each}
</div>

<style>
  ul { display: flex; flex-wrap: wrap; gap: 6px; margin: 0; padding: 4px 4px 0; list-style: none; }
  li { display: flex; align-items: center; gap: 6px; max-width: 100%; padding: 3px 4px 3px 8px; border: 1px solid var(--line); border-radius: 9px; font-size: 12.5px; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  li button { border: 0; background: none; color: var(--muted); padding: 0 4px; }
  li .open { display: flex; align-items: center; gap: 6px; min-width: 0; padding: 0; color: inherit; font: inherit; }
  img { width: 40px; height: 40px; object-fit: cover; border-radius: 6px; }
  p { margin: 4px 8px 0; font-size: 12.5px; }
  .dragging { outline: 1px dashed var(--accent); border-radius: 10px; }
</style>
