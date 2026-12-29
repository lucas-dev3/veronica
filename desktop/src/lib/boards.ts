// What the board screen works out on its own. The rules of the kanban are the
// engine's: here only what is shown, and what is sent back.
import type { Card, Priority, Status } from "./protocol";

export const USER = "@user";

export const priorities: Record<Priority, string> = { 0: "Sem prioridade", 1: "Baixa", 2: "Média", 3: "Alta" };

/** The day as a due date is written, by the local clock. */
export function today(now = new Date()): string {
  const two = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`;
}

export const overdue = (card: Card, status: Status, day: string) => !status.done && !!card.due && card.due < day;

const months = ["jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"];

/** A due date as it is read, as of the day `now`. */
export function dueText(due: string, now: string): string {
  if (due === now) return "hoje";
  const [year, month, day] = due.split("-").map(Number);
  return `${day} ${months[month - 1]}${due.slice(0, 4) === now.slice(0, 4) ? "" : ` ${year}`}`;
}

/** null in `priority` or `assignee` is "any": 0 and "" are choices of their own. */
export interface Filter {
  text: string;
  tag: string;
  priority: Priority | null;
  assignee: string | null;
}

export const noFilter: Filter = { text: "", tag: "", priority: null, assignee: null };

const plain = (text: string) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

export function filterCards(cards: Card[], filter: Filter): Card[] {
  const text = plain(filter.text.trim());
  const tag = filter.tag.toLowerCase();
  return cards.filter(
    (c) =>
      (!text || [c.title, ...c.tags].some((t) => plain(t).includes(text))) &&
      (!tag || c.tags.some((t) => t.toLowerCase() === tag)) &&
      (filter.priority === null || c.priority === filter.priority) &&
      (filter.assignee === null || c.assignee === filter.assignee),
  );
}

/**
 * The position card.move takes for `moving` dropped on the card `over` (null:
 * on the column) of the column `ids`; null when it would stay where it is.
 */
export function dropIndex(ids: string[], moving: string, over: string | null, after: boolean): number | null {
  const from = ids.indexOf(moving);
  if (over === moving) return null;
  const rest = ids.filter((id) => id !== moving);
  const at = over === null ? rest.length : rest.indexOf(over) + (after ? 1 : 0);
  return at === from ? null : at;
}

/** The fields the user writes of a card. */
export interface Draft {
  title: string;
  description: string;
  priority: Priority;
  due: string;
  tags: string[];
  assignee: string;
}

/** Only what changed is sent: the rest may have been changed by an agent meanwhile. */
export function changes(before: Draft, after: Draft): Partial<Draft> {
  return Object.fromEntries(
    (Object.keys(after) as (keyof Draft)[]).filter((k) => JSON.stringify(before[k]) !== JSON.stringify(after[k])).map((k) => [k, after[k]]),
  );
}

export function tagsOf(text: string): string[] {
  const tags = new Map<string, string>();
  for (const tag of text.split(",").map((t) => t.trim())) {
    if (tag && !tags.has(tag.toLowerCase())) tags.set(tag.toLowerCase(), tag);
  }
  return [...tags.values()];
}

/** The colour of a label, out of `count`: the same word, the same colour. */
export function hueOf(tag: string, count: number): number {
  let sum = 0;
  for (const c of tag.toLowerCase()) sum = (sum * 31 + c.codePointAt(0)!) >>> 0;
  return sum % count;
}

/** The day `days` after `now`, as a due date is written. */
export const later = (days: number, now = new Date()) => today(new Date(now.getFullYear(), now.getMonth(), now.getDate() + days));

/** The six weeks a calendar draws for the month "2026-02", from a Sunday. */
export function monthDays(month: string): string[] {
  const [year, m] = month.split("-").map(Number);
  const first = new Date(year, m - 1, 1);
  return Array.from({ length: 42 }, (_, i) => today(new Date(year, m - 1, 1 - first.getDay() + i)));
}

/** The day `days` away from the written one. */
export function shiftDay(date: string, days: number): string {
  const [year, month, day] = date.split("-").map(Number);
  return later(days, new Date(year, month - 1, day));
}

/** The same day `months` away, or the last one of a month that is shorter. */
export function shiftMonth(date: string, months: number): string {
  const [year, month, day] = date.split("-").map(Number);
  const last = new Date(year, month - 1 + months + 1, 0).getDate();
  return today(new Date(year, month - 1 + months, Math.min(day, last)));
}
