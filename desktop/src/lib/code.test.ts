import { describe, expect, it } from "vitest";
import { highlight, patchLines, tree, visible } from "./code";

describe("a patch", () => {
  it("is read line by line, with the numbers of each side and no header", () => {
    const patch = "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -3,2 +3,2 @@ fn a\n um\n---dois\n+++três\n\\ No newline at end of file\n";
    expect(patchLines(patch).map((l) => [l.kind, l.old, l.new, l.text])).toEqual([
      ["hunk", undefined, undefined, "@@ -3,2 +3,2 @@ fn a"],
      ["same", 3, 3, "um"],
      ["removed", 4, undefined, "--dois"],
      ["added", undefined, 4, "++três"],
    ]);
  });
});

describe("the tree of files", () => {
  it("has folders before files, and shows only what is open", () => {
    const nodes = tree(["z.txt", "src/b.rs", "src/lib/a.rs", "a.txt"]);
    const names = (open: string[]) => visible(nodes, new Set(open)).map((n) => `${n.depth} ${n.name}`);
    expect(names([])).toEqual(["0 src", "0 a.txt", "0 z.txt"]);
    expect(names(["src"])).toEqual(["0 src", "1 lib", "1 b.rs", "0 a.txt", "0 z.txt"]);
  });
});

describe("highlighting", () => {
  it("colors a known language and never lets the file write HTML", () => {
    expect(highlight("fn a() {}", "x.rs")).toContain("hljs-keyword");
    expect(highlight("<img src=x onerror=alert(1)>", "x.desconhecido")).toBe("&lt;img src=x onerror=alert(1)&gt;");
    expect(highlight('const a = "<script>";', "a.ts")).not.toContain("<script>");
  });
});
