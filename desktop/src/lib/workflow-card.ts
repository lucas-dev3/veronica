// The card of a workflow an agent wants to write: every step is read before it
// is allowed.
import { plain, plainLine } from "./plain";
import { cronWords } from "./schedule";

// What each kind of step says, as the engine reads it.
const bodies: Record<string, string> = { agent: "task", condition: "rule", approval: "question" };

function readable(step: unknown): boolean {
  if (!step || typeof step !== "object") return false;
  const s = step as Record<string, unknown>;
  if (typeof s.kind !== "string" || !Object.hasOwn(bodies, s.kind)) return false;
  const own = ["id", "kind", "name", "after", bodies[s.kind], ...(s.kind === "approval" ? [] : ["agent"])];
  if (Object.entries(s).some(([key, value]) => !own.includes(key) && value !== null && value !== "")) return false;
  return s.after == null || (Array.isArray(s.after) && s.after.every((a) => typeof a === "string"));
}

// Line breaks and a usual indent stay; padding, which would push the rest of a
// step out of sight, is written by its size.
function said(value: unknown): string {
  const lines = String(value ?? "").split("\n").map((line) => {
    const [, indent, rest] = line.replace(/\r$/, "").replaceAll("\t", "    ").match(/^( {0,8})(.*)$/s)!;
    return indent + plain(rest);
  });
  return lines.join("\n").replace(/(?:^[^\S\n]*\n){3,}/gm, (run) => `⟨${run.split("\n").length - 1} linhas em branco⟩\n`);
}

/** Null for other tools, and for steps it cannot read: those are shown raw. */
export function workflowCard(tool: string, input: Record<string, unknown>) {
  if (tool !== "save_workflow") return null;
  const { name, cron, steps, replaces, aviso } = input;
  if (typeof name !== "string" || !Array.isArray(steps) || !steps.every(readable)) return null;
  const all = steps as Record<string, unknown>[];

  // A step is named by its place on the card, never by the id the agent made up.
  const place = (from: string) => {
    const [id, side] = from.split(":");
    const at = all.findIndex((s) => s.id === id);
    return at < 0 ? "início" : `${at + 1}${side ? ` (${side})` : ""}`;
  };
  const rows = all.map((step, i) => {
    const after = Array.isArray(step.after) && step.after.length ? `, depois de ${step.after.map((a) => place(String(a))).join(" e ")}` : "";
    const agent = plain(String(step.agent ?? ""));
    const what = step.kind === "approval" ? "você aprova" : `${agent} ${step.kind === "agent" ? "faz" : "decide"}`;
    return [`${i + 1}. ${plainLine(String(step.name ?? ""))} · ${what}${after}`, said(step[bodies[step.kind as string]])];
  });
  const when = typeof cron === "string" && cron.trim() ? cronWords(cron.trim()) : "só quando você mandar";
  return {
    title: typeof replaces === "string" ? `Alterar o workflow ${plainLine(replaces)}?` : `Criar o workflow ${plainLine(name)}?`,
    warning: typeof aviso === "string" ? aviso : undefined,
    rows: [...(typeof replaces === "string" && replaces !== name ? [["Novo nome", plainLine(name)]] : []), ["Quando roda", plain(when)], ...rows],
  };
}
