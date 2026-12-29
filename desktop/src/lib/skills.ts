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

// As the engine reads what comes before "/name" (skills.rs): mentions apart by these.
const apart = " \t\r\n,;";

/** The "/name" under the caret, when it opens the message, after any "@name"s. */
export function slashAt(text: string, caret: number): Slash | null {
  let i = 0;
  const skip = (chars: string) => {
    while (i < text.length && chars.includes(text[i])) i++;
  };
  skip(apart);
  while (text[i] === "@") {
    while (i < text.length && !`${apart}:`.includes(text[i])) i++;
    skip(":");
    skip(apart);
  }
  if (text[i] !== "/") return null;
  const end = i + /^\S*/.exec(text.slice(i))![0].length;
  if (caret <= i || caret > end) return null;
  return { start: i, end, query: text.slice(i + 1, caret) };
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
