// The schedule as the screen asks for it. The engine keeps a cron of five
// fields; this is the only place that writes and reads it.

export type Schedule =
  | { every: "minutes"; n: number }
  | { every: "hours"; n: number }
  | { every: "day"; time: string }
  | { every: "week"; days: number[]; time: string }
  | { every: "month"; day: number; time: string }
  /** A cron written some other way: it is shown, and replaced if changed. */
  | { every: "custom" };

export type Every = Exclude<Schedule["every"], "custom">;

export const everyNames: Record<Every, string> = {
  day: "Todo dia",
  week: "Dias da semana",
  month: "Todo mês",
  hours: "A cada tantas horas",
  minutes: "A cada tantos minutos",
};

export const MINUTES = [15, 20, 30];
export const HOURS = [1, 2, 3, 4, 6, 8, 12];
/** Sunday is 0, as in the cron. */
export const dayNames = ["Dom", "Seg", "Ter", "Qua", "Qui", "Sex", "Sáb"];

const START = "09:00";

export function blankSchedule(every: Every, time = START): Schedule {
  if (every === "minutes") return { every, n: 30 };
  if (every === "hours") return { every, n: 1 };
  if (every === "week") return { every, days: [1, 2, 3, 4, 5], time };
  if (every === "month") return { every, day: 1, time };
  return { every, time };
}

export function toCron(s: Exclude<Schedule, { every: "custom" }>): string {
  if (s.every === "minutes") return `*/${s.n} * * * *`;
  if (s.every === "hours") return s.n === 1 ? "0 * * * *" : `0 */${s.n} * * *`;
  const [hour, minute] = s.time.split(":").map(Number);
  const at = `${minute} ${hour}`;
  if (s.every === "day") return `${at} * * *`;
  if (s.every === "month") return `${at} ${s.day} * *`;
  return `${at} * * ${[...s.days].sort((a, b) => a - b).join(",")}`;
}

/** The days of a week field such as "1-5" or "0,6"; null if it says more. */
function days(field: string): number[] | null {
  const found = new Set<number>();
  for (const part of field.split(",")) {
    const range = part.match(/^([0-7])(?:-([0-7]))?$/);
    if (!range) return null;
    const [from, to] = [Number(range[1]), Number(range[2] ?? range[1])];
    if (from > to) return null;
    for (let day = from; day <= to; day++) found.add(day % 7);
  }
  return [...found].sort((a, b) => a - b);
}

/** The schedule in a few words; "à mão" without one. */
export function cronWords(cron: string): string {
  if (!cron) return "à mão";
  const s = fromCron(cron);
  if (s.every === "minutes") return `a cada ${s.n} minutos`;
  if (s.every === "hours") return s.n === 1 ? "de hora em hora" : `a cada ${s.n} horas`;
  if (s.every === "day") return `todo dia às ${s.time}`;
  if (s.every === "week") return `${s.days.map((d) => dayNames[d]).join(", ")} às ${s.time}`;
  if (s.every === "month") return `dia ${s.day} de cada mês às ${s.time}`;
  return cron;
}

export function fromCron(cron: string): Schedule {
  const [minute, hour, day, month, week, ...rest] = cron.trim().split(/\s+/);
  const custom: Schedule = { every: "custom" };
  if (week === undefined || rest.length || month !== "*") return custom;
  const any = day === "*" && week === "*";
  const step = (field: string) => Number(field.match(/^\*\/(\d+)$/)?.[1]);
  if (any && hour === "*" && MINUTES.includes(step(minute))) return { every: "minutes", n: step(minute) };
  if (any && minute === "0" && hour === "*") return { every: "hours", n: 1 };
  if (any && minute === "0" && HOURS.includes(step(hour))) return { every: "hours", n: step(hour) };
  const number = (field: string, max: number) => (/^\d{1,2}$/.test(field) && Number(field) <= max ? Number(field) : null);
  const [m, h] = [number(minute, 59), number(hour, 23)];
  if (m === null || h === null) return custom;
  const time = `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;
  if (any) return { every: "day", time };
  if (week === "*") {
    const d = number(day, 31);
    return d ? { every: "month", day: d, time } : custom;
  }
  const on = day === "*" ? days(week) : null;
  return on ? { every: "week", days: on, time } : custom;
}
