import { describe, expect, it } from "vitest";
import { continueList, format } from "./editor";

/** "a|b|c" is the text "abc" with "b" selected. */
const at = (marked: string) => {
  const [a, b = "", c] = marked.split("|");
  return c === undefined ? ([a + b, a.length, a.length] as const) : ([a + b + c, a.length, a.length + b.length] as const);
};
const show = (e: { text: string; from: number; to: number; insert: string; start: number; end: number }, text: string) => {
  const out = text.slice(0, e.from) + e.insert + text.slice(e.to);
  return out.slice(0, e.start) + "|" + out.slice(e.start, e.end) + "|" + out.slice(e.end);
};
const run = (kind: Parameters<typeof format>[3], marked: string) => {
  const [text, start, end] = at(marked);
  return show({ text, ...format(text, start, end, kind) }, text);
};

describe("format", () => {
  it("wraps what is selected", () => {
    expect(run("bold", "um |dois| três")).toBe("um **|dois|** três");
    expect(run("italic", "|x|")).toBe("_|x|_");
    expect(run("code", "|x|")).toBe("`|x|`");
  });

  it("takes the marks off what already has them", () => {
    expect(run("bold", "um **|dois|** três")).toBe("um |dois| três");
  });

  it("leaves a link with the address to be typed", () => {
    expect(run("link", "ver |guia|")).toBe("ver [guia](|https://|)");
  });

  it("marks every line of the selection, and unmarks them", () => {
    expect(run("list", "a|a\nb|b")).toBe("|- aa\n- bb|");
    expect(run("list", "|- aa\n- bb|")).toBe("|aa\nbb|");
    expect(run("check", "fazer|")).toBe("- [ ] fazer||");
    expect(run("heading", "Objetivo|")).toBe("## Objetivo||");
  });
});

describe("continueList", () => {
  const enter = (marked: string) => {
    const [text, start] = at(marked);
    const edit = continueList(text, start);
    return edit && show({ text, ...edit }, text);
  };

  it("starts the next item of a list", () => {
    expect(enter("- um|")).toBe("- um\n- ||");
    expect(enter("- [x] um|")).toBe("- [x] um\n- [ ] ||");
    expect(enter("1. um|")).toBe("1. um\n2. ||");
  });

  it("ends the list on an empty item", () => {
    expect(enter("- um\n- |")).toBe("- um\n||");
  });

  it("leaves plain text to the browser", () => {
    expect(enter("um|")).toBeNull();
    expect(enter("|- um")).toBeNull();
  });
});
