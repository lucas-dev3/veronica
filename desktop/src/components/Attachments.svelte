<!-- The files of a card: chosen, dropped on the page or pasted. -->
<script module lang="ts">
  import type { Client } from "../lib/client";
  import { fileData } from "../lib/notes";

  interface Upload {
    sending: { key: number; name: string }[];
    errors: string[];
  }

  // By card, and outside the page: what is on its way goes on when the card is
  // left, and is there, with what was refused, when it is opened again.
  const uploads = $state<Record<string, Upload>>({});
  const queues = new Map<string, Promise<void>>();
  let made = 0;

  /** One at a time, in the order they were given. */
  function upload(client: Client, card: string, files: File[]) {
    if (!files.length) return;
    uploads[card] ??= { sending: [], errors: [] };
    const state = uploads[card];
    if (!state.sending.length) state.errors = [];
    for (const file of files) {
      const key = ++made;
      state.sending.push({ key, name: file.name });
      const send = async () => {
        try {
          // Read only now: not all of them in memory at once.
          const data = await fileData(file);
          await client.call("attachment.add", { card, name: file.name, data });
        } catch (e) {
          state.errors.push(`${file.name}: ${(e as Error).message}`);
        }
        state.sending = state.sending.filter((s) => s.key !== key);
      };
      queues.set(card, (queues.get(card) ?? Promise.resolve()).then(send));
    }
  }
</script>

<script lang="ts">
  import { reveal } from "../transport";
  import { USER } from "../lib/boards";
  import { modal } from "../lib/dialog";
  import { imageType, sizeText } from "../lib/notes";
  import type { Agent, Attachment } from "../lib/protocol";
  import { displayName, lastName, shortTime } from "../lib/view";
  import Confirm from "./Confirm.svelte";
  import Icon from "./Icon.svelte";
  import Thumbnail from "./Thumbnail.svelte";

  let {
    client,
    card,
    attachments,
    disabled,
    dragging = $bindable(),
    remove,
  }: {
    client: Client;
    /** A page is for one card. */
    card: string;
    attachments: Attachment[];
    disabled: boolean;
    /** A file is held over the page. */
    dragging: boolean;
    remove: (id: string) => void;
  } = $props();

  let section: HTMLElement;
  let chooser: HTMLInputElement;
  let removing = $state.raw<Attachment | null>(null);
  let zoomed = $state.raw<{ id: string; name: string; url: string } | null>(null);
  const going = $derived(uploads[card]);
  const nameOf = (who: string) => (who === USER ? "Você" : displayName(lastName(who)));

  /** Over this card's page, and not over a dialog of it. */
  function here(event: Event) {
    const page = section.closest("article")!;
    const at = event.target as Node;
    const element = at instanceof Element ? at : at.parentElement;
    return !disabled && page.checkVisibility() && page.contains(at) && !element?.closest("dialog");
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
    upload(client, card, Array.from(event.dataTransfer.files));
  }

  function paste(event: ClipboardEvent) {
    const data = event.clipboardData;
    const page = section.closest("article")!;
    const at = event.target as Element;
    if (!data?.files.length || disabled || !page.checkVisibility() || at.closest?.("dialog")) return;
    // Text copied with a picture of it beside: in a box, the text is what is meant.
    if (data.types.includes("text/plain") && at.closest?.("input, textarea")) return;
    event.preventDefault();
    upload(client, card, Array.from(data.files));
  }

  function chosen() {
    upload(client, card, Array.from(chooser.files!));
    chooser.value = "";
  }

  /** Why the last one asked for was not shown. */
  let unshown = $state("");

  async function folder(id: string) {
    unshown = "";
    try {
      const { path } = await client.call<{ path: string }>("attachment.path", { id });
      await reveal(path);
    } catch (e) {
      // What the app's command refuses comes as plain text.
      unshown = e instanceof Error ? e.message : String(e);
    }
  }

  const show = (dialog: HTMLDialogElement) => dialog.showModal();
</script>

<svelte:window
  ondragover={over}
  ondragleave={(e) => !e.relatedTarget && (dragging = false)}
  ondrop={drop}
  onpaste={paste}
/>

<section bind:this={section} aria-label="Anexos">
  <input bind:this={chooser} type="file" multiple hidden onchange={chosen} />
  {#if attachments.length || going?.sending.length}
  <header>
    <h2>Anexos {#if attachments.length}<span class="count">{attachments.length}</span>{/if}</h2>
    <span class="spacer"></span>
    <button type="button" class="pill add" {disabled} onclick={() => chooser.click()}><Icon name="clip" size={14} />Anexar arquivo</button>
  </header>
    <ul>
      {#each attachments as file (file.id)}
        {const type = $derived(imageType(file.name))}
        <li>
          {#if type}
            <Thumbnail {client} id={file.id} {type} name={file.name} open={(url) => (zoomed = { id: file.id, name: file.name, url })} />
          {:else}
            <span class="tile"><Icon name="file" size={20} /></span>
          {/if}
          <div class="about">
            <b title={file.name}>{file.name}</b>
            <span class="muted">{sizeText(file.size)}, {nameOf(file.author)}, <time datetime={file.created} title={new Date(file.created).toLocaleString("pt-BR")}>{shortTime(file.created)}</time></span>
          </div>
          <button type="button" class="tool" title="Mostrar na pasta" aria-label="Mostrar {file.name} na pasta" onclick={() => folder(file.id)}><Icon name="folder" size={14} /></button>
          <button type="button" class="tool danger" title="Apagar anexo" aria-label="Apagar anexo {file.name}" {disabled} onclick={() => (removing = file)}><Icon name="trash" size={14} /></button>
        </li>
      {/each}
      {#each going?.sending ?? [] as sent (sent.key)}
        <li class="sending" role="status">
          <span class="tile"><Icon name="clip" size={18} /></span>
          <div class="about"><b>{sent.name}</b><span class="muted">Enviando…</span></div>
        </li>
      {/each}
    </ul>
  {:else}
    <button type="button" class="empty" {disabled} onclick={() => chooser.click()}>
      <Icon name="clip" size={16} />Anexar arquivo<span class="muted">ou arraste, ou cole uma imagem (até 10 MB)</span>
    </button>
  {/if}

  {#if unshown}<p class="error refused" role="alert">{unshown}</p>{/if}
  {#each going?.errors ?? [] as message, i (i)}
    <p class="error refused" role="alert">{message}</p>
  {/each}
</section>

{#if removing}
  <Confirm title="Apagar o anexo {removing.name}?" text="Não há como desfazer." action="Apagar" run={() => remove(removing!.id)} close={() => (removing = null)} />
{/if}
{#if zoomed && attachments.some((a) => a.id === zoomed!.id)}
  <dialog class="zoom" {@attach modal} {@attach show} aria-label={zoomed.name} onclose={() => (zoomed = null)}>
    <header>
      <b>{zoomed.name}</b>
      <button type="button" class="tool shown" title="Fechar (Esc)" aria-label="Fechar" onclick={(e) => e.currentTarget.closest("dialog")!.close()}><Icon name="close" /></button>
    </header>
    <img src={zoomed.url} alt={zoomed.name} draggable="false" />
  </dialog>
{/if}

<style>
  section { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
  header { display: flex; align-items: center; gap: 8px; }
  h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 13px; font-weight: 650; }
  .count { color: var(--muted); font-size: 12px; font-weight: 500; font-variant-numeric: tabular-nums; }
  .add { display: flex; align-items: center; gap: 7px; font-size: 13px; }
  ul { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(280px, 100%), 1fr)); gap: 8px; margin: 0; padding: 0; list-style: none; }
  li { display: flex; align-items: center; gap: 10px; min-width: 0; padding: 8px; border: 1px solid var(--line); border-radius: 12px; }
  li.sending { border-style: dashed; }
  .tile { flex: none; width: 56px; height: 56px; display: grid; place-items: center; border-radius: 9px; background: var(--raised); color: var(--muted); }
  .about { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; font-size: 12px; font-variant-numeric: tabular-nums; }
  li .about + .tool + .tool { margin-left: -8px; }
  .about b { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; font-weight: 500; }
  .tool { flex: none; width: 28px; height: 28px; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); opacity: 0; }
  li:hover .tool:not(:disabled), li:focus-within .tool:not(:disabled), .tool.shown { opacity: 1; }
  @media (hover: none) { .tool:not(:disabled) { opacity: 1; } }
  .tool:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .tool.danger:hover:not(:disabled) { color: var(--danger); }
  .empty { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 11px; align-self: flex-start; min-height: 36px; margin: 0 -10px; padding: 4px 10px; border: 0; border-radius: 9px; background: none; font-size: 13.5px; text-align: left; }
  .empty:hover:not(:disabled) { background: var(--raised); }
  .empty span { font-size: 12px; }
  .empty :global(svg) { color: var(--muted); }
  .refused { margin: 0; overflow-wrap: anywhere; }
  .zoom { max-width: calc(100vw - 48px); max-height: calc(100vh - 48px); padding: 10px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  .zoom::backdrop { background: light-dark(#0006, #000c); }
  .zoom header { padding: 0 0 8px 6px; }
  .zoom header b { flex: 1; min-width: 0; width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; }
  .zoom img { display: block; min-width: 240px; max-width: 100%; max-height: calc(100vh - 118px); margin: 0 auto; object-fit: contain; border-radius: 8px; }
</style>
