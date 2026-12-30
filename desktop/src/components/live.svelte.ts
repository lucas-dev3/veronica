// For the tests of the steps: props the test can change after the mount.
import type { Entry } from "../lib/protocol";

export const props = $state<{ items: Entry[]; live: boolean }>({ items: [], live: false });
