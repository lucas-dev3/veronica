// @vitest-environment happy-dom
import { describe, expect, it, vi } from "vitest";
import { attach, create, dispose, end, instance, pressed, write } from "./terminal-view";

const sent = () => vi.fn<(method: string, params: object) => void>();

describe("terminal view", () => {
  it("TERM-04 what is typed is told to the engine", () => {
    const send = sent();
    create(1, send);
    instance(1)!.input("ls\r");
    expect(send).toHaveBeenCalledWith("terminal.input", { id: 1, data: "ls\r" });
    dispose(1);
  });

  it("TERM-04 the output is written and the engine's count is acked", async () => {
    create(2, sent());
    const ack = vi.fn();
    write(2, "olá\r\n", 6, ack);
    await vi.waitFor(() => expect(ack).toHaveBeenCalledWith(6));
    expect(instance(2)!.buffer.active.getLine(0)!.translateToString(true)).toBe("olá");
    dispose(2);
  });

  it("TERM-04 output of a terminal that is not there is acked at once", () => {
    const ack = vi.fn();
    write(99, "x", 1, ack);
    expect(ack).toHaveBeenCalledWith(1);
  });

  it("TERM-05 a new size of the screen is told to the engine", () => {
    const send = sent();
    create(3, send);
    instance(3)!.resize(100, 30);
    expect(send).toHaveBeenCalledWith("terminal.resize", { id: 3, cols: 100, rows: 30 });
    dispose(3);
  });

  it("TERM-09 a shell that ended shows the line after its output and takes no more keys", async () => {
    const send = sent();
    create(4, send);
    write(4, "tchau", 5, () => {});
    end(4, "Processo encerrado (código 3)");
    const line = (n: number) => instance(4)!.buffer.active.getLine(n)?.translateToString(true);
    await vi.waitFor(() => expect(line(1)).toBe("Processo encerrado (código 3)"));
    expect(line(0)).toBe("tchau");
    instance(4)!.input("x");
    expect(send).not.toHaveBeenCalled();
    dispose(4);
  });

  const press = (key: string, over: Partial<KeyboardEvent> = {}) => ({ type: "keydown", key, ctrlKey: true, metaKey: false, shiftKey: true, altKey: false, preventDefault: vi.fn(), ...over }) as unknown as KeyboardEvent;

  it("TERM-22 Ctrl+Shift+C copies the selection, and nothing without one", () => {
    const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const none = { hasSelection: () => false, getSelection: () => "" };
    const some = { hasSelection: () => true, getSelection: () => "trecho" };
    expect(pressed(none, press("C"))).toBe(false);
    expect(copy).not.toHaveBeenCalled();
    const e = press("C");
    expect(pressed(some, e)).toBe(false);
    expect(copy).toHaveBeenCalledExactlyOnceWith("trecho");
    expect(e.preventDefault).toHaveBeenCalled();
    pressed(some, press("C", { type: "keyup" }));
    expect(copy).toHaveBeenCalledOnce();
    copy.mockRestore();
  });

  it("TERM-22 Ctrl+Shift+V is left to the webview, which pastes: not sent as a key, not stopped", () => {
    const e = press("V");
    expect(pressed({ hasSelection: () => false, getSelection: () => "" }, e)).toBe(false);
    expect(e.preventDefault).not.toHaveBeenCalled();
  });

  it("TERM-21 the keys of the app go up, the others go to the shell", () => {
    const term = { hasSelection: () => false, getSelection: () => "" };
    expect(pressed(term, press("j", { shiftKey: false }))).toBe(false);
    expect(pressed(term, press("Tab", { shiftKey: false }))).toBe(false);
    for (const k of ["w", "b", "c"]) expect(pressed(term, press(k, { shiftKey: false }))).toBe(true);
  });

  it("TERM-22 pasted text reaches the shell", () => {
    const send = sent();
    create(5, send);
    attach(5, document.body.appendChild(document.createElement("div")));
    instance(5)!.paste("colado");
    expect(send).toHaveBeenCalledWith("terminal.input", { id: 5, data: "colado" });
    dispose(5);
  });

  it("TERM-16 the same terminal goes from one place to another with what it had", async () => {
    create(6, sent());
    const panel = document.body.appendChild(document.createElement("div"));
    const tab = document.body.appendChild(document.createElement("div"));
    const term = instance(6);
    attach(6, panel);
    const box = panel.firstElementChild;
    write(6, "antes", 5, () => {});
    attach(6, tab);
    expect(panel.childElementCount).toBe(0);
    expect(tab.firstElementChild).toBe(box);
    attach(6, panel);
    expect(panel.firstElementChild).toBe(box);
    expect(instance(6)).toBe(term);
    await vi.waitFor(() => expect(term!.buffer.active.getLine(0)!.translateToString(true)).toBe("antes"));
    dispose(6);
  });
});
