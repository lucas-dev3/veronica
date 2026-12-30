// The terminals on the screen: which there are and whether the panel shows.
// What they say is in terminal-view.ts, loaded with the first one.

import type { Content } from "./tabs";

/** `ended` is the line it was left with: nothing more is typed to it. */
export type Term = { id: number; title: string; place: "panel" | "tab"; ended?: string };
export type Terms = { list: Term[]; panel: boolean; active: number | null };

export const noTerms: Terms = { list: [], panel: false, active: null };

/** A terminal the engine opened: in the panel, in front. */
export const added = (t: Terms, id: number, title: string): Terms => ({ list: [...t.list, { id, title, place: "panel" }], active: id, panel: true });

/** A shell that did not open: a terminal of the screen alone, to say why. Its
 * id is negative, never one of the engine's. */
export function failed(t: Terms, text: string): Terms {
  const id = Math.min(0, ...t.list.map((x) => x.id)) - 1;
  return { list: [...t.list, { id, title: "Terminal", place: "panel", ended: text }], active: id, panel: true };
}

export const ended = (t: Terms, id: number, text: string): Terms => ({ ...t, list: t.list.map((x) => (x.id === id ? { ...x, ended: text } : x)) });

/** The ids of the terminals whose shell still runs. */
export const running = (t: Terms) => t.list.filter((x) => x.ended === undefined).map((x) => x.id);

/** The engine stopped, and the shells with it. */
export const allEnded = (t: Terms, text: string): Terms => ({ ...t, list: t.list.map((x) => (x.ended === undefined ? { ...x, ended: text } : x)) });

/** The last terminal of the panel takes the panel with it. */
export function closed(t: Terms, id: number): Terms {
  const list = t.list.filter((x) => x.id !== id);
  const inPanel = list.filter((x) => x.place === "panel");
  const active = t.active === id ? (inPanel.at(-1)?.id ?? null) : t.active;
  return { list, active, panel: t.panel && inPanel.length > 0 };
}

/** The line a shell leaves on the screen when it ends. */
export const endText = (code: number | null) => (code === null ? "Processo encerrado" : `Processo encerrado (código ${code})`);

export const toggled = (t: Terms): Terms => ({ ...t, panel: !t.panel });

/** The agent whose folder a new terminal opens in; none is the user's own folder. */
export const folderAgent = (tab: { kind: Content["kind"]; path?: string | null } | undefined) => (tab?.kind === "agent" || tab?.kind === "file" || tab?.kind === "source" ? (tab.path ?? undefined) : undefined);

/** Between the panel and a tab: the same terminal, shell and all. */
export function moved(t: Terms, id: number, place: Term["place"]): Terms {
  const list = t.list.map((x) => (x.id === id ? { ...x, place } : x));
  if (place === "panel") return { list, active: id, panel: true };
  const left = list.filter((x) => x.place === "panel");
  return { list, active: t.active === id ? (left.at(-1)?.id ?? null) : t.active, panel: t.panel && left.length > 0 };
}

export const inPanel = (t: Terms) => t.list.some((x) => x.place === "panel");

export const selected = (t: Terms, id: number): Terms => (t.list.some((x) => x.id === id) ? { ...t, active: id } : t);

/** Copying and pasting with Shift, so that Ctrl+C stays the shell's. */
export function clipboardAction(e: { key: string; ctrlKey: boolean; shiftKey: boolean; altKey: boolean }): "copy" | "paste" | null {
  if (!e.ctrlKey || !e.shiftKey || e.altKey) return null;
  const key = e.key.toLowerCase();
  return key === "c" ? "copy" : key === "v" ? "paste" : null;
}

/** The keys that stay with the app while a terminal has the focus. */
export function appKeeps(e: { key: string; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; altKey: boolean }): boolean {
  if (e.altKey) return false;
  if (e.key === "Tab") return e.ctrlKey;
  return e.key.toLowerCase() === "j" && !e.shiftKey && (e.ctrlKey || e.metaKey);
}
