// @vitest-environment happy-dom
// The code sidebar against an engine that answers from here.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Client } from "../lib/client";
import { codeArea } from "../lib/code.svelte";
import CodeSidebar from "./CodeSidebar.svelte";

const calls: [string, any][] = [];
let status = "ok";
const change = (path: string, status = "M") => ({ path, status, added: 1, removed: 0, binary: false });
const views: Record<string, object> = {
  files: { files: ["README.md", "novo/x.ts", "src/main.rs"], ignored: [".env", "dist/"] },
  changes: { changes: [change("src/main.rs"), change("novo/x.ts", "A")] },
  branch: { changes: [change("feito.rs", "A")] },
  turn: { changes: [change("do-turno.rs", "A")] },
};
const client = {
  call: async (method: string, params: any) => {
    calls.push([method, params]);
    if (method === "code.status") return { state: status };
    if (method === "code.branches") return { current: "main", local: ["main", "outra"], remotes: ["origin/main", "origin/nova"], upstream: "origin/main", ahead: 2, behind: 0, remote_exists: true };
    if (method === "code.commit" && params.message === "quebra") throw new Error("git: reprovado pelo lint");
    if (method === "code.folder") return { names: ["dist/app.js"] };
    if (method === "code.view") return { root: "/p/loja", head: "main", base: params.base || "main", bases: ["main", "outra"], ...views[params.kind] };
    return null;
  },
} as unknown as Client;

const opened: unknown[] = [];
let shown: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (shown) await unmount(shown);
  document.body.innerHTML = "";
  calls.length = opened.length = 0;
  status = "ok";
});

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const open = async (turn?: string) => {
  const props = { client, path: "a", name: "Ana", turn, open: (s: unknown) => opened.push(s), leaveTurn: () => {}, close: () => {} };
  shown = mount(CodeSidebar, { target: document.body, props });
  await settle();
};
const button = (label: string) => document.querySelector<HTMLElement>(`[aria-label="${label}"]`)!;
const row = (path: string) => document.querySelector<HTMLElement>(`.row[title="${path}"]`)!;
const press = async (element: HTMLElement) => {
  element.click();
  await settle();
};
const type = async (value: string) => {
  const box = document.querySelector<HTMLInputElement>("input")!;
  box.value = value;
  box.dispatchEvent(new Event("input", { bubbles: true }));
  await settle();
};
const text = () => document.body.textContent!.replace(/\s+/g, " ");
const asked = () => calls.filter(([m]) => m === "code.view").map(([, p]) => p.kind);

describe("the code sidebar", () => {
  it("shows the project's name and branch, and the explorer first", async () => {
    await open();
    expect(text()).toContain("loja");
    expect(text()).toContain("main");
    expect(row("README.md")).toBeTruthy();
    expect(asked().sort()).toEqual(["changes", "files"]);
  });

  it("marks what is new, what changed and what git ignores", async () => {
    await open();
    expect(row("novo").className).toContain("new");
    expect(row("novo").textContent).toContain("U");
    expect(row("src").className).toContain("changed");
    expect(row(".env").className).toContain("ignored");
    expect(row("README.md").className).not.toMatch(/new|changed|ignored/);
  });

  it("opens folders, reading an ignored one only when asked, and folds them all", async () => {
    await open();
    await press(row("src"));
    await press(row("src/main.rs"));
    expect(opened.at(-1)).toEqual({ file: "src/main.rs", part: "files" });
    expect(calls.some(([m]) => m === "code.folder")).toBe(false);
    await press(row("dist"));
    expect(calls.at(-1)).toEqual(["code.folder", { path: "a", folder: "dist" }]);
    expect(row("dist/app.js").className).toContain("ignored");
    await press(button("Recolher pastas"));
    expect(row("src/main.rs")).toBeNull();
  });

  it("finds files by name", async () => {
    await open();
    await type("MAIN");
    expect(row("README.md")).toBeNull();
    await press(row("src/main.rs"));
    expect(opened.at(-1)).toEqual({ file: "src/main.rs", part: "files" });
    await type("zzz");
    expect(text()).toContain("Nenhum arquivo");
  });

  it("has one box to find files, and the icon of each kind", async () => {
    await open();
    expect(document.querySelectorAll("input")).toHaveLength(1);
    expect(text()).not.toContain("Conteúdo");
    expect(row("README.md").querySelector('[data-icon="readme"] svg')).toBeTruthy();
    await press(row("src"));
    expect(row("src/main.rs").querySelector('[data-icon="rust"]')).toBeTruthy();
  });

  it("opens a diff from the changes", async () => {
    await open();
    await press(button("Alterações"));
    await press(row("src/main.rs"));
    expect(opened.at(-1)).toEqual({ file: "src/main.rs", part: "changes" });
  });

  it("opens a branch diff against the base chosen", async () => {
    await open();
    await press(button("Branch"));
    const select = document.querySelector("select")!;
    select.value = "outra";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
    await press(row("feito.rs"));
    expect(opened.at(-1)).toEqual({ file: "feito.rs", part: "branch", base: "outra" });
  });

  it("shows what one answer changed, in the changes", async () => {
    await open("t1");
    expect(text()).toContain("Desta resposta");
    await press(row("do-turno.rs"));
    expect(opened.at(-1)).toEqual({ file: "do-turno.rs", part: "turn", turn: "t1" });
  });

  it("sums the changes up and groups them by folder", async () => {
    await open();
    expect(button("Alterações").textContent).toContain("2");
    await press(button("Alterações"));
    expect(text()).toContain("2 arquivos");
    expect(document.querySelector(".total")!.textContent).toContain("+2");
    expect(Array.from(document.querySelectorAll(".group")).map((g) => g.textContent!.trim())).toEqual(["novo", "src"]);
    // A count of zero says nothing.
    expect(row("src/main.rs").textContent).not.toContain("−0");
    expect(row("novo/x.ts").querySelector(".mark")!.textContent).toBe("U");
    expect(row("novo/x.ts").querySelector(".mark")!.getAttribute("title")).toBe("Novo");
  });

  it("says what the branch is compared with, and calls a new file added there", async () => {
    await open();
    await press(button("Branch"));
    expect(document.querySelector(".compare")!.textContent).toContain("main");
    expect(text()).toContain("1 arquivo");
    expect(row("feito.rs").querySelector(".mark")!.textContent).toBe("A");
  });

  it("reads again by itself, with no button for it", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    await open();
    expect(button("Atualizar")).toBeNull();
    calls.length = 0;
    vi.advanceTimersByTime(5000);
    await settle();
    expect(asked().sort()).toEqual(["changes", "files"]);
    vi.useRealTimers();
  });

  const named = (label: string) => Array.from(document.querySelectorAll("button")).find((b) => b.textContent!.replace(/\s+/g, " ").trim() === label)!;
  const done = () => calls.filter(([m]) => /code\.(switch|branch$|commit|push|pull)/.test(m));

  it("says the branch in use, switches to another and makes a new one", async () => {
    await open();
    expect(button("Trocar de branch").textContent).toContain("main");
    await press(button("Trocar de branch"));
    // A remote branch with a local one of the same name is not listed twice.
    expect(Array.from(document.querySelectorAll(".branches .choice")).map((b) => b.textContent!.trim())).toEqual(["main", "outra", "origin/nova"]);
    await press(named("outra"));
    expect(done().at(-1)).toEqual(["code.switch", { path: "a", branch: "outra" }]);
    await press(button("Trocar de branch"));
    await type("feat/nova");
    await press(named("Criar a branch feat/nova"));
    expect(done().at(-1)).toEqual(["code.branch", { path: "a", branch: "feat/nova" }]);
  });

  it("sends the commits there are to send", async () => {
    await open();
    await press(named("Push ↑2"));
    expect(done().at(-1)).toEqual(["code.push", { path: "a" }]);
  });

  it("commits the files that are ticked, and says why when git refuses", async () => {
    await open();
    await press(button("Alterações"));
    const box = document.querySelector("textarea")!;
    const say = async (value: string) => {
      box.value = value;
      box.dispatchEvent(new Event("input", { bubbles: true }));
      await settle();
    };
    await press(document.querySelector<HTMLInputElement>('input[aria-label="Incluir novo/x.ts"]')!);
    await say("quebra");
    await press(named("Commit de 1 arquivo"));
    expect(text()).toContain("reprovado pelo lint");
    expect(box.value).toBe("quebra");
    await say("feat: main");
    await press(named("Commit de 1 arquivo"));
    expect(done().at(-1)).toEqual(["code.commit", { path: "a", message: "feat: main", files: ["src/main.rs"] }]);
    expect(box.value).toBe("");
  });

  it("reads again when the agent's folder changes", async () => {
    await open();
    calls.length = 0;
    codeArea.changed++;
    await settle();
    expect(calls.map(([m]) => m)).toContain("code.status");
    expect(asked().sort()).toEqual(["changes", "files"]);
  });

  it.each([
    ["off", "Área de código"],
    ["none", "não é um repositório git"],
    ["missing", "git não está instalado"],
  ])("says why there is nothing when the state is %s", async (state, why) => {
    status = state;
    await open();
    expect(text()).toContain(why);
    expect(asked()).toEqual([]);
  });
});
