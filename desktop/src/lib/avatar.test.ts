import { describe, expect, it } from "vitest";
import { avatarSeed, avatarSvg, avatarUrl, colorOf, colors, moodOf, newSeeds, seedOf } from "./avatar";

describe("the chosen character", () => {
  it("is the seed after voxel:", () => {
    expect(seedOf("voxel:k3f9a")).toBe("k3f9a");
    expect(avatarSeed("acme/ayla", "voxel:k3f9a")).toBe("k3f9a");
  });
  it("is the agent's own when there is none, or an id of the old catalog", () => {
    for (const old of [undefined, "", "bola", "mug", "menina-ruiva", "voxel:"]) {
      expect(seedOf(old), String(old)).toBeNull();
      expect(avatarSeed("acme/ayla", old), String(old)).toBe("acme/ayla");
    }
  });
  it("offers distinct new ones", () => {
    const seeds = newSeeds(12);
    expect(new Set(seeds).size).toBe(12);
  });
});

describe("colorOf", () => {
  it("is the chosen colour, or one of the list by the character", () => {
    expect(colorOf("ana", "", "#123456")).toBe("#123456");
    expect(colors).toContain(colorOf("ana"));
    expect(colorOf("ana")).toBe(colorOf("ana", "bola", "xyz"));
    expect(colorOf("ana", "voxel:x")).toBe(colorOf("bia", "voxel:x"));
  });
});

it("draws Veronica as a redhead woman, unless someone picks another for her", () => {
  const veronica = avatarSvg({ seed: "veronica", color: colorOf("veronica") });
  expect(colorOf("veronica")).toBe("#2fbf9f");
  expect(colorOf("veronica", "menina-ruiva")).toBe("#2fbf9f");
  expect(veronica).toContain("#c4471c");
  expect(avatarSvg({ seed: "veronica", color: "#2fbf9f", mood: "happy" })).toContain("#c4471c");
  expect(avatarSeed("veronica", "voxel:k3f9a")).toBe("k3f9a");
});

it("maps the agent's state to a face", () => {
  const states = ["trabalhando", "esperando você", "aguardando vaga", "com falha", "parado", undefined];
  expect(states.map((s) => moodOf(s))).toEqual(["working", "waiting", "idle", "idle", "idle", "idle"]);
  expect(moodOf("parado", true)).toBe("happy");
  expect(moodOf("trabalhando", true)).toBe("working");
});

describe("avatarSvg", () => {
  const draw = (more = {}) => avatarSvg({ seed: "ana", color: "#8b5cf6", ...more });

  it("draws the same character for the same seed", () => {
    expect(draw()).toBe(draw());
    expect(draw({ seed: "bia" })).not.toBe(draw());
  });
  it("changes with the mood, the colour and the framing", () => {
    const all = [draw(), draw({ mood: "working" }), draw({ mood: "waiting" }), draw({ mood: "happy" }), draw({ color: "#2fbf9f" }), draw({ head: true })];
    expect(new Set(all).size).toBe(all.length);
  });
  it("frames every hair and hat whole inside a circle", () => {
    // Measured over all the style's hair and hats: the smallest circles that hold
    // them are (63, 44.5) r 53.7 down to the chin and (63, 61) r 66.8 whole.
    for (const [head, cy, radius] of [[true, 44.5, 53.7], [false, 61, 66.8]] as const) {
      const svg = draw({ head });
      const [x, y, width, height] = svg.match(/viewBox="([^"]+)"/)![1].split(" ").map(Number);
      expect(width).toBe(height);
      expect([x + width / 2, y + height / 2]).toEqual([63, cy]);
      expect(width / 2).toBeGreaterThan(radius);
      expect(svg).toContain(`<rect x="${x}" y="${y}" width="${width}" height="${height}" fill="#`);
    }
  });
  it("only moves when there is something going on, and respects reduced motion", () => {
    expect(draw()).not.toContain("@keyframes");
    for (const mood of ["working", "waiting", "happy"] as const) {
      expect(draw({ mood }), mood).toContain("@keyframes");
      expect(draw({ mood }), mood).toContain("prefers-reduced-motion");
    }
  });
});

it("makes one address for each drawing", () => {
  const a = avatarUrl({ seed: "ana", color: "#8b5cf6" });
  expect(a).toMatch(/^blob:/);
  expect(avatarUrl({ seed: "ana", color: "#8b5cf6" })).toBe(a);
  expect(avatarUrl({ seed: "ana", color: "#8b5cf6", head: true })).not.toBe(a);
});
