import { describe, expect, it } from "vitest";
import { blankSchedule, cronWords, fromCron, HOURS, MINUTES, toCron, type Schedule } from "./schedule";

describe("schedule", () => {
  const cases: [Exclude<Schedule, { every: "custom" }>, string][] = [
    [{ every: "minutes", n: 15 }, "*/15 * * * *"],
    [{ every: "hours", n: 1 }, "0 * * * *"],
    [{ every: "hours", n: 6 }, "0 */6 * * *"],
    [{ every: "day", time: "09:05" }, "5 9 * * *"],
    [{ every: "week", days: [1, 2, 3, 4, 5], time: "18:30" }, "30 18 * * 1,2,3,4,5"],
    [{ every: "month", day: 10, time: "00:00" }, "0 0 10 * *"],
  ];

  it("writes the cron of each choice and reads it back", () => {
    for (const [schedule, cron] of cases) {
      expect(toCron(schedule)).toBe(cron);
      expect(fromCron(cron)).toEqual(schedule);
    }
    for (const n of MINUTES) expect(fromCron(toCron({ every: "minutes", n }))).toEqual({ every: "minutes", n });
    for (const n of HOURS) expect(fromCron(toCron({ every: "hours", n }))).toEqual({ every: "hours", n });
  });

  it("reads the ranges of a cron typed before", () => {
    expect(fromCron("0 9 * * 1-5")).toEqual({ every: "week", days: [1, 2, 3, 4, 5], time: "09:00" });
    expect(fromCron("0 9 * * 6,7")).toEqual({ every: "week", days: [0, 6], time: "09:00" });
  });

  it("keeps as custom what the lists cannot say", () => {
    for (const cron of ["0 9 * 1 *", "0,30 9 * * *", "0 9 1 * 1", "*/17 * * * *", "0 9-17 * * *", "0 9 * * mon", "nada"])
      expect(fromCron(cron)).toEqual({ every: "custom" });
  });

  it("says the schedule in words", () => {
    expect(cronWords("")).toBe("à mão");
    expect(cronWords("0 9 * * 1-5")).toBe("Seg, Ter, Qua, Qui, Sex às 09:00");
    expect(cronWords("0 */6 * * *")).toBe("a cada 6 horas");
  });

  it("starts each frequency with a schedule that can be saved", () => {
    expect(toCron(blankSchedule("day") as { every: "day"; time: string })).toBe("0 9 * * *");
    expect(blankSchedule("week", "14:00")).toEqual({ every: "week", days: [1, 2, 3, 4, 5], time: "14:00" });
  });
});
