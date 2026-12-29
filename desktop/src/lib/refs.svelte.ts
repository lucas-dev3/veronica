// What of the project goes with the next message to an agent: a file, or a part
// of one.
import type { PatchLine } from "./code";

export interface Ref {
  file: string;
  from?: number;
  to?: number;
  /** The chosen part; without it, the whole file. */
  text?: string;
  /** The text is of a diff: its lines carry signs. */
  diff?: boolean;
}

/** By conversation, and outside the page: they wait there like the text does. */
export const refs = $state<Record<string, Ref[]>>({});

const range = (ref: Ref) => (ref.from === undefined ? "" : ref.from === ref.to ? `${ref.from}` : `${ref.from}–${ref.to}`);

// Line breaks and other controls, and what is not seen or turns the text around.
const unsafe = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]/gu;

/** A path with any of those is shown escaped: a name in somebody else's
 * repository must not pass for words of the user. */
export const shown = (file: string) =>
  file.search(unsafe) < 0 ? file : JSON.stringify(file).replace(unsafe, (c) => `\\u{${c.codePointAt(0)!.toString(16)}}`);

// One backtick more than the longest run inside, so the code is not cut.
const ticks = (text: string, least: number) => "`".repeat(Math.max(least, ...(text.match(/`+/g) ?? []).map((run) => run.length + 1)));

function span(text: string) {
  const mark = ticks(text, 1);
  const pad = text.startsWith("`") || text.endsWith("`") ? " " : "";
  return `${mark}${pad}${text}${pad}${mark}`;
}

export function tag(ref: Ref) {
  const name = shown(ref.file.slice(ref.file.lastIndexOf("/") + 1));
  const lines = range(ref);
  return lines ? `${name} · ${lines}` : name;
}

function block(ref: Ref) {
  const lines = range(ref);
  const said = [lines && `${ref.from === ref.to ? "linha" : "linhas"} ${lines}`, ref.diff && "trecho do diff"].filter(Boolean).join(", ");
  const head = `Arquivo: ${span(shown(ref.file))}${said ? ` (${said})` : ""}`;
  if (ref.text === undefined) return head;
  const fence = ticks(ref.text, 3);
  const language = ref.diff ? "diff" : (/\.([a-z0-9]+)$/i.exec(ref.file)?.[1] ?? "");
  return `${head}\n${fence}${language}\n${ref.text.replace(/\n$/, "")}\n${fence}`;
}

/** The message with what goes with it, after what was written. */
export const compose = (text: string, held: Ref[]) => [text, ...held.map(block)].filter(Boolean).join("\n\n");

/** The lines of a diff from one to another, as chosen on screen. */
export function fromDiff(file: string, lines: PatchLine[], first: number, last: number): Ref {
  const chosen = lines.slice(first, last + 1).filter((l) => l.kind !== "hunk");
  const numbers = chosen.flatMap((l) => (l.new === undefined || l.new === null ? [] : [l.new]));
  const signs = { hunk: "", same: " ", added: "+", removed: "-" };
  return {
    file,
    ...(numbers.length ? { from: Math.min(...numbers), to: Math.max(...numbers) } : {}),
    text: chosen.map((l) => signs[l.kind] + l.text).join("\n"),
    diff: true,
  };
}

/** A file of the project by its whole path, which any agent can open. */
export const under = (root: string, file: string) => `${root.replace(/[\\/]+$/, "")}/${file}`;
