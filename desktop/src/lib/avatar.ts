// The character each agent has: DiceBear's Voxel Art, drawn here from a seed.
import { Avatar, Style } from "@dicebear/core";
import voxel from "@dicebear/styles/voxel-art.json";

/** The colours that tell agents (and spaces) apart. */
export const colors = ["#8b5cf6", "#f59a23", "#5b6ef5", "#2fbf9f", "#ee6f8e", "#9ccc3c"];

const prefix = "voxel:";

/** The seed someone chose, or null: none, or an avatar of before. */
export const seedOf = (avatar?: string) => (avatar?.startsWith(prefix) && avatar.slice(prefix.length)) || null;

/** What gets saved in the agent when a character is chosen. */
export const avatarId = (seed: string) => prefix + seed;

/** Without a choice, the agent's path: always the same character for it. */
export const avatarSeed = (path: string, avatar?: string) => seedOf(avatar) ?? path;

/** Characters to choose from. */
export function newSeeds(n: number) {
  const seeds = new Set<string>();
  while (seeds.size < n) seeds.add(Math.random().toString(36).slice(2, 8));
  return [...seeds];
}

// Who has a face of their own when no other was chosen. The colour is one that
// lets red hair stand out.
const own: Record<string, { color: string; look: object }> = {
  veronica: {
    color: "#2fbf9f",
    look: {
      topVariant: ["longWavy"], topProbability: 100, hairColor: ["#c4471c"], skinColor: ["#f5d0b0"],
      outfitVariant: ["dress"], noseVariant: ["small"], eyebrowsVariant: ["soft"],
      cheeksVariant: ["freckles"], cheeksProbability: 100, beardProbability: 0, glassesProbability: 0,
    },
  },
};

/** The colour that is the agent's (or the space's) own. */
export function colorOf(path: string, avatar?: string, color?: string) {
  if (/^#[0-9a-f]{6}$/i.test(color ?? "")) return color!;
  const seed = avatarSeed(path, avatar);
  if (own[seed]) return own[seed].color;
  let h = 0;
  for (const c of seed) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return colors[h % colors.length];
}

export type Mood = "idle" | "working" | "waiting" | "happy";

/** What the face says. News only shows on who is not busy. */
export function moodOf(state?: string, happy = false): Mood {
  if (state === "trabalhando") return "working";
  if (state === "esperando você") return "waiting";
  return happy ? "happy" : "idle";
}

const faces: Record<Mood, object> = {
  idle: { eyesVariant: ["open"], mouthVariant: ["smile"] },
  working: { eyesVariant: ["side"], mouthVariant: ["flat"], blinkAnimation: true },
  waiting: { eyesVariant: ["wide"], mouthVariant: ["ooh"], blinkAnimation: true },
  happy: { eyesVariant: ["happy"], mouthVariant: ["bigSmile"], stretchAnimation: true },
};

const style = new Style(voxel);

export interface Drawing {
  seed: string;
  color: string;
  mood?: Mood;
  /** Close on the face, for small sizes. */
  head?: boolean;
}

/** The colour washed with white, so clothes and hair stand out on it. */
const tint = (hex: string) =>
  "#" + [1, 3, 5].map((i) => Math.round(parseInt(hex.slice(i, i + 2), 16) * 0.45 + 255 * 0.55).toString(16).padStart(2, "0")).join("");

// The drawing fills its canvas up to the edge (bunny ears start at y 0.5) and
// the app shows it in a circle, so the frame is ours: x, y and side.
const frames = { body: [-6, -8, 138], head: [8, -10.5, 110] };

export function avatarSvg({ seed, color, mood = "idle", head = false }: Drawing) {
  const svg = new Avatar(style, {
    seed,
    backgroundColor: ["#00000000"],
    animationRespectReducedMotion: true,
    ...own[seed]?.look,
    ...faces[mood],
  }).toString();
  const [x, y, side] = head ? frames.head : frames.body;
  const background = `<rect x="${x}" y="${y}" width="${side}" height="${side}" fill="${tint(color)}"/>`;
  return svg.replace(/viewBox="[^"]*"([^>]*)>/, `viewBox="${x} ${y} ${side} ${side}"$1>${background}`);
}

const urls = new Map<string, string>();

/** An address for an <img>: the app's content policy takes blob:, not data:. */
export function avatarUrl(drawing: Drawing) {
  const key = JSON.stringify([drawing.seed, drawing.color, drawing.mood ?? "idle", !!drawing.head]);
  let url = urls.get(key);
  if (!url) {
    url = URL.createObjectURL(new Blob([avatarSvg(drawing)], { type: "image/svg+xml" }));
    urls.set(key, url);
  }
  return url;
}
