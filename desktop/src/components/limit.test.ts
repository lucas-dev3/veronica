// @vitest-environment happy-dom
// Who asks the provider, and what shows of the declared ceiling.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Client } from "../lib/client";
import type { Limit } from "../lib/usage";
import LimitMeter from "./LimitMeter.svelte";
import Usage from "./Usage.svelte";

const soon = Math.floor(Date.now() / 1000) + 3600;
const cap = { limit: 1000, used: 900, resets: soon };
const real = { used: 0.1, resets: soon, seen: soon - 3600 };
const codex: Limit = { account: "g", label: "ChatGPT", kind: "codex", five: null, week: null, cap };

function client(limit: Limit) {
  const calls: [string, unknown][] = [];
  const answers: Record<string, unknown> = {
    "usage.limit": limit,
    "usage.get": { limits: [limit], days: [], weeks: [], agents: [], models: [] },
    "account.list": [{ id: "g", kind: "codex" }, { id: "m", kind: "muse" }],
  };
  const call = async (method: string, params?: object) => (calls.push([method, params]), answers[method]);
  return { calls, client: { call } as unknown as Client };
}

let mounted: object | null = null;
afterEach(() => {
  if (mounted) unmount(mounted);
  mounted = null;
  document.body.innerHTML = "";
});
const asked = (calls: [string, unknown][]) => calls.filter(([m]) => m === "account.usage").map(([, p]) => p);
const text = () => document.body.textContent!.replace(/\s+/g, " ");

async function meter(limit: Limit) {
  const fake = client(limit);
  mounted = mount(LimitMeter, { target: document.body, props: { path: "ana", client: fake.client } });
  await vi.waitFor(() => expect(document.querySelector(".chip")).not.toBeNull());
  document.querySelector<HTMLButtonElement>(".chip")!.click();
  flushSync();
  return fake;
}

async function screen(limit: Limit) {
  const fake = client(limit);
  mounted = mount(Usage, { target: document.body, props: { client: fake.client, agents: [] } });
  await vi.waitFor(() => expect(text()).toContain("ChatGPT"));
  return fake;
}

describe("the meter", () => {
  it("asks the provider for the account of the agent and reads again", async () => {
    const { calls } = await meter(codex);
    await vi.waitFor(() => expect(calls.map(([m]) => m).slice(0, 3)).toEqual(["usage.limit", "account.usage", "usage.limit"]));
    expect(asked(calls)[0]).toEqual({ id: "g" });
  });
  it("hides the declared ceiling and its form over a live window", async () => {
    await meter({ ...codex, five: real });
    expect(text()).toContain("10%");
    expect(text()).not.toContain("Teto por semana");
    expect(document.querySelector("form")).toBeNull();
    expect(text()).not.toContain("Estimativa");
  });
  it("offers the ceiling while there is no live window", async () => {
    await meter(codex);
    expect(text()).toContain("Teto por semana");
    expect(text()).toContain("90%");
  });
});

describe("the usage screen", () => {
  it("asks every account that says its limit, as it opens", async () => {
    const { calls } = await screen(codex);
    await vi.waitFor(() => expect(asked(calls)).toEqual([{ id: "g" }]));
  });
  it("shows the windows instead of the ceiling", async () => {
    await screen({ ...codex, five: real });
    expect(text()).toContain("Limite de 5 horas");
    expect(text()).not.toContain("Tokens da semana");
    expect(text()).not.toContain("teto informado");
  });
  it("shows the ceiling while there is no live window", async () => {
    await screen(codex);
    expect(text()).toContain("Tokens da semana");
  });
});
