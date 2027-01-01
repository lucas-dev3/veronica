// What is heard in a call: the ringing, the voice and the hang-up, in order.
import type { Player } from "./calling";

export function callPlayer(): Player {
  const context = new AudioContext();
  interface Sound {
    make: () => Promise<AudioBuffer | null> | AudioBuffer;
    started?: () => void;
  }
  const waiting: Sound[] = [];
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
    const sound = waiting.shift();
    if (!sound) {
      if (closing) void context.close();
      return;
    }
    busy = true;
    const mine = turn;
    const buffer = await sound.make();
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
    sound.started?.();
  }

  const add = (make: Sound["make"], started?: () => void) => {
    waiting.push({ make, started });
    void next();
  };

  const player: Player = {
    ring: () => add(() => tone(1.8, [[0, 0.7], [1, 1.7]], 425)),
    hangup: () => add(() => tone(0.6, [[0, 0.15], [0.25, 0.4]], 350)),
    play: (data, started) => add(() => context.decodeAudioData(Uint8Array.from(atob(data), (c) => c.charCodeAt(0)).buffer).catch(() => null), started),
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
