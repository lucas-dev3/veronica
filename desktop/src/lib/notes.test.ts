import { describe, expect, it, vi } from "vitest";
import { dataBytes, fileData, imageType, MAX_FILE, sizeText } from "./notes";

describe("fileData", () => {
  it("refuses a file over 10 MB without reading it", async () => {
    const arrayBuffer = vi.fn();
    await expect(fileData({ size: 10 * 1024 * 1024 + 1, arrayBuffer } as unknown as Blob)).rejects.toThrow("o arquivo passa de 10 MB");
    expect(arrayBuffer).not.toHaveBeenCalled();
  });

  it("takes a file of exactly 10 MB", async () => {
    const data = await fileData(new Blob([new Uint8Array(MAX_FILE)]));
    expect(data.length).toBe(Math.ceil(MAX_FILE / 3) * 4);
  });

  it("gives the bytes in base64, and they come back the same", async () => {
    const bytes = Uint8Array.from({ length: 70_000 }, (_, i) => i % 256);
    const data = await fileData(new Blob([bytes]));
    expect(dataBytes(data)).toEqual(bytes);
    expect(await fileData(new Blob(["Man"]))).toBe("TWFu");
  });
});

describe("imageType", () => {
  it("knows PNG, JPEG, GIF and WebP, whatever the case", () => {
    expect(["a.png", "a.JPG", "a.jpeg", "a.gif", "a.b.WebP"].map(imageType)).toEqual(["image/png", "image/jpeg", "image/jpeg", "image/gif", "image/webp"]);
  });

  it("takes nothing else for an image, SVG neither", () => {
    expect(["a.svg", "a.pdf", "png", "a.png.exe", "a.constructor", ""].map(imageType)).toEqual(["", "", "", "", "", ""]);
  });
});

describe("sizeText", () => {
  it("says bytes, KB and MB", () => {
    expect([0, 1023, 1024, 1536 * 1024, 10 << 20].map(sizeText)).toEqual(["0 B", "1023 B", "1 KB", "1,5 MB", "10,0 MB"]);
  });

  it("does not say 1024 KB", () => {
    expect(sizeText((1 << 20) - 1)).toBe("1,0 MB");
  });
});
