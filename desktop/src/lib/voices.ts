// The voices of the call, as the screens name them.

export interface CallVoiceOption {
  id: string;
  name: string;
  /** "f" or "m"; the service may not say. */
  gender?: string;
}

/** The ones of Kokoro, that the engine has; ElevenLabs tells its own. */
export const LOCAL_VOICES: CallVoiceOption[] = [
  { id: "pf_dora", name: "Dora", gender: "f" },
  { id: "pm_alex", name: "Alex", gender: "m" },
  { id: "pm_santa", name: "Santa", gender: "m" },
];

export const voiceLabel = (v: CallVoiceOption) => (v.gender === "f" ? `${v.name} (feminina)` : v.gender === "m" ? `${v.name} (masculina)` : v.name);
