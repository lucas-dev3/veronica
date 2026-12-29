// What the user chooses about the app, kept on this computer.
import type { Agent } from "./protocol";
import { defaultTones, tones, type Sound, type Tone } from "./sounds";

export interface Settings {
  sendWith: "enter" | "ctrlEnter";
  sortBy: "name" | "recent";
  openSteps: boolean;
  /** The next message, suggested in the box. */
  suggest: boolean;
  closeQuits: boolean;
  openLinks: "tab" | "browser";
  sounds: boolean;
  theme: "light" | "dark" | "system";
  /** The sound chosen for each warning. */
  tones: Record<Sound, Tone>;
}

export const defaults: Settings = { sendWith: "enter", sortBy: "name", openSteps: false, suggest: true, closeQuits: false, openLinks: "tab", sounds: true, theme: "dark", tones: defaultTones };

/** The saved settings; what is missing or unreadable keeps its default. */
export function parse(saved: string | null): Settings {
  let read: Partial<Settings> = {};
  try {
    read = JSON.parse(saved ?? "{}") ?? {};
  } catch {
    // Unreadable: the defaults.
  }
  const tone = (sound: Sound) => {
    const chosen = read.tones?.[sound];
    return chosen && Object.hasOwn(tones, chosen) ? chosen : defaultTones[sound];
  };
  return {
    tones: { sucesso: tone("sucesso"), erro: tone("erro"), precisa: tone("precisa") },
    sendWith: read.sendWith === "ctrlEnter" ? "ctrlEnter" : defaults.sendWith,
    sortBy: read.sortBy === "recent" ? "recent" : defaults.sortBy,
    openSteps: read.openSteps === true,
    suggest: read.suggest !== false,
    closeQuits: read.closeQuits === true,
    openLinks: read.openLinks === "browser" ? "browser" : defaults.openLinks,
    sounds: read.sounds !== false,
    theme: read.theme === "light" || read.theme === "system" ? read.theme : defaults.theme,
  };
}

/** Whether this key sends the message being written. */
export function sends(
  event: { key: string; shiftKey: boolean; ctrlKey: boolean; metaKey: boolean; isComposing: boolean },
  with_: Settings["sendWith"],
) {
  if (event.key !== "Enter" || event.shiftKey || event.isComposing) return false;
  return with_ === "enter" || event.ctrlKey || event.metaKey;
}

export const byActivity = (agents: Agent[]) => [...agents].sort((a, b) => (Date.parse(b.lastAt ?? "") || 0) - (Date.parse(a.lastAt ?? "") || 0));
