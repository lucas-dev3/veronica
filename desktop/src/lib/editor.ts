// What the toolbar of the description does to the text. Each answer is one
// replacement, so the box can apply it and still undo it.

export type Mark = "bold" | "italic" | "code" | "link" | "heading" | "list" | "check";

export interface Edit {
  from: number;
  to: number;
  insert: string;
  /** What is left selected. */
  start: number;
  end: number;
}

const wraps = { bold: "**", italic: "_", code: "`" };
const prefixes = { heading: "## ", list: "- ", check: "- [ ] " };

export function format(text: string, start: number, end: number, kind: Mark): Edit {
  const chosen = text.slice(start, end);
  if (kind === "link") {
    const url = "https://";
    const at = start + chosen.length + 3;
    return { from: start, to: end, insert: `[${chosen}](${url})`, start: at, end: at + url.length };
  }
  if (kind === "bold" || kind === "italic" || kind === "code") {
    const mark = wraps[kind];
    const n = mark.length;
    if (text.slice(start - n, start) === mark && text.slice(end, end + n) === mark) {
      return { from: start - n, to: end + n, insert: chosen, start: start - n, end: end - n };
    }
    return { from: start, to: end, insert: mark + chosen + mark, start: start + n, end: end + n };
  }
  const prefix = prefixes[kind];
  const from = text.lastIndexOf("\n", start - 1) + 1;
  const next = text.indexOf("\n", end);
  const to = next < 0 ? text.length : next;
  const lines = text.slice(from, to).split("\n");
  const all = lines.every((l) => l.startsWith(prefix));
  const insert = lines.map((l) => (all ? l.slice(prefix.length) : prefix + l)).join("\n");
  // A caret stays a caret, after what was put before it.
  if (start === end) {
    const at = Math.max(from, start + insert.length - (to - from));
    return { from, to, insert, start: at, end: at };
  }
  return { from, to, insert, start: from, end: from + insert.length };
}

/** Enter at `at`: the next item of the list, or null to let the box do it. */
export function continueList(text: string, at: number): Edit | null {
  const from = text.lastIndexOf("\n", at - 1) + 1;
  const found = /^(\s*)([-*] \[[ xX]\] |[-*] |(\d+)\. )/.exec(text.slice(from, at));
  if (!found) return null;
  const [marker, indent, bullet, number] = found;
  // An empty item ends the list.
  if (at === from + marker.length) return { from, to: at, insert: "", start: from, end: from };
  const next = number ? `${Number(number) + 1}. ` : bullet.replace(/\[[xX]\]/, "[ ]");
  const insert = `\n${indent}${next}`;
  return { from: at, to: at, insert, start: at + insert.length, end: at + insert.length };
}
