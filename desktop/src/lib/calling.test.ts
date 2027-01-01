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
    // Already on the way, before the engine answers the cut.
    s.calling.hear({ path: "esp/ana", audio: "no caminho", turn: 0 });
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

  it("o que se dizia quando a tela passou a esperar é descartado", async () => {
    const s = await answered();
    s.blocks(1, 0.2);
    s.calling.hear({ path: "esp/ana", waiting: true });
    s.calling.hear({ path: "esp/ana", waiting: false, working: false });
    s.blocks(2, 0);
    await settle();
    expect(s.methods()).not.toContain("call.hear");
    expect(s.methods()).not.toContain("call.say");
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

  it("sem resposta da ligação por vir, o estado não volta a pensando", async () => {
    const s = await answered();
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    // Something written asked for permission, and nothing of the call follows.
    s.calling.hear({ path: "esp/ana", waiting: true });
    s.calling.hear({ path: "esp/ana", waiting: false, working: false });
    s.calling.hear({ path: "esp/ana", audio: "um", turn: 0 });
    s.idle();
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

  it("sem internet em duas conferências seguidas, encerra com o aviso", async () => {
    const s = await answered();
    s.calling.reached(false);
    // One that fails alone, and one that answers, start the count again.
    s.calling.reached(true);
    s.calling.reached(false);
    expect(s.calling.view.phase).toBe("listening");
    s.calling.reached(false);
    expect(s.calling.view).toMatchObject({ phase: "ended", error: "A internet caiu; a ligação foi encerrada." });
    expect(s.methods()).toContain("call.end");
  });

  it("só frases de despedida desligam", () => {
    expect(["tchau", "Pode desligar.", "encerra a ligação"].every(goodbye)).toBe(true);
    expect(["desliga o servidor", "até mais tarde eu vejo"].some(goodbye)).toBe(false);
  });
});

/** A group called "produto", whose audios only begin when the player says so. */
async function grouped(refused = "") {
  const asked: [string, any][] = [];
  const starts: (() => void)[] = [];
  let busy = false;
  const player: Player = {
    ring: () => {},
    hangup: () => {},
    play: (_, started) => ((busy = true), void starts.push(started!)),
    stop: () => ((busy = false), void (starts.length = 0)),
    get busy() {
      return busy;
    },
    onidle: () => {},
    close: () => {},
  };
  const call = vi.fn(async (method: string, params?: any) => {
    asked.push([method, params]);
    if (method === "call.prepare") return { ok: true };
    if (method === "call.hear") return { text: "como está o lançamento" };
    if (method === "call.hush") return { turn: 1 };
    if (method === "call.start" && refused) throw new Error(refused);
    return undefined;
  });
  let feed = (_: Float32Array) => {};
  const calling = new Calling({ room: "produto" }, call as never, player, () => {}, () => true, async (b) => ((feed = b), () => {}));
  await calling.start();
  const heard = (m: object) => calling.hear({ room: "produto", ...m });
  const blocks = (seconds: number, level: number) => {
    for (let i = 0; i < seconds * 10; i++) feed(block(level));
  };
  const start = () => starts.shift()!();
  const idle = () => ((busy = false), player.onidle());
  return { calling, asked, heard, blocks, start, idle, methods: () => asked.map((a) => a[0]) };
}

describe("ligação de grupo", () => {
  it("chama e fala pelo grupo, e só ouve o que é dele", async () => {
    const s = await grouped();
    expect(s.asked.at(-1)).toEqual(["call.start", { room: "produto" }]);
    s.calling.hear({ room: "outro", audio: "x", turn: 0 });
    s.calling.hear({ path: "produto", audio: "x", turn: 0 });
    expect(s.calling.view.phase).toBe("ringing");
    s.heard({ audio: "oi", turn: 0, who: "produto/lia" });
    s.start();
    s.idle();
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    expect(s.asked.find((a) => a[0] === "call.say")?.[1]).toEqual({ room: "produto", text: "como está o lançamento" });
  });

  it("quem fala é o dono do áudio que está tocando, não o do último que chegou", async () => {
    const s = await grouped();
    s.heard({ audio: "um", turn: 0, who: "lia" });
    s.heard({ audio: "dois", turn: 0, who: "rui" });
    s.start();
    expect(s.calling.view.who).toBe("lia");
    s.start();
    expect(s.calling.view.who).toBe("rui");
    s.idle();
    expect(s.calling.view.who).toBe("");
  });

  it("guarda o estado de cada membro até o fim da resposta", async () => {
    const s = await grouped();
    s.heard({ who: "lia", working: true });
    s.heard({ who: "rui", working: true });
    expect(s.calling.view.members).toEqual({ lia: "working", rui: "working" });
    s.heard({ who: "lia", working: false });
    expect(s.calling.view.members).toEqual({ rui: "working" });
    s.heard({ done: true });
    expect(s.calling.view.members).toEqual({});
  });

  it("um membro que espera você na tela pausa o microfone e é dito qual", async () => {
    const s = await grouped();
    s.heard({ audio: "oi", turn: 0, who: "lia" });
    s.idle();
    s.heard({ waiting: true, working: true, who: "rui" });
    expect(s.calling.view).toMatchObject({ phase: "waiting", members: { rui: "waiting" } });
    s.blocks(1, 0.2);
    s.blocks(2, 0);
    await settle();
    expect(s.methods()).not.toContain("call.hear");
    s.heard({ waiting: false, working: true, who: "rui" });
    expect(s.calling.view).toMatchObject({ phase: "thinking", members: { rui: "working" } });
  });

  it("interromper cala quem fala e limpa a fila", async () => {
    const s = await grouped();
    s.heard({ who: "rui", working: true });
    s.heard({ audio: "um", turn: 0, who: "lia" });
    s.heard({ audio: "dois", turn: 0, who: "rui" });
    s.start();
    s.calling.cut();
    expect(s.methods()).toContain("call.hush");
    expect(s.calling.view).toMatchObject({ phase: "listening", who: "", members: {} });
    await settle();
    s.heard({ audio: "velho", turn: 0, who: "rui" });
    expect(s.calling.view.phase).toBe("listening");
  });

  it("um membro que falha mostra o motivo e a ligação segue", async () => {
    const s = await grouped();
    s.heard({ audio: "oi", turn: 0, who: "lia" });
    s.heard({ who: "rui", notice: "rui: sem limite de uso" });
    expect(s.calling.view).toMatchObject({ phase: "speaking", notice: "rui: sem limite de uso", error: "" });
  });

  it("grupo apagado encerra com o motivo, sem encerrar outra ligação", async () => {
    const s = await grouped();
    s.heard({ ended: "o grupo foi apagado" });
    expect(s.calling.view).toMatchObject({ phase: "ended", error: "O grupo foi apagado." });
    expect(s.methods()).not.toContain("call.end");
  });

  it("recusada por já haver outra ligação, não a derruba", async () => {
    const s = await grouped("já há uma ligação aberta");
    expect(s.calling.view).toMatchObject({ phase: "ended", error: "já há uma ligação aberta" });
    expect(s.methods()).not.toContain("call.end");
  });

  it("recusada por outro motivo, encerra o que houver", async () => {
    const s = await grouped("grupo desconhecido");
    expect(s.methods()).toContain("call.end");
  });
});
