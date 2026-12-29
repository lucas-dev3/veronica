import { describe, expect, it, vi } from "vitest";
import { compose, Dictation, record, refusal, wav } from "./voice";

const block = (level: number) => new Float32Array(1600).fill(level);
const speech = (d: Dictation, seconds: number) => Array.from({ length: seconds * 10 }, () => d.feed(block(0.2)));
const silence = (d: Dictation, tenths: number) => Array.from({ length: tenths }, () => d.feed(block(0)));
const samples = (data: string) => (atob(data).length - 44) / 2;
const settle = () => new Promise((r) => setTimeout(r));

/** An engine that answers when told to. */
function engine() {
  const asked: { seconds: number; answer: (text: string) => void; fail: (e: Error) => void }[] = [];
  const transcribe = (data: string) => new Promise<string>((answer, fail) => asked.push({ seconds: samples(data) / 16000, answer, fail }));
  return { asked, transcribe };
}

function start(typed = "") {
  const { asked, transcribe } = engine();
  const box = { text: typed, error: "" };
  const d = new Dictation(typed, transcribe, (t) => (box.text = t), (e) => (box.error = e.message));
  return { d, asked, box };
}

describe("voz", () => {
  it("gera um WAV de 16 kHz, mono, 16 bits", () => {
    const bytes = Uint8Array.from(atob(wav(new Float32Array([0, 1, -1]))), (c) => c.charCodeAt(0));
    const view = new DataView(bytes.buffer);
    expect(String.fromCharCode(...bytes.slice(0, 4), ...bytes.slice(8, 12))).toBe("RIFFWAVE");
    expect([view.getUint16(22, true), view.getUint32(24, true), view.getUint16(34, true), view.getUint32(40, true)]).toEqual([1, 16000, 16, 6]);
    expect([view.getInt16(44, true), view.getInt16(46, true), view.getInt16(48, true)]).toEqual([0, 32767, -32767]);
  });

  it("junta o digitado e o que foi dito, na ordem", () => {
    expect(compose("Por favor,", ["liste", "", "os arquivos"])).toBe("Por favor, liste os arquivos");
    expect(compose("linha\n", ["oi"])).toBe("linha\noi");
    expect(compose("", ["oi"])).toBe("oi");
    expect(compose("digitado", [""])).toBe("digitado");
  });

  it("só reenvia o trecho aberto quando há fala nova, e nunca um curto demais", async () => {
    const { d, asked } = start();
    speech(d, 1);
    d.tick();
    expect(asked.length).toBe(0);
    speech(d, 1);
    d.tick();
    asked[0].answer("liste");
    await settle();
    speech(d, 0.3);
    d.tick();
    expect(asked.length).toBe(1);
    speech(d, 0.1);
    d.tick();
    expect(asked[1].seconds).toBeCloseTo(2.4);
  });

  it("um trecho de 8 segundos fecha na primeira respiração", () => {
    const { d, asked } = start();
    speech(d, 7);
    silence(d, 3);
    speech(d, 1);
    expect(asked.length).toBe(0);
    silence(d, 3);
    expect(asked.map((a) => a.seconds)).toEqual([8.6]);
  });

  it("reescreve o trecho aberto, com um pedido por vez", async () => {
    const { d, asked, box } = start("Oi.");
    speech(d, 2);
    d.tick();
    speech(d, 2);
    d.tick();
    expect(asked.length).toBe(1);
    asked[0].answer("liste");
    await settle();
    expect(box.text).toBe("Oi. liste");
    d.tick();
    expect(asked[1].seconds).toBe(4);
    asked[1].answer("liste os arquivos");
    await settle();
    expect(box.text).toBe("Oi. liste os arquivos");
  });

  it("fecha o trecho na pausa de 700 ms e não o reescreve mais", async () => {
    const { d, asked, box } = start();
    speech(d, 1);
    silence(d, 6);
    expect(asked.length).toBe(0);
    silence(d, 1);
    expect(asked.length).toBe(1);
    expect(asked[0].seconds).toBe(1.7);
    speech(d, 2);
    d.tick();
    asked[0].answer("primeiro.");
    await settle();
    d.tick();
    asked[1].answer("segundo");
    await settle();
    expect(box.text).toBe("primeiro. segundo");
  });

  it("fecha o trecho que chega a 25 segundos", () => {
    const { d, asked } = start();
    speech(d, 26);
    expect(asked.map((a) => a.seconds)).toEqual([25]);
  });

  it("não manda silêncio e não diz ter ouvido", async () => {
    const { d, asked, box } = start("antes");
    silence(d, 100);
    d.tick();
    await d.stop();
    expect(asked.length).toBe(0);
    expect(d.heard).toBe(false);
    expect(box.text).toBe("antes");
  });

  it("ao parar transcreve o que falta", async () => {
    const { d, asked, box } = start();
    speech(d, 1);
    const stopped = d.stop();
    asked[0].answer("fim");
    await stopped;
    expect(box.text).toBe("fim");
    expect(d.heard).toBe(true);
    speech(d, 30);
    expect(asked.length).toBe(1);
  });

  it("cancelar devolve a caixa como estava e ignora o que chegar depois", async () => {
    const { d, asked, box } = start("antes");
    speech(d, 2);
    d.tick();
    asked[0].answer("dito");
    await settle();
    speech(d, 1);
    d.tick();
    d.cancel();
    asked[1].answer("tarde");
    await settle();
    expect(box.text).toBe("antes");
  });

  it("uma falha mantém o texto que chegou e encerra", async () => {
    const { d, asked, box } = start();
    speech(d, 1);
    silence(d, 7);
    asked[0].answer("primeiro");
    await settle();
    speech(d, 1);
    silence(d, 7);
    asked[1].fail(new Error("o motor parou"));
    await settle();
    expect(box).toEqual({ text: "primeiro", error: "o motor parou" });
    speech(d, 30);
    expect(asked.length).toBe(2);
  });

  it("diz se o microfone foi negado ou não existe", () => {
    expect(refusal({ name: "NotAllowedError" })).toContain("negado");
    expect(refusal({ name: "NotFoundError" })).toContain("Nenhum microfone");
  });
});

describe("o microfone", () => {
  it("é desligado pelo que record devolve", async () => {
    const stop = vi.fn();
    const close = vi.fn(async () => {});
    vi.stubGlobal("navigator", { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop }] }) } });
    vi.stubGlobal("AudioContext", class {
      audioWorklet = { addModule: async () => {} };
      createMediaStreamSource = () => ({ connect: () => {} });
      close = close;
    });
    vi.stubGlobal("AudioWorkletNode", class { port = {}; });
    (await record(() => {}))();
    expect(stop).toHaveBeenCalledOnce();
    expect(close).toHaveBeenCalledOnce();
    vi.unstubAllGlobals();
  });
});

describe("a ordem dos pedidos", () => {
  it("manda o trecho fechado antes do parcial", async () => {
    const { d, asked } = start();
    speech(d, 2);
    d.tick();
    silence(d, 7);
    speech(d, 2);
    d.tick();
    asked[0].answer("um");
    await settle();
    expect(asked[1].seconds).toBe(2.7);
  });

  it("depois de sumir a caixa nada mais é escrito nem pedido", async () => {
    const { d, asked, box } = start("antes");
    speech(d, 2);
    d.tick();
    d.drop();
    asked[0].answer("tarde");
    await settle();
    speech(d, 30);
    expect(box.text).toBe("antes");
    expect(asked.length).toBe(1);
  });
});
