import { expect, test, describe, it } from "vitest";
import { marks } from "./app-marks";
import { about, appState, categories, category, count, examples, matching, shelves, type App, type Tab, appTool, filled, visible, type Field, accounts, baseOf, cards, label, together, users, ruleName, usable } from "./apps";
import { initial, reduce } from "./state";

const app = (state: App["state"], reason = ""): App => ({ id: "linear", name: "Linear", state, reason });

test("says how each app is, with the reason of an error", () => {
  expect(appState(app("disconnected"))).toBe("Desconectado");
  expect(appState(app("connected"))).toBe("Conectado");
  expect(appState(app("error", "o serviço não respondeu"))).toBe("Erro: o serviço não respondeu");
  expect(appState(app("error"))).toBe("Erro: não deu para usar o app");
});

test("each app of the catalog says what it is", () => {
  for (const id of Object.keys(marks)) {
    expect(about(id)).not.toBe("");
    expect(categories).toContain(category(id));
  }
  expect(Object.keys(marks)).toHaveLength(29);
  expect(about("outro")).toBe("");
});

const store: App[] = [
  { id: "atlassian", name: "Atlassian", state: "disconnected", reason: "" },
  { id: "notion", name: "Notion", state: "error", reason: "x" },
  { id: "linear", name: "Linear", state: "connected", reason: "" },
  { id: "miro", name: "Miro", state: "disconnected", reason: "" },
];
const ids = (list: App[]) => list.map((a) => a.id);
const names = (tab: Tab) => shelves(store, tab).map((s) => [s.title, ids(s.apps)]);

test("groups by category, with who has a login first in each", () => {
  expect(names("all")).toEqual([["Produtividade", ["atlassian"]], ["Documentos", ["notion"]], ["Design", ["miro"]], ["Desenvolvimento", ["linear"]]]);
  const two: App[] = [{ id: "trello", name: "Trello", state: "disconnected", reason: "" }, { id: "clickup", name: "ClickUp", state: "connected", reason: "" }];
  expect(ids(shelves(two, "all")[0].apps)).toEqual(["clickup", "trello"]);
  const unknown: App[] = [{ id: "novo", name: "Novo", state: "disconnected", reason: "" }, { id: "mcp-banco-1a2b", name: "banco", state: "connected", reason: "" }];
  expect(shelves(unknown, "all").map((s) => s.title)).toEqual(["Meus servidores", "Outros"]);
});

test("each tab shows and counts its own", () => {
  expect(names("connected")).toEqual([["Desenvolvimento", ["linear"]]]);
  expect(names("attention")).toEqual([["Documentos", ["notion"]]]);
  expect(names("available")).toEqual([["Produtividade", ["atlassian"]], ["Design", ["miro"]]]);
  expect((["all", "connected", "attention", "available"] as const).map((tab) => count(store, tab))).toEqual([4, 1, 1, 2]);
});

test("every app set up in the store has its logo", () => {
  for (const id of ["grafana", "datadog", "kafka", "sentry", "meta"]) expect(marks[id]).toBeDefined();
});

test("searches name, description and category, with or without accents", () => {
  expect(ids(matching(store, "jira", null))).toEqual(["atlassian"]);
  expect(ids(matching(store, "pagINAS", null))).toEqual(["atlassian", "notion"]);
  expect(ids(matching(store, "", "Design"))).toEqual(["miro"]);
  expect(ids(matching(store, "nada disso", null))).toEqual([]);
});

test("every app of the store has three example requests", () => {
  const all = "atlassian clickup monday trello todoist fireflies granola notion coda dropbox canva miro linear vercel netlify supabase neon stripe zapier".split(" ");
  expect(all.map((id) => new Set(examples(id)).size)).toEqual(all.map(() => 3));
  expect(examples("outro")).toEqual([]);
});

describe("the form of an app", () => {
  const field = (key: string, more: Partial<Field> = {}): Field => ({ key, label: key, hint: "", secret: false, required: false, options: [], when: [], value: "", kept: false, ...more });
  const fields = [field("kind"), field("url", { required: true, when: [["kind", ["url"]]] }), field("command", { required: true, when: [["kind", ["command"]]] })];

  it("shows the fields of the choice and asks for the required ones", () => {
    const shown = visible(fields, { kind: "url" });
    expect(shown.map((f) => f.key)).toEqual(["kind", "url"]);
    expect(filled(shown, { kind: "url", url: " " })).toBe(false);
    expect(filled(shown, { kind: "url", url: "https://a.com" })).toBe(true);
  });

  it("does not ask again for a key that is kept", () => {
    expect(filled([field("token", { required: true, kept: true })], { token: "" })).toBe(true);
  });

  it("names the tools of a server of the user's own", () => {
    expect(appTool("mcp-meu-banco__ler")).toEqual({ app: "meu-banco", tool: "ler" });
    expect(category("mcp-meu-banco")).toBe("Meus servidores");
  });
});

const linear = (id: string, state: App["state"], more: Partial<App> = {}): App => ({ id, name: "Linear", state, reason: "", ...more });
const two = [linear("linear", "disconnected"), linear("notion", "connected", { name: "Notion" }), linear("linear_2", "connected", { of: "linear", account: "Pessoal" })];

test("reads an account by its app and its name", () => {
  expect([baseOf("linear_2"), baseOf("linear"), baseOf("mcp-banco-1a2b"), baseOf("a_b")]).toEqual(["linear", "linear", "mcp-banco-1a2b", "a_b"]);
  expect(label(two[2])).toBe("Linear · Pessoal");
  expect(label(two[0])).toBe("Linear");
  expect(appTool("linear_2__create_issue")).toEqual({ app: "Linear", tool: "create_issue" });
});

test("keeps the accounts of an app together and the store with one card each", () => {
  expect(accounts(two, "linear").map((a) => a.id)).toEqual(["linear", "linear_2"]);
  expect(together(two).map((a) => a.id)).toEqual(["linear", "linear_2", "notion"]);
  expect(cards(two).map((a) => [a.id, a.state])).toEqual([["linear", "connected"], ["notion", "connected"]]);
  const broken = [linear("linear", "connected"), linear("linear_2", "error", { of: "linear", reason: "x" })];
  expect(cards(broken)[0]).toMatchObject({ state: "error", reason: "x" });
});

test("counts an agent once however many accounts it has", () => {
  // linear_3 was removed: who only had it uses nothing.
  expect(users({ ana: ["linear", "linear_2"], bia: ["linear_2"], caio: ["linear_3"], duda: ["notion"] }, ["linear", "linear_2"])).toBe(2);
});

test("says which account a rule of always is for", () => {
  expect(ruleName("linear_2__create_issue", two)).toBe("Linear · Pessoal: create_issue");
  expect(ruleName("linear__create_issue", two)).toBe("Linear: create_issue");
  // Removed since: still read as its app.
  expect(ruleName("linear_3__create_issue", two)).toBe("Linear: create_issue");
  expect(ruleName("outra", two)).toBe("outra");
});

test("an added account serves requests while the first is out", () => {
  expect(usable(two, "linear")).toEqual(["linear_2"]);
  expect(usable(two, "vercel")).toEqual([]);
});
