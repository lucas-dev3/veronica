// @vitest-environment happy-dom
// The bubble of what was sent: a skill called by "/name" is a chip, the rest is text.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, expect, it } from "vitest";
import { learn } from "../lib/skillNames.svelte";
import Message from "./Message.svelte";

let shown: ReturnType<typeof mount> | undefined;
const say = (text: string) => {
  shown = mount(Message, { target: document.body, props: { entry: { kind: "user", text, at: "2026-12-30T10:00:00-03:00" }, people: [] } });
  flushSync();
  return document.querySelector(".said")!;
};
beforeEach(() => learn([{ name: "caveman", description: "", problem: "" }, { name: "resumo", description: "", problem: "" }, { name: "quebrada", description: "", problem: "sem SKILL.md" }]));
afterEach(async () => {
  if (shown) await unmount(shown);
  shown = undefined;
  document.body.innerHTML = "";
  learn([]);
});

it("shows the chip in the middle of the sentence, in its place", () => {
  const bubble = say("use /caveman e depois\n/resumo agora");
  expect(Array.from(bubble.querySelectorAll(".skill")).map((c) => c.textContent)).toEqual(["caveman", "resumo"]);
  expect(bubble.textContent).toBe("use caveman e depois\nresumo agora");
});

it("leaves as text what is not a skill: unknown, broken, glued to a word, a link, a path or code", () => {
  const text = "/nada /quebrada a/caveman https://x.com/resumo /home/caveman `/resumo`";
  const bubble = say(text);
  expect(bubble.querySelector(".skill")).toBeNull();
  expect(bubble.textContent).toBe(text);
});

it("does not read what was typed as HTML", () => {
  const bubble = say('<b>/caveman</b> /caveman');
  expect(bubble.querySelectorAll(".skill")).toHaveLength(1);
  expect(bubble.querySelector("b")).toBeNull();
});
