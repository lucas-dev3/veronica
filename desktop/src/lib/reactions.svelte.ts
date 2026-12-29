import { queue, type Waiting } from "./reactions";

let version = $state(0);
const sending = queue(() => version++);

/** The one queue of the app, read again when it changes. */
export const pending = {
  get(key: string): Waiting | undefined {
    void version;
    return sending.get(key);
  },
  add: sending.add,
  undo: sending.undo,
};
