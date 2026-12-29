// The pages of the links, in tabs. Each is a view of the system laid over the
// window: the page says where, and hides it when something of the app is there.

export type Area = { x: number; y: number; width: number; height: number };
/** Where a tab is now, as its view tells. */
export type Page = { url: string; title: string };

/** A site a tab takes: never an address of this computer, where the app's own
 * pages live (src-tauri refuses them too). */
export function tabbable(url: string): boolean {
  if (!URL.canParse(url)) return false;
  const { protocol, hostname } = new URL(url);
  const host = hostname.replace(/\.$/, "");
  if (protocol !== "http:" && protocol !== "https:") return false;
  // The same addresses written as IPv6, as the URL rewrites them.
  const mapped = /^\[::ffff:(7f[0-9a-f]{2}:[0-9a-f]{1,4}|0:0)\]$/;
  return !(host === "localhost" || host.endsWith(".localhost") || host === "0.0.0.0" || host === "[::1]" || host === "[::]" || mapped.test(host) || /^127(\.\d+){3}$/.test(host));
}

/** Whether a page may open another tab now: only the one in front (`active` is
 * undefined while something else is), one a second. */
export function pageAsks() {
  let last = -Infinity;
  return (from: number, active: number | undefined, now: number) => {
    if (from !== active || now - last < 1000) return false;
    last = now;
    return true;
  };
}

/** The address of a page from what was typed, or null when it is not one. */
export function typed(text: string): string | null {
  const t = text.trim();
  if (!t || /\s/.test(t)) return null;
  // "site.com:3000" is a host and a port, not a scheme.
  const full = /^[a-z][a-z0-9+.-]*:(?!\d)/i.test(t) ? t : `https://${t}`;
  return /^https?:/i.test(full) && URL.canParse(full) ? new URL(full).href : null;
}

export const hostOf = (url: string) => (URL.canParse(url) ? new URL(url).hostname : url);

/** Tells a view where to be, one call at a time and only when that changes: a
 * second call while it is being created would create it again. */
export function placer(view: { show: (area: Area) => Promise<unknown>; hide: () => Promise<unknown>; close: () => Promise<unknown> }) {
  let last = "";
  let closed = false;
  let queue: Promise<unknown> = Promise.resolve();
  const next = (call: () => Promise<unknown>) => {
    const done = queue.then(call);
    queue = done.catch(() => {});
    return done;
  };
  return {
    place(area: Area | null) {
      const wanted = area && area.width > 0 && area.height > 0 ? area : null;
      const key = wanted ? JSON.stringify(wanted) : "";
      if (closed || key === last) return Promise.resolve();
      last = key;
      return next(() => (wanted ? view.show(wanted) : view.hide()));
    },
    close() {
      closed = true;
      return next(view.close);
    },
  };
}
