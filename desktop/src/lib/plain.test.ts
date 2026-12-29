import { describe, expect, it } from "vitest";
import { plain, plainLine } from "./plain";

describe("plain", () => {
  it("writes by number what turns the reading around", () => {
    for (const code of [0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069]) {
      expect(plain(`a${String.fromCodePoint(code)}b`)).toBe(`a⟨U+${code.toString(16).toUpperCase()}⟩b`);
    }
  });

  it("keeps a name in its line", () => {
    expect(plain("a.md\nSKILL.md\r\t\u2028\u0000")).toBe("a.md⟨U+000A⟩SKILL.md⟨U+000D⟩⟨U+0009⟩⟨U+2028⟩⟨U+0000⟩");
  });

  it("writes by number what draws nothing", () => {
    const hidden = [0x00ad, 0x034f, 0x061c, 0x115f, 0x1160, 0x180e, 0x200b, 0x200c, 0x200d, 0x200e, 0x200f, 0x2060, 0x2061, 0x2062, 0x2063, 0x2064, 0x206a, 0x206f, 0x2800, 0x3164, 0xfe00, 0xfe0f, 0xfeff, 0xffa0, 0xe0000, 0xe0001, 0xe0041, 0xe007f];
    for (const code of hidden) {
      expect(plain(`a${String.fromCodePoint(code)}b`)).toBe(`a⟨U+${code.toString(16).toUpperCase().padStart(4, "0")}⟩b`);
    }
  });

  it("keeps accents and emoji, the joined ones too", () => {
    for (const text of ["ação à é ñ", "cafe\u0301", "🙂 🚀", "❤️", "👩‍💻", "👨‍👩‍👧", "🏳️‍🌈", "👍🏽", "🧑🏽‍🚒", "1️⃣", "🇧🇷"]) {
      expect(plain(text)).toBe(text);
      expect(plainLine(text)).toBe(text);
    }
  });

  it("does not keep a joiner or a variant outside an emoji", () => {
    expect(plain("👩\u200Dx")).toBe("👩⟨U+200D⟩x");
    expect(plain("x\u200D👩")).toBe("x⟨U+200D⟩👩");
    expect(plain("1\uFE0F.md")).toBe("1⟨U+FE0F⟩.md");
  });

  it("says how long a run of spaces is instead of drawing it", () => {
    expect(plain(`a.md${" ".repeat(200)}.exe`)).toBe("a.md⟨200 espaços⟩.exe");
    expect(plain("a\u00A0\u3000\u2003b")).toBe("a⟨3 espaços⟩b");
    expect(plain("um  dois.md")).toBe("um  dois.md");
    expect(plainLine("um.    dois")).toBe("um. dois");
  });

  it("leaves common text as it is", () => {
    expect(plain("ref/ção 1 (dois).md")).toBe("ref/ção 1 (dois).md");
  });

  it("joins the lines of a description", () => {
    expect(plainLine(" Resume textos. \n\n  Use sempre.\u202E\n")).toBe("Resume textos. Use sempre.⟨U+202E⟩");
  });
});
