// Every text of a card comes from the model: it is shown, never read as HTML,
// and it loads nothing (spec "catalog", criteria 4 and 5).
import { render } from "svelte/server";
import { describe, expect, it } from "vitest";
import UiBlocks from "./UiBlocks.svelte";

const hostile = ["<img src=http://x>", "<script>alert(1)</script>", "![a](http://x)"];

describe("card", () => {
  it.each(hostile)("shows %s without interpreting it, wherever the model writes", (text) => {
    // Each place says where it is, to tell that it was drawn at all.
    const at = (place: string) => `${place} ${text}`;
    const { body } = render(UiBlocks, {
      props: {
        title: at("titulo"),
        blocks: [
          { type: "text", text: at("texto") },
          { type: "fields", items: [{ label: at("rotulo"), value: at("valor") }] },
          { type: "table", columns: [at("coluna")], rows: [[at("celula")]] },
        ],
      },
    });
    for (const place of ["titulo", "texto", "rotulo", "valor", "coluna", "celula"]) expect(body).toContain(place);
    expect(body).not.toMatch(/<(img|script)\b/i);
  });
});
