import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Recorder, type View } from "./recorder";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((a, b) => ((resolve = a), (reject = b)));
  return { promise, resolve, reject };
}

function setup({ downloaded = true, typed = "antes" } = {}) {
  const status = deferred<object>();
  const mic = deferred<() => void>();
  const box = { text: typed, setups: 0, view: { phase: "idle", seconds: 0, error: "" } as View, asked: [] as string[], levels: [] as number[] };
  const off = vi.fn();
  let feed: (block: Float32Array) => void = () => {};
  let said = "dito";
  let broken = "";
  let late: ReturnType<typeof deferred<object>> | undefined;
  const open = vi.fn((block: (s: Float32Array) => void) => ((feed = block), mic.promise));
  const recorder = new Recorder(
    {
      call: (async (method: string) => {
        box.asked.push(method);
        if (method === "voice.prepare") return status.promise;
        if (method === "voice.transcribe" && broken) throw new Error(broken);
        if (method === "voice.transcribe" && late) return late.promise;
        return { text: said };
      }) as never,
      typed: () => box.text,
      write: (t) => (box.text = t),
      setup: () => box.setups++,
      changed: (v) => (box.view = v),
      level: (n) => box.levels.push(n),
    },
    open,
  );
  const answer = () => status.resolve({ models: [{ downloaded }] });
  const speak = (level = 0.2) => Array.from({ length: 20 }, () => feed(new Float32Array(1600).fill(level)));
  const flush = () => vi.advanceTimersByTimeAsync(0);
  async function begin() {
    const started = recorder.start();
    answer();
    mic.resolve(off);
    await started;
  }
  return { recorder, box, off, open, mic, answer, speak, flush, begin, silent: () => (said = ""), fail: (why: string) => (broken = why), hold: () => (late = deferred<object>()) };
}

describe("gravação", () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it("transcreve enquanto se fala, sem esperar pela pausa", async () => {
    const { box, speak, begin } = setup();
    await begin();
    expect(box.view.phase).toBe("recording");
    speak();
    await vi.advanceTimersByTimeAsync(200);
    expect(box.text).toBe("antes dito");
  });

  it("entrega o volume de cada bloco, para as ondas, até a gravação acabar", async () => {
    const { recorder, box, speak, begin } = setup();
    await begin();
    speak(0.5);
    speak(0);
    expect(box.levels.length).toBe(40);
    expect(box.levels[0]).toBeCloseTo(0.5);
    expect(box.levels[39]).toBe(0);
    recorder.cancel();
    speak(0.5);
    expect(box.levels.length).toBe(40);
  });

  it("não abre o microfone se a caixa sumiu enquanto perguntava pelos modelos", async () => {
    const { recorder, box, open, answer, flush } = setup();
    void recorder.start();
    recorder.dispose();
    answer();
    await flush();
    expect(open).not.toHaveBeenCalled();
    expect(box.view.phase).toBe("idle");
  });

  it("desliga o microfone que chega depois de desistir", async () => {
    const { recorder, box, off, mic, answer, flush } = setup();
    void recorder.start();
    expect(box.view.phase).toBe("starting");
    answer();
    await flush();
    recorder.cancel();
    mic.resolve(off);
    await flush();
    expect(off).toHaveBeenCalledOnce();
    expect(box.view.phase).toBe("idle");
  });

  it("sem modelo abre as configurações e não grava", async () => {
    const { box, open, begin } = setup({ downloaded: false });
    await begin();
    expect(box.setups).toBe(1);
    expect(open).not.toHaveBeenCalled();
    expect(box.view.phase).toBe("idle");
  });

  it("diz o motivo quando o microfone é negado e mantém a caixa", async () => {
    const { recorder, box, mic, answer } = setup();
    const started = recorder.start();
    answer();
    mic.reject({ name: "NotAllowedError" });
    await started;
    expect(box.view.error).toContain("negado");
    expect(box.text).toBe("antes");
  });

  it("parar desliga o microfone, escreve o que falta e libera", async () => {
    const { recorder, box, off, speak, begin } = setup();
    await begin();
    speak();
    await recorder.stop();
    expect(off).toHaveBeenCalledOnce();
    expect(box.view).toMatchObject({ phase: "idle", error: "" });
    expect(box.text).toBe("antes dito");
  });

  it("diz que não ouviu nada numa gravação sem fala", async () => {
    const { recorder, box, speak, begin, silent } = setup();
    silent();
    await begin();
    speak(0);
    await recorder.stop();
    expect(box.view.error).toBe("Não ouvi nada no áudio.");
    expect(box.text).toBe("antes");
  });

  it("para sozinha aos 5 minutos", async () => {
    const { box, off, begin } = setup();
    await begin();
    await vi.advanceTimersByTimeAsync(299_000);
    expect(box.view.phase).toBe("recording");
    await vi.advanceTimersByTimeAsync(1000);
    expect(box.view.phase).toBe("idle");
    expect(off).toHaveBeenCalledOnce();
  });

  it("cancelar e sumir desligam o microfone e encerram a transcrição", async () => {
    for (const how of ["cancel", "dispose"] as const) {
      const { recorder, box, off, speak, begin } = setup();
      await begin();
      speak();
      await vi.advanceTimersByTimeAsync(2000);
      recorder[how]();
      expect(off).toHaveBeenCalledOnce();
      expect(box.asked).toContain("voice.cancel");
      // Given back on cancel; left as it is when the box is gone.
      expect(box.text).toBe(how === "cancel" ? "antes" : "antes dito");
    }
  });

  it("uma transcrição que falha desliga o microfone e diz o motivo", async () => {
    const { box, off, speak, begin, fail } = setup();
    await begin();
    fail("a transcrição falhou");
    speak();
    await vi.advanceTimersByTimeAsync(2000);
    expect(off).toHaveBeenCalledOnce();
    expect(box.view).toMatchObject({ phase: "idle", error: "a transcrição falhou" });
    expect(box.text).toBe("antes");
  });

  it("depois de sumir, nem a resposta atrasada escreve nem o relógio anda", async () => {
    const { recorder, box, speak, begin, hold } = setup();
    await begin();
    const answer = hold();
    speak();
    await vi.advanceTimersByTimeAsync(2000);
    recorder.dispose();
    answer.resolve({ text: "tarde" });
    await vi.advanceTimersByTimeAsync(5000);
    expect(box.text).toBe("antes");
    expect(box.view.seconds).toBe(2);
    expect(vi.getTimerCount()).toBe(0);
  });
});
