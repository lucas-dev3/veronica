// @vitest-environment happy-dom
// A tab with a source file or its diff.
import { EditorView } from "@codemirror/view";
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Client } from "../lib/client";
import { chooseTheme, THEMES } from "../lib/codeTheme.svelte";
import { drafts } from "../lib/edits.svelte";
import SourceTab from "./SourceTab.svelte";

const calls: [string, any][] = [];
let changed = ["src/main.rs"];
let stale = false;
const client = {
  call: async (method: string, params: any) => {
    calls.push([method, params]);
    if (method === "code.view") return { from: "f", to: "t", changes: changed.map((path) => ({ path, status: "M" })) };
    if (method === "code.diff") return { text: "@@ -1 +1 @@\n+linha nova\n", binary: false, large: false };
    if (method === "code.open") throw new Error("não achei o VS Code");
    if (method === "code.save") {
      if (stale && !params.over) throw new Error("src/main.rs mudou no disco depois que você abriu");
      return null;
    }
    return { text: "fn main() {\n    um();\n}\n", binary: false, large: false };
  },
} as unknown as Client;

let shown: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (shown) await unmount(shown);
  document.body.innerHTML = "";
  calls.length = 0;
  changed = ["src/main.rs"];
  stale = false;
  for (const key of Object.keys(drafts)) delete drafts[key];
});

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const open = async (part: "files" | "changes" | "turn", turn?: string) => {
  shown = mount(SourceTab, { target: document.body, props: { client, path: "a", file: "src/main.rs", part, turn } });
  await settle();
};
const text = () => document.body.textContent!.replace(/\s+/g, " ");

const editor = () => EditorView.findFromDOM(document.querySelector<HTMLElement>(".cm-editor")!)!;
const write = async (insert: string) => {
  editor().dispatch({ changes: { from: 0, insert } });
  await settle();
};
const press = async (label: string) => {
  Array.from(document.querySelectorAll("button")).find((b) => (b.getAttribute("aria-label") ?? b.textContent!.trim()) === label)!.click();
  await settle();
};
const button = (name: string) => document.querySelector<HTMLButtonElement>(`button[aria-label="${name}"]`);
const saved = () => calls.filter(([m]) => m === "code.save").map(([, p]) => p);

describe("a tab of the code", () => {
  it("takes the theme chosen, in the file and in the diff, and keeps it", async () => {
    await open("files");
    // The choice is made in the settings.
    expect(document.querySelector("select")).toBeNull();
    chooseTheme("dracula");
    await settle();
    expect(localStorage.getItem("code.theme")).toBe("dracula");
    expect(getComputedStyle(document.querySelector(".cm-editor")!).backgroundColor).toMatch(/282a36|40, ?42, ?54/i);
    await unmount(shown!);
    document.body.innerHTML = "";
    await open("changes");
    expect(document.querySelector<HTMLElement>(".source")!.style.getPropertyValue("--code-bg")).toBe("#282a36");
  });

  it("offers each theme with the colors its diffs take", () => {
    expect(THEMES.map((t) => t.label)).toEqual(["VS Code", "Dracula", "One Dark", "Tokyo Night", "GitHub escuro", "GitHub claro", "Monokai", "Nord"]);
    for (const theme of THEMES.slice(1)) expect([theme.editor !== undefined, theme.colors!.length]).toEqual([true, 10]);
  });

  it("saves what was written, over what was read", async () => {
    await open("files");
    expect(button("Salvar")).toBeNull();
    await write("// meu\n");
    await press("Salvar");
    expect(saved()).toEqual([{ path: "a", file: "src/main.rs", text: "// meu\nfn main() {\n    um();\n}\n", was: "fn main() {\n    um();\n}\n", over: false }]);
    expect(Object.keys(drafts)).toEqual([]);
    expect(button("Salvar")).toBeNull();
  });

  it("shows saving and discarding as icons", async () => {
    await open("files");
    await write("x");
    for (const name of ["Salvar", "Descartar"]) {
      expect(button(name)!.textContent!.trim()).toBe("");
      expect(button(name)!.querySelector("svg")).toBeTruthy();
    }
  });

  it("asks before writing over what changed on disk", async () => {
    stale = true;
    await open("files");
    await write("x");
    await press("Salvar");
    expect(text()).toContain("mudou no disco");
    expect(editor().state.doc.toString().startsWith("x")).toBe(true);
    await press("Sobrescrever");
    expect(saved().at(-1).over).toBe(true);
    expect(Object.keys(drafts)).toEqual([]);
  });

  it("keeps what was not saved when the tab is left and opened again", async () => {
    await open("files");
    await write("// guardado\n");
    await unmount(shown!);
    document.body.innerHTML = "";
    await open("files");
    expect(editor().state.doc.toString()).toContain("// guardado");
    await press("Descartar");
    expect(editor().state.doc.toString()).not.toContain("guardado");
  });

  it("shows the file, and says when VS Code cannot open it", async () => {
    await open("files");
    expect(editor().state.doc.toString()).toBe("fn main() {\n    um();\n}\n");
    expect(document.querySelector(".cm-lineNumbers")).toBeTruthy();
    expect(text()).toContain("Rust · 3 linhas");
    const code = document.querySelector<HTMLButtonElement>('button[aria-label="Abrir no VS Code"]')!;
    expect(code.textContent!.trim()).toBe("");
    expect(code.querySelector("svg")).toBeTruthy();
    code.click();
    await settle();
    expect(calls.at(-1)).toEqual(["code.open", { path: "a", file: "src/main.rs" }]);
    expect(text()).toContain("não achei o VS Code");
  });

  it("reads again by itself, with no button for it", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    await open("files");
    expect(text()).not.toContain("Atualizar");
    calls.length = 0;
    vi.advanceTimersByTime(5000);
    await settle();
    expect(calls.map(([m]) => m)).toEqual(["code.file"]);
    vi.useRealTimers();
  });

  it("shows the diff of what changed", async () => {
    await open("changes");
    expect(text()).toContain("linha nova");
    expect(calls.at(-1)).toEqual(["code.diff", { path: "a", file: "src/main.rs", from: "f", to: "t" }]);
  });

  it("warns that the folder of a turn was shared, and says when nothing changes any more", async () => {
    changed = [];
    await open("turn", "t1");
    expect(text()).toContain("aparecem juntas");
    expect(text()).toContain("não tem mais mudanças");
    expect(calls[0]).toEqual(["code.view", { path: "a", kind: "turn", turn: "t1", base: "" }]);
  });
});
