// The sounds that tell the user, without a look at the screen, that work ended,
// failed or waits for them. They are made here: the app ships no audio file.
import type { State } from "./state";
import { busy } from "./view";

export type Sound = "erro" | "precisa" | "sucesso";

/** The most important first. */
const order: Sound[] = ["erro", "precisa", "sucesso"];

/** What changed between two states that is worth a sound. What was not there
 * before says nothing, so the first lists from the engine are silent. */
export function signal(before: State, after: State): Sound | null {
  const found = new Set<Sound>();

  for (const agent of after.agents) {
    const was = before.agents.find((a) => a.path === agent.path)?.state;
    if (was === undefined || was === agent.state) continue;
    if (agent.state === "esperando você") found.add("precisa");
    // Only from work: one back from a permission already told how it ended.
    else if (busy(was) && agent.state === "terminou") found.add("sucesso");
    else if (busy(was) && agent.state === "com falha") found.add("erro");
  }

  for (const group of after.channels) {
    const was = before.channels.find((c) => c.name === group.name);
    if (!was) continue;
    if (group.asking && !was.asking) found.add("precisa");
    if ((group.failed ?? 0) > (was.failed ?? 0)) found.add("erro");
    // Stopped by the user ends the work without adding to what is done.
    if (was.working && !group.working && (group.done ?? 0) > (was.done ?? 0)) found.add("sucesso");
  }

  for (const thread of after.threads) {
    const was = before.threads.find((t) => t.id === thread.id);
    if (!was) continue;
    if (thread.asking && !was.asking) found.add("precisa");
    if (thread.failed && !was.failed) found.add("erro");
    if (was.working && !thread.working && thread.done) found.add("sucesso");
  }

  // A task has no news at start: only a live one can ask.
  for (const task of after.tasks) {
    if (task.asking && !before.tasks.find((t) => t.id === task.id)?.asking) found.add("precisa");
  }

  return order.find((sound) => found.has(sound)) ?? null;
}

type Played = { sound: Sound; at: number };

/** Whether this sound still plays after the last one: within a second, only
 * a more important one does. */
export function louder(sound: Sound, now: number, last: Played | null) {
  return !last || now - last.at >= 1000 || order.indexOf(sound) < order.indexOf(last.sound);
}

/** A sound to choose: its notes are pitch in Hz, start and length in seconds. */
type Voice = { label: string; wave: OscillatorType; volume: number; notes: [number, number, number][] };

export const tones = {
  subida: { label: "Subida", wave: "sine", volume: 0.18, notes: [[660, 0, 0.12], [990, 0.11, 0.25]] },
  descida: { label: "Descida", wave: "triangle", volume: 0.3, notes: [[311, 0, 0.18], [208, 0.17, 0.32]] },
  dupla: { label: "Duas batidas", wave: "sine", volume: 0.18, notes: [[784, 0, 0.14], [784, 0.2, 0.22]] },
  sino: { label: "Sino", wave: "sine", volume: 0.14, notes: [[1047, 0, 0.9], [2093, 0, 0.4], [3136, 0, 0.2]] },
  gota: { label: "Gota", wave: "sine", volume: 0.22, notes: [[1319, 0, 0.06], [880, 0.05, 0.14]] },
  arpejo: { label: "Arpejo", wave: "triangle", volume: 0.2, notes: [[523, 0, 0.12], [659, 0.09, 0.12], [784, 0.18, 0.12], [1047, 0.27, 0.35]] },
  suave: { label: "Toque suave", wave: "sine", volume: 0.2, notes: [[523, 0, 0.5], [659, 0.02, 0.5]] },
  alerta: { label: "Alerta", wave: "square", volume: 0.07, notes: [[880, 0, 0.09], [880, 0.13, 0.09], [880, 0.26, 0.09]] },
  grave: { label: "Grave", wave: "sawtooth", volume: 0.1, notes: [[165, 0, 0.18], [147, 0.22, 0.32]] },
  pergunta: { label: "Interrogação", wave: "triangle", volume: 0.22, notes: [[587, 0, 0.14], [554, 0.14, 0.1], [880, 0.26, 0.28]] },
} satisfies Record<string, Voice>;

export type Tone = keyof typeof tones;

export const defaultTones: Record<Sound, Tone> = { sucesso: "subida", erro: "descida", precisa: "dupla" };

let context: AudioContext | undefined;
let last: Played | null = null;

/** Plays now, whatever played before: the choice in the settings. */
export async function hear(tone: Tone) {
  context ??= new AudioContext();
  await context.resume();
  const { wave, volume, notes } = tones[tone] as Voice;
  for (const [pitch, start, length] of notes) {
    const at = context.currentTime + start;
    const tone = context.createOscillator();
    const gain = context.createGain();
    tone.type = wave;
    tone.frequency.value = pitch;
    gain.gain.setValueAtTime(0, at);
    gain.gain.linearRampToValueAtTime(volume, at + 0.01);
    gain.gain.exponentialRampToValueAtTime(0.001, at + length);
    tone.connect(gain).connect(context.destination);
    tone.start(at);
    tone.stop(at + length);
  }
}

/** A warning of the app, in the tone chosen: several together become one. */
export function play(sound: Sound, tone: Tone) {
  const now = Date.now();
  if (!louder(sound, now, last)) return;
  last = { sound, at: now };
  // With no audio device there is nothing to warn about it with.
  hear(tone).catch((e) => console.warn("sem som:", e));
}
