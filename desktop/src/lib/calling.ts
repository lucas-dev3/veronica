// A call with an agent, apart from the screen: whose turn it is, when what is
// said has ended, what is played and what speaking over it does. Time is
// counted by the sound of the microphone, that keeps coming.
import { Dictation, loudness, RATE, record, refusal } from "./voice";

export type Phase = "ringing" | "listening" | "thinking" | "speaking" | "waiting" | "ended";

export interface View {
  phase: Phase;
  seconds: number;
  muted: boolean;
  error: string;
  /** How loud each side is now, for the waves. */
  level: number;
}

/** What plays in the call, one after the other. */
export interface Player {
  ring(): void;
  hangup(): void;
  play(data: string): void;
  stop(): void;
  readonly busy: boolean;
  onidle: () => void;
  close(): void;
}

/** What the engine tells of the call. */
export interface Heard {
  path: string;
  audio?: string;
  turn?: number;
  done?: boolean;
  waiting?: boolean;
  working?: boolean;
  error?: string;
}

type Call = <T = unknown>(method: string, params?: object) => Promise<T>;

/** Louder than this is speech; over the voice of the app it takes more. */
const LOUD = 0.012;
const OVER = 0.04;
const SPOKE = 0.2 * RATE;
/** The silence that ends what was said. */
export const END = 1.2 * RATE;
/** How long over the voice is taken as cutting it. */
const CUT = 0.25 * RATE;
/** Kept of what was said over the voice, so its start is not lost. */
const KEPT = 0.8 * RATE;
/** Silence of the agent after which it says it is looking. */
const WAIT = 2.5 * RATE;

export function goodbye(text: string): boolean {
  return /^\s*(pode\s+)?(desligar?|(desliga|desligar|encerra|encerrar) a ligação|tchau(,?\s*tchau)?|até (mais|logo))[\s.!]*$/i.test(text);
}

export class Calling {
  view: View = { phase: "ringing", seconds: 0, muted: false, error: "", level: 0 };
  private off?: () => void;
  /** What is being said, and the words of it so far. */
  private dictation?: { d: Dictation; said: { text: string } };
  private samples = 0;
  private spoke = 0;
  private quiet = 0;
  private over = 0;
  private kept: Float32Array[] = [];
  /** Audio of an older turn was cut, and is not played. */
  private turn = 0;
  private answering = false;
  private waitedFor = 0;
  private cued = false;
  private leaving = false;
  /** The voice failed: nothing more will be heard. */
  private voiceless = false;
  private onScreen = false;
  /** One transcription at a time, as the engine takes it. */
  private line: Promise<unknown> = Promise.resolve();

  constructor(
    private path: string,
    private call: Call,
    private player: Player,
    private changed: (view: View) => void,
    private interrupts: () => boolean = () => true,
    private open: typeof record = record,
  ) {
    player.onidle = () => this.idle();
  }

  private set(changes: Partial<View>) {
    this.view = { ...this.view, ...changes };
    this.changed(this.view);
  }

  get ended() {
    return this.view.phase === "ended";
  }

  async start() {
    this.player.ring();
    this.changed(this.view);
    try {
      // The model is loaded while it rings.
      const { ok } = await this.call<{ ok: boolean }>("call.prepare");
      if (!ok) return this.end("Baixe um modelo de voz em Configurações, Voz.");
      if (this.ended) return;
      const off = await this.open((block) => this.block(block)).catch((e) => {
        throw new Error(refusal(e));
      });
      if (this.ended) return off();
      this.off = off;
      await this.call("call.start", { path: this.path });
    } catch (e) {
      this.end((e as Error).message);
    }
  }

  hear(m: Heard) {
    if (this.ended || m.path !== this.path) return;
    if (m.audio !== undefined && (m.turn ?? 0) >= this.turn) {
      // No "let me see" in the middle of an answer.
      if (this.answering) this.cued = true;
      this.player.play(m.audio);
      this.set({ phase: this.onScreen ? "waiting" : "speaking" });
    }
    if (m.done) {
      this.answering = false;
      if (!this.player.busy) this.idle();
    }
    if (m.waiting !== undefined) {
      this.onScreen = m.waiting;
      if (m.waiting) {
        this.forget();
        void this.cue("screen");
        this.set({ phase: "waiting" });
      } else if (m.working) {
        this.answering = true;
        this.think();
      } else {
        this.set({ phase: "listening" });
      }
    }
    if (m.error) {
      this.voiceless = true;
      if (this.leaving) return this.end();
      this.set({ error: `${m.error}. A resposta segue em texto.` });
      if (this.view.phase === "ringing") this.set({ phase: "listening" });
      if (!this.player.busy) this.idle();
    }
  }

  private think() {
    this.waitedFor = 0;
    this.cued = false;
    this.set({ phase: "thinking" });
  }

  private idle() {
    // The ringing goes on until the agent answers.
    if (this.ended || this.view.phase === "ringing") return;
    if (this.leaving) return this.end();
    if (this.onScreen) return this.set({ phase: "waiting" });
    if (this.answering) this.set({ phase: "thinking" });
    else this.set({ phase: "listening" });
  }

  private async cue(cue: string) {
    await this.call("call.cue", { cue }).catch(() => {});
  }

  private forget() {
    this.dictation?.d.drop();
    this.dictation = undefined;
    this.spoke = this.quiet = this.over = 0;
    this.kept = [];
  }

  block(block: Float32Array) {
    if (this.ended) return;
    const before = Math.floor(this.samples / RATE);
    this.samples += block.length;
    const seconds = Math.floor(this.samples / RATE);
    if (seconds !== before && this.view.phase !== "ringing") this.set({ seconds: this.view.seconds + 1 });
    const loud = loudness(block);
    if (this.view.muted || this.onScreen || this.leaving) return;
    if (this.player.busy) return this.overVoice(block, loud);
    if (this.view.phase === "ringing") return;
    this.set({ level: loud });
    if (this.view.phase === "thinking" && !this.cued && (this.waitedFor += block.length) >= WAIT) {
      this.cued = true;
      void this.cue("wait");
    }
    this.feed(block, loud > LOUD);
  }

  private overVoice(block: Float32Array, loud: number) {
    if (!this.interrupts() || this.view.phase !== "speaking") return;
    this.kept.push(block);
    while (this.kept.reduce((n, b) => n + b.length, 0) > KEPT) this.kept.shift();
    this.over = loud > OVER ? this.over + block.length : 0;
    if (this.over < CUT) return;
    const said = this.kept;
    this.cut();
    for (const b of said) this.feed(b, loudness(b) > LOUD);
  }

  /** Stops what is being said, and listens. */
  cut() {
    if (this.view.phase !== "speaking") return;
    this.answering = false;
    this.over = 0;
    this.kept = [];
    // Until the engine says from which turn it counts, nothing old plays.
    this.turn = Number.MAX_SAFE_INTEGER;
    this.player.stop();
    this.set({ phase: "listening" });
    this.call<{ turn: number } | null>("call.hush").then(
      (said) => (this.turn = said?.turn ?? 0),
      () => (this.turn = 0),
    );
  }

  private feed(block: Float32Array, loud: boolean) {
    this.dictation ??= this.listen();
    this.dictation.d.feed(block);
    if (loud) {
      this.spoke += block.length;
      this.quiet = 0;
    } else {
      this.quiet += block.length;
    }
    if (this.spoke >= SPOKE && this.quiet >= END) void this.send();
    // A noise too short to be words.
    else if (this.quiet >= END) this.spoke = 0;
  }

  private listen() {
    const said = { text: "" };
    const d = new Dictation(
      "",
      (data) => {
        const asked = this.line.then(async () => (await this.call<{ text: string }>("call.hear", { data })).text);
        this.line = asked.catch(() => {});
        return asked;
      },
      (text) => (said.text = text),
      (e) => this.set({ error: e.message }),
    );
    return { d, said };
  }

  private async send() {
    const mine = this.dictation!;
    this.dictation = undefined;
    this.spoke = this.quiet = 0;
    await mine.d.stop();
    const { text } = mine.said;
    if (this.ended || this.onScreen || !text) return;
    if (goodbye(text)) {
      if (this.voiceless) return this.end();
      this.leaving = true;
      return void this.cue("bye");
    }
    this.answering = true;
    this.think();
    try {
      await this.call("call.say", { path: this.path, text });
    } catch (e) {
      this.answering = false;
      this.set({ phase: this.onScreen ? "waiting" : "listening", error: (e as Error).message });
    }
  }

  mute(muted: boolean) {
    if (muted) this.forget();
    this.set({ muted, level: 0 });
  }

  end(error = "") {
    if (this.ended) return;
    this.forget();
    this.off?.();
    this.off = undefined;
    this.player.stop();
    this.player.hangup();
    void this.call("call.end").catch(() => {});
    this.set({ phase: "ended", error, level: 0 });
  }
}
