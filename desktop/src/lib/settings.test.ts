import { describe, expect, it } from "vitest";
import type { Agent } from "./protocol";
import { byActivity, defaults, parse, sends } from "./settings";

const enter = { key: "Enter", shiftKey: false, ctrlKey: false, metaKey: false, isComposing: false };

describe("settings", () => {
  it("keeps the defaults for what is missing or unreadable", () => {
    expect(parse(null)).toEqual(defaults);
    expect(parse("isto não é json")).toEqual(defaults);
    expect(parse('{"sendWith":"outro","openSteps":"sim","closeQuits":true}')).toEqual({ ...defaults, closeQuits: true });
    expect(parse(null).openLinks).toBe("tab");
    expect(parse('{"openLinks":"browser"}').openLinks).toBe("browser");
    expect(parse('{"openLinks":"x"}').openLinks).toBe("tab");
    // The old name is left behind: its "browser" may never have been chosen.
    expect(parse('{"linksIn":"browser"}').openLinks).toBe("tab");
    expect(parse('{"openLinks":"browser"}').sounds).toBe(true);
    expect(parse('{"sounds":false}').sounds).toBe(false);
    expect(parse('{"tones":{"erro":"sino","sucesso":"não existe","precisa":"toString"}}').tones).toEqual({ ...defaults.tones, erro: "sino" });
    expect(parse('{"tones":null}').tones).toEqual(defaults.tones);
    expect(parse(null).theme).toBe("dark");
    expect(parse('{"theme":"light"}').theme).toBe("light");
    expect(parse('{"theme":"system"}').theme).toBe("system");
    expect(parse('{"theme":"x"}').theme).toBe("dark");
  });

  it("sends with the keys chosen, never while composing", () => {
    expect(sends(enter, "enter")).toBe(true);
    expect(sends({ ...enter, shiftKey: true }, "enter")).toBe(false);
    expect(sends(enter, "ctrlEnter")).toBe(false);
    expect(sends({ ...enter, ctrlKey: true }, "ctrlEnter")).toBe(true);
    expect(sends({ ...enter, isComposing: true }, "enter")).toBe(false);
  });

  it("puts the latest conversation first, the silent ones last", () => {
    const list = [{ path: "a" }, { path: "b", lastAt: "2026-01-01T10:00:00Z" }, { path: "c", lastAt: "2026-01-02T10:00:00Z" }] as Agent[];
    expect(byActivity(list).map((a) => a.path)).toEqual(["c", "b", "a"]);
  });
});
