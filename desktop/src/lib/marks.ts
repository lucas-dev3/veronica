import { tick } from "svelte";
import type { Client } from "./client";
import type { Change, Quote } from "./protocol";

/** Applies a change to a message of conv; a refusal is told by say. */
export const changer = (client: Client, conv: string, say: (error: string) => void) => (id: string, root: Quote, change: Change) =>
  void client.call("mark.set", { conv, id, root, change }).then(
    () => say(""),
    (e: Error) => say(e.message),
  );

/** Shows the message marked id, once the view that holds it is back. */
export async function reveal(scroller: () => HTMLElement | undefined, id: string) {
  await tick();
  scroller()?.querySelector(`[data-mark="${CSS.escape(id)}"]`)?.scrollIntoView({ block: "center" });
}
