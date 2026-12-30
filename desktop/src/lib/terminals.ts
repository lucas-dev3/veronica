// The terminals on the screen: which there are and whether the panel shows.
// What they say is in terminal-view.ts, loaded with the first one.

import type { Content } from "./tabs";

export type Term = { id: number; title: string; place: "panel" | "tab" };
export type Terms = { list: Term[]; panel: boolean; active: number | null };

export const noTerms: Terms = { list: [], panel: false, active: null };

/** A terminal the engine opened: in the panel, in front. */
export const added = (t: Terms, id: number, title: string): Terms => ({ list: [...t.list, { id, title, place: "panel" }], active: id, panel: true });

export const toggled = (t: Terms): Terms => ({ ...t, panel: !t.panel });

/** The agent whose folder a new terminal opens in; none is the user's own folder. */
export const folderAgent = (tab: { kind: Content["kind"]; path?: string | null } | undefined) => (tab?.kind === "agent" || tab?.kind === "file" || tab?.kind === "source" ? (tab.path ?? undefined) : undefined);

/** The keys that stay with the app while a terminal has the focus. */
export function appKeeps(e: { key: string; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; altKey: boolean }): boolean {
  if (e.altKey) return false;
  if (e.key === "Tab") return e.ctrlKey;
  return e.key.toLowerCase() === "j" && !e.shiftKey && (e.ctrlKey || e.metaKey);
}
