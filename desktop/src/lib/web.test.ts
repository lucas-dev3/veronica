import { describe, expect, it } from "vitest";
import { placer, tabbable, hostOf, pageAsks, typed } from "./web";

const fake = () => {
  const calls: string[] = [];
  return {
    calls,
    api: {
      show: async (r: { x: number; width: number }) => void calls.push(`show ${r.x} ${r.width}`),
      hide: async () => void calls.push("hide"),
      close: async () => void calls.push("close"),
    },
  };
};
const rect = { x: 10, y: 20, width: 300, height: 200 };

describe("web tabs", () => {
  it("takes into a tab only sites outside this computer", () => {
    expect(tabbable("https://example.com/a")).toBe(true);
    expect(tabbable("HTTP://example.com")).toBe(true);
    for (const url of ["mailto:a@b.com", "http://localhost:3000", "http://app.localhost./", "http://127.0.0.1:8000", "http://127.1.2.3/", "http://0.0.0.0/", "http://[::1]/", "http://[::]/", "http://[::ffff:127.0.0.1]:3000/", "http://[::ffff:0.0.0.0]/", "file:///etc/passwd", "nada"]) {
      expect(tabbable(url), url).toBe(false);
    }
  });

  it("lets only the page in front open another, and not in a burst", () => {
    const may = pageAsks();
    expect(may(1, 2, 1000)).toBe(false);
    expect(may(1, undefined, 1000)).toBe(false);
    expect(may(1, 1, 1000)).toBe(true);
    expect(may(1, 1, 1999)).toBe(false);
    expect(may(1, 1, 2000)).toBe(true);
  });

  it("names a tab with no title by its host", () => {
    expect(hostOf("https://docs.example.com/x?y")).toBe("docs.example.com");
  });

  it("creates the page only when there is room for it, and tells only what changed", async () => {
    const { calls, api } = fake();
    const p = placer(api);
    await p.place(null);
    await p.place(rect);
    await p.place({ ...rect });
    await p.place({ ...rect, x: 50 });
    await p.place({ ...rect, width: 0 });
    await p.place(null);
    await p.place({ ...rect, x: 50 });
    expect(calls).toEqual(["show 10 300", "show 50 300", "hide", "show 50 300"]);
  });

  it("closes after what was still on the way, and shows nothing afterwards", async () => {
    const { calls, api } = fake();
    let release!: () => void;
    const p = placer({ ...api, show: (r) => new Promise<void>((done) => (release = () => void api.show(r).then(done))) });
    void p.place(rect);
    const closed = p.close();
    await Promise.resolve();
    expect(calls).toEqual([]);
    release();
    await closed;
    await p.place({ ...rect, x: 99 });
    expect(calls).toEqual(["show 10 300", "close"]);
  });

  it("tells the failure and tries again at the next change", async () => {
    const { calls, api } = fake();
    let fail = true;
    const p = placer({ ...api, show: async (r) => (fail ? Promise.reject(new Error("sem webview")) : api.show(r)) });
    await expect(p.place(rect)).rejects.toThrow("sem webview");
    fail = false;
    await p.place({ ...rect, x: 11 });
    expect(calls).toEqual(["show 11 300"]);
  });
});

describe("the address typed in a tab", () => {
  it("takes a site with or without the scheme", () => {
    expect(typed(" example.com/a?b=1 ")).toBe("https://example.com/a?b=1");
    expect(typed("http://example.com")).toBe("http://example.com/");
    expect(typed("localhost:3000/x")).toBe("https://localhost:3000/x");
  });

  it("refuses what is not the address of a page", () => {
    for (const text of ["", "  ", "duas palavras", "javascript:alert(1)", "file:///etc/passwd", "mailto:a@b.com", "https://"]) expect(typed(text), text).toBeNull();
  });
});
