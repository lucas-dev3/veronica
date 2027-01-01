<script lang="ts">
  import { payload } from "./lib/files";
  import { MediaQuery } from "svelte/reactivity";
  import { onMount, untrack, flushSync, tick } from "svelte";
  import AgentPage from "./components/AgentPage.svelte";
  import Apps from "./components/Apps.svelte";
  import Boards from "./components/Boards.svelte";
  import Library from "./components/Library.svelte";
  import LimitsPeek from "./components/LimitsPeek.svelte";
  import Skills from "./components/Skills.svelte";
  import Chat from "./components/Chat.svelte";
  import CallScreen from "./components/CallScreen.svelte";
  import { hang, phone, receive } from "./lib/phone.svelte";
  import Confirm from "./components/Confirm.svelte";
  import RailIcon from "./components/RailIcon.svelte";
  import Menu, { type Item } from "./components/Menu.svelte";
  import NewDialog, { type Editing } from "./components/NewDialog.svelte";
  import Problem from "./components/Problem.svelte";
  import Resizer from "./components/Resizer.svelte";
  import Room from "./components/Room.svelte";
  import Settings from "./components/Settings.svelte";
  import { voice } from "./lib/voice.svelte";
  import { declineUpdate, lookForUpdate, showUpdate, update } from "./lib/update.svelte";
  import UpdateDialog from "./components/UpdateDialog.svelte";
  import CloseGuard from "./components/CloseGuard.svelte";
  import Sidebar from "./components/Sidebar.svelte";
  import Starter from "./components/Starter.svelte";
  import TabBar from "./components/TabBar.svelte";
  import Usage from "./components/Usage.svelte";
  import WebTab from "./components/WebTab.svelte";
  import FileTab from "./components/FileTab.svelte";
  import WindowControls from "./components/WindowControls.svelte";
  import { createClient, type Client } from "./lib/client";
  import { learn } from "./lib/skillNames.svelte";
  import type { Skill } from "./lib/skills";
  import { icons } from "./lib/icons";
  import { prefs, set } from "./lib/prefs.svelte";
  import { byActivity } from "./lib/settings";
  import { play, signal } from "./lib/sounds";
  import { displayName, see, type Seen, type Visit } from "./lib/view";
  import type { Agent, Failure } from "./lib/protocol";
  import { initial, open, openRoom, reduce } from "./lib/state";
  import { activate, activeTab, closeTab, cycleTab, dropAgent, follow, finishForm, newTab, noTabs, openAgent, openChannel, openFile, openForm, openSource, openTerminalTab, openWeb, renameAgent, terminalTab, type Tabs } from "./lib/tabs";
  import { appTransport, inApp, onShown, openLink, setCloseQuits, setTheme, web } from "./transport";
  import { noHistory, step, visit as arrive, type Place, type View } from "./lib/history";
  import { pageAsks, tabbable, type Page } from "./lib/web";
  import { draftKey, drafts as unsaved } from "./lib/edits.svelte";
  import { refs, under, type Ref } from "./lib/refs.svelte";
  import { added, allEnded, closed, ended, endText, failed, folderAgent, noTerms, appKeeps, inPanel, moved, running, selected, toggled } from "./lib/terminals";

  let app = $state.raw(initial());
  let failure = $state.raw<Failure | null>(null);
  let client = $state.raw<Client | null>(null);
  let connected = $state(false);
  // What the main pane shows: the active tab.
  let tabs = $state.raw(noTabs);
  let notice = $state("");
  // Links open in tabs where the system can; `pages` is where each one is now.
  let canTab = false;
  const mayOpen = pageAsks();
  let pages = $state<Record<number, Page>>({});
  let settings = $state(false);
  /** The section the settings open in; empty is the first one. */
  let settingsAt = $state("");
  // The microphone was asked for with no model to hear with.
  $effect(() => {
    if (!voice.setup) return;
    voice.setup = false;
    settingsAt = "Voz";
    settings = true;
  });
  $effect(() => void (settings || (settingsAt = "")));
  // The kanban is a section of its own: it needs the whole width.
  let kanban = $state(false);
  // And the workflows, with their board of steps.
  let flows = $state(false);
  // A part of its own: the library that draws the arrows stays out of the start.
  const loadCodeBar = () => import("./components/CodeSidebar.svelte");
  const loadSource = () => import("./components/SourceTab.svelte");
  const loadFlows = () => import("./components/Workflows.svelte");
  // And the terminal, with its emulator.
  const loadTerminalPanel = () => import("./components/TerminalPanel.svelte");
  const loadTerminalView = () => import("./lib/terminal-view");
  const loadTerminalTab = () => import("./components/TerminalTab.svelte");
  let TerminalTab = $state.raw<Awaited<ReturnType<typeof loadTerminalTab>>["default"]>();
  let terminalView: Awaited<ReturnType<typeof loadTerminalView>> | undefined;
  let terms = $state.raw(noTerms);
  // In the page as soon as it is here: the focus goes to a terminal already drawn.
  let TerminalPanel = $state.raw<Awaited<ReturnType<typeof loadTerminalPanel>>["default"]>();
  let openingTerminal = false;
  // So is what was spent.
  let spending = $state(false);
  // The library, which stays in place once opened: what was typed is in it.
  let shelf = $state(false);
  let shelved = $state(false);
  // And so is the page of the apps and the skills.
  let shop = $state<"apps" | "skills" | null>(null);
  // Which of the two that page opens on: the last one looked at.
  let extra = $state<"apps" | "skills">("apps");
  // The list put away, to give the conversation the room; remembered.
  let folded = $state(localStorage.getItem("sidebar.folded") === "true");
  // Only opening and closing is animated: dragging the width follows the hand.
  let moving = $state(false);
  let settle: ReturnType<typeof setTimeout>;
  function fold(next: boolean) {
    if (next === folded) return;
    moving = true;
    clearTimeout(settle);
    settle = setTimeout(() => (moving = false), 300);
    folded = next;
    localStorage.setItem("sidebar.folded", String(next));
  }
  let adding = $state<"pick" | "group" | null>(null);

  // The width of the list, as the user left it, never crowding out the conversation.
  const SIDE = 280;
  const MIN_SIDE = 220;
  let wanted = $state(Number(localStorage.getItem("sidebar.width")) || SIDE);
  let windowWidth = $state(window.innerWidth);
  const maxSide = $derived(Math.max(MIN_SIDE, Math.min(520, windowWidth - 484)));
  const side = $derived(Math.min(maxSide, Math.max(MIN_SIDE, wanted)));

  // What was seen of each agent: the rest is news in the list.
  let seen = $state.raw<Seen>(JSON.parse(localStorage.getItem("agents.seen") ?? "{}"));
  $effect(() => {
    const next = see(untrack(() => seen), app.agents, settings || kanban || flows || spending || shelf || shop ? undefined : shownPath);
    if (next === untrack(() => seen)) return;
    seen = next;
    localStorage.setItem("agents.seen", JSON.stringify(next));
  });

  function resize(width: number) {
    wanted = width;
    localStorage.setItem("sidebar.width", String(width));
  }
  $effect(() => void setCloseQuits(prefs.closeQuits));
  $effect(() => void setTheme(prefs.theme));
  const lightSystem = new MediaQuery("prefers-color-scheme: light");
  /** What is on screen now, the computer's choice resolved. */
  const light = $derived(prefs.theme === "system" ? lightSystem.current : prefs.theme === "light");
  // What was typed and not sent, by agent.
  const drafts = new Map<string, string>();
  // Counts the requests put in a box from outside: the conversation is read anew.
  let handed = $state(0);

  const tab = $derived(activeTab(tabs));
  // The code bar, at the right: closed until asked for.
  const CODE = 300;
  let coding = $state(false);
  let codeWidth = $state(Number(localStorage.getItem("code.width")) || CODE);
  let codeTurn = $state.raw<{ path: string; id: string } | null>(null);
  // It shows the project of the agent whose tab is in front.
  const codePath = $derived(folderAgent(tab));
  const codeAgent = $derived(app.agents.find((a) => a.path === codePath));
  function resizeCode(width: number) {
    codeWidth = width;
    localStorage.setItem("code.width", String(width));
  }
  /** The button of the conversation and of an answer. */
  function showCode(path: string, turn?: string) {
    coding = turn ? true : !coding;
    codeTurn = turn ? { path, id: turn } : null;
  }
  const forms = $derived(tabs.list.filter((t) => t.kind === "form"));
  const webs = $derived(tabs.list.filter((t) => t.kind === "web"));
  const shownPath = $derived(tab?.kind === "agent" ? tab.path : undefined);
  const current = $derived(app.agents.find((a) => a.path === shownPath));
  const shownRoom = $derived(tab?.kind === "channel" ? tab.path : undefined);

  async function call(method: string, params?: object) {
    notice = "";
    try {
      await client!.call(method, params);
      return true;
    } catch (e) {
      notice = (e as Error).message;
      return false;
    }
  }

  function reopen(path: string) {
    app = open(app, path);
    call("open", { path });
  }

  function enter(name: string) {
    app = openRoom(app, name);
    call("channel.open", { name });
  }

  /** Changes the tabs; an agent coming to the front has its conversation read. */
  function go(next: Tabs) {
    const before = tabs.active;
    tabs = next;
    const now = activeTab(next);
    if (next.active === before) return;
    notice = "";
    if (now?.kind === "agent") reopen(now.path);
    if (now?.kind === "channel") enter(now.path);
  }

  function select(path: string) {
    const next = openAgent(tabs, path);
    // The agent already in front is read again, as a click asks.
    if (next.active === tabs.active) {
      reopen(path);
      // Its box is already there: the click took the focus from it.
      document.querySelector<HTMLTextAreaElement>("main .composer textarea")?.focus();
    }
    go(next);
  }

  /** A request from an app's page: it waits in the agent's box, not sent. */
  function hand(path: string, text: string) {
    const had = drafts.get(path);
    drafts.set(path, had?.trim() ? `${had}\n${text}` : text);
    handed++;
    shop = null;
    select(path);
  }

  // The right click on the code: to whom a file, or a part of it, goes.
  let offered = $state.raw<{ x: number; y: number; owner: string; ref: Ref; copy?: string; choosing?: boolean } | null>(null);

  /** It waits over the agent's box, not sent, with the whole path of the file. */
  async function take(to: string, owner: string, ref: Ref) {
    notice = "";
    try {
      const { root } = await client!.call<{ root: string }>("code.view", { path: owner, kind: "changes" });
      refs[to] = [...(refs[to] ?? []), { ...ref, file: under(root, ref.file) }];
      select(to);
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  function offers({ owner, ref, copy, choosing }: NonNullable<typeof offered>): Item[] {
    if (choosing)
      return app.agents
        .filter((a) => a.path !== owner)
        .map((a) => ({ label: [a.path, a.responsabilidade || a.description].filter(Boolean).join(" — "), icon: icons.agent, run: () => void take(a.path, owner, ref) }));
    return [
      ...(copy ? [{ label: "Copiar", icon: icons.copy, run: () => void navigator.clipboard.writeText(copy) }] : []),
      { label: "Enviar para a conversa", icon: icons.forward, run: () => void take(owner, owner, ref) },
      { label: "Enviar para outro agente…", icon: icons.agent, keep: true, run: () => (offered = { ...offered!, choosing: true }) },
    ];
  }

  /** From the empty conversation to another part of the app. */
  function visit(where: Visit) {
    if (where === "new") adding = "pick";
    else if (where === "boards") kanban = true;
    else shop = extra = where;
  }

  /** A message from the empty window: its tab opens once the engine takes it. */
  async function begin(path: string, text: string, files: File[]) {
    try {
      await client!.call("send", { path, text, files: files.length ? await payload(files) : undefined });
    } catch (e) {
      return (e as Error).message;
    }
    select(path);
    return "";
  }

  function selectRoom(name: string) {
    const next = openChannel(tabs, name);
    if (next.active === tabs.active) {
      enter(name);
      document.querySelector<HTMLTextAreaElement>("main .composer textarea")?.focus();
    }
    go(next);
  }

  /** Back to the conversations, from whatever section is in front. */
  function home() {
    settings = kanban = flows = spending = shelf = false;
    shop = null;
  }

  function openApps() {
    home();
    shop = extra = "apps";
  }

  /** The page of an agent, in its tab. */
  function configure(path: string) {
    home();
    go(openForm(tabs, path));
  }

  // Where the window has been, for the arrows of the header.
  let history = $state.raw(noHistory);
  const view = $derived<View>(settings ? "settings" : kanban ? "boards" : flows ? "workflows" : shelf ? "library" : spending ? "usage" : (shop ?? "tabs"));
  $effect(() => {
    const place: Place = { view, tab: view === "tabs" ? tabs.active : null };
    history = arrive(untrack(() => history), place);
  });
  /** A closed tab is not gone back to. */
  const exists = (p: Place) => p.tab === null || tabs.list.some((t) => t.id === p.tab);
  const behind = $derived(step(history, -1, exists));
  const ahead = $derived(step(history, 1, exists));

  function travel(to: typeof behind) {
    if (!to) return;
    history = to;
    const place = to.list[to.at];
    settings = place.view === "settings";
    kanban = place.view === "boards";
    flows = place.view === "workflows";
    shelf = place.view === "library";
    if (shelf) shelved = true;
    spending = place.view === "usage";
    shop = place.view === "apps" || place.view === "skills" ? place.view : null;
    if (shop) extra = shop;
    if (place.view !== "tabs") return;
    go(place.tab === null ? { ...tabs, active: null } : activate(tabs, place.tab));
  }

  /** The accounts live in the settings. */
  function toProviders() {
    settingsAt = "Provedores";
    settings = true;
  }

  /** The agent that comes with veronica, asked from anywhere. */
  const host = $derived(app.agents.find((a) => a.fixed));

  function add() {
    go(newTab(tabs));
    fold(false);
    flushSync(); // the box is there to take the focus
    document.querySelector<HTMLInputElement>('input[aria-label="Buscar agente"]')?.focus();
  }

  /** Shows the panel, with a terminal in it, and gives it the focus. With
   * `another`, one more, in the folder of the tab in front. */
  async function openTerminal(another = false) {
    home();
    if (openingTerminal) return;
    openingTerminal = true;
    notice = "";
    try {
      terminalView = await loadTerminalView();
      TerminalPanel = (await loadTerminalPanel()).default;
      if (inPanel(terms) && !another) terms = { ...terms, panel: true };
      else {
        const agent = folderAgent(tab);
        // The empty panel first: its size is the shell's.
        terms = { ...terms, panel: true };
        await tick();
        const size = terminalView.measure(document.querySelector<HTMLElement>("section.terminal .screen")!);
        const { id, title } = await client!.call<{ id: number; title: string }>("terminal.open", { agent, ...size });
        terminalView.create(id, client!.tell, size);
        terms = added(terms, id, title);
      }
      await tick();
      terminalView.focus(terms.active!);
    } catch (e) {
      // The engine says first what kind of refusal it is.
      const why = (e as Error).message;
      if (why.startsWith("spawn: ") && terminalView) {
        const text = why.slice("spawn: ".length);
        terms = failed(terms, text);
        terminalView.create(terms.active!, client!.tell);
        terminalView.end(terms.active!, text);
        await tick();
        terminalView.focus(terms.active!);
      } else {
        if (!inPanel(terms)) terms = { ...terms, panel: false };
        notice = why.replace(/^limite: /, "");
      }
    } finally {
      openingTerminal = false;
    }
  }

  function closeTerminal(id: number) {
    const tab = terminalTab(tabs, id);
    terms = closed(terms, id);
    if (tab) go(closeTab(tabs, tab.id));
    terminalView?.dispose(id);
    // A negative one is of the screen alone.
    if (id > 0) void call("terminal.close", { id });
    if (!tab) void focusTerminal();
  }

  async function toTab(id: number) {
    TerminalTab = (await loadTerminalTab()).default;
    terms = moved(terms, id, "tab");
    go(openTerminalTab(tabs, id));
  }

  function toPanel(id: number) {
    const tab = terminalTab(tabs, id);
    terms = moved(terms, id, "panel");
    if (tab) go(closeTab(tabs, tab.id));
    void focusTerminal();
  }

  async function focusTerminal() {
    await tick();
    if (terms.panel && terms.active !== null) terminalView?.focus(terms.active);
  }

  function shortcut(event: KeyboardEvent) {
    // Before the rest: the terminal is asked for from any section.
    if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "j") {
      event.preventDefault();
      if (event.repeat || !connected) return;
      const inSight = terms.panel && !(settings || kanban || flows || spending || shelf || shop);
      if (inSight) terms = toggled(terms);
      else void openTerminal();
      return;
    }
    // In a terminal the other keys are the shell's.
    if ((event.target as Element).closest?.(".xterm") && !appKeeps(event)) return;
    if (settings || kanban || flows || spending || shelf || shop || !(event.ctrlKey || event.metaKey)) return;
    if (event.key.toLowerCase() === "b" && event.altKey && !event.shiftKey) {
      event.preventDefault();
      return void (coding = !coding);
    }
    if (event.key.toLowerCase() === "b" && !event.altKey && !event.shiftKey) {
      event.preventDefault();
      return fold(!folded);
    }
    if (event.key === "Tab" && event.ctrlKey && !event.altKey) {
      event.preventDefault();
      return go(cycleTab(tabs, event.shiftKey ? -1 : 1));
    }
    if (event.key.toLowerCase() !== "w") return;
    event.preventDefault();
    if (tabs.active !== null) shut(tabs.active);
  }

  /** Closes a tab, asking before what was written in it is lost. */
  function shut(id: number) {
    const closing = tabs.list.find((x) => x.id === id);
    // Its tab is all there is of it on the screen: the shell ends with it.
    if (closing?.kind === "terminal") return closeTerminal(Number(closing.path));
    const key = closing?.kind === "source" && closing.part === "files" ? draftKey(closing.path, closing.file) : undefined;
    if (!key || !unsaved[key]) return go(closeTab(tabs, id));
    asking = {
      title: "Fechar sem salvar?",
      text: `O que você escreveu em ${(closing as { file: string }).file} e não salvou será perdido.`,
      action: "Fechar sem salvar",
      run: () => {
        delete unsaved[key];
        go(closeTab(tabs, id));
      },
    };
  }

  // The menu of an agent of the list, and what it asks before doing.
  let menu = $state.raw<{ path: string; x: number; y: number; moving: boolean } | null>(null);
  let asking = $state.raw<{ title: string; text: string; action: string; extra?: string; run: (extra: boolean) => void } | null>(null);
  // The menu of a space or a group, and the one being changed.
  let placeMenu = $state.raw<{ kind: "space" | "group"; id: string; x: number; y: number } | null>(null);
  let editing = $state.raw<Editing | null>(null);
  let favorites = $state.raw<string[]>(JSON.parse(localStorage.getItem("agents.favorites") ?? "[]"));

  function keep(next: string[]) {
    favorites = next;
    localStorage.setItem("agents.favorites", JSON.stringify(next));
  }

  async function duplicate(path: string) {
    notice = "";
    try {
      select((await client!.call<{ path: string }>("agent.duplicate", { path })).path);
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  async function move(path: string, space: string) {
    notice = "";
    try {
      const { path: to } = await client!.call<{ path: string }>("agent.update", { path, agent: { space } });
      keep(favorites.map((f) => (f === path ? to : f)));
      if (drafts.has(path)) drafts.set(to, drafts.get(path)!);
      drafts.delete(path);
      if (refs[path]) refs[to] = refs[path];
      delete refs[path];
      const front = shownPath === path;
      tabs = renameAgent(tabs, path, to);
      if (front) reopen(to);
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  async function remove(path: string, history: boolean) {
    if (!(await call("agent.delete", { path, history }))) return;
    keep(favorites.filter((f) => f !== path));
    drafts.delete(path);
    delete refs[path];
    go(dropAgent(tabs, path));
  }

  function items(agent: Agent, moving: boolean): Item[] {
    const { path, name } = agent;
    if (moving) {
      const targets = ["", ...app.spaces.map((s) => s.path)].filter((s) => s !== (agent.space ?? ""));
      return [
        { label: "Voltar", icon: icons.back, keep: true, run: () => (menu = { ...menu!, moving: false }) },
        ...targets.map((s, i) => ({ label: s || "Fora de espaço", icon: s ? icons.folder : icons.loose, line: i === 0, run: () => move(path, s) })),
      ];
    }
    const favorite = favorites.includes(path);
    const list: Item[] = [
      {
        label: "Nova conversa",
        icon: icons.thread,
        run: () =>
          (asking = {
            title: `Começar uma nova conversa com ${name}?`,
            text: "A conversa atual sai da tela e do contexto do agente. Ela fica na aba Anteriores, só para leitura. As threads dela são apagadas.",
            action: "Começar",
            run: async () => (await call("conversation.clear", { path })) && select(path),
          }),
      },
      { label: favorite ? "Desfavoritar" : "Favoritar", icon: favorite ? icons.unstar : icons.star, run: () => keep(favorite ? favorites.filter((f) => f !== path) : [...favorites, path]) },
    ];
    // The fixed agent has no file to change, copy or delete.
    if (agent.fixed) return list;
    list.push({ label: "Editar agente", icon: icons.edit, line: true, run: () => go(openForm(tabs, path)) });
    if (app.spaces.some((s) => s.path !== agent.space) || agent.space) {
      list.push({ label: "Mudar para…", icon: icons.move, keep: true, run: () => (menu = { ...menu!, moving: true }) });
    }
    list.push({ label: "Duplicar agente", icon: icons.copy, run: () => duplicate(path) });
    list.push({
      label: "Apagar agente",
      icon: icons.trash,
      line: true,
      danger: true,
      run: () =>
        (asking = {
          title: `Apagar ${name}?`,
          text: "A definição, as memórias e as threads do agente são apagadas. A conversa fica guardada.",
          action: "Apagar",
          extra: "Apagar também a conversa",
          run: (history) => remove(path, history),
        }),
    });
    return list;
  }

  async function editPlace(kind: "space" | "group", id: string) {
    notice = "";
    try {
      const found = await client!.call<Omit<Editing, "kind" | "id">>(kind === "space" ? "space.get" : "channel.get", kind === "space" ? { path: id } : { name: id });
      editing = { ...found, kind, id };
    } catch (e) {
      notice = (e as Error).message;
    }
  }

  function placeItems(kind: "space" | "group", id: string): Item[] {
    const what = kind === "space" ? "espaço" : "grupo";
    return [
      { label: `Editar ${what}`, icon: icons.edit, run: () => editPlace(kind, id) },
      {
        label: `Apagar ${what}`,
        icon: icons.trash,
        line: true,
        danger: true,
        run: () =>
          (asking = {
            title: `Apagar ${id}?`,
            text: kind === "space" ? "Só um espaço vazio pode ser apagado." : "O grupo é apagado com o histórico dele. Não há como desfazer.",
            action: "Apagar",
            run: () => call(kind === "space" ? "space.delete" : "channel.delete", kind === "space" ? { path: id } : { name: id }),
          }),
      },
    ];
  }

  const menuAgent = $derived(app.agents.find((a) => a.path === menu?.path));

  async function start() {
    failure = null;
    connected = false;
    const path = shownPath;
    const room = shownRoom;
    app = initial();
    await client!.start();
    // The chips of the skills in the messages need the names.
    client!.call<{ skills: Skill[] }>("skill.list", {}).then((r) => learn(r?.skills ?? []), () => {});
    if (path && !failure) reopen(path);
    if (room && !failure) enter(room);
  }

  // The browser's menu has "reload", which would restart the engine and stop
  // every agent: it stays only where it serves to copy and paste.
  function browserMenu(event: MouseEvent) {
    const editable = (event.target as Element).closest?.("input, textarea");
    if (!editable && !window.getSelection()?.toString()) event.preventDefault();
  }

  function linkClicked(event: MouseEvent) {
    const called = (event.target as Element).closest?.<HTMLElement>("[data-mention]");
    if (called) return event.type === "click" ? select(called.dataset.mention!) : undefined;
    const link = (event.target as Element).closest?.("a");
    if (!link) return;
    // The window never navigates: a link opens in the browser.
    event.preventDefault();
    const url = link.getAttribute("href") ?? "";
    if (event.type === "click" && /^(https?|mailto):/i.test(url)) followLink(url);
  }

  function followLink(url: string) {
    const inside = prefs.openLinks === "tab" && tabbable(url);
    if (inside && canTab) {
      home();
      go(openWeb(tabs, url));
    } else openLink(url, inside).catch((e) => (notice = String(e)));
  }

  onMount(() => {
    void web.reset().then(async () => (canTab = await web.tabs()));
    const stop = web.on((event) => {
      // What a page asks never leaves the app, nor takes the user from elsewhere.
      if (event.kind === "new") {
        const front = settings || kanban || flows || spending || shelf || shop ? undefined : (tabs.active ?? undefined);
        if (mayOpen(event.id, front, Date.now()) && tabbable(event.url)) go(openWeb(tabs, event.url));
        return;
      }
      const title = event.title ?? (pages[event.id]?.url === event.url ? pages[event.id].title : "");
      pages[event.id] = { url: event.url, title };
    });
    return () => void stop.then((fn) => fn());
  });

  // A release says when there is a newer one; a build of one's own does not.
  onMount(() => {
    void lookForUpdate();
    const every = setInterval(() => void lookForUpdate(), 6 * 60 * 60 * 1000);
    return () => clearInterval(every);
  });

  onMount(() => {
    (async () => {
      const transport = inApp || !import.meta.env.DEV ? appTransport : (await import("./dev/fixture")).fixture;
      client = createClient(
        transport,
        (m) => {
          // A terminal's output comes by the thousands and changes nothing else.
          if (m.type === "terminal") {
            const ack = (bytes: number) => client!.tell("terminal.ack", { id: m.id, bytes });
            return terminalView ? terminalView.write(m.id, m.data, m.bytes, ack) : ack(m.bytes);
          }
          if (m.type === "terminal.end") {
            terms = ended(terms, m.id, endText(m.code));
            return terminalView?.end(m.id, endText(m.code));
          }
          if (m.type === "call") return receive(m);
          // A login no page asked for: nobody else would open it.
          if (m.type === "app" && m.open) openLink(m.url, false).catch((e) => (notice = String(e)));
          if (m.type === "hello") connected = true;
          const before = app;
          app = reduce(app, m);
          const sound = signal(before, app);
          if (sound && prefs.sounds) play(sound, prefs.tones[sound]);
          // What Veronica removed or renamed takes its tabs along.
          if (m.type === "gone") {
            const front = m.to !== undefined && shownPath === m.path;
            go(follow(tabs, m));
            if (front) reopen(m.to!);
          }
        },
        (f) => {
          hang("O motor parou; a ligação foi encerrada.");
          // An engine that never came up is told by the screen alone.
          if (f && connected && prefs.sounds) play("erro", prefs.tones.erro);
          failure = f;
          // The shells went with the engine. They stay on the screen, to be
          // read once it is back.
          // SPEC_DEVIATION: design.md removes them when the engine restarts.
          // Reason: the window is hidden until then, so TERM-10's line would never be seen.
          const stopped = "O motor parou; o terminal foi encerrado.";
          for (const id of running(terms)) terminalView?.end(id, stopped);
          terms = allEnded(terms, stopped);
        },
      );
      await start();
    })();
    // The window coming back: the engine let the idle agents go.
    const stop = onShown(() => shownPath && reopen(shownPath));
    return () => void stop.then((fn) => fn());
  });
</script>

<svelte:window onkeydown={shortcut} bind:innerWidth={windowWidth} />
<svelte:document onclick={linkClicked} onauxclick={linkClicked} oncontextmenu={browserMenu} />

{#snippet glyph(path: string, size = 18)}
  <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d={path} /></svg>
{/snippet}

<WindowControls />
<CloseGuard />

{#if update.showing && update.found}
  <UpdateDialog found={update.found} close={() => (update.showing = false)} />
{/if}

<!-- At the left, over the list: the view of a link's tab would cover it. -->
{#if update.told}
  <aside class="newer" aria-labelledby="newer-title">
    <b id="newer-title">Nova versão disponível</b>
    <span class="muted">Veronica {update.told.version} já pode ser instalada.</span>
    <div>
      <button class="primary" onclick={() => (showUpdate(), (update.told = null))}>Ver novidades</button>
      <button class="pill" onclick={declineUpdate}>Agora não</button>
    </div>
  </aside>
{/if}

{#if menu && menuAgent}
  <Menu x={menu.x} y={menu.y} label="Ações de {menuAgent.name}" items={items(menuAgent, menu.moving)} close={() => (menu = null)} />
{/if}

{#if offered}
  <Menu x={offered.x} y={offered.y} label="Enviar ao agente" items={offers(offered)} close={() => (offered = null)} />
{/if}

{#if placeMenu}
  <Menu x={placeMenu.x} y={placeMenu.y} label="Ações de {placeMenu.id}" items={placeItems(placeMenu.kind, placeMenu.id)} close={() => (placeMenu = null)} />
{/if}

{#if editing}
  <NewDialog client={client!} agents={app.agents} {editing} agent={() => {}} created={() => {}} close={() => (editing = null)} />
{/if}

{#if asking}
  <Confirm {...asking} close={() => (asking = null)} />
{/if}

{#if adding}
  <NewDialog
    client={client!}
    agents={app.agents}
    agent={() => go(openForm(tabs, null))}
    created={(kind, name) => kind === "group" && selectRoom(name)}
    start={adding}
    close={() => (adding = null)}
  />
{/if}

{#if failure || !connected}
  <div class="grip" data-tauri-drag-region></div>
{/if}

{#if failure}
  <Problem {failure} retry={start} />
{:else if !connected && !forms.length}
  <p class="muted loading">Iniciando a Veronica no WSL…</p>
{/if}
{#if connected || forms.length}
  <div class="window" hidden={!!failure} style:--side="{side}px">
    <header class="top" data-tauri-drag-region>
      <div class="arrows">
        <button class="fold" aria-label="Voltar" title="Voltar" disabled={!behind} onclick={() => travel(behind)}>
          {@render glyph("M19 12H5M11 6l-6 6 6 6")}
        </button>
        <button class="fold" aria-label="Avançar" title="Avançar" disabled={!ahead} onclick={() => travel(ahead)}>
          {@render glyph("M5 12h14M13 6l6 6-6 6")}
        </button>
      </div>
      <button class="fold" aria-label={folded ? "Mostrar a lista" : "Esconder a lista"} title="{folded ? "Mostrar" : "Esconder"} a lista (Ctrl+B)" aria-expanded={!folded} disabled={settings || kanban || flows || spending || shelf || !!shop} onclick={() => fold(!folded)}>
        <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="3" /><path d="M9 4v16" /></svg>
      </button>
      <TabBar
        {tabs}
        {pages}
        agents={app.agents}
        select={(id) => (home(), go(activate(tabs, id)))}
        close={shut}
        add={() => (home(), add())}
        terminal={() => void openTerminal()}
        terminals={terms.list}
      />
    </header>
    <div class="body">
      <nav class="rail" aria-label="Seções">
        <img class="mark" src="/icon.svg" alt="Veronica" title="Veronica" />
        <button class="first" aria-label="Agentes" title="Agentes" aria-current={settings || kanban || flows || spending || shelf || shop ? undefined : "page"} onclick={() => (home(), fold(false))}>
          <RailIcon name="agents" />
        </button>
        <button aria-label="Quadros" title="Quadros" aria-current={kanban && !settings ? "page" : undefined} onclick={() => (home(), (kanban = true))}>
          <RailIcon name="boards" />
        </button>
        <button aria-label="Workflows" title="Workflows" aria-current={flows && !settings ? "page" : undefined} onclick={() => (home(), (flows = true))}>
          <RailIcon name="workflows" />
        </button>
        <button aria-label="Biblioteca" title="Biblioteca" aria-current={shelf && !settings ? "page" : undefined} onclick={() => (home(), (shelf = shelved = true))}>
          <RailIcon name="library" />
        </button>
        <div class="foot">
          <LimitsPeek client={client!} current={spending && !settings} go={() => (home(), (spending = true))} />
        </div>
        <button aria-label="Apps e Skills" title="Apps e Skills" aria-current={(shop === "apps" || shop === "skills") && !settings ? "page" : undefined} onclick={() => (home(), (shop = extra))}>
          <RailIcon name="apps" />
        </button>
        <button aria-label={light ? "Usar o tema escuro" : "Usar o tema claro"} title={light ? "Usar o tema escuro" : "Usar o tema claro"} onclick={() => set("theme", light ? "dark" : "light")}>
          {@render glyph(light ? icons.moon : icons.sun)}
        </button>
        <button aria-label="Configurações" title="Configurações" aria-current={settings ? "page" : undefined} onclick={() => (settings = !settings)}>
          <RailIcon name="settings" />
        </button>
      </nav>
      <div class="board">
      {#if settings}
        <Settings engine={app.version} call={client!.call} agents={app.agents} at={settingsAt} progress={app.voice} downloads={app.downloads} logins={app.logins} close={() => (settings = false)} />
      {/if}
      {#if kanban}
        <div class="sheet" hidden={settings}>
          <Boards boards={app.boards} board={app.board} agents={app.agents} client={client!} closed={() => (app = { ...app, board: null })} />
        </div>
      {/if}
      {#if shelved}
        <div class="sheet" hidden={!shelf || settings}>
          <Library call={client!.call} active={shelf && !settings} />
        </div>
      {/if}
      {#if flows}
        <div class="sheet" hidden={settings}>
          {#await loadFlows()}
            <p class="muted loading">Abrindo os workflows…</p>
          {:then { default: Workflows }}
            <Workflows workflows={app.workflows} workflow={app.workflow} run={app.workflowRun} agents={app.agents} client={client!} closed={() => (app = { ...app, workflow: null, workflowRun: null })} runClosed={() => (app = { ...app, workflowRun: null })} />
          {:catch}
            <p class="muted loading" role="alert">Não deu para abrir a tela de workflows. Reinicie o app.</p>
          {/await}
        </div>
      {/if}
      {#if spending && !settings}
        <div class="sheet"><Usage client={client!} agents={app.agents} /></div>
      {/if}
      {#if shop && !settings}
        <div class="sheet">
          <div class="page">
            <div class="column wide">
                <div class="views" role="tablist" aria-label="Apps e Skills">
                  {#each [["apps", "Apps"], ["skills", "Skills"]] as const as [id, label] (id)}
                    <button role="tab" aria-selected={shop === id} onclick={() => (shop = extra = id)}>{label}</button>
                  {/each}
                </div>
                {#if shop === "apps"}
                  <Apps call={client!.call} logins={app.appLogins} agents={app.agents} ask={hand} {configure} />
                {:else}
                  <Skills call={client!.call} />
                {/if}
            </div>
          </div>
        </div>
      {/if}
      <!-- Stays in place behind the settings and the boards, with what was typed. -->
      <div class="work" hidden={settings || kanban || flows || spending || shelf || !!shop}>
      <div class={["side", folded && "folded", moving && "moving"]} inert={folded}>
        <Sidebar
            agents={prefs.sortBy === "recent" ? byActivity(app.agents) : app.agents}
            spaces={app.spaces}
            problems={app.problems}
            selected={shownPath ?? null}
            {select}
            create={(kind) => (adding = kind)}
            channels={app.channels}
            channel={shownRoom ?? null}
            openChannel={selectRoom}
            {favorites}
            {seen}
            menu={(a, x, y) => (menu = { path: a.path, x, y, moving: false })}
            edit={(kind, id, x, y) => (placeMenu = { kind, id, x, y })}
            width={side}
        />
        <Resizer width={side} min={MIN_SIDE} max={maxSide} initial={SIDE} {resize} />
      </div>
      <div class="sheet">
        <main>
          {#if notice}
            <p class="notice error" role="alert">{notice}</p>
          {/if}
          <!-- A form stays in place while another tab is in front, with what was typed. -->
          {#each forms as form (form.id)}
            <div class="pane" hidden={form.id !== tabs.active}>
              <AgentPage
                client={client!}
                path={form.path}
                agent={app.agents.find((a) => a.path === form.path)}
                spaces={app.spaces}
                tasks={app.tasks}
                agents={app.agents}
                active={form.id === tabs.active}
                {openApps}
                cancel={() => go(closeTab(tabs, form.id))}
                done={(path) => {
                  const front = tabs.active === form.id;
                  go(finishForm(tabs, form.id, path));
                  if (front) reopen(path);
                }}
              />
            </div>
          {/each}
          <!-- And a link's tab, with its page loaded. -->
          {#each webs as link (link.id)}
            <div class="pane" hidden={link.id !== tabs.active}>
              <WebTab id={link.id} url={pages[link.id]?.url ?? link.path} moved={(url) => (pages[link.id] = { title: pages[link.id]?.title ?? "", url })} />
            </div>
          {/each}
          {#if tab?.kind === "agent" && app.chat?.path === tab.path}
            {#key `${tab.path} ${handed}`}
              <Chat
                state={app}
                name={displayName(current?.name ?? tab.path)}
                agent={current}
                agents={app.agents}
                client={client!}
                providers={toProviders}
                more={current ? (x, y) => (menu = { path: current!.path, x, y, moving: false }) : undefined}
                {call}
                {drafts}
                {visit}
                {openApps}
                code={(turn) => showCode(current?.path ?? app.chat!.path, turn)}
                {coding}
                showFile={(file) => go(openFile(tabs, current?.path ?? app.chat!.path, file))}
              />
            {/key}
          {:else if tab?.kind === "channel" && app.room?.name === tab.path}
            {#key tab.path}
              <Room room={app.room} channel={app.channels.find((c) => c.name === tab.path)} agents={app.agents} {call} {drafts} marks={app.marks[`#${app.room.name}`] ?? []} client={client!} />
            {/key}
          {:else if tab?.kind === "terminal"}
            {const term = $derived(terms.list.find((x) => String(x.id) === tab.path))}
            {#if TerminalTab && term}
              {#key tab.id}
                <TerminalTab {term} move={() => toPanel(term.id)} />
              {/key}
            {/if}
          {:else if tab?.kind === "file"}
            {#key tab.id}
              <FileTab client={client!} path={tab.path} file={tab.file} />
            {/key}
          {:else if tab?.kind === "source"}
            {const owner = $derived(app.agents.find((a) => a.path === tab.path))}
            {#key tab.id}
              {#await loadSource() then { default: SourceTab }}
                <SourceTab client={client!} path={tab.path} file={tab.file} part={tab.part} turn={tab.turn} base={tab.base} state={owner?.state} edit={() => go(openSource(tabs, tab.path, { file: tab.file, part: "files" }))} share={(at, ref, copy) => (offered = { ...at, owner: tab.path, ref, copy })} />
              {/await}
            {/key}
          {:else if tab?.kind !== "form" && tab?.kind !== "web"}
            <div class={["welcome", app.agents.length && "started"]}>
              {#if app.agents.length}
                <Starter agents={app.agents} {favorites} client={client!} send={begin} {drafts} {visit} view={(path, file) => go(openFile(tabs, path, file))} />
              {:else}
                <h1>Com quem vamos trabalhar?</h1>
                <p class="muted">Ainda não há agentes. Crie o primeiro no botão + da lista.</p>
              {/if}
            </div>
          {/if}
          {#if TerminalPanel && (terms.list.length || terms.panel)}
            <TerminalPanel {terms} hide={() => (terms = toggled(terms))} close={closeTerminal} add={() => void openTerminal(true)} select={(id) => ((terms = selected(terms, id)), void focusTerminal())} move={(id) => void toTab(id)} />
          {/if}
        <CallScreen place="screen" away={!!(settings || kanban || flows || spending || shelf || shop)} agents={app.agents} channel={app.channels.find((c) => c.name === phone.room)} />
        </main>
      </div>
      {#if coding && codePath}
        <Resizer width={codeWidth} min={220} max={560} initial={CODE} resize={resizeCode} mirrored label="Largura do código" />
        <div class="sheet codebar" style:width="{codeWidth}px">
          {#key codePath}
            {#await loadCodeBar() then { default: CodeSidebar }}
              <CodeSidebar
                client={client!}
                path={codePath}
                name={displayName(codeAgent?.name ?? codePath)}
                state={codeAgent?.state}
                turn={codeTurn?.path === codePath ? codeTurn.id : undefined}
                current={tab?.kind === "source" ? tab : undefined}
                open={(source) => go(openSource(tabs, codePath!, source))}
                leaveTurn={() => (codeTurn = null)}
                close={() => (coding = false)}
                share={(at, ref) => (offered = { ...at, owner: codePath!, ref })}
              />
            {/await}
          {/key}
        </div>
      {/if}
      </div>
      </div>
    </div>
    <CallScreen place="bar" away={!!(settings || kanban || flows || spending || shelf || shop)} agents={app.agents} channel={app.channels.find((c) => c.name === phone.room)} />
    <footer class="status">
      {#if connected}
        <span class="engine"><span class="online"></span>Motor conectado</span>
      {/if}
      <span class="spacer"></span>
      {#if host}
        <button class="ask" onclick={() => (home(), select(host!.path))}>
          {@render glyph(icons.spark, 15)}
          Perguntar à {displayName(host.name)}
        </button>
      {/if}
    </footer>
  </div>
{/if}

<style>
  .window { height: 100%; display: flex; flex-direction: column; }
  .window[hidden] { display: none; }
  .top { height: 48px; flex: none; display: flex; align-items: center; gap: 12px; padding: 0 126px 0 13px; }
  .grip { position: fixed; inset: 0 0 auto 0; height: 48px; }
  .fold { width: 30px; height: 30px; flex: none; display: grid; place-items: center; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  /* The arrows and the button of the list are one group. */
  .arrows { display: flex; gap: 2px; margin-right: -10px; }
  .fold:hover:not(:disabled) { background: var(--on-frame); color: var(--text); }
  /* The list slides shut behind the rail; what is in it keeps its width. */
  .side { display: flex; flex: none; min-height: 0; overflow: hidden; interpolate-size: allow-keywords; }
  .side.folded { width: 0; visibility: hidden; }
  .side.moving { transition: width 260ms cubic-bezier(0.16, 1, 0.3, 1), visibility 260ms; }
  @media (prefers-reduced-motion: reduce) {
    .side.moving { transition: none; }
  }
  .body { flex: 1; display: flex; min-height: 0; padding-right: 8px; }
  .rail { width: 56px; flex: none; display: flex; flex-direction: column; align-items: center; gap: 4px; min-height: 0; overflow-y: auto; scrollbar-width: none; }
  .rail button { width: 34px; height: 34px; flex: none; border: 0; border-radius: 10px; background: none; color: var(--muted); display: grid; place-items: center; }
  .rail button:hover { background: var(--on-frame); color: var(--text); }
  .rail button[aria-current] { background: var(--on-frame); color: var(--text); }
  .rail button:focus-visible { outline-offset: -2px; }
  .mark { width: 34px; height: 34px; flex: none; border: 1px solid var(--edge); border-radius: 9px; }
  /* A new group of the rail keeps its distance. */
  .rail .first { margin-top: 12px; }
  /* What is about the app itself sits at the foot. */
  .rail .foot { margin-top: auto; }
  /* One card for the whole screen: the list and what is open, a line between them. */
  .board { flex: 1; min-width: 0; display: flex; background: var(--canvas); border: 1px solid var(--edge); border-radius: 14px; overflow: hidden; }
  .status { height: 36px; flex: none; display: flex; align-items: center; gap: 8px; padding: 0 12px 0 64px; font-size: 13px; color: var(--muted); white-space: nowrap; }
  .status button { display: flex; align-items: center; gap: 7px; height: 28px; padding: 0 10px; border: 0; border-radius: 8px; background: none; color: var(--muted); }
  .status button:hover { background: var(--on-frame); color: var(--text); }
  .engine { display: flex; align-items: center; gap: 8px; }
  .online { width: 7px; height: 7px; border-radius: 4px; background: var(--ok); }
  .newer { position: fixed; left: 64px; bottom: 44px; z-index: 20; width: 264px; display: flex; flex-direction: column; gap: 6px; padding: 14px; background: var(--canvas); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 12px 32px light-dark(#00000026, #000a); }
  .newer div { display: flex; gap: 8px; margin-top: 4px; white-space: nowrap; }
  .work { display: contents; }
  .work[hidden], .sheet[hidden] { display: none; }
  .page { flex: 1; min-width: 0; overflow-y: auto; }
  .page .column { max-width: 760px; margin: 0 auto; padding: 40px 32px; }
  .page .column.wide { max-width: 1160px; }
  /* An app's own page reads in one column, tabs included. */
  .page .column.wide:has(:global(.page-of)) { max-width: 824px; }
  .page { scrollbar-gutter: stable; }
  .page .views { margin-bottom: 24px; padding: 0; }
  .sheet { position: relative; flex: 1; min-width: 0; display: flex; overflow: hidden; }
  .sheet.codebar { flex: none; max-width: 45%; border-left: 1px solid var(--line); }
  main { position: relative; flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .welcome { position: relative; z-index: 1; width: 100%; max-width: 720px; margin: auto; padding: 24px 24px 14vh; text-align: center; }
  h1 { margin: 18px 0 20px; text-wrap: balance; font-size: 26px; font-weight: 500; letter-spacing: -0.01em; }
  .welcome p { margin: 0; }
  /* With agents the greeting takes the height and the box sits at the foot. */
  .welcome.started { flex: 1; min-height: 0; max-width: none; margin: 0; padding: 0; display: flex; flex-direction: column; overflow-y: auto; }
  .notice { margin: 0; padding: 10px 24px; border-bottom: 1px solid var(--line); white-space: pre-line; }
  .loading { margin: auto; }
  .pane { flex: 1; min-height: 0; display: flex; flex-direction: column; }
  .pane[hidden] { display: none; }
</style>
