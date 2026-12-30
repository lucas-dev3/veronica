// One xterm per terminal, alive while the terminal is, in a box of its own that
// goes wherever it is shown. Only imported by import(): nothing of the terminal
// is loaded before the first one.

import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { appKeeps, clipboardAction } from "./terminals";

type Send = (method: string, params: object) => void;
type View = { term: Terminal; fit: FitAddon; box: HTMLDivElement; ended?: boolean };

const views = new Map<number, View>();

/** A key with the focus in a terminal: false when xterm must leave it alone. */
export function pressed(term: Pick<Terminal, "hasSelection" | "getSelection">, e: KeyboardEvent): boolean {
  const action = clipboardAction(e);
  if (!action) return !appKeeps(e);
  if (action === "copy") {
    e.preventDefault();
    if (e.type === "keydown" && term.hasSelection()) void navigator.clipboard.writeText(term.getSelection());
  }
  // SPEC_DEVIATION: design.md reads the clipboard to paste.
  // Reason: the webview may not read it; left alone, it pastes on this key itself.
  return false;
}

function emulator() {
  const term = new Terminal({
    scrollback: 5000,
    fontFamily: "ui-monospace, 'Cascadia Code', Consolas, 'DejaVu Sans Mono', monospace",
    fontSize: 13,
    cursorBlink: true,
    // The colors programs ask for stay readable in the light theme.
    minimumContrastRatio: 4.5,
  });
  const fit = new FitAddon();
  term.loadAddon(fit);
  return { term, fit };
}

/** The lines and columns that fit in `host`: the shell starts with them, and
 * does not have to draw its prompt again. */
export function measure(host: HTMLElement): { cols: number; rows: number } | undefined {
  const { term, fit } = emulator();
  const box = document.createElement("div");
  box.style.height = "100%";
  host.append(box);
  term.open(box);
  const size = fit.proposeDimensions();
  term.dispose();
  box.remove();
  return size;
}

/** Before anything is written to it. */
export function create(id: number, send: Send, size?: { cols: number; rows: number }) {
  const { term, fit } = emulator();
  if (size) term.resize(size.cols, size.rows);
  term.onData((data) => views.get(id)?.ended || send("terminal.input", { id, data }));
  term.onResize(({ cols, rows }) => send("terminal.resize", { id, cols, rows }));
  term.attachCustomKeyEventHandler((e) => pressed(term, e));
  const box = document.createElement("div");
  box.style.height = "100%";
  views.set(id, { term, fit, box });
}

export const instance = (id: number) => views.get(id)?.term;

/** `bytes` is what the engine counted, confirmed once the screen took it. */
export function write(id: number, data: string, bytes: number, ack: (bytes: number) => void) {
  const view = views.get(id);
  // Nobody will draw it: the shell is not left waiting.
  if (!view) return ack(bytes);
  view.term.write(data, () => ack(bytes));
}

/** The shell is gone: the line says so, after its output, and no key is sent. */
export function end(id: number, text: string) {
  const view = views.get(id);
  if (!view) return;
  view.ended = true;
  view.term.options.cursorBlink = false;
  // And the cursor goes: nothing is typed there.
  view.term.write(`\r\n${text}\r\n\x1b[?25l`);
}

export function attach(id: number, host: HTMLElement) {
  const view = views.get(id);
  if (!view || view.box.parentElement === host) return;
  host.replaceChildren(view.box);
  if (!view.term.element) view.term.open(view.box);
  recolor();
  fit(id);
}

/** As many lines and columns as fit; a hidden one keeps what it had. */
export function fit(id: number) {
  const view = views.get(id);
  if (view?.box.clientHeight) view.fit.fit();
}

export const focus = (id: number) => views.get(id)?.term.focus();

/** The theme of the app, read from the box the terminal is in. */
export function recolor() {
  for (const { term, box } of views.values()) {
    if (!box.parentElement) continue;
    const { color, backgroundColor } = getComputedStyle(box.parentElement);
    term.options.theme = { foreground: color, background: backgroundColor, cursor: color, cursorAccent: backgroundColor, selectionBackground: "#8886" };
  }
}

export function dispose(id: number) {
  const view = views.get(id);
  view?.term.dispose();
  view?.box.remove();
  views.delete(id);
}
