import { parse, type Settings } from "./settings";

export const prefs = $state(parse(localStorage.getItem("settings")));

export function set<K extends keyof Settings>(key: K, value: Settings[K]) {
  prefs[key] = value;
  localStorage.setItem("settings", JSON.stringify(prefs));
}
