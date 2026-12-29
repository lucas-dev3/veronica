// @vitest-environment happy-dom
// The right click on the code offers what was clicked.
import { EditorView } from "@codemirror/view";
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it } from "vitest";
import type { Client } from "../lib/client";
import CodeSidebar from "./CodeSidebar.svelte";
import SourceTab from "./SourceTab.svelte";

const client = {
  call: async (method: string) => {
    if (method === "code.status") return { state: "ok" };
    if (method === "code.view") return { root: "/p", files: ["a.ts"], changes: [] };
    if (method === "code.file") return { text: "um\ndois\ntres\n", binary: false, large: false };
    return {};
  },
} as unknown as Client;

let shown: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (shown) await unmount(shown);
  document.body.innerHTML = "";
});
const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const click = (element: Element) => element.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }));

describe("sending code to an agent", () => {
  it("offers a file of the explorer", async () => {
    const offered: unknown[] = [];
    const share = (_: unknown, ref: unknown) => offered.push(ref);
    shown = mount(CodeSidebar, { target: document.body, props: { client, path: "a", name: "Ana", open: () => {}, leaveTurn: () => {}, close: () => {}, share } });
    await settle();
    click(document.querySelector('.row[title="a.ts"]')!);
    expect(offered).toEqual([{ file: "a.ts" }]);
  });

  it("offers the selected lines of an open file, or the whole of it", async () => {
    const offered: unknown[] = [];
    const share = (_: unknown, ref: unknown) => offered.push(ref);
    shown = mount(SourceTab, { target: document.body, props: { client, path: "a", file: "a.ts", part: "files", share } });
    await settle();
    const editor = document.querySelector<HTMLElement>(".editor")!;
    click(editor);
    EditorView.findFromDOM(editor)!.dispatch({ selection: { anchor: 0, head: 8 } }); // "um\ndois\n"
    click(editor);
    expect(offered).toEqual([{ file: "a.ts" }, { file: "a.ts", from: 1, to: 2, text: "um\ndois\n" }]);
  });
});
