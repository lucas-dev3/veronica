// The code tab: what the engine says of the folder of an agent, and how it is
// laid out.
import hljs from "highlight.js/lib/common";

/** Which part of the project something is from. */
export type Part = "files" | "changes" | "branch" | "turn";

/** What a tab of the code shows. */
export interface Source {
  file: string;
  part: Part;
  turn?: string;
  base?: string;
}

export interface Change {
  path: string;
  /** git's letter: A, M, D or T. */
  status: string;
  added: number;
  removed: number;
  binary: boolean;
}

/** One part of the tab (code.view). */
export interface CodeView {
  root: string;
  head: string;
  base: string | null;
  bases: string[];
  from?: string;
  to?: string;
  changes?: Change[];
  files?: string[];
  /** What git ignores; a folder ignored whole ends in "/". */
  ignored?: string[];
}

/** A patch, or what a file holds (code.diff, code.file). */
export interface Content {
  text: string;
  binary: boolean;
  large: boolean;
  /** Not UTF-8: shown, not edited. */
  locked?: boolean;
}

/** code.branches. */
export interface Branches {
  current: string;
  local: string[];
  remotes: string[];
  upstream: string | null;
  ahead: number;
  behind: number;
  remote_exists: boolean;
}

export interface PatchLine {
  kind: "hunk" | "same" | "added" | "removed";
  old?: number;
  new?: number;
  text: string;
}

/** The lines of a patch of one file, without its header. */
export function patchLines(patch: string): PatchLine[] {
  const lines: PatchLine[] = [];
  let old = 0;
  let next = 0;
  let inside = false;
  for (const line of patch.split("\n")) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(line);
    if (hunk) {
      [old, next, inside] = [Number(hunk[1]), Number(hunk[2]), true];
      lines.push({ kind: "hunk", text: line });
    } else if (!inside) continue;
    else if (line[0] === "+") lines.push({ kind: "added", new: next++, text: line.slice(1) });
    else if (line[0] === "-") lines.push({ kind: "removed", old: old++, text: line.slice(1) });
    else if (line[0] === " ") lines.push({ kind: "same", old: old++, new: next++, text: line.slice(1) });
  }
  return lines;
}

export interface Node {
  name: string;
  path: string;
  depth: number;
  folder: boolean;
  /** git ignores it. */
  ignored?: boolean;
  children: Node[];
}

/** The files as folders: folders first, each level by name. */
export function tree(files: string[], ignored: string[] = []): Node[] {
  const roots: Node[] = [];
  const folders = new Map<string, Node>();
  const all = [...files.map((f) => [f, false] as const), ...ignored.map((f) => [f, true] as const)];
  for (const [file, hidden] of all) {
    const whole = file.endsWith("/");
    const parts = (whole ? file.slice(0, -1) : file).split("/");
    let level = roots;
    parts.forEach((name, depth) => {
      const path = parts.slice(0, depth + 1).join("/");
      const last = depth === parts.length - 1;
      const folder = !last || whole;
      let node = folder ? folders.get(path) : undefined;
      if (!node) {
        node = { name, path, depth, folder, children: [] };
        level.push(node);
        if (folder) folders.set(path, node);
      }
      // What is above an ignored file is not ignored for that.
      if (hidden && last) node.ignored = true;
      level = node.children;
    });
  }
  const sort = (nodes: Node[]) => {
    nodes.sort((a, b) => Number(b.folder) - Number(a.folder) || a.name.localeCompare(b.name));
    nodes.forEach((n) => sort(n.children));
  };
  sort(roots);
  return roots;
}

/** The nodes on screen: a folder shows what is in it when it is open. */
export const visible = (nodes: Node[], open: Set<string>): Node[] => nodes.flatMap((n) => [n, ...(open.has(n.path) ? visible(n.children, open) : [])]);

const escape = (text: string) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

const LANGUAGES: Record<string, string> = { rs: "Rust", py: "Python", js: "JavaScript", ts: "TypeScript", tsx: "TypeScript JSX", jsx: "JavaScript JSX", json: "JSON", md: "Markdown", html: "HTML", css: "CSS", svelte: "Svelte", go: "Go", java: "Java", sh: "Shell", yml: "YAML", yaml: "YAML", toml: "TOML", sql: "SQL" };

/** What the file is written in, by its ending. */
export function language(path: string): string {
  const ending = path.slice(path.lastIndexOf(".") + 1).toLowerCase();
  return LANGUAGES[ending] ?? hljs.getLanguage(ending)?.name ?? "Texto";
}

/** The file as HTML: colored when its ending names a language, escaped either way. */
export function highlight(text: string, path: string): string {
  const language = path.slice(path.lastIndexOf(".") + 1).toLowerCase();
  return hljs.getLanguage(language) ? hljs.highlight(text, { language, ignoreIllegals: true }).value : escape(text);
}
