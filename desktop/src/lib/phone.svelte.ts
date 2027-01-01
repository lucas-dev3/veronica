// The one call of the app: who it is with, and what the screen shows of it.
import { callPlayer } from "./callAudio";
import { Calling, type Heard, type Target, type View } from "./calling";
import type { Client } from "./client";
import { voice } from "./voice.svelte";

export const INTERRUPT = "ligacao.interromper";

/** `path` of the agent called, or `room` of the group; the other is empty. */
export const phone = $state<{ path: string; room: string; name: string; minimized: boolean; view: View | null }>({ path: "", room: "", name: "", minimized: false, view: null });

let current: Calling | undefined;
let close = () => {};
let watch: ReturnType<typeof setInterval> | undefined;

/** `check` is the agent whose provider has to be reached: of a group, the lead. */
export function dial(client: Client, target: Exclude<Target, string> | { path: string }, name: string, check: string) {
  if (phone.view && phone.view.phase !== "ended") return;
  hide();
  const player = callPlayer();
  const mine = new Calling(
    "path" in target ? target.path : target,
    client.call,
    player,
    (view) => {
      if (current !== mine) return;
      phone.view = view;
      if (view.phase !== "ended") return;
      voice.recording = false;
      clearInterval(watch);
      player.close();
      // One that ended well leaves by itself.
      if (!view.error) setTimeout(() => current === mine && hide(), 1500);
    },
    () => localStorage.getItem(INTERRUPT) !== "nao",
  );
  current = mine;
  close = () => player.close();
  Object.assign(phone, { path: "", room: "", ...target, name, minimized: false, view: mine.view });
  // The other microphones wait.
  voice.recording = true;
  let lost = 0;
  watch = setInterval(async () => {
    const online = await client.call<{ online: boolean }>("call.check", { path: check }).then(
      (said) => said.online,
      () => false,
    );
    lost = online ? 0 : lost + 1;
    if (lost >= 2) mine.end("A internet caiu; a ligação foi encerrada.");
  }, 15_000);
  void mine.start();
}

export const receive = (heard: Heard) => current?.hear(heard);
export const hang = (why = "") => current?.end(why);
export const mute = () => current?.mute(!phone.view?.muted);
export const cut = () => current?.cut();

export function hide() {
  if (phone.view?.phase !== "ended") return;
  close();
  current = undefined;
  phone.view = null;
  phone.path = phone.room = "";
}
