<!-- A source file of an agent's folder, or what changed in it. Reading only:
     editing is in VS Code. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { language, type CodeView, type Content, type Part } from "../lib/code";
  import { everyFew } from "../lib/refresh";
  import { themeStyle } from "../lib/codeTheme.svelte";
  import { draftKey, drafts } from "../lib/edits.svelte";
  import type { Ref } from "../lib/refs.svelte";
  import CodeDiff from "./CodeDiff.svelte";
  import Editor from "./Editor.svelte";
  import FileIcon from "./FileIcon.svelte";
  import Icon from "./Icon.svelte";
  import VsCode from "./VsCode.svelte";

  let {
    client,
    path,
    file,
    part,
    turn,
    base = "",
    state: working,
    edit: openFile,
    share,
  }: {
    client: Client;
    path: string;
    file: string;
    /** "files" shows what the file holds; the others, its diff. */
    part: Part;
    turn?: string;
    base?: string;
    /** The agent's state: the tab reads again when a turn ends. */
    state?: string;
    /** Opens the file to be edited, from its diff. */
    edit?: () => void;
    /** Offers the file, or a part of it, to an agent. */
    share?: (at: { x: number; y: number }, ref: Ref, copy?: string) => void;
  } = $props();

  const labels: Record<Part, string> = { files: "", changes: "alterações", branch: "na branch", turn: "desta resposta" };
  const busy = $derived(working === "trabalhando");

  let content = $state.raw<Content | null>(null);
  let gone = $state(false);
  let failed = $state("");
  let refused = $state("");
  let round = $state(0);
  // Answers that come late, for what is no longer asked, are let go.
  let asked = 0;
  // A slow folder is not asked again before it answers.
  let reading = 0;

  async function read(params: { path: string; file: string; part: Part; turn?: string; base: string }) {
    if (params.part === "files") return client.call<Content>("code.file", { path: params.path, file: params.file });
    const view = await client.call<CodeView>("code.view", { path: params.path, kind: params.part, turn: params.turn, base: params.base });
    if (!view.changes?.some((c) => c.path === params.file)) return null;
    return client.call<Content>("code.diff", { path: params.path, file: params.file, from: view.from, to: view.to });
  }

  $effect(() => {
    void [busy, round];
    const params = { path, file, part, turn, base };
    const mine = ++asked;
    reading++;
    read(params)
      .then(
        (said) => {
          if (mine !== asked) return;
          // The same text is left as it is: what is selected stays selected.
          if (!said || !content || JSON.stringify(said) !== JSON.stringify(content)) content = said;
          [gone, failed] = [!said, ""];
        },
        (e) => mine === asked && ([content, gone, failed] = [null, false, (e as Error).message]),
      )
      .finally(() => reading--);
  });

  $effect(() => everyFew(() => reading || round++));

  // The editor speaks "\n" whatever the file's line ends are.
  const plain = (t: string) => t.replace(/\r\n/g, "\n");
  const key = $derived(draftKey(path, file));
  const draft = $derived(part === "files" ? drafts[key] : undefined);
  const editable = $derived(part === "files" && !!content && !content.binary && !content.large);
  const disk = $derived(editable ? plain(content!.text) : "");
  // What was not saved stays on screen, whatever happens to the file.
  const written = $derived(draft?.text ?? (editable ? disk : null));
  const moved = $derived(!!draft && editable && disk !== plain(draft.was));
  const count = $derived(written === null ? 0 : written.replace(/\n$/, "").split("\n").length);
  const crumbs = $derived(file.split("/"));
  let conflict = $state(false);
  let saving = $state(false);

  function change(text: string) {
    const was = draft?.was ?? content?.text ?? "";
    if (text === plain(was)) delete drafts[key];
    else drafts[key] = { text, was };
  }

  async function save(over = false) {
    const kept = drafts[key];
    if (!kept || saving) return;
    saving = true;
    refused = "";
    try {
      await client.call("code.save", { path, file, text: kept.text, was: kept.was, over });
      asked++; // what was being read is from before
      content = { text: kept.text, binary: false, large: false };
      conflict = false;
      // What was written while it was saving is still to be saved.
      if (drafts[key]?.text === kept.text) delete drafts[key];
      else drafts[key] = { text: drafts[key].text, was: kept.text };
    } catch (e) {
      const why = (e as Error).message;
      if (why.includes("mudou no disco")) conflict = true;
      else refused = why;
    }
    saving = false;
  }

  function discard() {
    delete drafts[key];
    conflict = false;
    round++;
  }

  function whole(event: MouseEvent) {
    if (!share) return;
    event.preventDefault();
    share({ x: event.clientX, y: event.clientY }, { file });
  }

  async function open() {
    refused = "";
    try {
      await client.call("code.open", { path, file: gone ? undefined : file });
    } catch (e) {
      refused = (e as Error).message;
    }
  }
</script>

<svelte:window onfocus={() => round++} />

<section class="source" aria-label={file} style={themeStyle()}>
  <header>
    <FileIcon path={file} />
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions (also in the code bar) -->
    <nav class="crumbs" aria-label="Caminho" title={file} oncontextmenu={whole}>
      {#each crumbs as crumb, i (i)}
        {#if i}<span class="muted">›</span>{/if}
        {#if i === crumbs.length - 1}<b>{crumb}</b>{:else}<span class="muted">{crumb}</span>{/if}
      {/each}
    </nav>
    {#if labels[part]}<span class="muted">{labels[part]}</span>{/if}
    {#if draft}<span class="dot" title="Não salvo" aria-label="não salvo"></span>{/if}
    <span class="spacer"></span>
    {#if draft}
      <button class="tool" aria-label="Descartar" title="Descartar" onclick={discard}><Icon name="undo" size={17} /></button>
      <button class="tool save" aria-label="Salvar" title="Salvar (Ctrl+S)" disabled={saving} onclick={() => save()}><Icon name="save" size={17} /></button>
    {/if}
    {#if part !== "files" && openFile && !gone}<button class="pill" onclick={openFile}>Editar arquivo</button>{/if}
    <button class="open" aria-label="Abrir no VS Code" title="Abrir no VS Code" onclick={open}><VsCode /></button>
  </header>
  {#if part === "turn"}<p class="note muted">O que mudou na pasta durante esta resposta. Se você ou outro agente mexeu nela ao mesmo tempo, as mudanças aparecem juntas.</p>{/if}
  {#if refused}<p class="note error" role="alert">{refused}</p>{/if}
  {#if conflict || moved}
    <p class="note warn" role="alert">
      O arquivo mudou no disco depois que você começou a escrever.
      <button class="pill" onclick={() => save(true)}>Sobrescrever</button>
    </p>
  {/if}
  <div class="content">
    {#if part === "files" && written !== null}
      <Editor text={written} {file} readonly={content?.locked} {change} save={() => save()} menu={share && ((at, chosen) => share(at, { file, ...chosen }, chosen?.text))} />
    {:else if failed}
      <p class="note error" role="alert">{failed}</p>
    {:else if gone}
      <p class="note muted">Este arquivo não tem mais mudanças.</p>
    {:else if !content}
      <p class="note muted">Lendo…</p>
    {:else if part !== "files"}
      <CodeDiff {content} {file} menu={share && ((at, chosen) => share(at, chosen ?? { file }, chosen?.text))} />
    {:else if content.binary}
      <p class="note muted">Arquivo binário.</p>
    {:else}
      <p class="note muted">Arquivo grande demais para mostrar. Abra no VS Code.</p>
    {/if}
  </div>
  {#if written !== null}<footer class="muted">{language(file)} · {count} {count === 1 ? "linha" : "linhas"}{content?.locked ? " · só leitura (não é UTF-8)" : ""}</footer>{/if}
</section>

<style>
  .source { flex: 1; min-height: 0; display: flex; flex-direction: column; }
  header { display: flex; flex: none; align-items: center; gap: 8px; height: 45px; padding: 0 8px 0 12px; border-bottom: 1px solid var(--line); }
  .crumbs { min-width: 0; display: flex; gap: 6px; overflow: hidden; white-space: nowrap; font-size: 13px; }
  .crumbs b { font-weight: 600; }
  .spacer { flex: 1; }
  p { margin: 0; }
  .open, .tool { width: 30px; height: 30px; flex: none; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; }
  .open:hover, .tool:hover:not(:disabled) { background: var(--active); }
  .tool { color: var(--muted); }
  .tool:hover:not(:disabled) { color: var(--text); }
  .tool.save, .tool.save:hover:not(:disabled) { color: var(--accent); }
  .note { padding: 10px 16px; }
  .content { flex: 1; min-height: 0; overflow: auto; }
  .dot { width: 8px; height: 8px; flex: none; border-radius: 50%; background: var(--warn); }
  .warn { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; color: var(--warn); }
  footer { padding: 3px 12px; border-top: 1px solid var(--line); font-size: 12px; }
  .content { background: var(--code-bg, transparent); color: var(--code-fg, inherit); }
</style>
