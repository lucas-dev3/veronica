import type { Failure, FieldError, Message } from "./protocol";

export type EngineEvent = { kind: "line"; line: string } | { kind: "ended"; failure: Failure };

/** Whatever carries the lines to the engine and back. */
export interface Transport {
  start(on: (e: EngineEvent) => void): Promise<void>;
  send(line: string): Promise<void>;
}

export class RpcError extends Error {
  constructor(
    message: string,
    readonly fields: FieldError[] = [],
  ) {
    super(message);
  }
}

export function createClient(transport: Transport, onMessage: (m: Message) => void, onFailure: (f: Failure) => void) {
  let id = 0;
  const waiting = new Map<number, { resolve: (v: unknown) => void; reject: (e: Error) => void }>();

  function fail(why: string) {
    for (const w of waiting.values()) w.reject(new RpcError(why));
    waiting.clear();
  }

  function receive(e: EngineEvent) {
    if (e.kind === "ended") {
      fail("o motor parou");
      onFailure(e.failure);
      return;
    }
    let m: Message;
    try {
      m = JSON.parse(e.line);
    } catch {
      return;
    }
    if (m.type !== "response") return onMessage(m);
    const w = waiting.get(m.id);
    if (!w) return;
    waiting.delete(m.id);
    if (m.error) w.reject(new RpcError(m.error.message, m.error.fields));
    else w.resolve(m.result);
  }

  return {
    /** What has no answer: the keys, the size and the acks of a terminal. */
    tell(method: string, params: object) {
      // An engine that stopped is told of by `onFailure`.
      transport.send(JSON.stringify({ method, params })).catch(() => {});
    },
    async start() {
      fail("o motor foi reiniciado");
      await transport.start(receive);
    },
    call<T = unknown>(method: string, params?: object): Promise<T> {
      const request = ++id;
      return new Promise<T>((resolve, reject) => {
        waiting.set(request, { resolve: resolve as (v: unknown) => void, reject });
        transport.send(JSON.stringify({ id: request, method, params })).catch((e) => {
          waiting.delete(request);
          reject(new RpcError(String(e)));
        });
      });
    },
  };
}

export type Client = ReturnType<typeof createClient>;
