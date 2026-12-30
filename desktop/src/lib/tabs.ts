// The tabs above the conversation. Closing one only takes it off the screen:
// the agent keeps working.

import type { Source } from "./code";

/** An attachment on the screen: kept by the engine (`id`), or still in the box
 * (`blob`). */
export type Viewed = { name: string; id?: string; blob?: Blob };

export type Content = { kind: "file"; path: string; file: Viewed } | { kind: "agent"; path: string } | { kind: "form"; path: string | null } | { kind: "channel"; path: string } | { kind: "web"; path: string } | { kind: "terminal"; path: string } | ({ kind: "source"; path: string } & Source) | { kind: "empty" };
export type Tab = Content & { id: number };
export type Tabs = { list: Tab[]; active: number | null; next: number };

export const noTabs: Tabs = { list: [], active: null, next: 1 };

export const activeTab = (t: Tabs) => t.list.find((x) => x.id === t.active);

export const activate = (t: Tabs, id: number): Tabs => ({ ...t, active: id });

/** The tab beside the active one, going around at the ends. */
export function cycleTab(t: Tabs, step: 1 | -1): Tabs {
  const at = t.list.findIndex((x) => x.id === t.active);
  if (at < 0) return t;
  return activate(t, t.list[(at + step + t.list.length) % t.list.length].id);
}

function same(a: Content, b: Content): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === "empty") return true;
  if (a.path !== (b as { path: string | null }).path) return false;
  if (a.kind === "source") {
    const other = b as typeof a;
    return a.file === other.file && a.part === other.part && a.turn === other.turn;
  }
  if (a.kind !== "file") return true;
  const other = (b as typeof a).file;
  return a.file.id === other.id && a.file.blob === other.blob;
}

/** Goes to the tab with this content, or makes it: in place of the empty one. */
function show(t: Tabs, content: Content): Tabs {
  const found = t.list.find((x) => same(x, content));
  // A source tab takes the base it is opened with.
  if (found) return { ...activate(t, found.id), list: t.list.map((x) => (x === found ? { ...content, id: x.id } : x)) };
  const tab = { ...content, id: t.next };
  const current = activeTab(t);
  const list = current?.kind === "empty" ? t.list.map((x) => (x === current ? tab : x)) : [...t.list, tab];
  return { list, active: tab.id, next: t.next + 1 };
}

export const openAgent = (t: Tabs, path: string) => show(t, { kind: "agent", path });
export const openForm = (t: Tabs, path: string | null) => show(t, { kind: "form", path });
/** A group's tab: path is its name. */
export const openChannel = (t: Tabs, name: string) => show(t, { kind: "channel", path: name });
/** A link's tab: path is the address it was opened at, wherever it went. */
export const openWeb = (t: Tabs, url: string) => show(t, { kind: "web", path: url });
/** A file of an agent's folder, or what changed in it. */
export const openSource = (t: Tabs, path: string, source: Source) => show(t, { kind: "source", path, ...source });
/** An attachment of a message to the agent. */
export const openFile = (t: Tabs, path: string, file: Viewed) => show(t, { kind: "file", path, file });
/** A terminal taken out of the panel: path is its id. */
export const openTerminalTab = (t: Tabs, id: number) => show(t, { kind: "terminal", path: String(id) });
export const terminalTab = (t: Tabs, id: number) => t.list.find((x) => x.kind === "terminal" && x.path === String(id));
export const newTab = (t: Tabs) => show(t, { kind: "empty" });

export function closeTab(t: Tabs, id: number): Tabs {
  const at = t.list.findIndex((x) => x.id === id);
  if (at < 0) return t;
  const list = t.list.filter((x) => x.id !== id);
  const active = t.active === id ? (list[Math.min(at, list.length - 1)]?.id ?? null) : t.active;
  return { ...t, list, active };
}

/** The form saved: its tab gives way to the agent's. */
export function finishForm(t: Tabs, id: number, path: string): Tabs {
  const open = t.list.find((x) => x.kind === "agent" && x.path === path);
  if (open) return activate(closeTab(t, id), open.id);
  return { ...t, list: t.list.map((x) => (x.id === id ? { kind: "agent", path, id } : x)), active: id };
}

const ofAgent = (x: Tab): x is Tab & { path: string } => x.kind === "agent" || x.kind === "form" || x.kind === "source" || x.kind === "file";

/** The agent is gone: its tabs close. */
export const dropAgent = (t: Tabs, path: string): Tabs =>
  t.list.filter((x) => ofAgent(x) && x.path === path).reduce((t, x) => closeTab(t, x.id), t);

/** The agent moved: its tabs go with it. */
export const renameAgent = (t: Tabs, from: string, to: string): Tabs => ({
  ...t,
  list: t.list.map((x) => (ofAgent(x) && x.path === from ? { ...x, path: to } : x)),
});

/** An agent or channel changed by someone else than this screen: its tabs
 * close, or go with it to `to`. */
export function follow(t: Tabs, gone: { kind: "agent" | "channel"; path: string; to?: string }): Tabs {
  if (gone.to) return renameAgent(t, gone.path, gone.to);
  if (gone.kind === "agent") return dropAgent(t, gone.path);
  return t.list.filter((x) => x.kind === "channel" && x.path === gone.path).reduce((t, x) => closeTab(t, x.id), t);
}
