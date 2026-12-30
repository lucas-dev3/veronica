// @vitest-environment happy-dom
// Closing the app asks first.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import CloseGuard from "./CloseGuard.svelte";

let ask: () => void;
const calls: string[] = [];
vi.mock("../transport", () => ({
  closing: {
    onAsk: async (fn: () => void) => ((ask = fn), () => {}),
    heard: async () => void calls.push("heard"),
    quit: async () => void calls.push("quit"),
  },
}));

let shown: ReturnType<typeof mount>;
beforeEach(() => {
  shown = mount(CloseGuard, { target: document.body });
  flushSync();
});
afterEach(async () => {
  await unmount(shown);
  document.body.innerHTML = "";
  calls.length = 0;
});

const settle = async () => {
  await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const press = async (label: string) => {
  Array.from(document.querySelectorAll("button")).find((b) => b.textContent?.trim() === label)!.click();
  await settle();
};

describe("closing the app", () => {
  it("shows nothing until asked, then asks and tells the app it was heard", async () => {
    expect(document.querySelector("dialog")).toBeNull();
    ask();
    await settle();
    expect(document.querySelector("dialog[open]")?.textContent).toContain("Fechar a Veronica?");
    expect(calls).toEqual(["heard"]);
  });

  it("ends the app only on a yes", async () => {
    ask();
    await settle();
    await press("Cancelar");
    expect(calls).not.toContain("quit");
    expect(document.querySelector("dialog")).toBeNull();
    ask();
    await settle();
    await press("Fechar");
    expect(calls).toContain("quit");
  });
});
