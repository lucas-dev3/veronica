// The new version of the app, when there is one.
import { updates, type Available } from "../transport";
import { worthTelling } from "./update";

/** The version the user said "not now" to is not announced again. */
const DECLINED = "veronica-update-declined";

export const update = $state({ found: null as Available | null, told: null as Available | null, busy: false, failed: "", showing: false });

/** `asked` is the user pressing the button: only then is a failure news. */
export async function lookForUpdate(asked = false) {
  if (update.busy) return;
  update.busy = true;
  update.failed = "";
  try {
    update.found = await updates.check();
    update.told = worthTelling(update.found, localStorage.getItem(DECLINED));
  } catch (e) {
    if (asked) update.failed = String((e as Error).message ?? e);
  }
  update.busy = false;
}

/** Opens the window that tells what the version found brings. */
export function showUpdate() {
  update.failed = "";
  update.showing = true;
}

export function declineUpdate() {
  if (update.told) localStorage.setItem(DECLINED, update.told.version);
  update.told = null;
}

export async function installUpdate(version: string) {
  update.busy = true;
  update.failed = "";
  try {
    await updates.install(version);
  } catch (e) {
    update.failed = String((e as Error).message ?? e);
    // The engine may have been closed for the install.
    await updates.revive();
  }
  update.busy = false;
}
