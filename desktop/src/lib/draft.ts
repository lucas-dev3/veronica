// The message being written: the keys that make it better or take the
// suggestion, and when a new suggestion is due.
type Key = { key: string; code: string; shiftKey: boolean; ctrlKey: boolean; metaKey: boolean; altKey: boolean; isComposing: boolean };

/** Alt+H, by the place of the key: a Mac writes another letter with Alt. */
export const isRefine = (e: Key) => e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && !e.isComposing && e.code === "KeyH";

export const accepts = (e: Key, draft: string, suggestion: string) =>
  e.key === "Tab" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey && !draft && !!suggestion;

/** Names the answer a suggestion follows; empty when the last word is not the
    agent's. */
export function stamp(said: { kind: string; text?: string }[]): string {
  const spoken = said.filter((m) => m.kind === "user" || m.kind === "text" || m.kind === "agent" || m.kind === "ui");
  const last = spoken.at(-1);
  return last && last.kind !== "user" ? `${spoken.length} ${(last.text ?? "").slice(-200)}` : "";
}
