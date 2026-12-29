// @vitest-environment happy-dom
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it } from "vitest";
import type { Client } from "../lib/client";
import type { Viewed } from "../lib/tabs";
import FileTab from "./FileTab.svelte";

const calls: [string, unknown][] = [];
const client = {
  call: async (method: string, params: { id: string }) => {
    calls.push([method, params]);
    if (params.id === "gone") throw new Error("o anexo não existe mais");
    return { data: btoa("<b>oi</b>") };
  },
} as unknown as Client;

let tab: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (tab) await unmount(tab);
  document.body.innerHTML = "";
  calls.length = 0;
});

const open = async (file: Viewed) => {
  tab = mount(FileTab, { target: document.body, props: { client, path: "a", file } });
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};

describe("the attachment tab", () => {
  it("asks for a kept text and shows it as text", async () => {
    await open({ name: "n.html", id: "1" });
    expect(calls).toEqual([["file.get", { path: "a", id: "1" }]]);
    expect(document.querySelector("pre")!.textContent).toBe("<b>oi</b>");
    expect(document.querySelector("pre b")).toBeNull();
  });
  it("draws an image still in the box without asking", async () => {
    await open({ name: "t.png", blob: new Blob(["x"]) });
    expect(calls).toEqual([]);
    expect(document.querySelector("img")!.getAttribute("src")).toMatch(/^blob:/);
  });
  it("says why one does not open", async () => {
    await open({ name: "n.txt", id: "gone" });
    expect(document.querySelector('[role="alert"]')!.textContent).toBe("o anexo não existe mais");
  });
});
