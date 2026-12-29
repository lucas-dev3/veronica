// The "@agent", "@file" and "/skill" written in a box.

/** The mention being typed: from its sign to the end of the name. */
export interface Mention {
  sign: "@" | "/";
  start: number;
  end: number;
  query: string;
}

/** The mention under the caret. It begins a word, so that paths and e-mail
 * addresses open nothing. */
export function mentionAt(text: string, caret: number): Mention | null {
  // A file has dots and accents in its name.
  const found = /(?<![^\s([{"'`*_,;:])([@/])([\p{L}\p{N}/._-]*)$/u.exec(text.slice(0, caret));
  if (!found) return null;
  const sign = found[1] as Mention["sign"];
  // A skill has no "/" in its name: with one it is a path of the computer.
  if (sign === "/" && found[2]!.includes("/")) return null;
  // A dot that ends a sentence is not of the name.
  const rest = /^(?:[\p{L}\p{N}/_-]|\.(?=[\p{L}\p{N}_]))*/u.exec(text.slice(caret))![0];
  return { sign, start: found.index, end: caret + rest.length, query: found[2]!.toLowerCase() };
}

/** The names the typed text finds, those that begin with it first. */
export function search<T extends { name: string }>(list: T[], query: string): T[] {
  const found = list.filter((x) => x.name.toLowerCase().includes(query));
  const begins = (x: T) => x.name.toLowerCase().startsWith(query);
  return [...found.filter(begins), ...found.filter((x) => !begins(x))];
}

/** The text with the chosen name, and where the caret goes: after a space. */
export function mention(text: string, at: Mention, name: string): { text: string; caret: number } {
  const rest = text.slice(at.end);
  const head = `${text.slice(0, at.start)}${at.sign}${name}`;
  return { text: head + (/^[\s.,;:!?)]/.test(rest) ? rest : ` ${rest}`), caret: head.length + (/^[.,;:!?)]/.test(rest) ? 0 : 1) };
}
