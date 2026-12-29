import { expect, test } from "vitest";
import { mention, mentionAt, search } from "./typed";

test("opens on a sign that begins a word, anywhere in the text", () => {
  expect(mentionAt("peça ao @li", 11)).toEqual({ sign: "@", start: 8, end: 11, query: "li" });
  expect(mentionAt("use /res.", 8)).toEqual({ sign: "/", start: 4, end: 8, query: "res" });
  expect(mentionAt("(@time/ca", 9)).toMatchObject({ sign: "@", query: "time/ca" });
  for (const text of ["ana@empresa", "em src/lib", "veja /home/x", "sem nada"]) expect(mentionAt(text, text.length)).toBeNull();
});

test("takes the name of a file, and leaves the dot of a sentence", () => {
  expect(mentionAt("veja @src/Ação_1.ts", 19)).toMatchObject({ query: "src/ação_1.ts" });
  expect(mentionAt("@lia.", 2)).toMatchObject({ end: 4 });
});

test("writes the chosen name over what was typed", () => {
  const at = mentionAt("peça ao @li, já", 11)!;
  expect(mention("peça ao @li, já", at, "time/lia")).toEqual({ text: "peça ao @time/lia, já", caret: 17 });
  expect(mention("@li", mentionAt("@li", 3)!, "lia")).toEqual({ text: "@lia ", caret: 5 });
});

test("finds first who begins with what was typed", () => {
  expect(search([{ name: "analia" }, { name: "lia" }, { name: "bia" }], "li").map((x) => x.name)).toEqual(["lia", "analia"]);
});
