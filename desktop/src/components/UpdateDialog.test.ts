// @vitest-environment happy-dom
// What a new version brings, before installing it.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { update } from "../lib/update.svelte";
import UpdateDialog from "./UpdateDialog.svelte";

const installed: string[] = [];
let fails = false;
vi.mock("../transport", () => ({
  updates: {
    check: async () => null,
    install: async (version: string) => {
      installed.push(version);
      if (fails) throw new Error("não deu para baixar a versão nova");
    },
    revive: async () => {},
  },
}));

let shown: ReturnType<typeof mount> | undefined;
let closed = 0;
const open = (notes: string) => {
  update.found = { version: "0.4.0", notes };
  shown = mount(UpdateDialog, { target: document.body, props: { found: update.found, close: () => closed++ } });
  flushSync();
};
afterEach(async () => {
  if (shown) await unmount(shown);
  document.body.innerHTML = "";
  installed.length = 0;
  closed = 0;
  fails = false;
  update.failed = "";
});

const settle = async () => {
  for (let i = 0; i < 3; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const press = async (label: string) => {
  Array.from(document.querySelectorAll("button")).find((b) => b.textContent?.trim() === label)!.click();
  await settle();
};

describe("the window of a new version", () => {
  it("shows the version and what it brings, each part under its title", () => {
    open("### Novidades\n\n- Tema claro\n\n### Correções\n\n- Janela maximizada");
    const dialog = document.querySelector("dialog[open]")!;
    expect(dialog.textContent).toContain("0.4.0");
    expect(Array.from(dialog.querySelectorAll("h3")).map((h) => h.textContent)).toEqual(["Novidades", "Correções"]);
    expect(dialog.querySelectorAll("li")).toHaveLength(2);
    expect(installed).toEqual([]);
  });

  it("says when a version came with no description", () => {
    open("");
    expect(document.querySelector("dialog")!.textContent).toContain("Sem descrição");
  });

  it("installs the version shown", async () => {
    open("- algo");
    await press("Atualizar agora");
    expect(installed).toEqual(["0.4.0"]);
  });

  it("stays open and says why when the install fails", async () => {
    fails = true;
    open("- algo");
    await press("Atualizar agora");
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("não deu para baixar");
    expect(closed).toBe(0);
  });
});
