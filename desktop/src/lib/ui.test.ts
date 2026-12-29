import { describe, expect, it } from "vitest";
import type { UiField } from "./protocol";
import { canSend, fieldError, formValues, initialDrafts } from "./ui";

const field = (type: UiField["type"], more: Partial<UiField> = {}): UiField => ({ name: "a", label: "A", type, options: ["x", "y"], ...more });
const required = (type: UiField["type"]) => field(type, { required: true });

describe("form", () => {
  it("starts each type empty, or with the value given", () => {
    const types: UiField["type"][] = ["text", "longtext", "number", "date", "boolean", "choice", "multichoice"];
    expect(initialDrafts(types.map((t) => field(t)))).toEqual(["", "", "", "", null, "", []]);
    const given = [
      field("text", { value: "oi" }),
      field("longtext", { value: "a\nb" }),
      field("number", { value: 2.5 }),
      field("date", { value: "2026-12-29" }),
      field("boolean", { value: false }),
      field("choice", { value: "y" }),
      field("multichoice", { value: ["x"] }),
    ];
    expect(initialDrafts(given)).toEqual(["oi", "a\nb", "2,5", "2026-12-29", false, "y", ["x"]]);
  });

  it("asks for a required field that is empty, and lets an optional one be", () => {
    const empty: [UiField["type"], Parameters<typeof fieldError>[1]][] = [
      ["text", "  "], ["longtext", "\n"], ["number", " "], ["date", ""], ["boolean", null], ["choice", ""], ["multichoice", []],
    ];
    for (const [type, draft] of empty) {
      expect(fieldError(required(type), draft), type).toBe("preencha este campo");
      expect(fieldError(field(type), draft), type).toBe("");
    }
  });

  it("takes what serves each type", () => {
    const good: [UiField["type"], Parameters<typeof fieldError>[1]][] = [
      ["text", "a"], ["longtext", "a\nb"], ["number", "-2,5"], ["number", "10"], ["number", "0.5"], ["date", "2028-02-29"], ["boolean", false], ["choice", "y"], ["multichoice", ["x", "y"]],
    ];
    for (const [type, draft] of good) expect(fieldError(required(type), draft), `${type} ${draft}`).toBe("");
  });

  it("says what does not serve the type", () => {
    for (const bad of ["dois", "1,2,3", "12a", "1e999", "0x10"]) expect(fieldError(field("number"), bad), bad).toBe("precisa ser um número");
    expect(fieldError(field("number"), "1.000")).toBe("use vírgula nos decimais, sem separar os milhares");
    for (const bad of ["29/12/2026", "2026-02-30", "12026-01-01"]) expect(fieldError(field("date"), bad), bad).toBe("precisa ser uma data válida");
    expect(fieldError(field("choice"), "z")).toBe("precisa ser uma das opções");
    expect(fieldError(field("multichoice"), ["x", "z"])).toBe("precisa ser uma das opções");
  });

  it("only lets an empty form wait", () => {
    const fields = [field("text"), field("boolean"), field("multichoice")];
    expect(canSend(fields, ["", null, []])).toBe(false);
    expect(canSend(fields, ["  ", null, []])).toBe(false);
    // "não" is an answer.
    expect(canSend(fields, ["", false, []])).toBe(true);
    expect(canSend(fields, ["", null, ["x"]])).toBe(true);
    // A wrong value is something to send: sending shows what is wrong.
    expect(canSend([field("number")], ["dois"])).toBe(true);
  });

  it("lets an empty form with a required field be tried, so its errors are told", () => {
    const fields = [field("text", { required: true }), field("date")];
    expect(canSend(fields, ["", ""])).toBe(true);
    // Trying it sends nothing, and says why beside the field.
    expect(formValues(fields, ["", ""])).toEqual({ values: null, errors: ["preencha este campo", ""] });
  });

  it("lets a form with a half typed date be tried, though it reads as empty", () => {
    const fields = [field("text"), field("date")];
    expect(canSend(fields, ["", ""], [false, true])).toBe(true);
    expect(canSend(fields, ["", ""], [false, false])).toBe(false);
  });

  it("sends the values as the engine takes them, without the empty ones", () => {
    const fields = [
      field("text", { name: "t" }),
      field("longtext", { name: "l" }),
      field("number", { name: "n" }),
      field("date", { name: "d" }),
      field("boolean", { name: "b" }),
      field("choice", { name: "c" }),
      field("multichoice", { name: "m" }),
      field("text", { name: "vazio" }),
    ];
    expect(formValues(fields, ["oi", "a\nb", "2,5", "2026-12-29", false, "y", ["y", "x"], " "])).toEqual({
      values: { t: "oi", l: "a\nb", n: 2.5, d: "2026-12-29", b: false, c: "y", m: ["x", "y"] },
      errors: ["", "", "", "", "", "", "", ""],
    });
  });

  it("gives no values while a field is wrong, and tells which", () => {
    const fields = [field("text", { name: "t", required: true }), field("number", { name: "n" })];
    expect(formValues(fields, ["", "x"])).toEqual({ values: null, errors: ["preencha este campo", "precisa ser um número"] });
  });

  it("keeps any name the agent gave a field", () => {
    const { values } = formValues([field("text", { name: "__proto__" })], ["a"]);
    expect(JSON.stringify(values)).toBe('{"__proto__":"a"}');
  });
});
