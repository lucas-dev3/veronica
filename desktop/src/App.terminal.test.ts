// @vitest-environment happy-dom
// The terminal's wiring in the whole app, with an engine that only answers.
import { mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EngineEvent } from "./lib/client";

const engine = vi.hoisted(() => ({ say: (_: EngineEvent) => {}, sent: [] as { id?: number; method: string; params: Record<string, unknown> }[], viewLoaded: false, next: 0 }));

// Imported for the first time only when the app asks for a terminal.
vi.mock("./lib/terminal-view", async (real) => {
  engine.viewLoaded = true;
  return await real();
});

vi.mock("./transport", async (real) => {
  const actual = await real<typeof import("./transport")>();
  const line = (m: object) => queueMicrotask(() => engine.say({ kind: "line", line: JSON.stringify(m) }));
  return {
    ...actual,
    inApp: false,
    setTheme: async () => {},
    appTransport: {
      async start(on: (e: EngineEvent) => void) {
        engine.say = on;
        line({ type: "hello", version: "t" });
      },
      async send(text: string) {
        const m = JSON.parse(text);
        engine.sent.push(m);
        if (m.id === undefined) return;
        line({ type: "response", id: m.id, result: m.method === "terminal.open" ? { id: ++engine.next, title: `sh · ${engine.next}` } : {} });
      },
    },
  };
});

// The fixture stands in for the engine in development: the same fake serves.
vi.mock("./dev/fixture", async () => ({ fixture: (await import("./transport")).appTransport }));

import App from "./App.svelte";
// By import(), so that the first test can see it was not loaded yet.
const instance = async (id: number) => (await import("./lib/terminal-view")).instance(id);

let app: ReturnType<typeof mount>;
const $ = (s: string) => document.querySelector<HTMLElement>(s);
const until = (check: () => unknown) => vi.waitFor(() => expect(check()).toBeTruthy(), { timeout: 5000 });
const asked = (method: string) => engine.sent.filter((m) => m.method === method);
const screen = async (id: number) => {
  const buffer = (await instance(id))!.buffer.active;
  return Array.from({ length: buffer.length }, (_, n) => buffer.getLine(n)!.translateToString(true)).join("\n");
};

async function open() {
  await until(() => $('button[aria-label="Terminal"]'));
  $('button[aria-label="Terminal"]')!.click();
  await until(() => $('button[aria-label="Mover para aba"]'));
}

async function toTab() {
  $('button[aria-label="Mover para aba"]')!.click();
  await until(() => $('.strip button[aria-label^="Fechar a aba sh"]'));
}

beforeEach(() => {
  engine.sent = [];
  app = mount(App, { target: document.body });
});
afterEach(async () => {
  await unmount(app);
  document.body.innerHTML = "";
});

describe("the terminal in the app", () => {
  // The first: the modules stay loaded from one test to the next.
  it("TERM-20 the app comes up without the terminal's code or any request for one", async () => {
    await until(() => $('button[aria-label="Terminal"]'));
    await new Promise((r) => setTimeout(r, 100));
    expect(engine.viewLoaded).toBe(false);
    expect(engine.sent.filter((m) => m.method.startsWith("terminal."))).toEqual([]);
  });

  it("TERM-18 closing the tab of a terminal ends its shell", async () => {
    await open();
    await toTab();
    $('.strip button[aria-label^="Fechar a aba sh"]')!.click();
    await until(() => asked("terminal.close").length);
    expect(asked("terminal.close")[0].params).toEqual({ id: engine.next });
    expect($('.strip button[aria-label^="Fechar a aba sh"]')).toBeNull();
  });

  it("TERM-10 the engine stopping leaves its line in every terminal", async () => {
    await open();
    engine.say({ kind: "ended", failure: { kind: "stopped", detail: "x" } });
    const id = engine.next;
    await vi.waitFor(async () => expect(await screen(id)).toContain("O motor parou; o terminal foi encerrado."));
    await until(() => $(".terminal .pick.ended"));
  });
});
