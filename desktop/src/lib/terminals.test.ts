import { describe, expect, it } from "vitest";
import { added, allEnded, appKeeps, clipboardAction, closed, ended, endText, failed, folderAgent, noTerms, running, selected, toggled, inPanel, moved } from "./terminals";

const key = (k: string, over: Partial<Record<"ctrlKey" | "metaKey" | "shiftKey" | "altKey", boolean>> = {}) => ({ key: k, ctrlKey: true, metaKey: false, shiftKey: false, altKey: false, ...over });

describe("terminals", () => {
  it("TERM-01 the new terminal is in the panel, in front, with the panel open", () => {
    const t = added(noTerms, 7, "bash · obra");
    expect(t).toEqual({ list: [{ id: 7, title: "bash · obra", place: "panel" }], active: 7, panel: true });
  });

  it("TERM-01 hiding and showing keep the terminals", () => {
    const hidden = toggled(added(noTerms, 7, "bash"));
    expect(hidden.panel).toBe(false);
    expect(toggled(hidden)).toEqual(added(noTerms, 7, "bash"));
  });

  it("TERM-02 the folder asked for is the agent's on an agent, file or code tab", () => {
    for (const kind of ["agent", "file", "source"] as const) expect(folderAgent({ kind, path: "time/ana" })).toBe("time/ana");
  });

  it("TERM-02 any other tab asks for no agent", () => {
    for (const kind of ["channel", "form", "web", "empty"] as const) expect(folderAgent({ kind, path: "x" })).toBeUndefined();
    expect(folderAgent(undefined)).toBeUndefined();
  });

  it("TERM-01 Ctrl+J and Ctrl+Tab stay with the app", () => {
    expect(appKeeps(key("j"))).toBe(true);
    expect(appKeeps(key("J"))).toBe(true);
    expect(appKeeps(key("Tab"))).toBe(true);
    expect(appKeeps(key("Tab", { shiftKey: true }))).toBe(true);
  });

  it("TERM-04 the other keys go to the shell", () => {
    for (const k of ["w", "b", "c", "d", "l"]) expect(appKeeps(key(k))).toBe(false);
    expect(appKeeps(key("j", { ctrlKey: false }))).toBe(false);
    expect(appKeeps(key("j", { altKey: true }))).toBe(false);
    expect(appKeeps(key("Tab", { ctrlKey: false }))).toBe(false);
  });
});

describe("closing terminals", () => {
  const two = () => added(added(noTerms, 1, "um"), 2, "dois");

  it("TERM-15 closing the last terminal of the panel hides it", () => {
    expect(closed(added(noTerms, 1, "um"), 1)).toEqual(noTerms);
  });

  it("TERM-12 closing one of two keeps the panel, with the other in front", () => {
    expect(closed(two(), 2)).toEqual({ list: [{ id: 1, title: "um", place: "panel" }], active: 1, panel: true });
    expect(closed(two(), 1).active).toBe(2);
  });

  it("TERM-09 the line of a shell that ended says the code", () => {
    expect(endText(7)).toBe("Processo encerrado (código 7)");
    expect(endText(0)).toBe("Processo encerrado (código 0)");
    expect(endText(null)).toBe("Processo encerrado");
  });
});

describe("terminals that fail", () => {
  const stopped = "O motor parou; o terminal foi encerrado.";

  it("TERM-08 a shell that did not open is a terminal of the screen alone, already ended", () => {
    const t = failed(noTerms, "Não foi possível abrir o terminal: x");
    expect(t).toEqual({ list: [{ id: -1, title: "Terminal", place: "panel", ended: "Não foi possível abrir o terminal: x" }], active: -1, panel: true });
    expect(failed(t, "y").active).toBe(-2);
  });

  it("TERM-09 a terminal that ended is marked, the others are not", () => {
    const t = ended(added(added(noTerms, 1, "um"), 2, "dois"), 1, "fim");
    expect(t.list.map((x) => x.ended)).toEqual(["fim", undefined]);
  });

  it("TERM-10 the engine stopping ends every terminal still open, and only those", () => {
    const t = ended(added(added(noTerms, 1, "um"), 2, "dois"), 1, "fim");
    expect(running(t)).toEqual([2]);
    const after = allEnded(t, stopped);
    expect(after.list.map((x) => x.ended)).toEqual(["fim", stopped]);
    expect(running(after)).toEqual([]);
  });
});

describe("several terminals", () => {
  const two = () => added(added(noTerms, 1, "bash · um"), 2, "bash · dois");

  it("TERM-11 each new terminal is one more of the panel, in front; any can be brought back", () => {
    expect(two().list.map((x) => x.title)).toEqual(["bash · um", "bash · dois"]);
    expect(two().active).toBe(2);
    expect(selected(two(), 1)).toEqual({ ...two(), active: 1 });
    expect(selected(two(), 9)).toEqual(two());
  });

  it("TERM-22 Ctrl+Shift+C copies and Ctrl+Shift+V pastes, and only they", () => {
    expect(clipboardAction(key("C", { shiftKey: true }))).toBe("copy");
    expect(clipboardAction(key("V", { shiftKey: true }))).toBe("paste");
    expect(clipboardAction(key("v", { shiftKey: true }))).toBe("paste");
    expect(clipboardAction(key("c"))).toBeNull();
    expect(clipboardAction(key("v"))).toBeNull();
    expect(clipboardAction(key("C", { shiftKey: true, altKey: true }))).toBeNull();
    expect(clipboardAction(key("C", { shiftKey: true, ctrlKey: false }))).toBeNull();
  });
});

describe("terminal in a tab", () => {
  const two = () => added(added(noTerms, 1, "um"), 2, "dois");

  it("TERM-16 moving to a tab takes it out of the panel, which keeps the other in front", () => {
    const t = moved(two(), 2, "tab");
    expect(t.list.map((x) => [x.id, x.place])).toEqual([[1, "panel"], [2, "tab"]]);
    expect([t.active, t.panel]).toEqual([1, true]);
  });

  it("TERM-16 the panel with nothing left in it goes away, and the terminal stays", () => {
    const t = moved(added(noTerms, 1, "um"), 1, "tab");
    expect([t.list.length, t.active, t.panel]).toEqual([1, null, false]);
    expect(inPanel(t)).toBe(false);
  });

  it("TERM-17 moving back shows it in the panel, in front", () => {
    const t = moved(moved(two(), 1, "tab"), 1, "panel");
    expect([t.list[0].place, t.active, t.panel]).toEqual(["panel", 1, true]);
    expect(inPanel(t)).toBe(true);
  });

  it("TERM-18 closing one that is in a tab leaves the panel as it was", () => {
    const t = closed(moved(two(), 2, "tab"), 2);
    expect([t.list.map((x) => x.id), t.active, t.panel]).toEqual([[1], 1, true]);
  });
});
