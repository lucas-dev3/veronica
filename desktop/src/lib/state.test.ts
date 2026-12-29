import { describe, expect, it } from "vitest";
import session from "../dev/session.json";
import type { Message } from "./protocol";
import { entries, initial, open, openRoom, reduce } from "./state";

const agents = { type: "agents", agents: session.agents, spaces: [], problems: [] } as unknown as Message;
const conversation = (more: object) =>
  ({ type: "conversation", path: "redator", state: "terminou", ...more }) as unknown as Message;
const recorded = Object.values(session.lines);

describe("state", () => {
  it("lists the agents of the recorded session", () => {
    const s = reduce(initial(), agents);
    expect(s.agents.map((a) => [a.path, a.state, a.last])).toEqual([["redator", "terminou", "bom dia!"]]);
  });

  it("shows the conversation of the open agent in order", () => {
    let s = open(initial(), "redator");
    s = reduce(s, conversation({ reset: true, history: [{ kind: "user", text: "ontem" }], lines: [...recorded].reverse() }));
    expect(entries(s).map((e) => e.text)).toEqual(["ontem", "oi", "bom dia!", recorded[2].text]);
  });

  it("replaces a line that grew and keeps the rest", () => {
    let s = open(initial(), "redator");
    s = reduce(s, conversation({ reset: true, lines: recorded.slice(0, 2) }));
    s = reduce(s, conversation({ lines: [{ index: 1, kind: "text", text: "bom dia! tudo bem?" }] }));
    expect(entries(s).map((e) => e.text)).toEqual(["oi", "bom dia! tudo bem?"]);
  });

  it("drops what it had on reset", () => {
    let s = open(initial(), "redator");
    s = reduce(s, conversation({ reset: true, lines: recorded }));
    s = reduce(s, conversation({ reset: true }));
    expect(entries(s)).toEqual([]);
  });

  it("keeps the form while the engine sends it, and drops it once it is gone", () => {
    let s = open(initial(), "redator");
    const form = { id: "f1", title: "Reunião", fields: [{ name: "a", label: "Assunto", type: "text" as const }] };
    s = reduce(s, conversation({ form }));
    expect(s.chat?.form).toEqual(form);
    s = reduce(s, conversation({}));
    expect(s.chat?.form).toBeUndefined();
  });

  it("clears the question and the error once they are gone", () => {
    let s = open(initial(), "redator");
    const question = { questions: [{ question: "Qual?", options: [{ label: "a" }, { label: "b" }] }] };
    s = reduce(s, conversation({ question, error: "falhou" }));
    expect(s.chat?.question?.questions[0].question).toBe("Qual?");
    s = reduce(s, conversation({}));
    expect([s.chat?.question, s.chat?.error]).toEqual([undefined, undefined]);
  });

  it("ignores a conversation that is not the open one", () => {
    const s = reduce(open(initial(), "analista"), conversation({ reset: true, lines: recorded }));
    expect(entries(s)).toEqual([]);
  });
});

it("o que espera permissão no grupo aparece e some", () => {
  const permit = { id: "1", member: "esp/bia", path: "#g/esp/bia", tool: "shell", input: { command: "ls" }, always: true, folder: "/w", target: null, outside: false };
  let state = openRoom(initial(), "g");
  state = reduce(state, { type: "channel", name: "g", reset: true, messages: [], tasks: [], permits: [permit] });
  expect(state.room!.permits).toEqual([permit]);
  state = reduce(state, { type: "channel", name: "g", reset: true, messages: [], tasks: [] });
  expect(state.room!.permits).toEqual([]);
});

it("guarda as tarefas e a que está aberta", () => {
  const tasks = [{ id: "t-1", agent: "ana", title: "contar", state: "rodando", outcome: "" }];
  let state = reduce(initial(), { type: "tasks", tasks });
  expect(state.tasks).toEqual(tasks);
  state = reduce(state, { type: "task", id: "t-1", agent: "ana", title: "contar", state: "parada", outcome: "concluída", entries: [] });
  expect(state.task?.outcome).toBe("concluída");
});

it("guarda quantas notas o agente da conversa tem", () => {
  let state = reduce(initial(), { type: "tasks", tasks: [] });
  state = { ...state, chat: { path: "ana", history: [], lines: [], state: "parado", notes: 0 } as never };
  state = reduce(state, { type: "conversation", path: "ana", state: "parado", notes: 2 });
  expect(state.chat?.notes).toBe(2);
  state = reduce(state, { type: "conversation", path: "ana", state: "parado" });
  expect(state.chat?.notes).toBeUndefined();
});

it("guarda com quem há mensagens esperando", () => {
  let state = { ...initial(), chat: { path: "ana", history: [], lines: [], state: "parado" } as never };
  state = reduce(state, { type: "conversation", path: "ana", state: "parado", held: ["bia"] }) as never;
  expect((state as ReturnType<typeof initial>).chat?.held).toEqual(["bia"]);
});

describe("kanban", () => {
  const boards = (...ids: string[]) => ({ type: "boards" as const, boards: ids.map((id) => ({ id, name: id, cards: 0 })) });
  const board = { type: "board" as const, id: "b1", name: "Site", statuses: [{ id: "s1", name: "A fazer", done: false }], cards: [] };

  it("starts with no board, which is how the engine says there is none", () => {
    expect([initial().boards, initial().board]).toEqual([[], null]);
  });

  it("keeps the boards and the open one as they arrive", () => {
    let s = reduce(initial(), boards("b1", "b2"));
    s = reduce(s, board);
    expect(s.boards.map((b) => b.id)).toEqual(["b1", "b2"]);
    expect(s.board).toEqual(board);
    s = reduce(s, { ...board, name: "Portal" });
    expect(s.board?.name).toBe("Portal");
  });

  it("takes the open board off the screen once it is deleted", () => {
    let s = reduce(reduce(initial(), boards("b1", "b2")), board);
    s = reduce(s, boards("b1"));
    expect(s.board?.id).toBe("b1");
    s = reduce(s, boards());
    expect([s.boards, s.board]).toEqual([[], null]);
  });
});

it("keeps what the agent did with each message of the user", () => {
  const next = reduce(initial(), { type: "answers", path: "a", answers: [{ at: "t1", emoji: "👀" }] });
  expect(next.answers).toEqual({ path: "a", by: { t1: "👀" } });
});
