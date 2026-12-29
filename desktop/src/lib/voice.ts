// Speech into the box: the sound is cut into pieces at the pauses, each piece
// goes to the engine as a WAV, and what comes back is written after what was
// already typed. The open piece is sent again as it grows.

export const RATE = 16000;
const PAUSE = 0.7 * RATE;
const LONGEST = 25 * RATE;
/** A piece this long ends at any breath: the longer, the later its text comes. */
const LONG = 8 * RATE;
const BREATH = 0.3 * RATE;
/** Less than this is taken for words that were not said. */
const SHORTEST = 1.5 * RATE;
/** What has to be new in the open piece for it to be sent again. */
const NEWS = 0.4 * RATE;
/** Kept from before the first sound, so the first syllable is not cut. */
const BEFORE = 0.5 * RATE;
/** Louder than this is speech (root mean square of a block). */
const LOUD = 0.012;

/** How loud a block is (root mean square). */
export function loudness(block: Float32Array): number {
  return Math.sqrt(block.reduce((sum, s) => sum + s * s, 0) / (block.length || 1));
}

/** 16 kHz mono, 16 bits, as the engine takes it, in base64. */
export function wav(samples: Float32Array): string {
  const bytes = new Uint8Array(44 + samples.length * 2);
  const view = new DataView(bytes.buffer);
  const tag = (at: number, text: string) => [...text].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)));
  tag(0, "RIFF");
  view.setUint32(4, 36 + samples.length * 2, true);
  tag(8, "WAVE");
  tag(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true); // PCM
  view.setUint16(22, 1, true); // one channel
  view.setUint32(24, RATE, true);
  view.setUint32(28, RATE * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  tag(36, "data");
  view.setUint32(40, samples.length * 2, true);
  samples.forEach((s, i) => view.setInt16(44 + i * 2, Math.max(-1, Math.min(1, s)) * 0x7fff, true));
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(binary);
}

/** What was typed, then what was said, in the order it was said. */
export function compose(typed: string, said: string[]): string {
  const speech = said.filter(Boolean).join(" ");
  if (!speech) return typed;
  return !typed || /\s$/.test(typed) ? typed + speech : `${typed} ${speech}`;
}

interface Piece {
  text: string;
  /** The whole of a closed piece, until it is transcribed. */
  audio?: Float32Array;
}

/** One recording, from the first block of sound to its last word. */
export class Dictation {
  private pieces: Piece[] = [];
  private blocks: Float32Array[] = [];
  private length = 0;
  private quiet = 0;
  /** The piece being spoken; none while there is only silence. */
  private open?: Piece;
  private partial = false;
  /** How much of the open piece was sent last. */
  private sent = 0;
  private busy?: Promise<void>;
  private over = false;

  constructor(
    private typed: string,
    private transcribe: (data: string) => Promise<string>,
    private show: (text: string) => void,
    private failed: (error: Error) => void,
  ) {}

  /** True when something said became text. */
  get heard() {
    return this.pieces.some((p) => p.text);
  }

  feed(block: Float32Array) {
    if (this.over) return;
    const loud = loudness(block) > LOUD;
    this.blocks.push(block);
    this.length += block.length;
    this.quiet = loud ? 0 : this.quiet + block.length;
    if (loud && !this.open) this.pieces.push((this.open = { text: "" }));
    if (!this.open) {
      while (this.length - this.blocks[0].length >= BEFORE) this.length -= this.blocks.shift()!.length;
    } else if (this.quiet >= (this.length >= LONG ? BREATH : PAUSE) || this.length >= LONGEST) {
      this.close();
    }
  }

  private audio() {
    const all = new Float32Array(this.length);
    let at = 0;
    for (const b of this.blocks) {
      all.set(b, at);
      at += b.length;
    }
    return all;
  }

  private close() {
    if (!this.open) return;
    this.open.audio = this.audio();
    this.open = undefined;
    this.blocks = [];
    this.length = 0;
    this.sent = 0;
    this.pump();
  }

  /** Asks for the open piece as it is now; skipped while another is on its way. */
  tick() {
    if (this.busy || !this.open || this.length < SHORTEST || this.length - this.sent < NEWS) return;
    this.sent = this.length;
    this.partial = true;
    this.pump();
  }

  private pump() {
    this.busy ??= this.run().finally(() => (this.busy = undefined));
  }

  /** One request at a time; the closed pieces go first. */
  private async run() {
    while (!this.over) {
      const closed = this.pieces.find((p) => p.audio);
      const piece = closed ?? (this.partial ? this.open : undefined);
      this.partial = false;
      if (!piece) return;
      const audio = closed ? closed.audio! : this.audio();
      try {
        const text = await this.transcribe(wav(audio));
        if (this.over) return;
        piece.text = text;
        if (closed) closed.audio = undefined;
        this.show(compose(this.typed, this.pieces.map((p) => p.text)));
      } catch (e) {
        if (this.over) return;
        this.over = true;
        this.failed(e as Error);
      }
    }
  }

  /** Transcribes what is left and ends. */
  async stop() {
    this.close();
    this.pump();
    while (this.busy) await this.busy;
    this.over = true;
  }

  /** Gives the box back as it was. */
  cancel() {
    if (this.over) return;
    this.over = true;
    this.show(this.typed);
  }

  /** Ends without touching the box: it is gone, or keeps what it has. */
  drop() {
    this.over = true;
  }
}

/** Why the microphone could not be opened. */
export function refusal(error: unknown): string {
  const name = (error as Error)?.name;
  if (name === "NotAllowedError" || name === "SecurityError") return "O microfone foi negado. Libere o acesso nas configurações do Windows.";
  if (name === "NotFoundError" || name === "OverconstrainedError") return "Nenhum microfone foi encontrado.";
  return `Não deu para abrir o microfone: ${(error as Error)?.message ?? error}`;
}

/** Opens the microphone and hands over its sound; the answer turns it off. */
export async function record(block: (samples: Float32Array) => void): Promise<() => void> {
  const stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1 } });
  let context: AudioContext | undefined;
  const off = () => {
    stream.getTracks().forEach((t) => t.stop());
    void context?.close();
    context = undefined;
  };
  try {
    context = new AudioContext({ sampleRate: RATE });
    await context.audioWorklet.addModule("/voice-worklet.js");
    const worklet = new AudioWorkletNode(context, "voice", { numberOfOutputs: 0 });
    worklet.port.onmessage = (e) => block(e.data);
    context.createMediaStreamSource(stream).connect(worklet);
  } catch (e) {
    off();
    throw e;
  }
  return off;
}
