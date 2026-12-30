import { describe, expect, it, vi } from "vitest";
import { Calling, END, goodbye, type Player, type View } from "./calling";
import { RATE } from "./voice";

const block = (level: number) => new Float32Array(RATE / 10).fill(level);
const settle = () => new Promise((r) => setTimeout(r));

function setup() {
  const asked: [string, any][] = [];
  const played: string[] = [];
  let busy = false;
  const player: Player = {
    ring: () => {},
    hangup: () => {},
    play: (data) => ((busy = true), void played.push(data)),
    stop: () => (busy = false),
    get busy() {
      return busy;
    },
    onidle: () => {},
    close: () => {},
  };
  const idle = () => ((busy = false), player.onidle());
  const call = vi.fn(async (method: string, params?: any) => {
    asked.push([method, params]);
    if (method === "call.prepare") return { ok: true };
    if (method === "call.hear") return { text: said };
    if (method === "call.hush") return { turn: 1 };
    return undefined;
  });
  let said = "olha a pasta";
  let feed = (_: Float32Array) => {};
  const off = vi.fn();
  const views: View[] = [];
  const calling = new Calling("esp/ana", call as never, player, (v) => views.push(v), () => true, async (b) => ((feed = b), off));
  const blocks = (seconds: number, level: number) => {
    for (let i = 0; i < seconds * 10; i++) feed(block(level));
  };
  const methods = () => asked.map((a) => a[0]);
  return { calling, asked, methods, played, idle, blocks, off, say: (t: string) => (said = t) };
}

async function answered() {
  const s = setup();
  await s.calling.start();
  s.calling.hear({ path: "esp/ana", audio: "alo", turn: 0 });
  s.idle();
  return s;
}

describe("ligação", () => {
  it("chama até o agente atender e então escuta", async () => {
    const s = setup();
    await s.calling.start();
    expect(s.calling.view.phase).toBe("ringing");
    expect(s.methods()).toEqual(["call.prepare", "call.start"]);
    s.calling.hear({ path: "esp/ana", audio: "alo", turn: 0 });
    expect(s.calling.view.phase).toBe("speaking");
    s.idle();
    expect(s.calling.view.phase).toBe("listening");
  });

  it("envia sozinha o que foi dito quando vem o silêncio", async () => {
    const s = await answered();
    s.blocks(1, 0.2);
    s.blocks(END / RATE - 0.2, 0);
    await settle();
    expect(s.methods()).not.toContain("call.say");
    s.blocks(0.3, 0);
    await settle();
    expect(s.asked.find((a) => a[0] === "call.say")?.[1]).toEqual({ path: "esp/ana", text: "olha a pasta" });
    expect(s.calling.view.phase).toBe("thinking");
  });

  it("avisa que está olhando quando o agente demora, uma vez", async () => {
    const s = await answered();
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    s.blocks(8, 0);
    expect(s.asked.filter((a) => a[0] === "call.cue").map((a) => a[1].cue)).toEqual(["wait"]);
  });

  it("falar por cima cala a voz e o que era antigo não toca", async () => {
    const s = await answered();
    s.calling.hear({ path: "esp/ana", audio: "um", turn: 0 });
    s.blocks(0.5, 0.2);
    expect(s.methods()).toContain("call.hush");
    expect(s.calling.view.phase).toBe("listening");
    await settle();
    s.calling.hear({ path: "esp/ana", audio: "velho", turn: 0 });
    expect(s.played).toEqual(["alo", "um"]);
  });

  it("um som baixo sobre a voz não corta", async () => {
    const s = await answered();
    s.calling.hear({ path: "esp/ana", audio: "um", turn: 0 });
    s.blocks(2, 0.02);
    expect(s.methods()).not.toContain("call.hush");
  });

  it("com pergunta na tela nada do que é dito é enviado", async () => {
    const s = await answered();
    s.calling.hear({ path: "esp/ana", waiting: true });
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    expect(s.methods()).not.toContain("call.say");
    expect(s.calling.view.phase).toBe("waiting");
  });

  it("respondida ou dispensada a pergunta, a ligação segue", async () => {
    const s = await answered();
    s.calling.hear({ path: "esp/ana", waiting: true });
    s.calling.hear({ path: "esp/ana", waiting: false, working: true });
    expect(s.calling.view.phase).toBe("thinking");
    s.calling.hear({ path: "esp/ana", waiting: true });
    s.calling.hear({ path: "esp/ana", waiting: false, working: false });
    expect(s.calling.view.phase).toBe("listening");
  });

  it("mudo não ouve", async () => {
    const s = await answered();
    s.calling.mute(true);
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    expect(s.methods()).not.toContain("call.hear");
  });

  it("pedir para desligar encerra depois da despedida", async () => {
    const s = await answered();
    s.say("Tchau!");
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    expect(s.methods()).not.toContain("call.say");
    s.calling.hear({ path: "esp/ana", audio: "ate mais", turn: 0 });
    s.idle();
    expect(s.calling.view.phase).toBe("ended");
    expect(s.off).toHaveBeenCalled();
    expect(s.methods()).toContain("call.end");
  });

  it("falha da voz deixa a resposta em texto e a ligação de pé", async () => {
    const s = setup();
    await s.calling.start();
    s.calling.hear({ path: "esp/ana", error: "o crédito da ElevenLabs acabou" });
    expect(s.calling.view).toMatchObject({ phase: "listening", error: "o crédito da ElevenLabs acabou. A resposta segue em texto." });
  });

  it("só frases de despedida desligam", () => {
    expect(["tchau", "Pode desligar.", "encerra a ligação"].every(goodbye)).toBe(true);
    expect(["desliga o servidor", "até mais tarde eu vejo"].some(goodbye)).toBe(false);
  });
});
