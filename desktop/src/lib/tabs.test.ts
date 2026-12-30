import { describe, expect, it } from "vitest";
import { activeTab, closeTab, dropAgent, renameAgent, finishForm, newTab, noTabs, openAgent, openForm, openChannel, type Tabs, follow, cycleTab, openWeb, openSource, openFile, openTerminalTab, terminalTab } from "./tabs";

const shown = (t: Tabs) => t.list.map((x) => (x.kind === "empty" ? "vazia" : `${x.kind}:${x.path}`));

describe("tabs", () => {
  it("opens each link in its own tab, and goes back to one already open", () => {
    let t = openWeb(openWeb(openAgent(noTabs, "a"), "https://a.com/"), "https://b.com/");
    t = openWeb(t, "https://a.com/");
    expect(shown(t)).toEqual(["agent:a", "web:https://a.com/", "web:https://b.com/"]);
    expect(activeTab(t)).toMatchObject({ kind: "web", path: "https://a.com/" });
  });

  it("follows an agent that moved, and lets go of one that was deleted", () => {
    const t = openAgent(openForm(openAgent(noTabs, "a"), "a"), "b");
    expect(shown(renameAgent(t, "a", "x/a"))).toEqual(["agent:x/a", "form:x/a", "agent:b"]);
    expect(shown(dropAgent(t, "a"))).toEqual(["agent:b"]);
  });

  it("goes around the open tabs, both ways", () => {
    const t = openAgent(openAgent(openAgent(noTabs, "a"), "b"), "c");
    expect(activeTab(cycleTab(t, 1))).toMatchObject({ path: "a" });
    expect(activeTab(cycleTab(t, -1))).toMatchObject({ path: "b" });
    expect(cycleTab(noTabs, 1)).toBe(noTabs);
  });

  it("opens each agent in its own tab, only once", () => {
    let t = openAgent(openAgent(noTabs, "a"), "b");
    t = openAgent(t, "a");
    expect(shown(t)).toEqual(["agent:a", "agent:b"]);
    expect(activeTab(t)).toMatchObject({ path: "a" });
  });

  it("fills the empty tab with the agent chosen", () => {
    const t = openAgent(newTab(openAgent(noTabs, "a")), "b");
    expect(shown(t)).toEqual(["agent:a", "agent:b"]);
  });

  it("keeps a single empty tab", () => {
    expect(shown(newTab(newTab(noTabs)))).toEqual(["vazia"]);
  });

  it("goes to the neighbour when the active tab closes", () => {
    let t = openAgent(openAgent(openAgent(noTabs, "a"), "b"), "c");
    t = openAgent(t, "b");
    t = closeTab(t, activeTab(t)!.id);
    expect(activeTab(t)).toMatchObject({ path: "c" });
    t = closeTab(t, activeTab(t)!.id);
    expect(activeTab(t)).toMatchObject({ path: "a" });
    t = closeTab(t, activeTab(t)!.id);
    expect(activeTab(t)).toBeUndefined();
  });

  it("keeps the active tab when another closes", () => {
    let t = openAgent(openAgent(noTabs, "a"), "b");
    t = closeTab(t, t.list[0].id);
    expect(activeTab(t)).toMatchObject({ path: "b" });
  });

  it("opens a form once, and turns it into the agent saved", () => {
    let t = openForm(openForm(openAgent(noTabs, "a"), null), null);
    expect(shown(t)).toEqual(["agent:a", "form:null"]);
    t = finishForm(t, activeTab(t)!.id, "b");
    expect(shown(t)).toEqual(["agent:a", "agent:b"]);
    expect(activeTab(t)).toMatchObject({ path: "b" });
  });

  it("returns to the agent's tab after editing it", () => {
    let t = openForm(openAgent(noTabs, "a"), "a");
    t = finishForm(t, activeTab(t)!.id, "a");
    expect(shown(t)).toEqual(["agent:a"]);
    expect(activeTab(t)).toMatchObject({ kind: "agent", path: "a" });
  });
});

it("acompanha o que a Veronica mudou: fecha o que sumiu e renomeia o que mudou", () => {
  let t = openAgent(noTabs, "esp/ana");
  t = openChannel(t, "obra");
  t = openAgent(t, "veronica");
  expect(follow(t, { kind: "agent", path: "esp/ana" }).list.map((x) => ("path" in x ? x.path : ""))).toEqual(["obra", "veronica"]);
  expect(follow(t, { kind: "channel", path: "obra" }).list.map((x) => ("path" in x ? x.path : ""))).toEqual(["esp/ana", "veronica"]);
  expect(follow(t, { kind: "agent", path: "esp/ana", to: "loja/ana" }).list[0]).toMatchObject({ path: "loja/ana" });
});

describe("the tabs of source files", () => {
  const file = { file: "src/main.rs", part: "files" } as const;
  const diff = { file: "src/main.rs", part: "changes" } as const;

  it("is one for each agent, file and way of looking at it", () => {
    let t = openSource(openAgent(noTabs, "a"), "a", file);
    t = openSource(openSource(openSource(t, "a", diff), "b", file), "a", file);
    expect(t.list.map((x) => x.kind)).toEqual(["agent", "source", "source", "source"]);
    expect(activeTab(t)).toMatchObject({ kind: "source", path: "a", part: "files" });
    const turn = openSource(openSource(t, "a", { file: "x", part: "turn", turn: "t1" }), "a", { file: "x", part: "turn", turn: "t2" });
    expect(turn.list).toHaveLength(6);
  });

  it("takes the base it is opened with again", () => {
    let t = openSource(noTabs, "a", { file: "x", part: "branch", base: "main" });
    t = openSource(t, "a", { file: "x", part: "branch", base: "outra" });
    expect(t.list).toHaveLength(1);
    expect(activeTab(t)).toMatchObject({ base: "outra" });
  });

  it("goes with an agent that moved, and closes with one deleted", () => {
    const t = openSource(openAgent(noTabs, "a"), "a", file);
    expect(renameAgent(t, "a", "x/a").list.map((x) => "path" in x && x.path)).toEqual(["x/a", "x/a"]);
    expect(dropAgent(t, "a").list).toEqual([]);
    expect(follow(t, { kind: "agent", path: "a" }).list).toEqual([]);
  });
});

describe("an attachment's tab", () => {
  it("is one for each file, and found again", () => {
    const blob = new Blob(["a"]);
    let t = openFile(openAgent(noTabs, "a"), "a", { name: "t.png", id: "1" });
    t = openFile(openFile(t, "a", { name: "n.txt", id: "2" }), "a", { name: "new.png", blob });
    t = openFile(openFile(t, "a", { name: "t.png", id: "1" }), "a", { name: "new.png", blob });
    expect(t.list.map((x) => (x.kind === "file" ? x.file.name : x.kind))).toEqual(["agent", "t.png", "n.txt", "new.png"]);
    expect(activeTab(t)).toMatchObject({ file: { name: "new.png" } });
  });
  it("goes with the agent", () => {
    const t = openFile(openAgent(noTabs, "a"), "a", { name: "t.png", id: "1" });
    expect(renameAgent(t, "a", "b").list.map((x) => (x as { path: string }).path)).toEqual(["b", "b"]);
    expect(dropAgent(t, "a").list).toEqual([]);
  });
});

describe("the tab of a terminal", () => {
  it("TERM-16 it opens beside the others, once", () => {
    const one = openTerminalTab(openAgent(noTabs, "ana"), 7);
    expect(one.list.map((x) => x.kind)).toEqual(["agent", "terminal"]);
    expect(activeTab(one)).toMatchObject({ kind: "terminal", path: "7" });
    expect(openTerminalTab(one, 7)).toEqual(one);
    expect(openTerminalTab(one, 8).list).toHaveLength(3);
  });

  it("TERM-18 the tab of a terminal is found by its id, and an agent gone leaves it", () => {
    const t = openTerminalTab(openAgent(noTabs, "7"), 7);
    expect(terminalTab(t, 7)?.kind).toBe("terminal");
    expect(terminalTab(t, 9)).toBeUndefined();
    expect(dropAgent(t, "7").list.map((x) => x.kind)).toEqual(["terminal"]);
  });
});
