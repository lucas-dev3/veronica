// The names of the skills that exist, to draw "/name" as a chip in the box and
// in the sent messages. Whoever reads the list of skills teaches it here.
import type { Skill } from "./skills";

const state = $state.raw<{ names: ReadonlySet<string> }>({ names: new Set() });

/** The valid skills now: the chips follow what is installed. */
export const skillNames = () => state.names;

export function learn(skills: Skill[]) {
  const names = new Set(skills.filter((s) => !s.problem).map((s) => s.name));
  const same = names.size === state.names.size && [...names].every((n) => state.names.has(n));
  if (!same) state.names = names;
}
