// The list of a board: the cards of each status in the order asked.
import type { Agent, Card } from "./protocol";
import { lastName, displayName } from "./view";
import { USER } from "./boards";

export type SortKey = "title" | "assignee" | "due" | "priority" | "progress";
/** null is the order of the board, the one the user arranged. */
export type Sort = { key: SortKey; down: boolean } | null;

/** From 0 to 1; -1 when the card has no boxes to tell it by. */
export const progress = (card: Card) => (card.checks ? card.checks.done / card.checks.total : -1);

export function nameOf(who: string, agents: Agent[]): string {
  if (!who) return "";
  if (who === USER) return "Você";
  return displayName(agents.find((a) => a.path === who)?.name ?? lastName(who));
}

/** The first press of a column, the second, and back to the order of the board. */
export function nextSort(sort: Sort, key: SortKey): Sort {
  // What matters most comes first where more is more.
  const first = key === "priority" || key === "progress";
  if (sort?.key !== key) return { key, down: first };
  return sort.down === first ? { key, down: !first } : null;
}

/** Cards with nothing in the column go last, whichever way it is sorted. */
export function sorted(cards: Card[], sort: Sort, agents: Agent[]): Card[] {
  if (!sort) return cards;
  const value = (c: Card): string | number => {
    if (sort.key === "title") return c.title;
    if (sort.key === "assignee") return nameOf(c.assignee, agents);
    if (sort.key === "due") return c.due;
    if (sort.key === "priority") return c.priority || "";
    return c.checks ? progress(c) : "";
  };
  return [...cards].sort((a, b) => {
    const [x, y] = [value(a), value(b)];
    if (x === "" || y === "") return Number(x === "") - Number(y === "");
    const order = typeof x === "number" ? x - (y as number) : x.localeCompare(y as string, "pt-BR");
    return sort.down ? -order : order;
  });
}
