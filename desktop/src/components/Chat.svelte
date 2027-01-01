<script lang="ts">
  import type { Client } from "../lib/client";
  import { codeArea } from "../lib/code.svelte";
  import { colorOf } from "../lib/avatar";
  import { icons } from "../lib/icons";
  import { changer, reveal } from "../lib/marks";
  import type { Agent, Entry, Quote } from "../lib/protocol";
  import { prefs } from "../lib/prefs.svelte";
  import { answerable } from "../lib/reactions";
  import { sends } from "../lib/settings";
  import { entries, type State } from "../lib/state";
  import { setContext } from "svelte";
  import type { Viewed } from "../lib/tabs";
  import { payload } from "../lib/files";
  import { anchor, before, marked, quote, replies, threadCommand } from "../lib/threads";
  import { blocks, busy, displayName, elapsed, lastName, openElsewhere, thoughtLine, toolRunning, type Visit } from "../lib/view";
  import { stamp } from "../lib/draft";
  import Archive from "./Archive.svelte";
  import Attach, { pending, taking } from "./Attach.svelte";
  import Assist from "./Assist.svelte";
  import Memory from "./Memory.svelte";
  import Avatar from "./Avatar.svelte";
  import Me from "./Me.svelte";
  import Icon from "./Icon.svelte";
  import FileIcon from "./FileIcon.svelte";
  import Mic from "./Mic.svelte";
  import CallButton from "./CallButton.svelte";
  import ComposerFoot from "./ComposerFoot.svelte";
  import ModelPicker from "./ModelPicker.svelte";
  import Overview from "./Overview.svelte";
  import AgentPage from "./AgentPage.svelte";
  import Pinned from "./Pinned.svelte";
  import Post from "./Post.svelte";
  import Permit from "./Permit.svelte";
  import TaskPanel from "./TaskPanel.svelte";
  import Tasks from "./Tasks.svelte";
  import Jobs from "./Jobs.svelte";
  import Question from "./Question.svelte";
  import UiForm from "./UiForm.svelte";
  import SlashMenu from "./SlashMenu.svelte";
  import MentionMenu from "./MentionMenu.svelte";
  import { compose, refs, shown, tag } from "../lib/refs.svelte";
  import type { CodeView } from "../lib/code";
  import ThreadPanel from "./ThreadPanel.svelte";
  import Tools from "./Tools.svelte";
  import { lastTools } from "../lib/trace";
  import Turn from "./Turn.svelte";
  import Suggestions from "./Suggestions.svelte";
  import Welcome from "./Welcome.svelte";

  let {
    state: app,
    name,
    call,
    drafts,
    agent,
    openApps,
    agents,
    client,
    more,
    providers,
    visit,
    showFile,
    code,
    coding = false,
  }: {
    state: State;
    name: string;
    call: (method: string, params?: object) => Promise<boolean>;
    drafts: Map<string, string>;
    agent?: Agent;
    openApps: () => void;
    agents: Agent[];
    client: Client;
    /** Opens the code tab, on what one answer changed when a turn is said. */
    code?: (turn?: string) => void;
    /** The code bar is open. */
    coding?: boolean;
    /** Opens the agent's menu at a point. */
    more?: (x: number, y: number) => void;
    /** Opens the accounts, in the settings. */
    providers?: () => void;
    visit: (where: Visit) => void;
    /** Opens an attachment in a tab. */
    showFile: (file: Viewed) => void;
  } = $props();

  let hasCode = $state(false);
  // Derived: the conversation is replaced at every piece of an answer, and only
  // another agent or another state is worth asking again.
  const codePath = $derived(agent ? app.chat?.path : undefined);
  const codeState = $derived(agent?.state);
  $effect(() => {
    void [codeState, codeArea.changed];
    const path = codePath;
    if (!path) return void (hasCode = false);
    client.call<{ state: string }>("code.status", { path }).then(
      (said) => app.chat?.path === path && (hasCode = said.state === "ok" || said.state === "missing"),
      () => (hasCode = false),
    );
  });

  const chat = $derived(app.chat!);
  const list = $derived(blocks(entries(app)));
  // One that waits for a permission is still at work: it can be stopped.
  const working = $derived(busy(chat.state) || !!chat.permit);
  const elsewhere = $derived(chat.state === openElsewhere);
  let view = $state<"messages" | "pinned" | "past" | "memory" | "overview">("messages");
  const people = $derived(agents.map((a) => ({ path: a.path, name: a.name, color: colorOf(a.path, a.avatar, a.avatarCor) })));

  // Who speaks in each block; a header opens each change of voice.
  const voices = $derived.by(() => {
    let last = "";
    return list.map((block) => {
      const entry: Entry = block.kind === "tools" ? block.items[0] : block.entry;
      if (entry.kind === "info" || entry.kind === "error") return { who: "", head: false, at: entry.at };
      const who = entry.kind === "user" ? "me" : entry.kind === "agent" ? entry.from || "veronica" : chat.path;
      const head = who !== last;
      last = who;
      return { who, head, at: entry.at };
    });
  });
  const other = (path: string) => agents.find((a) => a.path === path);

  // The threads of this agent, each under its message.
  const messages = $derived(list.map((b) => (b.kind === "tools" ? null : b.entry)));
  const hung = $derived(anchor(messages, app.threads.filter((t) => t.agent === chat.path)));
  const marks = $derived(app.marks[chat.path] ?? []);
  const stamped = $derived(anchor(messages, marks));
  const pins = $derived(marks.filter((m) => m.pinned));
  const open = $derived(answerable(messages, !working && !elsewhere && !chat.question && !chat.form));
  const answered = $derived(app.answers.path === chat.path ? app.answers.by : {});
  let refused = $state("");
  // svelte-ignore state_referenced_locally (the parent keys this by agent)
  const change = changer(client, app.chat!.path, (e) => (refused = e));
  function go(id: string) {
    view = "messages";
    follow = false;
    reveal(() => scroller, id);
  }
  let area = $state(0);
  // The thread beside: a saved one, or the draft of one.
  let side = $state.raw<{ id: string | null; root: Quote; context: Quote[] } | null>(null);

  // The tasks of this agent, and the one whose panel is open.
  const tasks = $derived(app.tasks.filter((t) => t.agent === chat.path));
  const jobs = $derived(app.jobs.filter((j) => j.agent === chat.path));
  let task = $state<string | null>(null);
  const taskView = $derived(task && app.task?.id === task ? app.task : null);
  function openTask(id: string) {
    closeThread();
    task = id;
    client.call("task.open", { id }).catch(() => {});
  }
  function closeTask() {
    task = null;
    client.call("task.close").catch(() => {});
  }
  $effect(() => () => void client.call("task.close").catch(() => {}));

  function openThread(i: number) {
    const t = hung.get(i);
    const root = t?.root ?? stamped.get(i)?.root ?? quote(messages[i]);
    if (!root) return;
    if (task) closeTask();
    side = { id: t?.id ?? null, root, context: t ? [] : before(marked(messages, stamped), i) };
    if (t) client.call("thread.open", { id: t.id }).catch(() => {});
  }
  function closeThread() {
    side = null;
    client.call("thread.close").catch(() => {});
  }
  // Another tab: the engine stops sending the thread.
  $effect(() => () => void client.call("thread.close").catch(() => {}));

  // svelte-ignore state_referenced_locally (the parent keys this by agent)
  let draft = $state(drafts.get(app.chat!.path) ?? "");
  $effect(() => void drafts.set(chat.path, draft));
  let sending = $state(false);
  const held = $derived(refs[chat.path] ?? []);
  // Who and what "@" finds: the other agents, then the files of the project.
  let project = $state.raw<string[]>([]);
  const mentioning = $derived(draft.includes("@"));
  $effect(() => {
    const path = codePath;
    if (!mentioning || !hasCode || !path) return;
    client.call<CodeView>("code.view", { path, kind: "files" }).then(
      (said) => (project = said.files ?? []),
      () => (project = []),
    );
  });
  const names = $derived([
    ...agents.filter((a) => a.path !== app.chat?.path).map((a) => ({ name: a.path, about: a.responsabilidade || a.description || "" })),
    ...project.map((file) => ({ name: file, about: "arquivo" })),
  ]);
  let attach = $state<Attach>();
  const files = $derived(pending[chat.path] ?? []);
  // The history asks for the files of its messages.
  // svelte-ignore state_referenced_locally (one client for the whole app)
  setContext("files", { client, path: () => chat.path, view: (file: Viewed) => showFile(file) });
  /** Speech is being written in the box: it is not typed in nor sent. */
  let locked = $state(false);
  let scroller = $state<HTMLDivElement>();
  // Nothing said yet (and the conversation has arrived): greet, box in the middle.
  const fresh = $derived(!!chat.state && !list.length && !chat.question && !chat.form && !chat.error && !elsewhere && !chat.activity && !working && !chat.held?.length);
  // Follows the newest, unless the user scrolled up to read.
  let follow = true;

  $effect(() => {
    void list;
    void chat.question;
    void chat.form;
    void chat.taskPermits;
    void chat.permit;
    void chat.activity;
    if (follow && scroller) scroller.scrollTop = scroller.scrollHeight;
  });

  async function send() {
    const text = draft.trim();
    const to = chat.path;
    const sent = files;
    const going = held;
    if ((!text && !sent.length && !going.length) || taking[to] || elsewhere || sending || locked) return;
    const asked = threadCommand(text);
    if (asked !== null) return sendInThread(asked);
    sending = true;
    follow = true;
    refused = "";
    try {
      // A file that moved or was taken out since it was chosen does not read.
      const read = sent.length ? await payload(sent) : undefined;
      if (await call("send", { path: to, text: compose(text, going), files: read })) {
        draft = "";
        refs[to] = (refs[to] ?? []).filter((ref) => !going.includes(ref));
        pending[to] = (pending[to] ?? []).filter((f) => !sent.includes(f));
      }
    } catch (e) {
      refused = `não deu para ler o anexo: ${(e as Error).message}`;
    }
    sending = false;
  }

  const commands = [{ name: "thread", description: "Enviar a mensagem em uma thread", problem: "" }];

  /** "/thread …": the message stays in the chat and is answered beside it. */
  async function sendInThread(asked: string) {
    const to = chat.path;
    const going = held;
    refused = "";
    if (files.length) return void (refused = "a thread ainda não recebe anexos");
    if (!asked) return void (refused = "escreva a mensagem depois de /thread");
    sending = true;
    follow = true;
    const text = compose(asked, going).trim();
    const context = before(marked(messages, stamped), messages.length);
    try {
      const { id } = await client.call<{ id: string }>("thread.send", { path: to, text, context });
      draft = "";
      refs[to] = (refs[to] ?? []).filter((ref) => !going.includes(ref));
      if (task) closeTask();
      side = { id, root: { kind: "user", text }, context: [] };
    } catch (e) {
      refused = (e as Error).message;
    }
    sending = false;
  }

  /** Why the engine refused the form, to be told inside it. */
  function fill(id: string, values: object) {
    follow = true;
    return client.call("form.send", { path: chat.path, id, values }).then(
      () => "",
      (e: Error) => e.message,
    );
  }

  // A conversation that opens is ready to be typed in.
  const focus = (node: HTMLElement) => node.focus();

  let box = $state<HTMLTextAreaElement>();
  let menu = $state<SlashMenu>();
  let assist = $state<Assist>();
  let suggestion = $state("");
  // Suggested after an answer, with nothing else waiting for the user.
  const due = $derived(working || elsewhere || chat.question || chat.form || chat.error ? "" : stamp(entries(app)));

  function pick(request: string) {
    if (locked) return;
    draft = request;
    box?.focus();
  }

  function key(event: KeyboardEvent) {
    if (menu?.key(event) || assist?.key(event)) return;
    if (!sends(event, prefs.sendWith)) return;
    event.preventDefault();
    send();
  }

  const thought = $derived(chat.permit ? "" : thoughtLine(chat.activity?.thought ?? ""));
  const activity = $derived.by(() => {
    if (chat.permit) return "Esperando a sua permissão";
    if (!chat.activity) return working ? chat.state : "";
    if (chat.activity.queued) return "Na fila, esperando uma vaga";
    if (chat.activity.runningTool) return toolRunning(chat.activity.runningTool, chat.activity.runningInput);
    return chat.activity.writing ? "Escrevendo…" : "Pensando…";
  });
  const since = $derived(chat.permit || chat.activity?.queued ? "" : (chat.activity?.since ?? ""));

  let now = $state(Date.now());
  $effect(() => {
    if (!since) return;
    now = Date.now();
    const tick = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(tick);
  });
</script>

{#snippet icon(d: string)}
  <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path {d} /></svg>
{/snippet}

{#snippet changed(turn: { id: string; files: number })}
  <button class="replies" onclick={() => code?.(turn.id)}>
    {@render icon("M8 7l-5 5 5 5M16 7l5 5-5 5")}<b>ver {turn.files} {turn.files === 1 ? "arquivo" : "arquivos"}</b>
  </button>
{/snippet}

<header class="chat-head">
  <Avatar path={chat.path} {name} size={36} avatar={agent?.avatar} avatarColor={agent?.avatarCor} state={agent?.state} />
  <b>{name}</b>
  {#if agent?.space}<span class="muted">{agent.space}</span>{/if}
  <span class="spacer"></span>
  <CallButton {client} target={{ path: chat.path }} {name} check={chat.path} />
  {#if hasCode && code}
    <button class="act" aria-label="Barra de código" title="Barra de código (Ctrl+Alt+B)" aria-pressed={coding} onclick={() => code()}>{@render icon("M8 7l-5 5 5 5M16 7l5 5-5 5")}</button>
  {/if}
  {#if agent && !agent.fixed}
    <button class="act" aria-label="Configurar agente" title="Configurar agente" onclick={() => (view = "overview")}>{@render icon(icons.gear)}</button>
  {/if}
  {#if more}
    <button class="act" aria-label="Mais ações" title="Mais ações" onclick={(e) => more(e.currentTarget.getBoundingClientRect().left, e.currentTarget.getBoundingClientRect().bottom + 4)}>
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="currentColor"><circle cx="5" cy="12" r="1.8" /><circle cx="12" cy="12" r="1.8" /><circle cx="19" cy="12" r="1.8" /></svg>
    </button>
  {/if}
</header>
<div class="split" bind:clientWidth={area}>
<div class="left">
<div class="views" role="tablist" aria-label="O que ver">
  <button role="tab" aria-selected={view === "messages"} onclick={() => (view = "messages")}>{@render icon("M4 5h16v12H9l-5 4z")}Mensagens</button>
  <button role="tab" aria-selected={view === "pinned"} onclick={() => (view = "pinned")}>{@render icon("M9 4h6l-1 6 3 3v2H7v-2l3-3zM12 15v6")}Fixadas{#if pins.length}<span class="muted">{pins.length}</span>{/if}</button>
  <button role="tab" aria-selected={view === "past"} onclick={() => (view = "past")}>{@render icon("M12 7v5l3 2M3 12a9 9 0 1 0 3-6.7L3 8M3 3v5h5")}Anteriores</button>
  {#if agent}
    <button role="tab" aria-selected={view === "memory"} onclick={() => (view = "memory")}>{@render icon("M6 3h12v18l-6-4-6 4z")}Memória{#if chat.notes}<span class="muted">{chat.notes}</span>{/if}</button>
    <button role="tab" aria-selected={view === "overview"} onclick={() => (view = "overview")}>{@render icon(icons.info)}Visão geral</button>
  {/if}
</div>
{#if view === "pinned"}
  <Pinned marks={pins} who={() => name} {go} {change} />
{:else if view === "past"}
  <Archive path={chat.path} {name} {agent} {people} marks={[...(app.marks[`arquivo:${chat.path}`] ?? []), ...marks]} {client} />
{:else if view === "memory" && agent}
  <Memory path={chat.path} {name} count={chat.notes ?? 0} {client} />
{:else if view === "overview" && agent?.fixed}
  <Overview {agent} />
{:else if view === "overview" && agent}
  <AgentPage {client} path={agent.path} {agent} spaces={[]} tasks={app.tasks} {agents} {openApps} cancel={() => (view = "messages")} done={() => {}} />
{/if}
<div class="messages" hidden={view !== "messages"}>
<div class={["stage", fresh && "fresh"]}>
{#if fresh}
  <Welcome path={chat.path} {name} avatar={agent?.avatar} avatarColor={agent?.avatarCor} />
{:else}
<div class="scroll" bind:this={scroller} onscroll={() => (follow = scroller!.scrollHeight - scroller!.scrollTop - scroller!.clientHeight < 40)}>
  <div class="column">
    {#each list as block, i (i)}
      {const v = $derived(voices[i])}
      {const from = $derived(other(v.who === "me" ? "" : v.who))}
      {const thread = $derived(hung.get(i))}
      {const said = $derived(v.who === "me" ? "Você" : v.who === chat.path ? name : displayName(lastName(v.who)))}
      {#snippet face()}
        {#if v.who === "me"}
          <Me />
        {:else}
          <Avatar path={v.who} name={lastName(v.who)} size={34} avatar={from?.avatar} avatarColor={from?.avatarCor} />
        {/if}
      {/snippet}
      {#if block.kind === "tools"}
        <Turn head={v.head} at={v.at} name={said} {face}>
          <Tools items={block.items} live={working && i === lastTools(list)} />
          {const turn = $derived(block.items.find((e) => e.code)?.code)}
          {#if turn}{@render changed(turn)}{/if}
        </Turn>
      {:else}
        <Post
          entry={block.entry}
          mark={stamped.get(i)}
          head={v.head}
          name={said}
          at={v.at}
          {people}
          {face}
          {change}
          conv={chat.path}
          asks={i === open}
          answers={block.entry.kind === "user" && answered[block.entry.at ?? ""] ? [{ emoji: answered[block.entry.at!] }] : []}
          threaded={!!thread}
          current={!!side && (thread ? thread.id === side.id : !side.id && messages[i]?.text === side.root.text)}
          thread={quote(messages[i]) ? () => openThread(i) : undefined}
        >
          {#snippet after()}
            {#if block.entry.code}{@render changed(block.entry.code)}{/if}
            {#if thread}
              <button class="replies" onclick={() => openThread(i)}>
                <Avatar path={chat.path} {name} size={18} avatar={agent?.avatar} avatarColor={agent?.avatarCor} />
                <b>{replies(thread.replies)}</b>
                {#if thread.asking}<span class="muted">esperando você</span>{:else if thread.working}<span class="muted">respondendo…</span>{/if}
              </button>
            {/if}
          {/snippet}
        </Post>
      {/if}
    {/each}
    {#if chat.permit}
      {#key chat.permit.id}
        <Permit permit={chat.permit} answer={(said) => call("permit", { path: chat.path, id: chat.permit!.id, answer: said })} />
      {/key}
    {/if}
    {#each chat.taskPermits ?? [] as p (p.path + p.id)}
      <p class="muted status">A tarefa "{p.task}" pede a sua permissão</p>
      <Permit permit={p} answer={(said) => call("permit", { path: p.path, id: p.id, answer: said })} />
    {/each}
    {#if chat.question}
      {#key JSON.stringify(chat.question.questions)}
        <Question pending={chat.question} answer={(answers) => call("answer", { path: chat.path, answers })} dismiss={() => call("stop", { path: chat.path })} />
      {/key}
    {/if}
    {#if chat.form}
      <!-- By id: what was typed stays while other news arrives, and a new form starts over. -->
      {#key chat.form.id}
        <UiForm form={chat.form} send={(values) => fill(chat.form!.id, values)} dismiss={() => call("stop", { path: chat.path })} />
      {/key}
    {/if}
    {#if refused}<p class="error" role="alert">{refused}</p>{/if}
    {#if chat.error}
      <p class="error" role="alert">{chat.error}</p>
    {/if}
    {#if elsewhere}
      <p class="muted">Este agente está aberto em outra Veronica (no terminal, por exemplo). Feche lá para usar aqui.</p>
    {/if}
    {#if chat.held?.length}
      <p class="muted status" role="status">Há mensagens entre {name} e {chat.held.map((p) => displayName(lastName(p))).join(", ")} esperando desde que o app fechou. Elas seguem quando você escrever aqui.</p>
    {/if}
    {#if activity}
      <div class="muted status now">
        <div role="status">
          {#if thought}<p class="thought">{thought}</p>{/if}
          <p class="doing" title={activity}>{activity}</p>
        </div>
        <!-- Outside the status: a screen reader would tell every second. -->
        {#if since}<span class="clock" aria-hidden="true">{elapsed(since, now)}</span>{/if}
      </div>
    {/if}
  </div>
</div>
{/if}
{#if tasks.length}<Tasks {tasks} open={openTask} {call} />{/if}
{#if jobs.length}<Jobs {jobs} {call} />{/if}
<form class={["composer", "docked", fresh && "roomy"]} onsubmit={(e) => (e.preventDefault(), send())}>
  <SlashMenu bind:this={menu} bind:draft {box} {client} {commands} />
  <MentionMenu {box} text={draft} agents={names} write={(text) => (draft = text)} above label="Agentes e arquivos" />
  <div class="box">
  <Attach bind:this={attach} path={chat.path} disabled={elsewhere || sending} view={showFile} />
  {#if held.length}
    <ul class="refs" aria-label="Do projeto, a enviar">
      {#each held as ref, i (i)}
        <li title={shown(ref.file)}>
          <FileIcon path={ref.file} />{tag(ref)}
          <button type="button" aria-label="Tirar {tag(ref)}" title="Tirar" onclick={() => (refs[chat.path] = held.filter((_, at) => at !== i))}><Icon name="close" size={11} /></button>
        </li>
      {/each}
    </ul>
  {/if}
  <textarea bind:this={box} rows={Math.min(6, Math.max(2, draft.split("\n").length))} aria-label="Mensagem" placeholder={suggestion || `Continue a conversa com ${name}`} bind:value={draft} readonly={locked} onkeydown={(e) => locked || key(e)} {@attach focus}></textarea>
  <Assist bind:this={assist} bind:draft bind:suggestion {box} {client} path={chat.path} {due} />
  <div class="bar">
    {#if agent}<ModelPicker path={chat.path} fallback={agent.model ?? ""} fixed={agent.fixed} {client} {providers} />{/if}
    <span class="spacer"></span>
    <button type="button" class="clip" aria-label="Anexar arquivo" title="Anexar arquivo" disabled={elsewhere || sending} onclick={() => attach?.choose()}><Icon name="clip" size={16} /></button>
    <Mic {client} bind:draft bind:locked />
    <!-- A working agent still takes a message: it joins the turn or waits for it. -->
    {#if working}
      <button type="button" class="round" aria-label="Parar o agente" title="Parar" onclick={() => call("stop", { path: chat.path })}><svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="currentColor"><rect width="12" height="12" rx="2" /></svg></button>
    {/if}
    {#if !working || draft.trim() || files.length || held.length}
      <button type="submit" class="round" aria-label="Enviar" title="Enviar" disabled={(!draft.trim() && !files.length && !held.length) || !!taking[chat.path] || sending || locked || elsewhere}><svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 13V3M3.5 7.5L8 3l4.5 4.5" /></svg>{#if fresh}<span class="label">Enviar</span>{/if}</button>
    {/if}
  </div>
  </div>
  <ComposerFoot {agent} {client} busy={working} />
</form>
{#if fresh}<Suggestions {client} path={chat.path} {pick} />{/if}
{#if fresh}<p class="caveat muted">{name} pode errar. Confira as respostas importantes.</p>{/if}
</div>
</div>
</div>
{#if taskView}
  <TaskPanel view={taskView} close={closeTask} />
{/if}
{#if side}
  {#key side.root}
    <ThreadPanel
      id={side.id}
      root={side.root}
      context={side.context}
      view={app.thread}
      marks={app.marks}
      path={chat.path}
      {name}
      {agent}
      {people}
      {client}
      {drafts}
      {area}
      opened={(id) => (side = { ...side!, id })}
      close={closeThread}
    />
  {/key}
{/if}
</div>

<style>
  .refs { display: flex; flex-wrap: wrap; gap: 6px; margin: 4px 0 0; padding: 0 4px; list-style: none; }
  .refs li { display: flex; align-items: center; gap: 6px; padding: 3px 4px 3px 9px; border: 1px solid var(--edge); border-radius: 8px; font-size: 12.5px; }
  .refs button { display: grid; place-items: center; width: 18px; height: 18px; padding: 0; border: 0; border-radius: 5px; background: none; color: var(--muted); }
  .refs button:hover { background: var(--active); color: var(--text); }
  .scroll { flex: 1; overflow-y: auto; }
  .split { position: relative; flex: 1; min-height: 0; display: flex; container-type: inline-size; }
  .left { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  /* Under a thread in full page: out of sight and of the keyboard. */
  .split:has(> :global(.panel.full)) > .left { visibility: hidden; }
  .replies { align-self: flex-start; display: flex; align-items: center; gap: 8px; padding: 3px 8px 3px 4px; border: 1px solid transparent; border-radius: 9px; background: none; font-size: 12.5px; }
  .replies b { color: var(--accent); font-weight: 650; }
  .replies:hover { border-color: var(--line); background: var(--raised); }
  .messages { flex: 1; min-height: 0; display: flex; flex-direction: column; }
  .messages[hidden] { display: none; }
  .status { padding-left: 48px; }
  .now { display: flex; align-items: flex-end; gap: 10px; }
  .now > div { min-width: 0; }
  .thought { font-style: italic; }
  .doing { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .clock { flex: none; font-size: 12px; font-variant-numeric: tabular-nums; }
  .column { display: flex; flex-direction: column; gap: 6px; padding: 18px 24px; max-width: var(--chat); margin: 0 auto; }
  p { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
  .stage { flex: 1; min-height: 0; display: flex; flex-direction: column; }
  .stage.fresh { overflow-y: auto; }
</style>
