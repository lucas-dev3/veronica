import { describe, expect, it } from "vitest";
import { chips, typedChips } from "./mentions";

const people = [
  { path: "empresa/analista", name: "analista", color: "#111111" },
  { path: "vendas", name: "vendas", color: "#222222" },
];

describe("chips", () => {
  it("turns a call by name or by full path into a button to the agent", () => {
    const button = '<button type="button" class="mention" data-mention="empresa/analista" title="Abrir a conversa com Analista" style="--own:#111111">Analista</button>';
    expect(chips("<p>oi @analista e empresa/analista.</p>", people)).toBe(`<p>oi ${button} e ${button}.</p>`);
  });
  it("leaves a name said as a common word", () => {
    expect(chips("<p>as vendas da semana</p>", people)).toBe("<p>as vendas da semana</p>");
  });
  it("leaves code, links, attributes and longer words", () => {
    const html = '<pre><code>@vendas</code></pre><a href="mailto:x@vendas">@vendas</a><p>@vendasx a@vendas.com</p>';
    expect(chips(html, people)).toBe(html);
  });
});

describe("typedChips", () => {
  it("marks what was typed, without reading it as HTML", () => {
    const html = typedChips('<img src=x> @vendas\n```\n@vendas <b>\n```', people);
    expect(html.match(/data-mention/g)).toHaveLength(1);
    expect(html).toContain("&lt;img src=x&gt; <button");
    expect(html).toContain("```\n@vendas &lt;b&gt;\n```");
  });

  it("marks a skill called by /name next to a person, and not inside code", () => {
    const html = typedChips("/resumo @vendas `/resumo`", people, new Set(["resumo"]));
    expect(html.match(/class="skill"/g)).toHaveLength(1);
    expect(html).toContain("<i aria-hidden=\"true\"></i>resumo</span> <button");
    expect(html).toContain("`/resumo`");
  });
});
