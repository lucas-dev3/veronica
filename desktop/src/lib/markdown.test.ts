import { describe, expect, it } from "vitest";
import { render, renderDoc } from "./markdown";

describe("markdown", () => {
  it("renders what agents write", () => {
    expect(render("**oi**\n\n1. um")).toContain("<strong>oi</strong>");
    expect(render("**oi**\n\n1. um")).toContain("<ol>");
  });

  it("shows HTML as text", () => {
    const out = render('<img src=x onerror="alert(1)"><script>alert(1)</script>');
    expect(out).not.toMatch(/<(img|script)/);
    expect(out).toContain("&lt;script&gt;");
  });

  it("loads nothing from anywhere", () => {
    expect(render("![x](https://evil.example/p.png)")).not.toContain("<img");
  });

  it("makes no link that runs code", () => {
    for (const url of ["javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "vbscript:x"]) {
      expect(render(`[clique](${url})`)).not.toContain("href");
    }
    expect(render("[site](https://example.com)")).toContain('href="https://example.com"');
  });
});

describe("markdown of a card", () => {
  it("draws the task items as boxes that only show", () => {
    const out = renderDoc("- [ ] um\n- [x] dois");
    expect(out).toContain('<input type="checkbox" disabled> um');
    expect(out).toContain('<input type="checkbox" disabled checked> dois');
  });

  it("loads nothing and runs nothing, as in the chat", () => {
    expect(renderDoc("![x](https://evil.example/p.png)")).not.toContain("<img");
    expect(renderDoc("[clique](javascript:alert(1))")).not.toContain("href");
    expect(renderDoc("<script>alert(1)</script>")).not.toContain("<script");
  });

  it("leaves brackets outside a list, and HTML, as text", () => {
    expect(renderDoc("[ ] solto")).not.toContain("<input");
    expect(renderDoc('- [ ] <img src=x onerror="a()">')).not.toContain("<img");
  });
});
