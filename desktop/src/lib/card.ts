// What a card of the board can do with its step. The board gives it to the
// cards; without it they are only read.
import type { Agent, GraphNode } from "./protocol";

export interface CardActions {
  readonly agents: Agent[];
  /** A run is open: nothing else starts. */
  readonly busy: boolean;
  readonly nextDue?: string;
  readonly paused: boolean;
  /** What is typed; it is saved after a pause. */
  edit(id: string, fields: Partial<Record<"name" | "agent" | "task" | "rule" | "question", string>>): void;
  /** Saves now what was typed. */
  commit(): void;
  /** The schedule of the trigger; "" is by hand only. */
  schedule(cron: string): void;
  runAll(): void;
  runStep(id: string): void;
}

/** What the board itself does for a card. */
export interface BoardActions {
  /** The board has all the steps it takes. */
  readonly full: boolean;
  duplicate(id: string): void;
  remove(id: string): void;
  /** The list of the steps to tie to or untie from, under the button. */
  ties(id: string, button: HTMLElement): void;
}

export const CARD = Symbol("card");
export type Card = CardActions & BoardActions;
export type CardStep<K extends GraphNode["kind"]> = Extract<GraphNode, { kind: K }>;
