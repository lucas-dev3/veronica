// Downloads and logins under way, and what they change: they outlive the
// page that started them.
import type { App } from "./apps";
import type { Account, AccountStatus } from "./protocol";

export const seen = $state<{
  installed: Record<string, boolean> | null;
  accounts: Account[];
  statuses: Record<string, AccountStatus | undefined>;
  apps: App[] | null;
}>({ installed: null, accounts: [], statuses: {}, apps: null });

export const running = $state<{ busy: Record<string, { before: unknown } | undefined>; failed: Record<string, string | undefined> }>({
  busy: {},
  failed: {},
});

/** Runs one long request; `before` is what the last one of its kind said. */
export async function follow(key: string, before: unknown, work: () => Promise<unknown>) {
  if (running.busy[key]) return;
  running.busy[key] = { before };
  running.failed[key] = "";
  try {
    await work();
  } catch (e) {
    running.failed[key] = (e as Error).message;
  }
  running.busy[key] = undefined;
}
