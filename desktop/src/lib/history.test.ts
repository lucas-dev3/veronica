import { describe, expect, it } from "vitest";
import { noHistory, step, visit, type History, type Place } from "./history";

const tab = (id: number): Place => ({ view: "tabs", tab: id });
const boards: Place = { view: "boards", tab: null };
const walk = (...places: Place[]) => places.reduce<History>(visit, noHistory);
const here = (h: History | null) => h && h.list[h.at];
const all = () => true;

describe("history", () => {
  it("goes back and forward through what was on screen", () => {
    const h = walk(tab(1), boards, tab(2));
    const back = step(h, -1, all)!;
    expect(here(back)).toEqual(boards);
    expect(here(step(back, -1, all))).toEqual(tab(1));
    expect(here(step(back, 1, all))).toEqual(tab(2));
  });

  it("has nowhere to go past the ends", () => {
    expect(step(noHistory, -1, all)).toBeNull();
    expect(step(walk(tab(1)), -1, all)).toBeNull();
    expect(step(walk(tab(1), boards), 1, all)).toBeNull();
  });

  it("does not count the same place twice", () => {
    expect(walk(tab(1), tab(1)).list).toHaveLength(1);
  });

  it("forgets what was ahead when going somewhere else", () => {
    const h = visit(step(walk(tab(1), tab(2)), -1, all)!, boards);
    expect(h.list).toEqual([tab(1), boards]);
    expect(step(h, 1, all)).toBeNull();
  });

  it("skips a closed tab, and what is already on screen", () => {
    // 1, 2, 1 with 2 closed: there is nothing different behind.
    const open = (p: Place) => p.tab !== 2;
    expect(step(walk(tab(1), tab(2), tab(1)), -1, open)).toBeNull();
    expect(here(step(walk(boards, tab(2), tab(1)), -1, open))).toEqual(boards);
  });

  it("keeps only the latest places", () => {
    const h = walk(...Array.from({ length: 80 }, (_, i) => tab(i)));
    expect([h.list.length, h.at, h.list[0].tab]).toEqual([50, 49, 30]);
  });
});
