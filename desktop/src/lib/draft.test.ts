import { describe, expect, it } from "vitest";
import { accepts, isRefine, stamp } from "./draft";

const key = (more: Partial<KeyboardEvent>) => ({ key: "", code: "", shiftKey: false, ctrlKey: false, metaKey: false, altKey: false, isComposing: false, ...more });

describe("isRefine", () => {
  it("is Alt+H, whatever the layout writes with it", () => {
    expect(isRefine(key({ altKey: true, code: "KeyH", key: "˙" }))).toBe(true);
  });
  it("is not H alone, nor AltGr, which comes with Ctrl", () => {
    expect(isRefine(key({ code: "KeyH", key: "h" }))).toBe(false);
    expect(isRefine(key({ altKey: true, ctrlKey: true, code: "KeyH" }))).toBe(false);
  });
});

describe("accepts", () => {
  const tab = key({ key: "Tab", code: "Tab" });
  it("takes the suggestion with Tab in an empty box", () => {
    expect(accepts(tab, "", "Rode os testes")).toBe(true);
  });
  it("leaves Tab alone with text, without a suggestion or with a modifier", () => {
    expect(accepts(tab, "oi", "Rode os testes")).toBe(false);
    expect(accepts(tab, "", "")).toBe(false);
    expect(accepts(key({ key: "Tab", shiftKey: true }), "", "Rode")).toBe(false);
  });
});

describe("stamp", () => {
  it("is the last thing the agent said, and nothing while it is the user's turn", () => {
    expect(stamp([{ kind: "user", text: "oi" }, { kind: "text", text: "olá" }, { kind: "info", text: "x" }])).toBe("2 olá");
    expect(stamp([{ kind: "text", text: "olá" }, { kind: "user", text: "e aí" }])).toBe("");
    expect(stamp([])).toBe("");
    // A card is something the agent said, though it has no text.
    expect(stamp([{ kind: "user", text: "compare" }, { kind: "ui" }])).toBe("2 ");
  });
});
