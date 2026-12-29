// What a patch shows on screen.
import { render } from "svelte/server";
import { describe, expect, it } from "vitest";
import CodeDiff from "./CodeDiff.svelte";

const shown = (content: { text?: string; binary?: boolean; large?: boolean }) => render(CodeDiff, { props: { content: { text: "", binary: false, large: false, ...content } } }).body;

describe("the diff of a file", () => {
  it("shows the file's text without reading it as HTML", () => {
    const body = shown({ text: "@@ -1 +1 @@\n-<b>um</b>\n+<img src=x>\n" });
    expect(body).toContain("img");
    expect(body).toContain("&lt;");
    expect(body).not.toContain("<img");
  });

  it("says why there is nothing to show", () => {
    expect(shown({ binary: true })).toContain("binário");
    expect(shown({ large: true })).toContain("grande demais");
    expect(shown({})).toContain("Sem mudanças de conteúdo");
  });
});

describe("the colors of a diff", () => {
  it("come from the file's language, with the text still escaped", () => {
    const body = render(CodeDiff, { props: { file: "a.rs", content: { text: "@@ -1 +1 @@\n+fn <x>() {}\n", binary: false, large: false } } }).body;
    expect(body).toContain("hljs-keyword");
    expect(body).toContain("&lt;x&gt;");
  });
});
