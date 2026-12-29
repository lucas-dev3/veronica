import { describe, expect, it } from "vitest";
import { asDocument, folderOf, join, fromDisk, moved, opened, rows, toDisk } from "./library";

const tree = { folders: ["b", "a", "a/dentro", "vazia"], documents: ["z.md", "a/10.md", "a/2.md", "a/dentro/x.md", "c.md"], omitted: 0 };
const paths = (list: { path: string }[]) => list.map((r) => r.path);

describe("a árvore da biblioteca", () => {
  it("põe as pastas antes dos documentos, cada grupo por nome", () => {
    expect(paths(rows(tree))).toEqual(["a", "a/dentro", "a/dentro/x.md", "a/2.md", "a/10.md", "b", "vazia", "c.md", "z.md"]);
  });

  it("mostra a pasta vazia e diz o nome e a profundidade", () => {
    expect(rows(tree).find((r) => r.path === "vazia")).toEqual({ kind: "folder", path: "vazia", name: "vazia", depth: 0 });
    expect(rows(tree).find((r) => r.path === "a/dentro/x.md")).toEqual({ kind: "document", path: "a/dentro/x.md", name: "x.md", depth: 2 });
  });

  it("esconde o que está numa pasta fechada", () => {
    expect(paths(rows(tree, new Set(["a"])))).toEqual(["a", "b", "vazia", "c.md", "z.md"]);
  });

  it("acha a pasta do que está escolhido", () => {
    expect([folderOf(null), folderOf({ kind: "folder", path: "a/b" }), folderOf({ kind: "document", path: "a/b.md" }), folderOf({ kind: "document", path: "b.md" })]).toEqual(["", "a/b", "a", ""]);
    expect([join("", "x"), join("a", "x")]).toEqual(["x", "a/x"]);
  });

  it("dá a um documento o .md que falta", () => {
    expect([asDocument("notas"), asDocument("notas.md"), asDocument("NOTAS.MD"), asDocument("v1.2")]).toEqual(["notas.md", "notas.md", "NOTAS.MD", "v1.2.md"]);
  });

  it("abre as pastas até o que acabou de ser feito", () => {
    expect([...opened(new Set(["a", "a/b", "c", "ab"]), "a/b/novo.md")]).toEqual(["c", "ab"]);
  });

  it("devolve ao arquivo o fim de linha que ele tinha", () => {
    expect(fromDisk("a\r\nb\n")).toEqual({ text: "a\nb\n", crlf: true });
    expect([toDisk("a\nb\nc", true), toDisk("a\nb", false), fromDisk("a\nb").crlf]).toEqual(["a\r\nb\r\nc", "a\nb", false]);
  });

  it("acompanha o que foi movido", () => {
    expect([moved("a/x.md", "a", "b"), moved("a.md", "a.md", "c.md"), moved("ab/x.md", "a", "b")]).toEqual(["b/x.md", "c.md", "ab/x.md"]);
  });
});
