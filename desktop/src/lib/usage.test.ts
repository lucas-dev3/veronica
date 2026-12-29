import { describe, expect, it } from "vitest";
import { ago, ceiling, dayLabel, meterOf, modelLabel, refreshAccounts, refreshLimit, untilText, usesCap, paceOf, resetText, short, usd, windowOf, type Limit } from "./usage";

const at = (day: number, hour: number) => new Date(2026, 11, day, hour, 0).getTime() / 1000;
const now = at(27, 15) * 1000;

describe("usage", () => {
  it("shortens the tokens", () => {
    expect([0, 950, 84_000, 1_240_000].map(short)).toEqual(["0", "950", "84 k", "1,2 M"]);
  });
  it("says when a window resets", () => {
    expect(resetText(at(27, 18), now)).toBe("zera 18:00");
    expect(resetText(at(29, 9), now)).toBe("zera ter 09:00");
  });
  it("says how long is left to a reset", () => {
    const from = (seconds: number) => untilText(now / 1000 + seconds, now);
    expect([from(9120), from(540), from(20), from(2 * 86400 - 39600)]).toEqual(["em 2h 32m", "em 9m", "em 1m", "ter. 04:00"]);
  });
  it("says how old a reading is", () => {
    expect([now / 1000, now / 1000 - 180, now / 1000 - 7200, now / 1000 - 3 * 86400].map((t) => ago(t, now))).toEqual([
      "atualizado agora", "atualizado há 3 min", "atualizado há 2 h", "atualizado há 3 dias",
    ]);
  });
  it("shows a window by how full it is, and drops one that reset", () => {
    expect(windowOf({ used: 0.64, resets: at(27, 18), seen: 0 }, now)).toEqual({ percent: 64, level: "ok" });
    expect(windowOf({ used: 0.7, resets: at(27, 18), seen: 0 }, now)).toEqual({ percent: 70, level: "warn" });
    expect(windowOf({ used: 0.95, resets: at(27, 18), seen: 0 }, now)).toEqual({ percent: 95, level: "danger" });
    expect(windowOf({ used: 0.95, resets: at(27, 14), seen: 0 }, now)).toBeNull();
  });
  it("labels a day", () => {
    expect(dayLabel("2026-12-07")).toBe("07/12");
  });
  it("says where the week lands at this pace", () => {
    const week = (used: number, daysLeft: number) => ({ used, resets: now / 1000 + daysLeft * 86400, seen: 0 });
    expect(paceOf(week(0.3, 4), now)).toEqual({ percent: 70 });
    expect(paceOf(week(0.6, 4), now)).toEqual({ out: now / 1000 + 2 * 86400 });
    expect(paceOf(week(0.3, 6.5), now)).toBeNull();
    expect(paceOf(week(0.3, -1), now)).toBeNull();
  });
  it("rounds the axis up", () => {
    expect([0, 1, 430_000, 1_240_000].map(ceiling)).toEqual([0, 1, 600_000, 2_000_000]);
  });
  it("writes dollars", () => {
    expect([null, 0, 0.004, 1234.5].map(usd)).toEqual(["sem preço", "US$ 0,00", "< US$ 0,01", "US$ 1.234,50"]);
  });
  it("names a model", () => {
    expect(["claude-sonnet-5-5", "claude-haiku-4-5-20261001", "claude-opus-5[1m]", "gpt-5", "", "default"].map(modelLabel)).toEqual([
      "Sonnet 5.5", "Haiku 4.5", "Opus 5 (1M)", "gpt-5", "Modelo não registrado", "Padrão do provedor",
    ]);
  });
  it("fills the meter with what is nearest its end", () => {
    const none: Limit = { account: "a", label: "A", kind: "claude-code", five: null, week: null, cap: null };
    const window = (used: number, hour: number) => ({ used, resets: at(27, hour), seen: 0 });
    expect(meterOf({ ...none, five: window(0.3, 18), week: window(0.8, 20) }, now)).toEqual({ percent: 80, level: "warn" });
    expect(meterOf({ ...none, five: window(0.3, 18), week: window(0.8, 14) }, now)).toEqual({ percent: 30, level: "ok" });
    expect(meterOf({ ...none, kind: "codex", cap: { limit: 1000, used: 1200, resets: at(29, 0) } }, now)).toEqual({ percent: 120, level: "danger" });
    expect(meterOf(none, now)).toBeNull();
  });

  const codex: Limit = { account: "g", label: "G", kind: "codex", five: null, week: null, cap: { limit: 1000, used: 900, resets: at(29, 0) } };
  const real = { used: 0.1, resets: at(27, 18), seen: 0 };

  it("prefers what the provider said to the declared ceiling", () => {
    expect(usesCap({ ...codex, five: real }, now)).toBe(false);
    expect(meterOf({ ...codex, five: real }, now)).toEqual({ percent: 10, level: "ok" });
    expect(usesCap(codex, now)).toBe(true);
    expect(usesCap({ ...codex, five: { ...real, resets: at(27, 14) } }, now)).toBe(true);
    expect(meterOf({ ...codex, five: { ...real, resets: at(27, 14) } }, now)).toEqual({ percent: 90, level: "danger" });
    expect(usesCap({ ...codex, kind: "claude-code", cap: null }, now)).toBe(false);
  });

  const fake = (answers: Record<string, unknown[]>, failing = "") => {
    const calls: [string, unknown][] = [];
    return {
      calls,
      call: async <T>(method: string, params?: object) => {
        calls.push([method, params]);
        if (method === failing) throw new Error("x");
        return answers[method]?.shift() as T;
      },
    };
  };

  it("shows what is kept, asks the provider and reads again", async () => {
    const after = { ...codex, five: real };
    const client = fake({ "usage.limit": [codex, after] });
    const shown: unknown[] = [];
    await refreshLimit(client, "ana", (l) => shown.push(l));
    expect(client.calls).toEqual([["usage.limit", { path: "ana" }], ["account.usage", { id: "g" }], ["usage.limit", { path: "ana" }]]);
    expect(shown).toEqual([codex, after]);
  });

  it("asks nothing of who does not say its limit", async () => {
    const client = fake({ "usage.limit": [{ ...codex, kind: "muse" }] });
    await refreshLimit(client, "ana", () => {});
    expect(client.calls.map(([m]) => m)).toEqual(["usage.limit"]);
  });

  it("keeps what is shown when the question fails", async () => {
    const client = fake({ "usage.limit": [codex, codex] }, "account.usage");
    const shown: unknown[] = [];
    await refreshLimit(client, "ana", (l) => shown.push(l));
    expect(shown.at(-1)).toEqual(codex);
  });

  it("asks every Claude and GPT account for the usage screen", async () => {
    const accounts = ["claude-code", "codex", "muse", "gemini", "api"].map((kind) => ({ id: kind, kind }));
    const client = fake({ "account.list": [accounts] });
    await refreshAccounts(client);
    expect(client.calls.slice(1)).toEqual([["account.usage", { id: "claude-code" }], ["account.usage", { id: "codex" }]]);
  });
});
