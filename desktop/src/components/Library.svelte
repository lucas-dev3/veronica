<!-- The library: documents in Markdown, in folders, that every agent reads. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import { asDocument, folderOf, fromDisk, join, moved, opened, rows, toDisk, type Row } from "../lib/library";
  import { modal } from "../lib/dialog";
  import type { Library, Tree } from "../lib/protocol";
  import { inApp, pickFolder } from "../transport";
  import Confirm from "./Confirm.svelte";
  import Icon from "./Icon.svelte";
  import Menu, { type Item } from "./Menu.svelte";
  import MarkdownEditor from "./MarkdownEditor.svelte";
  import NameDialog from "./NameDialog.svelte";

  // The section stays in place when another is open, with what was typed.
  let { call, active }: { call: Client["call"]; active: boolean } = $props();

  let libraries = $state.raw<Library[] | null>(null);
  let chosen = $state("");
  let tree = $state.raw<Tree>({ folders: [], documents: [], omitted: 0 });
  /** The row of the tree that is chosen. */
  let row = $state.raw<Row | null>(null);
  let closed = $state.raw<ReadonlySet<string>>(new Set());
  /** The document in the editor, as it was last read or saved. */
  let open = $state.raw<{ library: string; path: string; saved: string; version: string; crlf: boolean } | null>(null);
  let text = $state("");
  let failed = $state("");
  /** The document changed outside: saving would write over it. */
  let stale = $state(false);
  let saving = $state(false);
  let naming = $state.raw<{ title: string; value?: string; action: string; save: (name: string) => Promise<unknown> } | null>(null);
  let asking = $state.raw<{ title: string; text: string; action: string; run: () => void } | null>(null);
  let menu = $state.raw<{ x: number; y: number; label: string; items: Item[] } | null>(null);
  let creating = $state(false);
  let name = $state("");
  let folder = $state("");
  let refused = $state("");

  const library = $derived(libraries?.find((l) => l.name === chosen) ?? null);
  const shown = $derived(rows(tree, closed));
  const dirty = $derived(!!open && text !== open.saved);
  const bare = $derived(!tree.folders.length && !tree.documents.length);
  const fail = (e: unknown) => (failed = (e as Error).message);

  async function load() {
    try {
      libraries = (await call<{ libraries: Library[] }>("library.list", {})).libraries;
      if (!libraries.some((l) => l.name === chosen)) chosen = libraries[0]?.name ?? "";
      await reload();
    } catch (e) {
      fail(e);
    }
  }

  /** The tree of the chosen library, and the open document if it was not touched. */
  async function reload() {
    const of = chosen;
    const found = library?.available ? await call<Tree>("library.tree", { name: of }) : { folders: [], documents: [], omitted: 0 };
    if (of !== chosen) return;
    tree = found;
    const was = open;
    if (!was || was.library !== of || dirty) return;
    if (!found.documents.includes(was.path)) return shut();
    const read = await call<{ text: string; version: string }>("library.read", { name: of, path: was.path });
    // Typed or changed while it was being read: what is there stays.
    if (open === was && !dirty && read.version !== was.version) show(of, was.path, read);
  }

  function show(of: string, path: string, read: { text: string; version: string }) {
    const found = fromDisk(read.text);
    open = { library: of, path, saved: found.text, version: read.version, crlf: found.crlf };
    text = found.text;
    stale = false;
    failed = "";
  }

  function shut() {
    open = null;
    text = "";
    stale = false;
  }

  /** What is not saved is only left behind on request. */
  function leaving(go: () => void) {
    if (!dirty) return go();
    asking = { title: "Descartar o que não foi salvo?", text: `${open!.path} tem alterações que ainda não foram gravadas.`, action: "Descartar", run: () => (shut(), go()) };
  }

  function choose(next: string) {
    if (next === chosen) return;
    leaving(() => {
      chosen = next;
      row = null;
      closed = new Set();
      tree = { folders: [], documents: [], omitted: 0 };
      shut();
      failed = "";
      reload().catch(fail);
    });
  }

  async function read(path: string) {
    const of = chosen;
    try {
      const found = await call<{ text: string; version: string }>("library.read", { name: of, path });
      if (of === chosen) show(of, path, found);
    } catch (e) {
      fail(e);
    }
  }

  function pick(next: Row) {
    if (next.kind === "folder") {
      row = next;
      const all = new Set(closed);
      if (!all.delete(next.path)) all.add(next.path);
      closed = all;
      return;
    }
    if (open?.path === next.path) return void (row = next);
    leaving(() => {
      row = next;
      shut();
      void read(next.path);
    });
  }

  async function save() {
    const was = open;
    if (!was || !dirty || saving) return;
    const written = text;
    saving = true;
    failed = "";
    try {
      const { version } = await call<{ version: string }>("library.save", { name: was.library, path: was.path, text: toDisk(written, was.crlf), version: was.version });
      if (open === was) {
        open = { ...was, saved: written, version };
        stale = false;
      }
    } catch (e) {
      fail(e);
      stale = failed.includes("mudou no disco");
    }
    saving = false;
  }

  function readAgain() {
    const path = open!.path;
    leaving(() => {
      shut();
      void read(path);
    });
  }

  function keys(event: KeyboardEvent) {
    if (!active || !(event.ctrlKey || event.metaKey) || event.key.toLowerCase() !== "s") return;
    event.preventDefault();
    void save();
  }

  /** The menu of a row, or of the list itself. */
  function contextMenu(event: MouseEvent, target: Row | null) {
    event.preventDefault();
    event.stopPropagation();
    const items: Item[] = [
      { label: "Novo documento", icon: icons.plus, run: () => newDocument(target) },
      { label: "Nova pasta", icon: icons.folder, run: () => newFolder(target) },
    ];
    if (target) {
      items.push({ label: "Renomear ou mover", icon: icons.edit, line: true, run: () => rename(target) });
      items.push({ label: "Apagar", icon: icons.trash, danger: true, run: () => remove(target) });
    }
    // Opened by the keyboard there is no pointer: it goes under what has the focus.
    const at = event.clientX || event.clientY ? { x: event.clientX, y: event.clientY } : under(event.target as Element);
    menu = { ...at, label: target ? `Ações de ${target.path}` : `Ações de ${chosen}`, items };
  }

  function under(element: Element) {
    const box = element.getBoundingClientRect();
    return { x: box.left, y: box.bottom };
  }

  /** `beside` is the row the new document goes next to, or into if it is a folder. */
  function newDocument(beside: Row | null) {
    const into = folderOf(beside);
    leaving(() => {
      naming = {
        title: into ? `Novo documento em ${into}` : "Novo documento",
        action: "Criar",
        save: async (given) => {
          const path = join(into, asDocument(given.trim()));
          const title = given.trim().split("/").pop()!.replace(/\.md$/i, "");
          const text = `# ${title}\n`;
          const { version } = await call<{ version: string }>("library.save", { name: chosen, path, text });
          show(chosen, path, { text, version });
          closed = opened(closed, path);
          row = { kind: "document", path, name: path.split("/").pop()!, depth: path.split("/").length - 1 };
          await reload();
        },
      };
    });
  }

  function newFolder(beside: Row | null) {
    const into = folderOf(beside);
    naming = {
      title: into ? `Nova pasta em ${into}` : "Nova pasta",
      action: "Criar",
      save: async (given) => {
        const path = join(into, given.trim());
        await call("library.folder", { name: chosen, path });
        closed = opened(closed, path);
        await reload();
      },
    };
  }

  function rename(target: Row) {
    naming = {
      title: "Renomear ou mover",
      value: target.path,
      action: "Salvar",
      save: async (given) => {
        const to = target.kind === "document" ? asDocument(given.trim()) : given.trim();
        if (to === target.path) return;
        await call("library.rename", { name: chosen, from: target.path, to });
        // What is being written follows its file.
        if (open) open = { ...open, path: moved(open.path, target.path, to) };
        row = null;
        closed = opened(closed, to);
        await reload();
      },
    };
  }

  const inside = (path: string, folder: string) => path === folder || path.startsWith(`${folder}/`);
  const LOST = " O que você digitou e não salvou também se perde.";

  function remove(target: Row) {
    asking = {
      title: target.kind === "folder" ? "Apagar a pasta?" : "Apagar o documento?",
      text: `${target.path}${target.kind === "folder" ? " e os documentos dela são apagados" : " é apagado"} do disco. Não há como desfazer.${dirty && inside(open!.path, target.path) ? LOST : ""}`,
      action: "Apagar",
      run: async () => {
        try {
          await call("library.delete", { name: chosen, path: target.path });
          if (open && inside(open.path, target.path)) shut();
          row = null;
          await reload();
        } catch (e) {
          fail(e);
        }
      },
    };
  }

  function removeLibrary(target: Library) {
    asking = {
      title: target.linked ? "Desfazer o vínculo?" : "Excluir a biblioteca?",
      text:
        (target.linked
          ? `${target.name} sai da Veronica. Os arquivos continuam em ${target.folder}.`
          : `${target.name} e todos os documentos dela são apagados do disco. Não há como desfazer.`) + (dirty ? LOST : ""),
      action: target.linked ? "Desfazer vínculo" : "Excluir",
      run: async () => {
        try {
          libraries = (await call<{ libraries: Library[] }>("library.remove", { name: target.name })).libraries;
          shut();
          row = null;
          chosen = libraries[0]?.name ?? "";
          await reload();
        } catch (e) {
          fail(e);
        }
      },
    };
  }

  async function create(event: SubmitEvent) {
    event.preventDefault();
    refused = "";
    try {
      const made = name.trim();
      libraries = (await call<{ libraries: Library[] }>("library.create", { name: made, folder: folder.trim() || undefined })).libraries;
      creating = false;
      choose(made);
    } catch (e) {
      refused = (e as Error).message;
    }
  }

  function startCreating() {
    name = folder = refused = "";
    creating = true;
  }

  async function browse() {
    folder = (await pickFolder()) ?? folder;
  }

  // Read again each time the section is opened: agents and editors change it.
  $effect(() => {
    if (active) void load();
  });
</script>

<svelte:window onkeydown={keys} onfocus={() => active && void load()} />

<div class="library">
  <aside aria-label="Bibliotecas">
    <header>
      <h1>Biblioteca</h1>
      <button type="button" class="tool" aria-label="Nova biblioteca" title="Nova biblioteca" onclick={startCreating}><Icon name="plus" size={16} /></button>
    </header>
    <ul>
      {#each libraries ?? [] as one (one.name)}
        <li>
          <button type="button" class="row" aria-current={one.name === chosen ? "true" : undefined} title={one.folder} onclick={() => choose(one.name)}>
            <Icon name="book" size={15} />
            <span>{one.name}</span>
            {#if !one.available}<em>indisponível</em>{/if}
          </button>
        </li>
      {/each}
    </ul>

    {#if library?.available}
      <!-- svelte-ignore a11y_no_static_element_interactions (the menu of the blank space of the list) -->
      <div class="list" oncontextmenu={(e) => contextMenu(e, null)}>
        <ul class="tree" aria-label="Documentos de {library.name}">
          {#each shown as item (item.path)}
            <li style:padding-left="{item.depth * 14}px" oncontextmenu={(e) => contextMenu(e, item)}>
              <button type="button" class="row" aria-current={row?.path === item.path ? "true" : undefined} aria-expanded={item.kind === "folder" ? !closed.has(item.path) : undefined} onclick={() => pick(item)}>
                {#if item.kind === "folder"}<Icon name="folder" size={15} />{/if}
                <span>{item.name}</span>
              </button>
              <button type="button" class="tool act" aria-label="Renomear ou mover {item.path}" title="Renomear ou mover" onclick={() => rename(item)}><Icon name="edit" size={14} /></button>
              <button type="button" class="tool act" aria-label="Apagar {item.path}" title="Apagar" onclick={() => remove(item)}><Icon name="trash" size={14} /></button>
            </li>
          {/each}
        </ul>
        {#if tree.omitted}<p class="muted note">Há documentos além do limite que não aparecem.</p>{/if}
      </div>
    {/if}
    {#if library}
      <button type="button" class="pill leave" onclick={() => removeLibrary(library)}>{library.linked ? "Desfazer vínculo" : "Excluir biblioteca"}</button>
    {/if}
  </aside>

  <section aria-label="Documento">
    {#if failed}
      <p class="error" role="alert">
        {failed}
        {#if stale && open}
          <button type="button" class="pill" onclick={readAgain}>Ler do disco</button>
        {/if}
      </p>
    {/if}
    {#if libraries && !libraries.length}
      <div class="empty">
        <h2>Nenhuma biblioteca ainda</h2>
        <p class="muted">Guarde aqui o que se sabe de uma aplicação ou de um projeto. Os agentes consultam, e só escrevem com a sua aprovação.</p>
        <button type="button" class="primary" onclick={startCreating}>Criar biblioteca</button>
      </div>
    {:else if library && !library.available}
      <div class="empty">
        <h2>Pasta indisponível</h2>
        <p class="muted">Não dá para abrir <code>{library.folder}</code>. Se ela foi movida ou apagada, desfaça o vínculo e aponte de novo.</p>
      </div>
    {:else if library && bare}
      <!-- svelte-ignore a11y_no_static_element_interactions (the button inside does the same) -->
      <div class="empty" oncontextmenu={(e) => contextMenu(e, null)}>
        <Icon name="book" size={32} />
        <h2>Biblioteca vazia</h2>
        <p class="muted">Crie o primeiro documento. Pastas e outras ações ficam no botão direito.</p>
        <button type="button" class="primary" onclick={() => newDocument(null)}>Criar documento</button>
      </div>
    {:else if open}
      <div class="head">
        <code>{open.path}</code>
        <span class="muted">{saving ? "Salvando…" : dirty ? "Não salvo" : "Salvo"}</span>
        <button type="button" class="primary" disabled={!dirty || saving} title="Salvar (Ctrl+S)" onclick={save}>Salvar</button>
      </div>
      {#key `${open.library}/${open.path}`}
        <MarkdownEditor bind:text max={null} label="Documento" placeholder="Escreva em Markdown." starter="" />
      {/key}
    {:else if library}
      <div class="empty"><p class="muted">Escolha um documento, ou clique com o botão direito na lista para criar.</p></div>
    {/if}
  </section>
</div>

{#if menu}
  <Menu x={menu.x} y={menu.y} label={menu.label} items={menu.items} close={() => (menu = null)} />
{/if}
{#if creating}
  <dialog {@attach (node: HTMLDialogElement) => node.showModal()} {@attach modal} onclose={() => (creating = false)} aria-labelledby="library-new">
    <h2 id="library-new">Nova biblioteca</h2>
    <form onsubmit={create}>
      <!-- svelte-ignore a11y_autofocus (the dialog opens to be typed in) -->
      <input class="field" bind:value={name} maxlength="64" autocomplete="off" aria-label="Nome" placeholder="Nome" autofocus />
      <div class="pick">
        <input class="field" bind:value={folder} autocomplete="off" aria-label="Pasta existente" placeholder="Pasta existente (opcional)" />
        {#if inApp}<button type="button" class="pill" onclick={browse}>Escolher</button>{/if}
      </div>
      <p class="muted">Sem pasta, a Veronica cria e guarda os arquivos. Apontando uma, como o docs de um projeto, eles continuam nela.</p>
      {#if refused}<p class="error" role="alert">{refused}</p>{/if}
      <div class="actions">
        <button type="button" class="pill" onclick={() => (creating = false)}>Cancelar</button>
        <button type="submit" class="primary" disabled={!name.trim()}>Criar</button>
      </div>
    </form>
  </dialog>
{/if}
{#if naming}
  <NameDialog title={naming.title} value={naming.value} action={naming.action} max={200} save={naming.save} close={() => (naming = null)} />
{/if}
{#if asking}
  <Confirm title={asking.title} text={asking.text} action={asking.action} run={() => asking?.run()} close={() => (asking = null)} />
{/if}

<style>
  .library { flex: 1; min-height: 0; min-width: 0; display: flex; }
  aside { width: var(--side, 280px); flex: none; display: flex; flex-direction: column; gap: 10px; padding: 0 12px 16px; border-right: 1px solid var(--line); background: var(--panel); overflow-y: auto; }
  header { display: flex; flex: none; align-items: center; justify-content: space-between; height: 58px; padding-left: 4px; margin-bottom: -10px; }
  h1 { margin: 0; font-size: 16px; font-weight: 650; }
  h2 { margin: 0; font-size: 16px; }
  ul { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 1px; }
  li { display: flex; align-items: center; }
  .row { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; min-height: 30px; padding: 0 8px; border: 0; border-radius: 7px; background: none; color: var(--text); text-align: left; }
  .row span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .row em { margin-left: auto; font-size: 11px; font-style: normal; color: var(--warn); }
  .row:hover { background: var(--raised); }
  .row[aria-current] { background: var(--active); }
  .tool { flex: none; width: 26px; height: 26px; display: grid; place-items: center; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  .tool:hover { background: var(--active); color: var(--text); }
  .act { opacity: 0; }
  li:hover .act, li:focus-within .act { opacity: 1; }
  .list { flex: 1; min-height: 80px; display: flex; flex-direction: column; gap: 10px; padding-top: 10px; border-top: 1px solid var(--line); }
  .note { margin: 0; font-size: 12.5px; }
  .leave { margin-top: auto; flex: none; color: var(--muted); }
  .empty > :global(svg) { color: var(--muted); }
  section { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 12px; padding: 16px 24px; overflow-y: auto; }
  .head { display: flex; align-items: center; gap: 12px; }
  .head code { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .error { margin: 0; }
  .empty { margin: auto; max-width: 420px; display: flex; flex-direction: column; align-items: center; gap: 12px; text-align: center; }
  .empty p { margin: 0; }
  dialog { width: min(460px, calc(100vw - 32px)); padding: 20px 22px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  dialog h2 { margin-bottom: 14px; }
  form { display: flex; flex-direction: column; gap: 12px; }
  form p { margin: 0; font-size: 12.5px; }
  .pick { display: flex; gap: 8px; }
  .pick input { flex: 1; min-width: 0; }
  .actions { display: flex; justify-content: flex-end; gap: 10px; }
</style>
