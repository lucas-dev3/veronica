import { describe, expect, it } from "vitest";
import { createClient, RpcError, type EngineEvent, type Transport } from "./client";
import type { Failure, Message } from "./protocol";

function fake() {
  const sent: any[] = [];
  let emit: (e: EngineEvent) => void = () => {};
  const transport: Transport = {
    start: async (on) => void (emit = on),
    send: async (line) => void sent.push(JSON.parse(line)),
  };
  const messages: Message[] = [];
  const failures: Failure[] = [];
  const client = createClient(transport, (m) => messages.push(m), (f) => failures.push(f));
  const say = (m: object) => emit({ kind: "line", line: JSON.stringify(m) });
  return { client, sent, messages, failures, say, emit: (e: EngineEvent) => emit(e) };
}

describe("client", () => {
  it("pairs each response with its request", async () => {
    const f = fake();
    await f.client.start();
    const a = f.client.call("form");
    const b = f.client.call("agent.get", { path: "ana" });
    expect(f.sent).toEqual([
      { id: 1, method: "form" },
      { id: 2, method: "agent.get", params: { path: "ana" } },
    ]);
    f.say({ type: "response", id: 2, result: "B" });
    f.say({ type: "response", id: 1, result: "A" });
    expect(await Promise.all([a, b])).toEqual(["A", "B"]);
  });

  it("rejects with the message and the fields of the error", async () => {
    const f = fake();
    await f.client.start();
    const call = f.client.call("agent.create", {});
    f.say({ type: "response", id: 1, error: { message: "nome inválido", fields: [{ field: "name", message: "nome inválido" }] } });
    const err = (await call.catch((e) => e)) as RpcError;
    expect(err).toBeInstanceOf(RpcError);
    expect(err.fields).toEqual([{ field: "name", message: "nome inválido" }]);
  });

  it("passes on what the engine says on its own", async () => {
    const f = fake();
    await f.client.start();
    f.say({ type: "hello", protocol: 1, version: "v1" });
    f.emit({ kind: "line", line: "not json" });
    expect(f.messages).toEqual([{ type: "hello", protocol: 1, version: "v1" }]);
  });

  it("fails what was waiting when the engine ends", async () => {
    const f = fake();
    await f.client.start();
    const call = f.client.call("form");
    f.emit({ kind: "ended", failure: { kind: "stopped", detail: "boom" } });
    await expect(call).rejects.toThrow("o motor parou");
    expect(f.failures).toEqual([{ kind: "stopped", detail: "boom" }]);
  });
});
