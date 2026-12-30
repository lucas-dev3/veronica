// What is heard in a call: the ringing, the voice and the hang-up, in order.
import type { Player } from "./calling";

export function callPlayer(): Player {
  const context = new AudioContext();
  const waiting: (() => Promise<AudioBuffer | null> | AudioBuffer)[] = [];
  let playing: AudioBufferSourceNode | undefined;
  let busy = false;
  /** Moves on at each stop: what was being decoded then is not played. */
  let turn = 0;
  let closing = false;

  function tone(seconds: number, on: [number, number][], hertz: number): AudioBuffer {
    const buffer = context.createBuffer(1, Math.ceil(seconds * context.sampleRate), context.sampleRate);
    const samples = buffer.getChannelData(0);
    for (const [from, to] of on) {
      for (let i = Math.floor(from * context.sampleRate); i < to * context.sampleRate && i < samples.length; i++) {
        samples[i] = 0.08 * Math.sin((2 * Math.PI * hertz * i) / context.sampleRate);
      }
    }
    return buffer;
  }

  async function next() {
    if (busy) return;
    const make = waiting.shift();
    if (!make) {
      if (closing) void context.close();
      return;
    }
    busy = true;
    const mine = turn;
    const buffer = await make();
    if (mine !== turn) return;
    const done = () => {
      if (mine !== turn) return;
      playing = undefined;
      busy = false;
      if (waiting.length || closing) void next();
      else player.onidle();
    };
    if (!buffer) return done();
    playing = context.createBufferSource();
    playing.buffer = buffer;
    playing.connect(context.destination);
    playing.onended = done;
    playing.start();
  }

  const add = (make: (typeof waiting)[number]) => {
    waiting.push(make);
    void next();
  };

  const player: Player = {
    ring: () => add(() => tone(1.8, [[0, 0.7], [1, 1.7]], 425)),
    hangup: () => add(() => tone(0.6, [[0, 0.15], [0.25, 0.4]], 350)),
    play: (data) => add(() => context.decodeAudioData(Uint8Array.from(atob(data), (c) => c.charCodeAt(0)).buffer).catch(() => null)),
    stop() {
      turn++;
      waiting.length = 0;
      playing?.stop();
      playing = undefined;
      busy = false;
    },
    get busy() {
      return busy || waiting.length > 0;
    },
    onidle: () => {},
    close() {
      closing = true;
      void next();
    },
  };
  return player;
}
