import { describe, expect, it } from "vitest";
import { changes, dropIndex, dueText, filterCards, noFilter, overdue, tagsOf, today, hueOf, later, monthDays, shiftDay, shiftMonth } from "./boards";
import type { Card } from "./protocol";

const card = (id: string, more: Partial<Card> = {}): Card => ({
  id, status: "s1", title: id, priority: 0, due: "", tags: [], assignee: "", hasDescription: false,
  createdBy: "@user", created: "", updatedBy: "@user", updated: "", ...more,
});
const ids = (cards: Card[]) => cards.map((c) => c.id);

describe("overdue", () => {
  const now = "2026-03-10";
  const open = { id: "s1", name: "A fazer", done: false };
  const done = { id: "s2", name: "Feito", done: true };

  it("is not overdue on the day it is due, and is the day after", () => {
    expect(overdue(card("a", { due: "2026-03-10" }), open, now)).toBe(false);
    expect(overdue(card("a", { due: "2026-03-09" }), open, now)).toBe(true);
  });

  it("is never overdue in a status that concludes", () => {
    expect(overdue(card("a", { due: "2026-03-09" }), done, now)).toBe(false);
  });

  it("is never overdue without a due date", () => {
    expect(overdue(card("a"), open, now)).toBe(false);
  });

  it("takes today from the local clock", () => {
    expect(today(new Date(2026, 0, 5, 23, 59))).toBe("2026-01-05");
    expect(today(new Date(2026, 0, 5, 0, 1))).toBe("2026-01-05");
  });
});

describe("dueText", () => {
  it("writes the day as it is read, with the year only when it is another", () => {
    expect(dueText("2026-03-09", "2026-03-10")).toBe("9 mar");
    expect(dueText("2027-01-02", "2026-12-27")).toBe("2 jan 2027");
  });

  it("says today", () => {
    expect(dueText("2026-03-10", "2026-03-10")).toBe("hoje");
  });
});

describe("filterCards", () => {
  const cards = [
    card("um", { title: "Revisão do texto", priority: 3, tags: ["Blog"], assignee: "empresa/redator" }),
    card("dois", { title: "Planilha", priority: 1, tags: ["blog", "vendas"], assignee: "@user" }),
    card("tres", { title: "Revisar preços", priority: 3, tags: ["vendas"] }),
  ];

  it("shows every card, in the kept order, with no filter", () => {
    expect(ids(filterCards(cards, noFilter))).toEqual(["um", "dois", "tres"]);
  });

  it("finds the text in the title or in a tag, without minding case or accents", () => {
    expect(ids(filterCards(cards, { ...noFilter, text: "  REVISAO " }))).toEqual(["um"]);
    expect(ids(filterCards(cards, { ...noFilter, text: "vend" }))).toEqual(["dois", "tres"]);
  });

  it("filters by tag, priority and assignee", () => {
    expect(ids(filterCards(cards, { ...noFilter, tag: "blog" }))).toEqual(["um", "dois"]);
    expect(ids(filterCards(cards, { ...noFilter, priority: 3 }))).toEqual(["um", "tres"]);
    expect(ids(filterCards(cards, { ...noFilter, assignee: "@user" }))).toEqual(["dois"]);
  });

  it("filters those with no priority and those with nobody", () => {
    expect(ids(filterCards([...cards, card("q")], { ...noFilter, priority: 0 }))).toEqual(["q"]);
    expect(ids(filterCards(cards, { ...noFilter, assignee: "" }))).toEqual(["tres"]);
  });

  it("asks for all the chosen filters at once", () => {
    expect(ids(filterCards(cards, { ...noFilter, tag: "vendas", priority: 3 }))).toEqual(["tres"]);
    expect(ids(filterCards(cards, { ...noFilter, text: "revis", assignee: "@user" }))).toEqual([]);
  });
});

describe("dropIndex", () => {
  // The index card.move takes counts the column without the card being moved.
  const column = ["a", "b", "c"];

  it("goes before or after the card it is dropped on", () => {
    expect(dropIndex(column, "x", "b", false)).toBe(1);
    expect(dropIndex(column, "x", "b", true)).toBe(2);
  });

  it("does not count itself when moving down or up its own column", () => {
    expect(dropIndex(column, "a", "c", false)).toBe(1);
    expect(dropIndex(column, "a", "c", true)).toBe(2);
    expect(dropIndex(column, "c", "a", false)).toBe(0);
  });

  it("goes to the end when dropped on the column itself", () => {
    expect(dropIndex(column, "x", null, false)).toBe(3);
    expect(dropIndex(column, "a", null, false)).toBe(2);
    expect(dropIndex([], "x", null, false)).toBe(0);
  });

  it("says nothing changes when it lands where it was", () => {
    expect(dropIndex(column, "b", "b", false)).toBeNull();
    expect(dropIndex(column, "b", "a", true)).toBeNull();
    expect(dropIndex(column, "b", "c", false)).toBeNull();
    expect(dropIndex(column, "c", null, false)).toBeNull();
  });
});

describe("changes", () => {
  const before = { title: "a", description: "texto", priority: 2 as const, due: "2026-03-09", tags: ["x", "y"], assignee: "@user" };

  it("sends nothing when nothing changed", () => {
    expect(changes(before, { ...before, tags: ["x", "y"] })).toEqual({});
  });

  it("sends only what changed", () => {
    expect(changes(before, { ...before, title: "b", tags: ["x"] })).toEqual({ title: "b", tags: ["x"] });
  });

  it("clears a field with an empty value, not with null", () => {
    expect(changes(before, { ...before, description: "", priority: 0, due: "", tags: [], assignee: "" }))
      .toEqual({ description: "", priority: 0, due: "", tags: [], assignee: "" });
  });
});

describe("tagsOf", () => {
  it("splits what was typed by commas, trimmed and without repeats", () => {
    expect(tagsOf(" blog, Vendas ,, BLOG ")).toEqual(["blog", "Vendas"]);
    expect(tagsOf("  ")).toEqual([]);
  });
});

describe("labels and quick dates", () => {
  it("gives a word the same colour however it is written", () => {
    expect(hueOf("Vendas", 10)).toBe(hueOf("vendas", 10));
    expect(hueOf("vendas", 10)).toBeLessThan(10);
  });

  it("counts days across months and years", () => {
    expect(later(0, new Date(2026, 11, 31))).toBe("2026-12-31");
    expect(later(1, new Date(2026, 11, 31))).toBe("2027-01-01");
    expect(later(7, new Date(2027, 1, 25))).toBe("2027-03-04");
  });
});

describe("the calendar", () => {
  it("draws six weeks from the Sunday before the first day", () => {
    const days = monthDays("2026-12");
    expect(days).toHaveLength(42);
    expect([days[0], days[2], days[41]]).toEqual(["2026-11-29", "2026-12-01", "2027-01-09"]);
  });

  it("walks days and months across the year, without skipping a short month", () => {
    expect(shiftDay("2026-12-31", 1)).toBe("2027-01-01");
    expect(shiftDay("2026-03-01", -1)).toBe("2026-02-28");
    expect(shiftMonth("2027-01-31", 1)).toBe("2027-02-28");
    expect(shiftMonth("2027-01-15", -1)).toBe("2026-12-15");
  });
});
