// @vitest-environment happy-dom
// The terminal's wiring in the whole app, with an engine that only answers.
import { mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EngineEvent } from "./lib/client";

const engine = vi.hoisted(() => ({ say: (_: EngineEvent) => {}, sent: [] as { id?: number; method: string; params: Record<string, unknown> }[], viewLoaded: false, next: 0, refuse: "" }));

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
        if (m.method === "terminal.open" && engine.refuse) return line({ type: "response", id: m.id, error: { message: engine.refuse } });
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
  engine.refuse = "";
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

  const tabNamed = () => $('.strip button[aria-label^="Fechar a aba sh"]');

  it("TERM-02 the terminal is asked for in the folder of the agent in front", async () => {
    await until(() => $('button[aria-label="Terminal"]'));
    const ana = { path: "ana", name: "ana", state: "parado", model: "sonnet", responsabilidade: "Textos", last: "" };
    engine.say({ kind: "line", line: JSON.stringify({ type: "agents", spaces: [], channels: [], problems: [], agents: [ana] }) });
    await until(() => Array.from(document.querySelectorAll<HTMLElement>("button.agent")).find((b) => b.textContent!.includes("Ana")));
    Array.from(document.querySelectorAll<HTMLElement>("button.agent")).find((b) => b.textContent!.includes("Ana"))!.click();
    await until(() => asked("agent.get").length);
    await open();
    expect(asked("terminal.open")[0].params).toMatchObject({ agent: "ana" });
  });

  it("TERM-14 what the terminal drew is confirmed to the engine", async () => {
    await open();
    const id = engine.next;
    engine.say({ kind: "line", line: JSON.stringify({ type: "terminal", id, data: "olá", bytes: 4 }) });
    await until(() => asked("terminal.ack").length);
    expect(asked("terminal.ack")[0].params).toEqual({ id, bytes: 4 });
    expect(await screen(id)).toContain("olá");
  });

  it("TERM-09 a shell that ends leaves its line in the terminal", async () => {
    await open();
    const id = engine.next;
    engine.say({ kind: "line", line: JSON.stringify({ type: "terminal.end", id, code: 3 }) });
    await vi.waitFor(async () => expect(await screen(id)).toContain("Processo encerrado (código 3)"));
    await until(() => $(".terminal .pick.ended"));
  });

  it("TERM-11 Novo terminal opens one more beside the first", async () => {
    await open();
    $('button[aria-label="Novo terminal"]')!.click();
    await until(() => document.querySelectorAll(".terminal .pick").length === 2);
    expect(asked("terminal.open")).toHaveLength(2);
  });

  it("TERM-17 moving back to the panel takes its tab away", async () => {
    await open();
    await toTab();
    Array.from(document.querySelectorAll<HTMLElement>("section.terminal button")).find((b) => b.textContent!.includes("Mover para o painel"))!.click();
    await until(() => $('button[aria-label="Mover para aba"]'));
    expect(tabNamed()).toBeNull();
    expect(asked("terminal.close")).toEqual([]);
  });

  it("TERM-21 a key of the app pressed in a terminal is left to the shell", async () => {
    await open();
    await toTab();
    // On the terminal's box, past the handler xterm has on its own text area.
    const press = (key: string) => $(".xterm")!.dispatchEvent(new KeyboardEvent("keydown", { key, ctrlKey: true, bubbles: true }));
    press("w");
    await new Promise((r) => setTimeout(r, 100));
    expect(tabNamed()).not.toBeNull();
    expect(asked("terminal.close")).toEqual([]);
    // Outside it the same key is the app's.
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "w", ctrlKey: true, bubbles: true }));
    await until(() => asked("terminal.close").length);
  });

  const panel = () => $("section.terminal:not([hidden])");
  const ctrlJ = () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "j", ctrlKey: true, bubbles: true }));

  it("TERM-12 closing a terminal in the panel ends its shell", async () => {
    await open();
    $('button[aria-label^="Fechar o terminal"]')!.click();
    await until(() => asked("terminal.close").length);
    expect(asked("terminal.close")[0].params).toEqual({ id: engine.next });
    expect($("section.terminal")).toBeNull();
  });

  it("TERM-06 Ctrl+J hides the panel and keeps the shell", async () => {
    await open();
    expect(panel()).not.toBeNull();
    ctrlJ();
    await until(() => !panel());
    expect($("section.terminal")).not.toBeNull();
    expect(asked("terminal.close")).toEqual([]);
  });

  it("TERM-01 showing the panel again opens no other terminal", async () => {
    await open();
    ctrlJ();
    await until(() => !panel());
    ctrlJ();
    await until(() => panel());
    $('button[aria-label="Terminal"]')!.click();
    await new Promise((r) => setTimeout(r, 100));
    expect(asked("terminal.open")).toHaveLength(1);
    expect(document.querySelectorAll(".terminal .pick")).toHaveLength(1);
  });

  it("TERM-08 a shell that does not start says why in a terminal", async () => {
    await until(() => $('button[aria-label="Terminal"]'));
    engine.refuse = "spawn: Não foi possível abrir o terminal: sem shell";
    $('button[aria-label="Terminal"]')!.click();
    await until(() => $(".terminal .pick.ended"));
    // One the screen made: the engine has none, so the id is its own.
    await vi.waitFor(async () => expect(await screen(-1)).toContain("Não foi possível abrir o terminal: sem shell"));
  });

  it("TERM-13 the refusal of an eleventh terminal is shown", async () => {
    await open();
    engine.refuse = "limite: Limite de 10 terminais abertos";
    $('button[aria-label="Novo terminal"]')!.click();
    await until(() => document.body.textContent!.includes("Limite de 10 terminais abertos"));
    expect(document.querySelectorAll(".terminal .pick")).toHaveLength(1);
  });

  /** Press on the terminal's name in the panel, go to `y`, let go over `under`. */
  function dragTo(under: () => Element | null, y: number) {
    const pick = $(".terminal .pick")!;
    const at = (type: string, clientY: number) => pick.dispatchEvent(new PointerEvent(type, { button: 0, pointerId: 1, clientX: 100, clientY, bubbles: true }));
    document.elementFromPoint = () => under();
    at("pointerdown", 500);
    at("pointermove", y);
    at("pointerup", y);
  }

  it("TERM-23 dragging a terminal onto the top bar makes it a tab", async () => {
    await open();
    dragTo(() => $("header.top"), 10);
    await until(() => tabNamed());
    expect($(".terminal .pick")).toBeNull();
    expect($("header.top.drop")).toBeNull();
    expect(asked("terminal.close")).toEqual([]);
    expect(asked("terminal.open")).toHaveLength(1);
  });

  it("TERM-23 let go anywhere else it stays in the panel, and a click moves nothing", async () => {
    await open();
    dragTo(() => $("section.terminal .screen"), 400);
    dragTo(() => $("header.top"), 502);
    await new Promise((r) => setTimeout(r, 100));
    expect(tabNamed()).toBeNull();
    expect($(".terminal .pick")).not.toBeNull();
  });
});
