import type { Quote } from "./protocol";

export const YES = "👍";
export const NO = "👎";
/** How long a reaction that sends something waits, for the user to undo it. */
export const WAIT = 5000;

/** What each reaction tells the agent, as its button says it. */
export const meanings: Record<string, string> = {
  [YES]: "Sim, pode seguir",
  [NO]: "Não é isso (diga o que faltou)",
  "❤️": "Quero sempre assim (guarda na memória)",
  "😂": "Gostei do tom (guarda na memória)",
  "🎉": "Deu certo de verdade (guarda na memória)",
  "🙏": "Obrigado, assunto encerrado",
};

/** What the marks of an agent on a message of the user say. */
export const states: Record<string, string> = { "👀": "Viu, está fazendo", "✅": "Terminou", "🤔": "Tem uma dúvida" };

/** Whether a message ends by asking something, whatever closes the sentence; the engine has the same rule (answers.rs). */
export const asks = (text = "") => /[?？]$/.test(text.replace(/[^\p{L}\p{N}?？]+$/u, ""));

/**
 * The message a yes answers at once: the last word of the agent, asking
 * something, with nothing else waiting for the user. -1 when there is none.
 */
export function answerable(entries: ({ kind: string; text?: string } | null)[], free: boolean): number {
  if (!free) return -1;
  const at = entries.map((e) => e?.kind === "user" || e?.kind === "text").lastIndexOf(true);
  return at >= 0 && entries[at]!.kind === "text" && asks(entries[at]!.text) ? at : -1;
}

export interface Waiting {
  react: string;
  /** When it is sent. */
  due: number;
}

/** One reaction on one message. */
export const keyOf = (conv: string, root: Quote) => `${conv} ${root.at ?? ""} ${root.text}`;

/**
 * The reactions about to be sent. They are not of the screen that shows them:
 * another tab does not stop the count.
 */
export function queue(changed: () => void) {
  const waiting = new Map<string, Waiting & { timer: ReturnType<typeof setTimeout> }>();
  const drop = (key: string) => {
    clearTimeout(waiting.get(key)?.timer);
    if (waiting.delete(key)) changed();
  };
  return {
    get: (key: string): Waiting | undefined => waiting.get(key),
    /** Sends after the wait; false when one is already on its way. */
    add(key: string, react: string, send: () => void): boolean {
      if (waiting.has(key)) return false;
      const timer = setTimeout(() => (drop(key), send()), WAIT);
      waiting.set(key, { react, due: Date.now() + WAIT, timer });
      changed();
      return true;
    },
    undo: drop,
  };
}
