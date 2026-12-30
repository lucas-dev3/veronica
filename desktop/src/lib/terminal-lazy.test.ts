/// <reference types="vite/client" />
import { describe, expect, it } from "vitest";

const sources = import.meta.glob(["../**/*.{ts,svelte}", "!../**/*.test.ts"], { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const named = Object.fromEntries(Object.entries(sources).map(([path, text]) => [path.replace(/^\.\//, "lib/").replace(/^\.\.\//, ""), text]));
/** What a file imports at the start: not by import(), nor only for the types. */
const startImports = (file: string) => [...named[file].matchAll(/^\s*import (?!type )(?:[^"()]*? from )?"([^"]+)"/gm)].map((m) => m[1]);

describe("terminal loading", () => {
  // The two parts that only an import() may bring.
  const lazy = ["lib/terminal-view.ts", "components/TerminalPanel.svelte", "components/TerminalTab.svelte"];

  it("TERM-20 nothing loaded at the start brings the emulator or the panel", () => {
    const bring = Object.keys(named).filter((f) => !lazy.includes(f) && startImports(f).some((from) => /@xterm\/|\/terminal-view$|\/Terminal(Panel|Tab)\.svelte$/.test(from)));
    expect(bring).toEqual([]);
  });

  it("TERM-20 the check sees the imports there are", () => {
    expect(Object.keys(named)).toContain("App.svelte");
    expect(startImports("components/TerminalPanel.svelte")).toContain("../lib/terminal-view");
    expect(startImports("lib/terminal-view.ts")).toContain("@xterm/xterm");
  });
});
