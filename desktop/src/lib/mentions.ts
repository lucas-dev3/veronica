import { skillChips } from "./skills";
import { displayName } from "./view";

export interface Person {
  path: string;
  name: string;
  color: string;
}

const escape = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/**
 * Marks in rendered markdown who is called: "@name", or the full path of an
 * agent of a space. A bare name may be a common word ("vendas") and is left.
 */
export function chips(html: string, people: Person[]): string {
  const known = new Map<string, Person>();
  for (const p of people) {
    known.set(`@${p.name}`, p);
    known.set(`@${p.path}`, p);
    if (p.path.includes("/")) known.set(p.path, p);
  }
  if (!known.size) return html;
  // The longest first, and never inside a longer word or an address.
  const calls = [...known.keys()].sort((a, b) => b.length - a.length).map(escape).join("|");
  const call = new RegExp(`(?<![\\w@/.-])(?:${calls})(?![\\w@/-]|\\.\\w)`, "g");
  let shut = 0; // inside code or a link
  return html
    .split(/(<[^>]*>)/)
    .map((part) => {
      if (part.startsWith("<")) {
        if (/^<(a|code|pre)\b/.test(part)) shut++;
        else if (/^<\/(a|code|pre)>/.test(part)) shut--;
        return part;
      }
      if (shut) return part;
      return part.replace(call, (found) => {
        const p = known.get(found)!;
        // The name of an agent is a slug and the colour is from the list or a #rrggbb.
        return `<button type="button" class="mention" data-mention="${p.path}" title="Abrir a conversa com ${displayName(p.name)}" style="--own:${p.color}">${displayName(p.name)}</button>`;
      });
    })
    .join("");
}

const entities: Record<string, string> = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" };

/** The same for what the user wrote, shown as typed: code between backticks,
 * as a part of a file sent along, is left alone. */
export function typedChips(text: string, people: Person[], skills: ReadonlySet<string> = new Set()): string {
  return text
    .split(/((`+)[\s\S]*?\2)/)
    .map((part, i) => {
      // Of each three: what is outside, the code, and its backticks.
      if (i % 3 === 2) return "";
      const safe = part.replace(/[&<>"]/g, (c) => entities[c]!);
      return i % 3 ? safe : chips(skillChips(safe, skills), people);
    })
    .join("");
}
