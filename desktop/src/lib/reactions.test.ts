import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { answerable, asks, queue, WAIT } from "./reactions";

describe("asks", () => {
  it("hears a question whatever closes it", () => {
    for (const text of ["Posso continuar?", "Fiz um. **Posso seguir?**", "Posso seguir? 😊", "Sigo (com os três)?)", "Sério?!", "Pode ser？\n"]) expect(asks(text), text).toBe(true);
  });
  it("does not take a question in the middle for one", () => {
    for (const text of ["Quer saber? Já fiz.", "Feito.", "", undefined]) expect(asks(text), text).toBe(false);
  });
});

describe("answerable", () => {
  const asked = { kind: "text", text: "Posso?" };
  it("is the last word of the agent, over notes and tools", () => {
    expect(answerable([{ kind: "user", text: "oi" }, asked, null, { kind: "info", text: "nota" }], true)).toBe(1);
  });
  it("is nothing once the user spoke, the agent is busy or it only told", () => {
    expect(answerable([asked, { kind: "user", text: "não" }], true)).toBe(-1);
    expect(answerable([asked], false)).toBe(-1);
    expect(answerable([asked, { kind: "text", text: "Feito." }], true)).toBe(-1);
    expect(answerable([], true)).toBe(-1);
  });
});

describe("queue", () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it("sends once, only after five seconds", () => {
    const send = vi.fn();
    const q = queue(() => {});
    expect(q.add("a", "👍", send)).toBe(true);
    expect(q.add("a", "👎", send)).toBe(false);
    expect(WAIT).toBe(5000);
    vi.advanceTimersByTime(4999);
    expect(send).not.toHaveBeenCalled();
    expect(q.get("a")?.react).toBe("👍");
    vi.advanceTimersByTime(1);
    expect(send).toHaveBeenCalledTimes(1);
    expect(q.get("a")).toBeUndefined();
  });
  it("sends nothing when undone, and leaves the others", () => {
    const [one, two] = [vi.fn(), vi.fn()];
    const q = queue(() => {});
    q.add("a", "👍", one);
    q.add("b", "👍", two);
    q.undo("a");
    vi.advanceTimersByTime(5000);
    expect(one).not.toHaveBeenCalled();
    expect(two).toHaveBeenCalledTimes(1);
  });
});
