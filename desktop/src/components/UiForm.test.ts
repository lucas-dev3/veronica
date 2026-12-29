// What the send button of a form allows before anything is typed.
import { render } from "svelte/server";
import { describe, expect, it } from "vitest";
import type { UiField } from "../lib/protocol";
import UiForm from "./UiForm.svelte";

const button = (fields: UiField[]) => {
  const props = { form: { id: "f", title: "F", fields }, send: async () => "", dismiss: async () => true };
  return render(UiForm, { props }).body.match(/<button type="submit"[^>]*>/)![0];
};

describe("form send button", () => {
  it("can be tried with a required field empty", () => {
    expect(button([{ name: "a", label: "A", type: "text", required: true }])).not.toContain("disabled");
  });

  it("waits while every field is optional and empty", () => {
    expect(button([{ name: "a", label: "A", type: "text" }])).toContain("disabled");
  });
});

// The same rule as the card's (spec "catalog", criteria 4 and 5).
describe("form text from the model", () => {
  const hostile = ["<img src=http://x>", "<script>alert(1)</script>", "![a](http://x)"];

  it.each(hostile)("shows %s without interpreting it, wherever the model writes", (text) => {
    const at = (place: string) => `${place} ${text}`;
    const form = {
      id: "f",
      title: at("titulo"),
      fields: [
        { name: "a", label: at("rotulo"), help: at("ajuda"), type: "text", value: at("valor") },
        { name: "b", label: at("escolha"), type: "choice", options: [at("opcao")] },
        { name: "c", label: at("varias"), type: "multichoice", options: [at("item")] },
      ] as UiField[],
    };
    const { body } = render(UiForm, { props: { form, send: async () => "", dismiss: async () => true } });
    for (const place of ["titulo", "rotulo", "ajuda", "valor", "escolha", "opcao", "varias", "item"]) expect(body).toContain(place);
    expect(body).not.toMatch(/<(img|script)\b/i);
  });
});
