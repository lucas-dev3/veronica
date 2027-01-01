import { describe, expect, it } from "vitest";
import type { Entry, ThreadSummary } from "./protocol";
import { anchor, before, marked, narrow, replies, savedWidth, threadCommand, widest, width } from "./threads";

const thread = (id: string, kind: "user" | "text", text: string, at?: string): ThreadSummary => ({ id, agent: "a", root: { kind, text, at }, replies: 1 });

const chat: (Entry | null)[] = [
  { kind: "user", text: "oi", at: "2026-01-01T10:00:00Z" },
  { kind: "text", text: "olá\n" },
  null,
  { kind: "user", text: "oi", at: "2026-01-02T10:00:00Z" },
];

describe("anchor", () => {
  it("puts each thread under its message", () => {
    const got = anchor(chat, [thread("1", "text", "olá"), thread("2", "user", "oi", "2026-01-01T10:00:01Z")]);
    expect([...got].map(([i, t]) => [i, t.id]).sort()).toEqual([[0, "2"], [1, "1"]]);
  });
  it("takes the closest in time of two equal messages, and the last without times", () => {
    expect([...anchor(chat, [thread("1", "user", "oi", "2026-01-02T09:00:00Z")]).keys()]).toEqual([3]);
    expect([...anchor(chat, [thread("1", "user", "oi")]).keys()]).toEqual([3]);
  });
  it("leaves out a thread whose message is not on the screen", () => {
    expect(anchor(chat, [thread("1", "text", "outra")]).size).toBe(0);
  });
});

describe("before", () => {
  it("quotes what was said before, not tools or notes", () => {
    const list: (Entry | null)[] = [{ kind: "user", text: "a" }, null, { kind: "info", text: "n" }, { kind: "text", text: "b" }, { kind: "user", text: "c" }];
    expect(before(list, 4).map((q) => q.text)).toEqual(["a", "b"]);
  });
});

it("quotes what the marks left", () => {
  const list: (Entry | null)[] = [{ kind: "user", text: "a" }, { kind: "text", text: "b" }, { kind: "user", text: "c" }];
  const marks = new Map([[0, { id: "1", root: { kind: "user" as const, text: "a" }, edited: "a2" }], [1, { id: "2", root: { kind: "text" as const, text: "b" }, removedAt: "2026-01-01T00:00:00Z" }]]);
  expect(before(marked(list, marks), 3).map((q) => q.text)).toEqual(["a2", "c"]);
});

it("counts replies", () => {
  expect([replies(1), replies(2)]).toEqual(["1 resposta", "2 respostas"]);
});

describe("threadCommand", () => {
  it("reads /thread only at the start of the message", () => {
    expect(threadCommand("/thread por que quebrou?")).toBe("por que quebrou?");
    expect(threadCommand("/thread\nduas\nlinhas")).toBe("duas\nlinhas");
    expect(threadCommand("/thread   ")).toBe("");
    expect(threadCommand("use /thread aqui")).toBeNull();
    expect(threadCommand("/threads x")).toBeNull();
  });
});

describe("the width of the thread", () => {
  it("is the one saved, or 400 when it is missing or not a number", () => {
    expect(savedWidth("520")).toBe(520);
    expect([savedWidth(null), savedWidth(""), savedWidth("larga"), savedWidth("Infinity"), savedWidth("-5")]).toEqual([400, 400, 400, 400, 400]);
  });

  it("stays between 320 and the area less 360 for the conversation", () => {
    expect(widest(1200)).toBe(840);
    expect([width(500, 1200), width(100, 1200), width(2000, 1200)]).toEqual([500, 320, 840]);
    expect([widest(681), width(600, 681)]).toEqual([321, 321]);
  });

  it("covers the conversation in an area of 680 or less", () => {
    expect([narrow(680), narrow(681)]).toEqual([true, false]);
  });
});
