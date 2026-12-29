<!-- The project of the agent on screen, at the right of its conversation:
     explorer, changes and branch. What is clicked opens in a tab. -->
<script lang="ts">
  import { untrack } from "svelte";
  import type { Client } from "../lib/client";
  import { codeArea } from "../lib/code.svelte";
  import { tree, visible, type Change, type CodeView, type Node, type Part, type Source } from "../lib/code";
  import { everyFew } from "../lib/refresh";
  import BranchBar from "./BranchBar.svelte";
  import type { Ref } from "../lib/refs.svelte";
  import FileIcon from "./FileIcon.svelte";
  import Icon from "./Icon.svelte";
  import VsCode from "./VsCode.svelte";

  let {
    client,
    path,
    name,
    state: working,
    turn,
    current,
    open,
    leaveTurn,
    close,
    share,
  }: {
    client: Client;
    path: string;
    name: string;
    /** The agent's state: the bar reads again when a turn ends. */
    state?: string;
    /** The answer whose changes were asked for. */
    turn?: string;
    /** What the tab in front shows. */
    current?: Source;
    open: (source: Source) => void;
    leaveTurn: () => void;
    close: () => void;
    /** Offers a file to an agent. */
    share?: (at: { x: number; y: number }, ref: Ref) => void;
  } = $props();

  const why: Record<string, string> = {
    off: "Ligue a Área de código em Configurações, Geral.",
    none: "A pasta de trabalho deste agente não é um repositório git. Escolha a pasta do projeto embaixo da caixa de mensagem.",
    missing: "O git não está instalado onde os agentes rodam. Instale (https://git-scm.com) e atualize.",
  };
  const busy = $derived(working === "trabalhando");

  type Pane = "files" | "changes" | "branch";
  const panes: [Pane, string, "explorer" | "source" | "compare"][] = [
    ["files", "Explorador", "explorer"],
    ["changes", "Alterações", "source"],
    ["branch", "Branch", "compare"],
  ];
  // Names on screen at once: the rest is found by typing more.
  const MOST = 200;

  let status = $state("");
  let pane = $state<Pane>("files");
  let views = $state.raw<Partial<Record<Part, CodeView>>>({});
  let errors = $state.raw<Partial<Record<Part, string>>>({});
  let folders = $state.raw(new Set<string>());
  // What is in the ignored folders that were opened.
  let inside = $state.raw<Record<string, string[]>>({});
  let query = $state("");
  let base = $state("");
  let failed = $state("");
  let refused = $state("");
  // A slow folder is not asked again before it answers.
  let reading = 0;
  let round = $state(0);
  // Answers that come late, for what is no longer asked, are let go.
  const asked: Partial<Record<Part, number>> = {};

  const ignored = $derived([...(views.files?.ignored ?? []), ...Object.values(inside).flat()]);
  const nodes = $derived(tree(views.files?.files ?? [], ignored));
  const named = $derived.by(() => {
    const wanted = query.trim().toLowerCase();
    if (!wanted) return [];
    return (views.files?.files ?? []).filter((f) => f.toLowerCase().includes(wanted));
  });
  // What is new or changed, on the file and on every folder above it.
  const marks = $derived.by(() => {
    const marks = new Map<string, "U" | "M">();
    for (const change of views.changes?.changes ?? []) {
      if (change.status === "D") continue;
      const mark = change.status === "A" ? "U" : "M";
      const parts = change.path.split("/");
      parts.forEach((_, i) => {
        const path = parts.slice(0, i + 1).join("/");
        marks.set(path, marks.get(path) === "M" ? "M" : mark);
      });
    }
    return marks;
  });
  const project = $derived(Object.values(views)[0]?.root.split(/[\\/]/).filter(Boolean).pop() ?? name);
  const ready = $derived(status === "ok");
  const pending = $derived(views.changes?.changes?.length ?? 0);
  const words: Record<string, string> = { U: "Novo", A: "Adicionado", M: "Modificado", D: "Apagado", T: "Tipo alterado" };

  /** By folder, the files of the top first. */
  function grouped(changes: Change[]) {
    const groups = new Map<string, Change[]>();
    for (const change of changes) {
      const folder = folderOf(change.path);
      groups.set(folder, [...(groups.get(folder) ?? []), change]);
    }
    return [...groups].sort(([a], [b]) => a.localeCompare(b));
  }
  const sum = (changes: Change[], side: "added" | "removed") => changes.reduce((n, c) => n + c[side], 0);

  $effect(() => {
    void [busy, round, path, codeArea.changed];
    const agent = path;
    client.call<{ state: string }>("code.status", { path: agent }).then(
      (said) => agent === path && ([status, failed] = [said.state, ""]),
      (e) => agent === path && ([status, failed] = ["", (e as Error).message]),
    );
  });

  function load(part: Part) {
    const mine = (asked[part] = (asked[part] ?? 0) + 1);
    reading++;
    client.call<CodeView>("code.view", { path, kind: part, turn: part === "turn" ? turn : undefined, base }).then(
      (said) => {
        reading--;
        if (mine !== asked[part]) return;
        views = { ...views, [part]: said };
        errors = { ...errors, [part]: "" };
        if (part === "files") Object.keys(inside).forEach(read);
      },
      (e) => (reading--, mine === asked[part] && (errors = { ...errors, [part]: (e as Error).message })),
    );
  }

  // Each part on screen reads for itself; the others read nothing. The explorer
  // needs the changes too, to mark them.
  for (const part of ["files", "changes", "branch", "turn"] as const) {
    const wanted = $derived(ready && (part === "files" ? pane === "files" : part === "changes" ? pane !== "branch" : part === "branch" ? pane === "branch" : pane === "changes" && !!turn));
    $effect(() => {
      void [busy, round, path, codeArea.changed, part === "branch" && base, part === "turn" && turn];
      if (wanted) untrack(() => load(part));
    });
  }

  $effect(() => everyFew(() => reading || round++));

  // What the user left out of the next commit.
  let left = $state.raw(new Set<string>());
  let message = $state("");
  let committing = $state(false);
  let uncommitted = $state("");
  const picked = $derived((views.changes?.changes ?? []).map((c) => c.path).filter((p) => !left.has(p)));

  function pick(file: string) {
    const next = new Set(left);
    if (!next.delete(file)) next.add(file);
    left = next;
  }

  async function commit() {
    if (committing || !message.trim() || !picked.length) return;
    [committing, uncommitted] = [true, ""];
    try {
      await client.call("code.commit", { path, message, files: picked });
      message = "";
    } catch (e) {
      uncommitted = (e as Error).message;
    }
    committing = false;
    round++;
  }

  // An answer whose changes were asked for is shown.
  $effect(() => {
    if (turn) pane = "changes";
  });

  function read(folder: string) {
    client.call<{ names: string[] }>("code.folder", { path, folder }).then(
      (said) => (inside = { ...inside, [folder]: said.names }),
      (e) => (failed = (e as Error).message),
    );
  }

  function press(node: Node) {
    if (!node.folder) return open(source(node.path, "files"));
    const next = new Set(folders);
    if (!next.delete(node.path)) {
      next.add(node.path);
      // git says nothing of what is in an ignored folder.
      if (node.ignored) read(node.path);
    }
    folders = next;
  }

  const source = (file: string, part: Part): Source => ({ file, part, ...(part === "turn" ? { turn } : {}), ...(part === "branch" && base ? { base } : {}) });
  const chosen = (file: string, part: Part) => current?.file === file && current.part === part;
  const folderOf = (file: string) => file.slice(0, Math.max(0, file.lastIndexOf("/")));
  const nameOf = (file: string) => file.slice(file.lastIndexOf("/") + 1);

  function offer(event: MouseEvent, file: string) {
    if (!share) return;
    event.preventDefault();
    share({ x: event.clientX, y: event.clientY }, { file });
  }

  async function edit() {
    refused = "";
    try {
      await client.call("code.open", { path });
    } catch (e) {
      refused = (e as Error).message;
    }
  }
</script>

<svelte:window onfocus={() => round++} />

{#snippet list(part: Part, title: string, changes: Change[] | undefined, none: string)}
  {#if errors[part]}
    <p class="note error" role="alert">{errors[part]}</p>
  {:else if !changes}
    <p class="note muted">Lendo…</p>
  {:else}
    <h2>
      <span>{title}</span>
      <span class="total">
        {#if changes.length}
          {changes.length} {changes.length === 1 ? "arquivo" : "arquivos"}
          {#if sum(changes, "added")}<span class="added">+{sum(changes, "added")}</span>{/if}
          {#if sum(changes, "removed")}<span class="removed">−{sum(changes, "removed")}</span>{/if}
        {/if}
      </span>
      {#if part === "turn"}<button class="act" aria-label="Fechar o que a resposta mudou" title="Fechar" onclick={leaveTurn}><Icon name="close" size={12} /></button>{/if}
    </h2>
    {#if !changes.length}
      <p class="empty muted"><Icon name="check" size={15} />{none}</p>
    {:else}
      <ul>
        {#each grouped(changes) as [folder, files] (folder)}
          {#if folder}<li class="group" title={folder}><Icon name="folder" size={13} /><span>{folder}</span></li>{/if}
          {#each files as change (change.path)}
            {const mark = $derived(change.status === "A" && part === "changes" ? "U" : change.status)}
            <li class="line">
              {#if part === "changes"}<input type="checkbox" aria-label="Incluir {change.path}" checked={!left.has(change.path)} onchange={() => pick(change.path)} />{/if}
              <button class={["row", "change", folder && "nested", change.status === "A" && "new", change.status === "M" && "changed", change.status === "D" && "gone"]} aria-current={chosen(change.path, part)} title={change.path} onclick={() => open(source(change.path, part))} oncontextmenu={(e) => offer(e, change.path)}>
                <FileIcon path={change.path} />
                <span class="name">{nameOf(change.path)}</span>
                {#if change.binary}
                  <span class="count muted">binário</span>
                {:else}
                  {#if change.added}<span class="count added">+{change.added}</span>{/if}
                  {#if change.removed}<span class="count removed">−{change.removed}</span>{/if}
                {/if}
                <span class="mark" title={words[mark]}>{mark}</span>
              </button>
            </li>
          {/each}
        {/each}
      </ul>
    {/if}
  {/if}
{/snippet}

<aside class="code" aria-label="Código de {name}">
  <nav class="panes" aria-label="Partes do código">
    {#each panes as [id, label, icon] (id)}
      <button aria-label={label} title={label} aria-pressed={pane === id} onclick={() => (pane = id)}>
        <Icon name={icon} size={17} />
        {#if id === "changes" && pending}<span class="badge">{pending > 99 ? "99+" : pending}</span>{/if}
      </button>
    {/each}
    <span class="spacer"></span>
    <button aria-label="Fechar a barra de código" title="Fechar (Ctrl+Alt+B)" onclick={close}><Icon name="close" size={15} /></button>
  </nav>
  <header>
    <b title={views.files?.root ?? name}>{project}</b>
    <span class="spacer"></span>
    {#if ready && pane === "files"}
      <button class="act" aria-label="Recolher pastas" title="Recolher pastas" onclick={() => (folders = new Set())}><Icon name="collapse" size={15} /></button>
    {/if}
    {#if ready}<button class="act" aria-label="Abrir no VS Code" title="Abrir no VS Code" onclick={edit}><VsCode size={14} /></button>{/if}
  </header>
  {#if failed || refused}<p class="note error" role="alert">{failed || refused}</p>{/if}
  {#if ready}<BranchBar {client} {path} round="{round} {busy} {codeArea.changed}" changed={() => round++} />{/if}
  {#if status && !ready}
    <p class="note muted">{why[status]}</p>
  {:else if ready}
    {#if pane === "files"}
      <div class="find">
        <label class="box">
          <Icon name="search" size={14} />
          <input type="search" placeholder="Encontrar arquivos" aria-label="Encontrar arquivos" bind:value={query} />
        </label>
      </div>
    {/if}
    <div class="scroll">
      {#if pane === "files"}
        {#if errors.files}
          <p class="note error" role="alert">{errors.files}</p>
        {:else if !views.files}
          <p class="note muted">Lendo…</p>
        {:else if query.trim()}
          {#if !named.length}<p class="note muted">Nenhum arquivo com esse nome.</p>{/if}
          <ul>
            {#each named.slice(0, MOST) as file (file)}
              <li>
                <button class={["row", marks.get(file) === "U" && "new", marks.get(file) === "M" && "changed"]} title={file} aria-current={chosen(file, "files")} onclick={() => open(source(file, "files"))} oncontextmenu={(e) => offer(e, file)}>
                  <FileIcon path={file} />
                  <span class="name">{nameOf(file)} <span class="dir">{folderOf(file)}</span></span>
                </button>
              </li>
            {/each}
          </ul>
          {#if named.length > MOST}<p class="note muted">Mais {named.length - MOST}; digite mais para afinar.</p>{/if}
        {:else}
          <ul>
            {#each visible(nodes, folders) as node (node.path + node.folder)}
              <li>
                <button class={["row", node.ignored && "ignored", !node.ignored && marks.get(node.path) === "U" && "new", !node.ignored && marks.get(node.path) === "M" && "changed"]} style:padding-left="{8 + node.depth * 12}px" title={node.path} aria-expanded={node.folder ? folders.has(node.path) : undefined} aria-current={!node.folder && chosen(node.path, "files")} onclick={() => press(node)} oncontextmenu={(e) => !node.folder && offer(e, node.path)}>
                  <span class={["chevron", node.folder && folders.has(node.path) && "open"]}>{#if node.folder}<Icon name="chevron" size={12} />{/if}</span>
                  {#if node.folder}<Icon name="folder" size={15} />{:else}<FileIcon path={node.path} />{/if}
                  <span class="name">{node.name}</span>
                  {#if node.ignored}
                    <Icon name="ignored" size={13} label="ignorado pelo git" />
                  {:else if marks.has(node.path)}
                    <span class="mark">{marks.get(node.path)}</span>
                  {/if}
                </button>
              </li>
            {/each}
          </ul>
        {/if}
      {:else if pane === "changes"}
        {#if turn}{@render list("turn", "Desta resposta", views.turn?.changes, "Nada mudou.")}{/if}
        {#if pending}
          <div class="commit">
            <textarea class="field" rows="2" placeholder="Mensagem do commit (Ctrl+Enter)" aria-label="Mensagem do commit" bind:value={message} onkeydown={(e) => e.key === "Enter" && (e.ctrlKey || e.metaKey) && (e.preventDefault(), commit())}></textarea>
            <button disabled={committing || !message.trim() || !picked.length} onclick={commit}>
              {committing ? "Commitando…" : `Commit de ${picked.length} ${picked.length === 1 ? "arquivo" : "arquivos"}`}
            </button>
            {#if uncommitted}<p class="error" role="alert">{uncommitted}</p>{/if}
          </div>
        {/if}
        {@render list("changes", "Não commitado", views.changes?.changes, "Nada para commitar.")}
      {:else}
        {#if views.branch}
          <div class="compare">
            <span class="muted">Branch</span>
            <b title={views.branch.head}><Icon name="source" size={13} />{views.branch.head}</b>
            <label class="muted" for="code-base">Base</label>
            <select id="code-base" class="field" value={views.branch.base ?? ""} onchange={(e) => (base = e.currentTarget.value)}>
              {#each views.branch.bases as b (b)}<option value={b}>{b}</option>{/each}
            </select>
          </div>
        {/if}
        {#if views.branch && !views.branch.base}
          <p class="note muted">Não achei a branch base (nem a do remoto, nem main ou master). Escolha uma acima.</p>
        {:else}
          {@render list("branch", "A mais que a base", views.branch?.changes, "Nada a mais que a base.")}
        {/if}
      {/if}
    </div>
  {/if}
</aside>

<style>
  .code { flex: 1; min-width: 0; min-height: 0; display: flex; flex-direction: column; font-size: 13px; }
  .spacer { flex: 1; }
  button { border: 0; background: none; color: inherit; }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .panes { display: flex; align-items: stretch; gap: 2px; padding: 0 8px; border-bottom: 1px solid var(--line); }
  .panes button { position: relative; width: 34px; height: 40px; display: grid; place-items: center; color: var(--muted); border-bottom: 2px solid transparent; margin-bottom: -1px; }
  .panes button:hover { color: var(--text); }
  .panes button[aria-pressed="true"] { color: var(--text); border-bottom-color: var(--text); }
  header { display: flex; align-items: center; gap: 6px; padding: 4px 8px 4px 12px; border-bottom: 1px solid var(--line); }
  header b { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .act { width: 24px; height: 24px; flex: none; display: grid; place-items: center; border-radius: 6px; color: var(--muted); }
  .act:hover { background: var(--active); color: var(--text); }
  .find { display: grid; gap: 8px; padding: 8px; border-bottom: 1px solid var(--line); }
  .box { display: flex; align-items: center; gap: 7px; height: 30px; padding: 0 9px; border: 1px solid var(--edge); border-radius: 8px; background: var(--raised); color: var(--muted); }
  .box:focus-within { border-color: var(--accent); }
  .box input { flex: 1; min-width: 0; border: 0; outline: 0; background: none; color: var(--text); font: inherit; font-size: 12.5px; }
  .box input::placeholder { color: var(--muted); }
  .scroll { flex: 1; min-height: 0; overflow: auto; padding: 6px 0 12px; scrollbar-width: thin; }
  ul { margin: 0; padding: 0; list-style: none; }
  .row { width: 100%; height: 24px; display: flex; align-items: center; gap: 6px; padding: 0 10px 0 8px; text-align: left; }
  .row :global(svg) { color: var(--muted); }
  .row:hover { background: var(--raised); }
  .row[aria-current="true"] { background: var(--active); }
  .chevron { width: 12px; flex: none; display: grid; place-items: center; }
  .chevron:not(.open) { transform: rotate(-90deg); }
  .name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .dir { color: var(--muted); font-size: 11.5px; }
  .mark { width: 12px; flex: none; text-align: center; font-size: 11px; font-weight: 700; }
  .new .name, .new .mark { color: var(--ok); }
  .changed .name, .changed .mark { color: var(--warn); }
  .ignored .name { color: var(--muted); font-style: italic; }
  .gone .name { text-decoration: line-through; color: var(--muted); }
  .gone .mark { color: var(--danger); }
  h2 { display: flex; align-items: center; gap: 8px; margin: 0; padding: 10px 10px 6px 12px; font-size: 12px; font-weight: 700; }
  h2:not(:first-child) { margin-top: 8px; border-top: 1px solid var(--line); }
  .total { flex: 1; min-width: 0; display: flex; justify-content: flex-end; gap: 6px; overflow: hidden; white-space: nowrap; color: var(--muted); font-weight: 500; font-variant-numeric: tabular-nums; }
  p { margin: 0; }
  .commit { display: grid; gap: 6px; padding: 4px 8px 8px; }
  .commit textarea { width: 100%; min-height: 0; resize: vertical; font: inherit; font-size: 12.5px; }
  .commit > button { height: 28px; border-radius: 6px; background: var(--accent); color: var(--on-accent); font-weight: 600; }
  .commit > button:disabled { background: var(--raised); color: var(--muted); }
  .commit .error { max-height: 160px; overflow: auto; font-size: 12px; white-space: pre-wrap; }
  .line { display: flex; align-items: center; }
  .line input { flex: none; margin: 0 0 0 10px; accent-color: var(--accent); }
  .line .row { flex: 1; min-width: 0; }
  .line input + .row { padding-left: 8px; }
  .line input + .row.nested { padding-left: 16px; }
  .note { padding: 6px 12px; font-size: 12.5px; }
  .badge { position: absolute; top: 3px; right: -4px; min-width: 15px; padding: 0 4px; border-radius: 8px; background: var(--accent); color: var(--on-accent); font-size: 10px; font-weight: 700; line-height: 15px; font-variant-numeric: tabular-nums; }
  .compare { display: grid; grid-template-columns: auto minmax(0, 1fr); align-items: center; gap: 6px 10px; margin: 2px 8px 6px; padding: 8px 10px; border-radius: 8px; background: var(--raised); font-size: 12px; }
  .compare b { display: flex; align-items: center; gap: 6px; min-width: 0; overflow: hidden; white-space: nowrap; font-weight: 600; }
  .compare select { width: 100%; min-width: 0; min-height: 0; height: 28px; padding-block: 0; font-size: 12px; }
  .group { display: flex; align-items: center; gap: 6px; padding: 6px 10px 2px 12px; color: var(--muted); font-size: 11.5px; }
  .group span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .row.change { padding-left: 12px; }
  .row.nested { padding-left: 24px; }
  .empty { display: flex; align-items: center; gap: 8px; padding: 6px 12px; font-size: 12.5px; }
  .count { flex: none; font-size: 11px; font-variant-numeric: tabular-nums; }
  .added { color: var(--ok); }
  .removed { color: var(--danger); }
</style>
