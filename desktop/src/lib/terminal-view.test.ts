// @vitest-environment happy-dom
import { describe, expect, it, vi } from "vitest";
import { create, dispose, end, instance, write } from "./terminal-view";

const sent = () => vi.fn<(method: string, params: object) => void>();

describe("terminal view", () => {
  it("TERM-04 what is typed is told to the engine", () => {
    const send = sent();
    create(1, send);
    instance(1)!.input("ls\r");
    expect(send).toHaveBeenCalledWith("terminal.input", { id: 1, data: "ls\r" });
    dispose(1);
  });

  it("TERM-04 the output is written and the engine's count is acked", async () => {
    create(2, sent());
    const ack = vi.fn();
    write(2, "olá\r\n", 6, ack);
    await vi.waitFor(() => expect(ack).toHaveBeenCalledWith(6));
    expect(instance(2)!.buffer.active.getLine(0)!.translateToString(true)).toBe("olá");
    dispose(2);
  });

  it("TERM-04 output of a terminal that is not there is acked at once", () => {
    const ack = vi.fn();
    write(99, "x", 1, ack);
    expect(ack).toHaveBeenCalledWith(1);
  });

  it("TERM-05 a new size of the screen is told to the engine", () => {
    const send = sent();
    create(3, send);
    instance(3)!.resize(100, 30);
    expect(send).toHaveBeenCalledWith("terminal.resize", { id: 3, cols: 100, rows: 30 });
    dispose(3);
  });

  it("TERM-09 a shell that ended shows the line after its output and takes no more keys", async () => {
    const send = sent();
    create(4, send);
    write(4, "tchau", 5, () => {});
    end(4, "Processo encerrado (código 3)");
    const line = (n: number) => instance(4)!.buffer.active.getLine(n)?.translateToString(true);
    await vi.waitFor(() => expect(line(1)).toBe("Processo encerrado (código 3)"));
    expect(line(0)).toBe("tchau");
    instance(4)!.input("x");
    expect(send).not.toHaveBeenCalled();
    dispose(4);
  });
});
