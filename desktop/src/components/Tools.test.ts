// @vitest-environment happy-dom
import { flushSync, mount, unmount } from "svelte";
import { afterEach, expect, it } from "vitest";
import type { Entry } from "../lib/protocol";
import Tools from "./Tools.svelte";

let mounted: object | null = null;
afterEach(() => {
  if (mounted) unmount(mounted);
  mounted = null;
  document.body.innerHTML = "";
});

function show(items: Entry[]) {
  mounted = mount(Tools, { target: document.body, props: { items } });
  flushSync();
  return document.querySelector<HTMLElement>(".trace")!;
}
const read = (p: string): Entry => ({ kind: "tool", name: "read_file", text: `{"path":"${p}"}` });

it("stays closed, says how many steps, and opens each one that has something to show", () => {
  const trace = show([read("a.csv"), { kind: "tool", name: "shell", text: '{"command":"ls"}', result: "a.csv" }]);
  expect(trace.hasAttribute("open")).toBe(false);
  expect(trace.querySelector(":scope > summary .total")?.textContent).toBe("2 etapas");
  const steps = trace.querySelectorAll("li");
  expect(steps.length).toBe(2);
  expect(steps[0].querySelector("details")).toBeNull();
  expect(steps[1].querySelector("details")?.open).toBe(false);
  expect(steps[1].querySelector("pre")?.textContent).toBe("a.csv");
});

it("does not open a single step with nothing more to tell", () => {
  const trace = show([read("a.csv")]);
  expect(trace.tagName).toBe("DIV");
  expect(trace.querySelector(".total")).toBeNull();
});

it("tells the failures on the closed line and in the step that failed", () => {
  const trace = show([read("a"), read("b"), { kind: "toolError", text: "read_file: não existe" }]);
  expect(trace.querySelector(":scope > summary .count")?.textContent).toBe("1 falha");
  expect(trace.querySelectorAll("li .node.failed").length).toBe(1);
});
