// One recording, from the button to the last word. Apart from the component so
// that what happens between one wait and the next can be tested: the box may be
// gone, or the recording given up, by the time an answer comes.
import { Dictation, loudness, record, refusal } from "./voice";

export const LONGEST = 5 * 60;

export type Phase = "idle" | "starting" | "recording" | "finishing";

export interface View {
  phase: Phase;
  seconds: number;
  error: string;
}

export interface Box {
  call<T = unknown>(method: string, params?: object): Promise<T>;
  typed(): string;
  write(text: string): void;
  /** No model to hear with: the settings are opened. */
  setup(): void;
  changed(view: View): void;
  /** How loud it is now, some 20 times a second. */
  level(loud: number): void;
}

export class Recorder {
  private view: View = { phase: "idle", seconds: 0, error: "" };
  private dictation?: Dictation;
  private off?: () => void;
  private timers: ReturnType<typeof setInterval>[] = [];
  /** Moves on at each end: what waited from before gives up. */
  private turn = 0;

  constructor(
    private box: Box,
    private open: typeof record = record,
  ) {}

  private set(changes: Partial<View>) {
    this.view = { ...this.view, ...changes };
    this.box.changed(this.view);
  }

  private mute() {
    this.timers.forEach(clearInterval);
    this.timers = [];
    this.off?.();
    this.off = undefined;
  }

  private end(error = this.view.error) {
    this.turn++;
    this.mute();
    this.dictation = undefined;
    this.set({ phase: "idle", error });
  }

  private giveUp() {
    void this.box.call("voice.cancel", { what: "transcribe" }).catch(() => {});
  }

  async start() {
    if (this.view.phase !== "idle") return;
    const turn = ++this.turn;
    this.set({ phase: "starting", seconds: 0, error: "" });
    try {
      const { models } = await this.box.call<{ models: { downloaded: boolean }[] }>("voice.prepare");
      if (turn !== this.turn) return;
      if (!models.some((m) => m.downloaded)) {
        this.box.setup();
        return this.end();
      }
    } catch (e) {
      if (turn === this.turn) this.end((e as Error).message);
      return;
    }
    const mine = new Dictation(
      this.box.typed(),
      async (data) => (await this.box.call<{ text: string }>("voice.transcribe", { data })).text,
      (text) => this.box.write(text),
      (e) => this.end(e.message),
    );
    this.dictation = mine;
    let off: () => void;
    try {
      off = await this.open((block) => {
        mine.feed(block);
        if (mine === this.dictation) this.box.level(loudness(block));
      });
    } catch (e) {
      if (turn === this.turn) this.end(refusal(e));
      return;
    }
    // Given up while the system asked for the microphone.
    if (turn !== this.turn) return off();
    this.off = off;
    this.set({ phase: "recording" });
    this.timers = [
      setInterval(() => {
        this.set({ seconds: this.view.seconds + 1 });
        if (this.view.seconds >= LONGEST) void this.stop();
      }, 1000),
      setInterval(() => mine.tick(), 200),
    ];
  }

  async stop() {
    const mine = this.dictation;
    if (!mine || this.view.phase !== "recording") return;
    const turn = this.turn;
    this.mute();
    this.set({ phase: "finishing" });
    await mine.stop();
    if (turn !== this.turn) return;
    this.end(mine.heard || this.view.error ? this.view.error : "Não ouvi nada no áudio.");
  }

  /** Gives the box back as it was. */
  cancel() {
    if (this.view.phase === "idle") return;
    this.dictation?.cancel();
    if (this.dictation) this.giveUp();
    this.end();
  }

  /** The box is gone: nothing more is written in it. */
  dispose() {
    if (this.view.phase === "idle") return;
    this.dictation?.drop();
    if (this.dictation) this.giveUp();
    this.end();
  }
}
