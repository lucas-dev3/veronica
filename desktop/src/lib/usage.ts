export interface Window {
  used: number;
  /** Seconds since 1970. */
  resets: number;
  seen: number;
}
export interface Spent {
  input: number;
  output: number;
  /** Read from the cache; not in `input`. */
  cache: number;
  /** Dollars, of what has a price; null when none of it does. */
  cost: number | null;
  /** Some of it has no price. */
  partial: boolean;
}
/** The week against the ceiling the user declared, in tokens. */
export interface Cap {
  limit: number;
  used: number;
  /** Seconds since 1970. */
  resets: number;
}
export interface Limit {
  account: string;
  label: string;
  kind: "claude-code" | "api" | "codex" | "muse" | "gemini";
  five: Window | null;
  week: Window | null;
  cap: Cap | null;
}
export interface Usage {
  limits: Limit[];
  days: (Spent & { date: string; models: Record<string, number> })[];
  weeks: (Spent & { date: string; models: Record<string, number> })[];
  agents: (Spent & { path: string })[];
  models: (Spent & { model: string })[];
}

const money = new Intl.NumberFormat("pt-BR", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
export function usd(n: number | null): string {
  if (n === null) return "sem preço";
  return n > 0 && n < 0.01 ? "< US$ 0,01" : `US$ ${money.format(n)}`;
}

/** "claude-sonnet-5-5[1m]" reads "Sonnet 5.5". */
export function modelLabel(id: string): string {
  if (!id) return "Modelo não registrado";
  if (id === "default") return "Padrão do provedor";
  const claude = /^claude-([a-z]+)-(\d{1,2})(?:-(\d{1,2}))?(?:-\d{8})?(\[1m\])?$/.exec(id);
  if (!claude) return id;
  const [, family, major, minor, long] = claude;
  return `${family[0].toUpperCase()}${family.slice(1)} ${major}${minor ? `.${minor}` : ""}${long ? " (1M)" : ""}`;
}

const oneDecimal = new Intl.NumberFormat("pt-BR", { maximumFractionDigits: 1 });
export function short(n: number): string {
  if (n >= 1_000_000) return `${oneDecimal.format(n / 1_000_000)} M`;
  if (n >= 1000) return `${Math.round(n / 1000)} k`;
  return String(n);
}

const WEEKDAYS = ["dom", "seg", "ter", "qua", "qui", "sex", "sáb"];
const two = (n: number) => String(n).padStart(2, "0");
export function resetText(resets: number, now: number): string {
  const at = new Date(resets * 1000);
  const time = `${two(at.getHours())}:${two(at.getMinutes())}`;
  return at.toDateString() === new Date(now).toDateString() ? `zera ${time}` : `zera ${WEEKDAYS[at.getDay()]} ${time}`;
}

/** "em 2h 32m" within a day, "sex. 04:00" further off. */
export function untilText(resets: number, now: number): string {
  const left = resets - now / 1000;
  if (left >= 86400) {
    const at = new Date(resets * 1000);
    return `${WEEKDAYS[at.getDay()]}. ${two(at.getHours())}:${two(at.getMinutes())}`;
  }
  const minutes = Math.max(1, Math.round(left / 60));
  return minutes < 60 ? `em ${minutes}m` : `em ${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

export function ago(seen: number, now: number): string {
  const s = Math.max(0, now / 1000 - seen);
  if (s < 60) return "atualizado agora";
  if (s < 3600) return `atualizado há ${Math.floor(s / 60)} min`;
  if (s < 86400) return `atualizado há ${Math.floor(s / 3600)} h`;
  const days = Math.floor(s / 86400);
  return `atualizado há ${days} ${days === 1 ? "dia" : "dias"}`;
}

/** What to draw of a window; nothing once it has reset. */
export function windowOf(w: Window, now: number): { percent: number; level: "ok" | "warn" | "danger" } | null {
  if (w.resets * 1000 <= now) return null;
  const percent = Math.round(Math.max(0, w.used) * 100);
  return { percent, level: percent >= 90 ? "danger" : percent >= 70 ? "warn" : "ok" };
}

const known = (windows: (Window | null)[], now: number) => windows.flatMap((w) => (w ? (windowOf(w, now) ?? []) : []));

/** The declared ceiling counts only while the provider has said nothing. */
export const usesCap = (l: Limit, now: number) => l.kind !== "claude-code" && !known([l.five, l.week], now).length;

/** The fullest of what is known of the account; nothing when nothing is. */
export function meterOf(l: Limit, now: number): ReturnType<typeof windowOf> {
  const cap = usesCap(l, now) && l.cap ? { used: l.cap.used / l.cap.limit, resets: l.cap.resets, seen: 0 } : null;
  return known([l.five, l.week, cap], now).sort((a, b) => b.percent - a.percent)[0] ?? null;
}

type Calls = { call: <T>(method: string, params?: object) => Promise<T> };
/** The providers whose program says how much is gone. */
const says = (kind: string) => kind === "claude-code" || kind === "codex";
/** A question that fails leaves the last reading. */
const ask = (client: Calls, id: string) => client.call("account.usage", { id }).catch(() => {});

/** Shows what is kept at once, then what the provider says now. */
export async function refreshLimit(client: Calls, path: string, show: (limit: Limit | null) => void) {
  const read = async () => {
    const limit = await client.call<Limit | null>("usage.limit", { path });
    show(limit);
    return limit;
  };
  const kept = await read();
  if (!kept || !says(kept.kind)) return;
  await ask(client, kept.account);
  await read();
}

export async function refreshAccounts(client: Calls) {
  const accounts = await client.call<{ id: string; kind: string }[]>("account.list");
  await Promise.all(accounts.filter((a) => says(a.kind)).map((a) => ask(client, a.id)));
}

export const dayLabel = (date: string) => `${date.slice(8, 10)}/${date.slice(5, 7)}`;

const WEEK = 7 * 86400;

/** Where the week lands if it goes on as it went: the percent at the reset, or
    when it runs out. Nothing on the first day, which says too little. */
export function paceOf(w: Window, now: number): { percent: number } | { out: number } | null {
  const left = w.resets - now / 1000;
  const elapsed = WEEK - left;
  if (left <= 0 || elapsed < 86400 || w.used <= 0 || w.used >= 1) return null;
  const end = (w.used * WEEK) / elapsed;
  return end <= 1 ? { percent: Math.round(end * 100) } : { out: Math.round(now / 1000 + (1 - w.used) * (elapsed / w.used)) };
}

/** "qua 14:00", or only the time when it is today. */
export const when = (at: number, now: number) => resetText(at, now).slice("zera ".length);

/** The end of the chart's axis: the first round number that holds the value. */
export function ceiling(n: number): number {
  if (n <= 0) return 0;
  const step = 10 ** Math.floor(Math.log10(n));
  return [1, 2, 4, 6, 8, 10].map((m) => m * step).find((v) => v >= n)!;
}
