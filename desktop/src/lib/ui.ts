// What a form holds while it is filled, and what of it can be sent. The engine
// checks again (engine/src/ui.rs): this is only to say it beside the field.
import type { UiField } from "./protocol";

/** What a control holds: a number is typed as text, a yes or no starts unsaid. */
export type Draft = string | boolean | string[] | null;

// By position, not by name: the names are the agent's.
export const initialDrafts = (fields: UiField[]): Draft[] =>
  fields.map(({ type, value }) => {
    if (type === "boolean") return typeof value === "boolean" ? value : null;
    if (type === "multichoice") return Array.isArray(value) ? [...value] : [];
    if (type === "number") return value === undefined ? "" : String(value).replace(".", ",");
    return typeof value === "string" ? value : "";
  });

const empty = (draft: Draft) => draft === null || (Array.isArray(draft) ? !draft.length : typeof draft === "string" && !draft.trim());

function isDate(text: string) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(text)) return false;
  const at = new Date(`${text}T00:00:00Z`);
  // A day the month does not have is read as one of the next.
  return !Number.isNaN(at.getTime()) && at.toISOString().startsWith(text);
}

const number = (text: string) => Number(text.trim().replace(",", "."));

function wrong({ type, options = [] }: UiField, draft: Draft): string {
  if (type === "number") {
    const text = String(draft).trim();
    // "1.000" is a thousand to who writes it, and one to who reads it.
    if (/^[+-]?[1-9]\d{0,2}(\.\d{3})+$/.test(text)) return "use vírgula nos decimais, sem separar os milhares";
    return /^[+-]?(\d+([.,]\d+)?|[.,]\d+)(e[+-]?\d+)?$/i.test(text) && Number.isFinite(number(text)) ? "" : "precisa ser um número";
  }
  if (type === "date") return isDate(String(draft)) ? "" : "precisa ser uma data válida";
  const picked = type === "choice" ? [String(draft)] : type === "multichoice" ? (draft as string[]) : [];
  return picked.every((p) => options.includes(p)) ? "" : "precisa ser uma das opções";
}

/** Why the field cannot be sent as it is; "" when it can. */
export const fieldError = (field: UiField, draft: Draft): string => (empty(draft) ? (field.required ? "preencha este campo" : "") : wrong(field, draft));

/**
 * An answer with nothing in it is not one, so a form of optional fields waits for
 * something. With a required field, or a date half typed (`half`, which reads as
 * empty), trying to send is how the errors are told.
 */
export const canSend = (fields: UiField[], drafts: Draft[], half: boolean[] = []) => fields.some((field, i) => field.required || half[i] || !empty(drafts[i]));

function value({ type, options = [] }: UiField, draft: Draft) {
  if (type === "number") return number(String(draft));
  // In the order of the form, not of the clicks.
  if (type === "multichoice") return options.filter((o) => (draft as string[]).includes(o));
  return draft;
}

/** The values as form.send takes them, or null while a field is wrong. */
export function formValues(fields: UiField[], drafts: Draft[]) {
  const errors = fields.map((field, i) => fieldError(field, drafts[i]));
  const filled = fields.flatMap((field, i) => (empty(drafts[i]) ? [] : [[field.name, value(field, drafts[i])] as const]));
  return { values: errors.some(Boolean) ? null : Object.fromEntries(filled), errors };
}
