// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from "vitest";
import { add, fit, payload, shrink } from "./files";

const file = (name: string, size: number, type = "") => new File([new Uint8Array(size)], name, { type });
const names = (files: File[]) => files.map((f) => f.name);

describe("fit", () => {
  it("draws down only what passes 2000 px on the longer side", () => {
    expect(fit(2000, 900)).toBeNull();
    expect(fit(4000, 1000)).toEqual({ width: 2000, height: 500 });
    expect(fit(1000, 8000)).toEqual({ width: 250, height: 2000 });
    expect(fit(9000, 1)).toEqual({ width: 2000, height: 1 });
  });
});

describe("shrink", () => {
  afterEach(() => void vi.restoreAllMocks());
  afterEach(() => void vi.unstubAllGlobals());

  /** A browser that opens any image with this size, and writes what it can. */
  function draws(width: number, height: number) {
    const made: number[][] = [];
    vi.stubGlobal("createImageBitmap", async () => ({ width, height }));
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({ drawImage: () => {} } as never);
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(function (this: HTMLCanvasElement, done, type) {
      made.push([this.width, this.height]);
      done(new Blob(["x"], { type: type === "image/gif" ? "image/png" : type }));
    });
    return made;
  }

  it("leaves a text file and a small image as they are", async () => {
    const made = draws(2000, 100);
    for (const given of [file("a.txt", 3, "text/plain"), file("a.png", 3, "image/png")]) expect(await shrink(given)).toBe(given);
    expect(made).toEqual([]);
  });
  it("draws a large image down to 2000 px, in its format", async () => {
    const made = draws(4000, 1000);
    const small = await shrink(file("a.jpg", 30, "image/jpeg"));
    expect(made).toEqual([[2000, 500]]);
    expect([small.name, small.type, small.size]).toEqual(["a.jpg", "image/jpeg", 1]);
  });
  it("draws a large GIF down as a PNG", async () => {
    draws(3000, 3000);
    const small = await shrink(file("a.gif", 30, "image/gif"));
    expect([small.name, small.type]).toEqual(["a.png", "image/png"]);
  });
});

describe("add", () => {
  it("takes up to five", () => {
    const held = [1, 2, 3, 4].map((n) => file(`${n}.txt`, 1));
    const { files, errors } = add(held, [file("5.txt", 1), file("6.txt", 1)]);
    expect(names(files)).toEqual(["1.txt", "2.txt", "3.txt", "4.txt", "5.txt"]);
    expect(errors).toEqual(["6.txt: são até 5 anexos por mensagem"]);
  });
  it("refuses what passes the limit of its kind, and keeps the rest", () => {
    const { files, errors } = add([], [file("g.png", (5 << 20) + 1), file("l.txt", (100 << 10) + 1), file("ok.png", 200 << 10)]);
    expect(names(files)).toEqual(["ok.png"]);
    expect(errors).toEqual(["g.png: a imagem passa de 5 MB", "l.txt: o arquivo passa de 100 KB"]);
  });
  it("keeps the message under 10 MB", () => {
    const { files, errors } = add([], [file("1.png", 4 << 20), file("2.png", 4 << 20), file("3.png", 4 << 20)]);
    expect(names(files)).toEqual(["1.png", "2.png"]);
    expect(errors).toEqual(["3.png: os anexos passam de 10 MB na mensagem"]);
  });
});

describe("payload", () => {
  it("gives the name and the bytes in base64", async () => {
    expect(await payload([new File(["um"], "n.txt")])).toEqual([{ name: "n.txt", data: "dW0=" }]);
  });
});
