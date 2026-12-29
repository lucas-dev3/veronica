import { describe, expect, it } from "vitest";
import type { Agent, Channel, TaskSummary, ThreadSummary } from "./protocol";
import { defaultTones, louder, signal, tones } from "./sounds";
import { initial, type State } from "./state";

const agent = (state: string, path = "a") => ({ path, state }) as Agent;
const agents = (...list: Agent[]): State => ({ ...initial(), agents: list });
const group = (more: Partial<Channel>): State => ({ ...initial(), channels: [{ name: "g", members: [], ...more }] });
const thread = (more: Partial<ThreadSummary>): State => ({ ...initial(), threads: [{ id: "t", ...more } as ThreadSummary] });
const task = (asking: boolean): State => ({ ...initial(), tasks: [{ id: "k", asking } as TaskSummary] });
const after = (from: string, to: string) => signal(agents(agent(from)), agents(agent(to)));

describe("sounds", () => {
  it("tells how an agent's work ended", () => {
    expect(after("trabalhando", "terminou")).toBe("sucesso");
    expect(after("em espera", "terminou")).toBe("sucesso");
    expect(after("trabalhando", "com falha")).toBe("erro");
    expect(after("trabalhando", "esperando você")).toBe("precisa");
    expect(after("parado", "esperando você")).toBe("precisa");
  });

  it("says nothing of a stop, of no change, or of what was not there", () => {
    expect(after("trabalhando", "parado")).toBeNull();
    expect(after("terminou", "terminou")).toBeNull();
    // Back from a permission of a thread: the success was already told.
    expect(after("esperando você", "terminou")).toBeNull();
    // The first list, also after the engine restarts.
    expect(signal(initial(), agents(agent("esperando você"), agent("com falha", "b")))).toBeNull();
    expect(signal(initial(), group({ asking: true, done: 2 }))).toBeNull();
  });

  it("plays the most important of several", () => {
    const before = agents(agent("trabalhando"), agent("trabalhando", "b"), agent("trabalhando", "c"));
    expect(signal(before, agents(agent("terminou"), agent("esperando você", "b"), agent("trabalhando", "c")))).toBe("precisa");
    expect(signal(before, agents(agent("terminou"), agent("esperando você", "b"), agent("com falha", "c")))).toBe("erro");
  });

  it("follows groups, threads and tasks", () => {
    expect(signal(group({ working: 1 }), group({ done: 1 }))).toBe("sucesso");
    expect(signal(group({ working: 2 }), group({ working: 1, done: 1 }))).toBeNull();
    expect(signal(group({ working: 2 }), group({ working: 1, failed: 1 }))).toBe("erro");
    expect(signal(group({ working: 1 }), group({}))).toBeNull();
    expect(signal(group({}), group({ asking: true }))).toBe("precisa");
    expect(signal(thread({ working: true }), thread({ done: true }))).toBe("sucesso");
    expect(signal(thread({ working: true }), thread({ failed: true }))).toBe("erro");
    expect(signal(thread({ working: true }), thread({}))).toBeNull();
    expect(signal(thread({}), thread({ asking: true }))).toBe("precisa");
    expect(signal(task(false), task(true))).toBe("precisa");
    expect(signal(initial(), task(true))).toBe("precisa");
  });

  it("offers several sounds, a different one for each warning at first", () => {
    expect(Object.keys(tones).length).toBeGreaterThanOrEqual(8);
    const chosen = Object.values(defaultTones);
    expect(new Set(chosen).size).toBe(3);
    for (const tone of chosen) expect(tones[tone]).toBeDefined();
  });

  it("keeps one sound a second, unless a more important one comes", () => {
    const played = { sound: "precisa" as const, at: 5000 };
    expect(louder("sucesso", 5500, played)).toBe(false);
    expect(louder("precisa", 5500, played)).toBe(false);
    expect(louder("erro", 5500, played)).toBe(true);
    expect(louder("sucesso", 6000, played)).toBe(true);
  });
});
