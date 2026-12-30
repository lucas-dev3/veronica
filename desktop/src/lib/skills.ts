// The "/name" menu of the box one writes in: when it opens, what it shows and
// what a choice writes.

/** A folder of the library; with a problem it is not offered to the agents. */
export interface Skill {
  name: string;
  description: string;
  problem: string;
}

/** The "/name" being typed: from the slash to the end of the name. */
export interface Slash {
  start: number;
  end: number;
  query: string;
}

/** The "/name" under the caret: the slash opens the message or follows a space or a line break. */
export function slashAt(text: string, caret: number): Slash | null {
  let start = caret;
  while (start > 0 && !/\s/.test(text[start - 1])) start--;
  // Another character before the slash ("a/b", a link, a path) leaves it as text.
  if (text[start] !== "/" || caret <= start) return null;
  const end = start + /^\S*/.exec(text.slice(start))![0].length;
  const query = text.slice(start + 1, caret);
  // "/home/x" is a path, not a name.
  if (query.includes("/")) return null;
  return { start, end, query };
}

/** A "/name" of an existing skill in the text: what the chip stands for. */
export interface Chip {
  start: number;
  end: number;
  name: string;
}

/** The "/name"s that are skills, at the start or after a space or a line break; the rest is text. */
export function chipsIn(text: string, names: ReadonlySet<string>): Chip[] {
  const found: Chip[] = [];
  for (const m of text.matchAll(/(?<=^|\s)\/(\S+)/g)) {
    if (names.has(m[1])) found.push({ start: m.index, end: m.index + m[0].length, name: m[1] });
  }
  return found;
}

/** The text cut in pieces for the sent bubble: plain text or the chip of a skill. */
export type Piece = { text: string } | { chip: string };

export function pieces(text: string, names: ReadonlySet<string>): Piece[] {
  const out: Piece[] = [];
  let at = 0;
  for (const c of chipsIn(text, names)) {
    if (c.start > at) out.push({ text: text.slice(at, c.start) });
    out.push({ chip: c.name });
    at = c.end;
  }
  if (at < text.length) out.push({ text: text.slice(at) });
  return out;
}

/** The text a chip stands for, as the agent receives it. */
export const written = (name: string) => `/${name}`;

/** Where a caret that fell inside a chip goes: the edge it was heading to. */
export function snap(caret: number, before: number, chips: Chip[]): number {
  const c = chips.find((c) => caret > c.start && caret < c.end);
  if (!c) return caret;
  return caret >= before ? c.end : c.start;
}

/** The chip a Backspace (caret at its end) or a Delete (caret at its start) takes whole. */
export function takes(key: "Backspace" | "Delete", caret: number, chips: Chip[]): Chip | undefined {
  return chips.find((c) => (key === "Backspace" ? c.end === caret : c.start === caret));
}

/** The skills the typed text finds, those that begin with it first. */
export function matches(skills: Skill[], query: string): Skill[] {
  const q = query.toLowerCase();
  const found = skills.filter((s) => !s.problem && s.name.includes(q));
  return [...found.filter((s) => s.name.startsWith(q)), ...found.filter((s) => !s.name.startsWith(q))];
}

/** What a key does to the open menu; null leaves it to the box. */
export function menuAction(event: { key: string; shiftKey: boolean; ctrlKey: boolean; metaKey: boolean; altKey: boolean; isComposing: boolean }) {
  if (event.shiftKey || event.ctrlKey || event.metaKey || event.altKey || event.isComposing) return null;
  const actions = { ArrowUp: "up", ArrowDown: "down", Tab: "pick", Enter: "pick", Escape: "close" } as const;
  return actions[event.key as keyof typeof actions] ?? null;
}

/** The next position of the choice, going round. */
export const move = (at: number, step: number, length: number) => (at + step + length) % length;

/** The text with the chosen name, and where the caret goes: after a space. */
export function complete(text: string, slash: Slash, name: string): { text: string; caret: number } {
  const rest = text.slice(slash.end);
  const head = `${text.slice(0, slash.start)}/${name}`;
  return { text: head + (/^\s/.test(rest) ? rest : ` ${rest}`), caret: head.length + 1 };
}

/** A link or a path, as pasted in the search of the skills page: to be read, not searched for. */
export function sourceOf(text: string): string | null {
  const t = text.trim();
  if (/^github\.com\//i.test(t)) return `https://${t}`;
  return /^(https?:\/\/|[a-z]:[\\/]|\\\\|~[\\/]|\.{1,2}[\\/]|\/[^/]+\/)/i.test(t) ? t : null;
}

/** The chip of a skill in the HTML of a sent message (text already escaped): the same "/name"s as chipsIn. */
export function skillChips(safe: string, names: ReadonlySet<string>): string {
  if (!names.size) return safe;
  return safe.replace(/(?<=^|\s)\/(\S+)/g, (all, name: string) => (names.has(name) ? `<span class="skill" title="Skill ${name}"><i aria-hidden="true"></i>${name}</span>` : all));
}
