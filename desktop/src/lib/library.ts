// The library as the screen shows it: the tree made from the paths.
import type { Tree } from "./protocol";

export interface Row {
  kind: "folder" | "document";
  path: string;
  name: string;
  depth: number;
}

/** The rows of the tree, each folder followed by what is in it; folders come
 * before documents, each by name. What is under a closed folder is left out. */
export function rows(tree: Tree, closed: ReadonlySet<string> = new Set()): Row[] {
  const inside = new Map<string, Row[]>();
  const add = (kind: Row["kind"], path: string) => {
    const at = path.lastIndexOf("/");
    const parent = path.slice(0, Math.max(at, 0));
    const depth = path.split("/").length - 1;
    const row = { kind, path, name: path.slice(at + 1), depth };
    inside.set(parent, [...(inside.get(parent) ?? []), row]);
  };
  tree.folders.forEach((path) => add("folder", path));
  tree.documents.forEach((path) => add("document", path));
  const order = (a: Row, b: Row) => (a.kind === b.kind ? a.name.localeCompare(b.name, "pt-BR", { numeric: true }) : a.kind === "folder" ? -1 : 1);
  const walk = (folder: string): Row[] =>
    (inside.get(folder) ?? []).sort(order).flatMap((row) => (row.kind === "folder" && !closed.has(row.path) ? [row, ...walk(row.path)] : [row]));
  return walk("");
}

/** The folder a new one goes into: the one chosen, or that of the document chosen. */
export function folderOf(row: Pick<Row, "kind" | "path"> | null): string {
  if (!row) return "";
  return row.kind === "folder" ? row.path : row.path.slice(0, Math.max(row.path.lastIndexOf("/"), 0));
}

export const join = (folder: string, name: string) => (folder ? `${folder}/${name}` : name);

/** A document's name, with the ".md" it must have. */
export const asDocument = (name: string) => (/\.md$/i.test(name) ? name : `${name}.md`);

/** Where a path goes when `from`, it or a folder of it, became `to`. */
export function moved(path: string, from: string, to: string): string {
  if (path === from) return to;
  return path.startsWith(`${from}/`) ? to + path.slice(from.length) : path;
}

/** The folders that must be open for a path to be seen. */
export function opened(closed: ReadonlySet<string>, path: string): ReadonlySet<string> {
  return new Set([...closed].filter((folder) => !path.startsWith(`${folder}/`)));
}

/** The editor works with LF only: the ends of line of the file are kept apart. */
export function fromDisk(text: string): { text: string; crlf: boolean } {
  return { text: text.replaceAll("\r\n", "\n"), crlf: text.includes("\r\n") };
}

export const toDisk = (text: string, crlf: boolean) => (crlf ? text.replaceAll("\n", "\r\n") : text);
