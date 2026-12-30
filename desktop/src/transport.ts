import { getVersion } from "@tauri-apps/api/app";
import { invoke } from "@tauri-apps/api/core";
import { listen, type UnlistenFn } from "@tauri-apps/api/event";
import { getCurrentWindow } from "@tauri-apps/api/window";
import { disable, enable, isEnabled } from "@tauri-apps/plugin-autostart";
import type { EngineEvent, Transport } from "./lib/client";
import type { Area } from "./lib/web";

export const inApp = "__TAURI_INTERNALS__" in window;

let unlisten: UnlistenFn | undefined;

/** The engine through the app's Rust side (src-tauri). */
export const appTransport: Transport = {
  async start(on) {
    unlisten?.();
    unlisten = await listen<EngineEvent>("engine", (e) => on(e.payload));
    try {
      await invoke("engine_start");
    } catch (failure) {
      on({ kind: "ended", failure: failure as never });
    }
  },
  send: (line) => invoke("engine_send", { line }),
};

const current = () => (inApp ? getCurrentWindow() : null);

/** The app draws its own title bar. In the browser the buttons do nothing. */
export const windowControls = {
  minimize: () => void current()?.minimize(),
  /** By the app's Rust side (window.rs): under WSLg the system's maximizing breaks the window. */
  toggleMaximize: () => void (inApp && invoke("window_toggle_maximize")),
  close: () => void current()?.close(),
  /** Tells whether the window is maximized, now and after each resize. */
  async onMaximized(fn: (maximized: boolean) => void) {
    const win = current();
    if (!win) return () => {};
    const check = async () => fn(await invoke<boolean>("window_maximized"));
    await check();
    return win.onResized(check);
  },
  /**
   * A double click on the title bar maximizes through the app, before
   * Tauri's own listener asks the system for it.
   */
  onTitleDoubleClick() {
    if (!inApp) return () => {};
    const taken = (e: MouseEvent) => {
      if (e.button !== 0 || e.detail !== 2 || !(e.target instanceof Element) || !e.target.hasAttribute("data-tauri-drag-region")) return;
      e.stopImmediatePropagation();
      e.preventDefault();
      windowControls.toggleMaximize();
    };
    window.addEventListener("mousedown", taken, true);
    return () => window.removeEventListener("mousedown", taken, true);
  },
};

/** Opening with the system. In the browser there is none. */
export const autostart = {
  enabled: async () => (inApp ? isEnabled() : false),
  set: async (on: boolean) => (inApp ? (on ? enable() : disable()) : undefined),
};

export const appVersion = async () => (inApp ? getVersion() : "dev");

export interface Available {
  version: string;
  notes: string;
}

/** New versions of the app (src-tauri/src/update.rs). */
export const updates = {
  check: async () => (inApp ? invoke<Available | null>("update_check") : null),
  install: async (version: string) => (inApp ? invoke<void>("update_install", { version }) : undefined),
  /** Opens the app's page again, which starts the engine an install closed. */
  revive: async () => location.reload(),
};

/** Ending the app, which the app's Rust side asks about before doing. */
export const closing = {
  onAsk: (fn: () => void) => (inApp ? listen("ask-quit", fn) : Promise.resolve(() => {})),
  /** The question is on screen: without this, a second try ends the app at once. */
  heard: async () => (inApp ? invoke<void>("quit_heard") : undefined),
  quit: async () => (inApp ? invoke<void>("quit_confirmed") : undefined),
};

/** The folder the user chose, or null. Only the app can ask. */
export const pickFolder = () => (inApp ? invoke<string | null>("pick_folder") : Promise.resolve(null));

/** Where veronica runs: a distribution of the WSL, or null for this system. */
export const places = {
  get: async () => (inApp ? invoke<{ current: string | null; distros: string[] }>("places") : { current: null, distros: [] }),
  /** Keeps the choice and opens the app again on it. */
  set: async (distro: string | null) => {
    await invoke("set_place", { distro });
    location.reload();
  },
};

/** Paints the page and the window in the theme chosen; "system" follows the computer. */
export async function setTheme(theme: "light" | "dark" | "system") {
  const root = document.documentElement;
  const paint = () => void (root.dataset.theme = theme);
  const first = !root.dataset.theme;
  // The first paint cannot wait for the window: the page would show in the
  // other theme.
  if (first) paint();
  // The window goes first: "system" reads the theme from it.
  await current()?.setTheme(theme === "system" ? null : theme);
  if (first || root.dataset.theme === theme) return;
  // The old colors dissolve into the new ones, all at once: a transition on
  // each element would leave them arriving at different times.
  if (document.startViewTransition && !matchMedia("(prefers-reduced-motion: reduce)").matches) document.startViewTransition(paint);
  else paint();
}

/** Tells the window what closing it means. */
export const setCloseQuits = (quits: boolean) => (inApp ? invoke("set_close_quits", { quits }) : Promise.resolve());

/** Called each time the window comes back from the tray. */
export const onShown = (fn: () => void) => (inApp ? listen("shown", fn) : Promise.resolve(() => {}));

/** Shows an attachment in its folder, never opening it. In the browser there is
    no folder to show. */
export const reveal = async (path: string) => void (inApp && (await invoke("reveal", { path })));

export const openLink = (url: string, inside: boolean) => (inApp ? invoke("open_link", { url, inside }) : Promise.resolve(window.open(url, "_blank", "noreferrer")));

/** What a page in a tab tells: where it is, or another it asked to open. */
export type WebEvent = { kind: "page"; id: number; url: string; title: string | null } | { kind: "new"; id: number; url: string };

/** The pages in tabs (src-tauri/src/web.rs). Only the app has them, and not on
    Linux, where a link opens in a window of its own. */
export const web = {
  tabs: async () => (inApp ? invoke<boolean>("web_tabs") : false),
  on: (fn: (event: WebEvent) => void) => (inApp ? listen<WebEvent>("web", (e) => fn(e.payload)) : Promise.resolve(() => {})),
  show: (id: number, url: string, area: Area) => invoke("web_show", { id, url, area }),
  hide: (id: number) => invoke("web_hide", { id }),
  close: (id: number) => invoke("web_close", { id }),
  load: (id: number, url: string) => invoke("web_load", { id, url }),
  /** Where the page is now: a site may move without loading again. */
  address: (id: number) => invoke<string | null>("web_address", { id }),
  go: (id: number, step: "back" | "forward" | "reload") => invoke("web_go", { id, step }),
  /** Closes what was left from before the app's page was loaded again. */
  reset: async () => (inApp ? invoke("web_reset") : undefined),
};
