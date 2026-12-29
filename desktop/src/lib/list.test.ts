import { describe, expect, it } from "vitest";
import { nextSort, progress, sorted } from "./list";
import type { Card } from "./protocol";

const card = (id: string, more: Partial<Card> = {}): Card => ({
  id, status: "s", title: id, priority: 0, due: "", tags: [], assignee: "", hasDescription: false,
  createdBy: "@user", created: "", updatedBy: "@user", updated: "", ...more,
});
const ids = (cards: Card[]) => cards.map((c) => c.id).join("");

describe("the list of a board", () => {
  const cards = [card("b", { priority: 1, due: "2026-02-01", checks: { done: 1, total: 4 } }), card("c"), card("a", { priority: 3, due: "2026-01-01", checks: { done: 2, total: 2 }, assignee: "@user" })];

  it("keeps the order of the board until a column is pressed", () => expect(ids(sorted(cards, null, []))).toBe("bca"));

  it("sorts by each column, the empty ones always last", () => {
    expect(ids(sorted(cards, { key: "title", down: false }, []))).toBe("abc");
    expect(ids(sorted(cards, { key: "due", down: false }, []))).toBe("abc");
    expect(ids(sorted(cards, { key: "due", down: true }, []))).toBe("bac");
    expect(ids(sorted(cards, { key: "priority", down: true }, []))).toBe("abc");
    expect(ids(sorted(cards, { key: "priority", down: false }, []))).toBe("bac");
    expect(ids(sorted(cards, { key: "progress", down: true }, []))).toBe("abc");
    expect(ids(sorted(cards, { key: "assignee", down: true }, []))).toBe("abc");
  });

  it("goes first way, other way, and back to the order of the board", () => {
    expect(nextSort(null, "priority")).toEqual({ key: "priority", down: true });
    expect(nextSort({ key: "priority", down: true }, "priority")).toEqual({ key: "priority", down: false });
    expect(nextSort({ key: "priority", down: false }, "priority")).toBeNull();
    expect(nextSort({ key: "priority", down: false }, "title")).toEqual({ key: "title", down: false });
  });

  it("tells progress by the boxes only", () => {
    expect(progress(cards[0])).toBe(0.25);
    expect(progress(cards[1])).toBe(-1);
  });
});
