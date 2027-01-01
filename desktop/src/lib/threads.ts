import type { Entry, Mark, Quote } from "./protocol";

// The messages have no id: a thread finds its own by what it says. The start
// is enough, as the live text and the saved one may differ at the end.
const key = (kind: string, text = "") => `${kind} ${text.trim().slice(0, 200)}`;

/** Which entry of the conversation (null: not a message) each thread hangs from. */
export function anchor<T extends { root: Quote }>(entries: (Entry | null)[], threads: T[]): Map<number, T> {
  const out = new Map<number, T>();
  for (const t of threads) {
    const wanted = key(t.root.kind, t.root.text);
    const when = Date.parse(t.root.at ?? "");
    let best = -1;
    let off = Infinity;
    entries.forEach((e, i) => {
      if (!e || out.has(i) || key(e.kind, e.text) !== wanted) return;
      const d = Math.abs(Date.parse(e.at ?? "") - when);
      // Without times, the last one said.
      if (Number.isNaN(d) ? off === Infinity : d <= off) {
        best = i;
        if (!Number.isNaN(d)) off = d;
      }
    });
    if (best >= 0) out.set(best, t);
  }
  return out;
}

const quotable = (e: Entry | null | undefined): e is Entry & { kind: "user" | "text" } => !!e && (e.kind === "user" || e.kind === "text") && !!e.text?.trim();

export const quote = (e: Entry | null | undefined): Quote | null => (quotable(e) ? { kind: e.kind, text: e.text!, at: e.at } : null);

/** What was said before the entry at, for the agent to know what it is about. */
export function before(entries: (Entry | null)[], at: number): Quote[] {
  return entries
    .slice(0, at)
    .filter(quotable)
    .slice(-12)
    .map((e) => ({ kind: e.kind, text: e.text! }));
}

/** What follows "/thread" at the start of a message; null when it is not the command. */
export function threadCommand(text: string): string | null {
  const m = /^\/thread(?:\s+|$)/.exec(text);
  return m ? text.slice(m[0].length).trim() : null;
}

export const replies = (n: number) => `${n} ${n === 1 ? "resposta" : "respostas"}`;

/** The conversation as the marks leave it, for what is quoted: the removed are out, the edited say the new text. */
export function marked(entries: (Entry | null)[], marks: Map<number, Mark>): (Entry | null)[] {
  return entries.map((e, i) => {
    const m = marks.get(i);
    if (!e || !m) return e;
    return m.removedAt ? null : m.edited ? { ...e, text: m.edited } : e;
  });
}

/** The width of the thread beside, when the user has not chosen one. */
export const WIDTH = 400;
export const MIN_WIDTH = 320;

export function savedWidth(text: string | null): number {
  const n = Number(text);
  return Number.isFinite(n) && n > 0 ? n : WIDTH;
}

/** The conversation keeps 360 of the area. */
export const widest = (area: number) => Math.max(MIN_WIDTH, area - 360);

export const width = (wanted: number, area: number) => Math.min(widest(area), Math.max(MIN_WIDTH, wanted));

/** No room for both: the thread covers the conversation. */
export const narrow = (area: number) => area <= 680;
