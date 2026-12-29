// Where the window has been, for the arrows of the header.

export type View = "tabs" | "boards" | "workflows" | "library" | "usage" | "apps" | "skills" | "settings";
/** A section, or the tab in front of the conversations (none: the empty screen). */
export type Place = { view: View; tab: number | null };
export type History = { list: Place[]; at: number };

export const noHistory: History = { list: [], at: -1 };

const KEPT = 50;
const same = (a: Place, b: Place) => a.view === b.view && a.tab === b.tab;

/** Arriving somewhere: what was ahead is gone. */
export function visit(h: History, place: Place): History {
  if (h.at >= 0 && same(h.list[h.at], place)) return h;
  const list = [...h.list.slice(0, h.at + 1), place].slice(-KEPT);
  return { list, at: list.length - 1 };
}

/** The nearest place that way which still exists and is not the one on screen. */
export function step(h: History, way: 1 | -1, exists: (place: Place) => boolean): History | null {
  for (let at = h.at + way; at >= 0 && at < h.list.length; at += way) {
    if (exists(h.list[at]) && !same(h.list[at], h.list[h.at])) return { ...h, at };
  }
  return null;
}
