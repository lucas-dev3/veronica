// @vitest-environment happy-dom
// The steps of a turn: open while the agent works, closed after, and the hand wins.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it } from "vitest";
import { lastTools, traceOpen } from "../lib/trace";
import { prefs } from "../lib/prefs.svelte";
import type { Entry } from "../lib/protocol";
import { props } from "./live.svelte";
import Tools from "./Tools.svelte";

const step = (n: number): Entry => ({ kind: "tool", name: "read_file", text: `{"path":"a${n}.ts"}` });
let shown: ReturnType<typeof mount> | undefined;
const draw = (live: boolean, n = 1) => {
  props.items = Array.from({ length: n }, (_, i) => step(i));
  props.live = live;
  shown = mount(Tools, { target: document.body, props });
  flushSync();
};
const trace = () => document.querySelector<HTMLDetailsElement>("details.trace")!;
const settle = async () => {
  await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
afterEach(async () => {
  if (shown) await unmount(shown);
  shown = undefined;
  document.body.innerHTML = "";
  prefs.openSteps = false;
});

describe("o bloco de passos do turno", () => {
  it("o último bloco fica aberto durante o trabalho e os anteriores, fechados", () => {
    expect(lastTools([{ kind: "tools" }, { kind: "entry" }, { kind: "tools" }, { kind: "entry" }])).toBe(2);
    expect(lastTools([{ kind: "entry" }])).toBe(-1);
    expect(traceOpen(true, false, false)).toBe(true);
    expect(traceOpen(false, false, false)).toBe(false);
  });

  it("aberto ao vivo, fechado ao terminar", async () => {
    draw(true);
    expect(trace().open).toBe(true);
    props.live = false;
    await settle();
    expect(trace().open).toBe(false);
  });

  it("com openSteps ligado continua aberto ao terminar", async () => {
    prefs.openSteps = true;
    draw(true);
    props.live = false;
    await settle();
    expect(trace().open).toBe(true);
  });

  it("fechado à mão durante o trabalho, não reabre com um passo novo", async () => {
    draw(true);
    trace().open = false;
    await settle();
    props.items = [...props.items, step(2)];
    await settle();
    expect(trace().open).toBe(false);
    // The next turn starts again from open.
    props.live = false;
    await settle();
    props.live = true;
    await settle();
    expect(trace().open).toBe(true);
  });

  it("um passo novo aparece na lista aberta", async () => {
    draw(true, 1);
    expect(trace().querySelectorAll("ol > li")).toHaveLength(1);
    props.items = [...props.items, step(2)];
    await settle();
    expect(trace().open).toBe(true);
    expect(trace().querySelectorAll("ol > li")).toHaveLength(2);
  });
});
