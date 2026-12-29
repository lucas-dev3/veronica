import { describe, expect, it } from "vitest";
import type { Agent, Entry } from "./protocol";
import { access, answersFor, blocks, busy, failureText, groups, moveSpace, startAgent, preview, shortTime, slug, displayName, see, unseen, starred, toolsSummary, toolSteps, toolRunning, thoughtLine, folderName, elapsed, starters } from "./view";

const agent = (a: Partial<Agent>): Agent => ({ path: "ana", name: "ana", state: "parado", ...a });

describe("view", () => {
  it("groups the agents by space, the loose ones first", () => {
    const list = [
      agent({ path: "veronica", name: "veronica" }),
      agent({ path: "empresa/redator", name: "redator", space: "empresa" }),
    ];
    expect(groups(list, [{ path: "empresa" }, { path: "vazio" }], "").map((g) => [g.space, g.agents.map((a) => a.name)])).toEqual([
      ["", ["veronica"]],
      ["empresa", ["redator"]],
      ["vazio", []],
    ]);
    expect(groups(list, [], "REDA").map((g) => g.space)).toEqual(["empresa"]);
  });

  it("puts the spaces in the order chosen, the new ones after them", () => {
    const list = ["a", "b", "c"].map((space) => agent({ path: `${space}/x`, space })).concat(agent({}));
    expect(groups(list, [], "", ["b"]).map((g) => g.space)).toEqual(["", "b", "a", "c"]);
  });

  it("keeps the favorites apart from the rest of the list", () => {
    const list = [agent({ path: "x/a", name: "a", space: "x" }), agent({ path: "x/b", name: "b", space: "x" }), agent({ path: "solto" })];
    expect(starred(list, "", ["solto", "x/b"]).map((a) => a.path)).toEqual(["x/b", "solto"]);
    expect(starred(list, "SOL", ["solto", "x/b"]).map((a) => a.path)).toEqual(["solto"]);
    expect(groups(list, [], "", [], ["solto", "x/b"]).map((g) => [g.space, g.agents.map((a) => a.path)])).toEqual([["x", ["x/a"]]]);
  });

  it("does not call empty a space whose agents are elsewhere", () => {
    const list = [agent({ path: "x/a", space: "x" }), agent({ path: "y/z/b", space: "y/z" })];
    expect(groups(list, [{ path: "y" }], "", [], ["x/a"]).map((g) => g.space)).toEqual(["y/z"]);
  });

  it("turns what was typed into a name", () => {
    expect(slug("Ações de Vendas!")).toBe("acoes-de-vendas-");
    expect(slug("  Time 1")).toBe("time-1");
  });

  it("finds an agent by what it answers for", () => {
    const list = [agent({ path: "ana", responsabilidade: "Vendas" }), agent({ path: "bia" })];
    expect(groups(list, [], "vend")[0].agents.map((a) => a.path)).toEqual(["ana"]);
  });

  it("writes names as they are read", () => {
    expect(["maria-hill", "c-3po", "alpha-5", "a-maquina"].map(displayName)).toEqual(["Maria Hill", "C-3po", "Alpha-5", "A Maquina"]);
  });

  it("tells what is new since the agent was last seen", () => {
    const before = agent({ lastAt: "2026-12-01T10:00:00Z" });
    const after = agent({ lastAt: "2026-12-01T11:00:00Z" });
    const seen = see({}, [before]);
    expect(unseen(before, seen)).toBe(false);
    expect(unseen(after, seen)).toBe(true);
    expect(unseen(after, see(seen, [after], "ana"))).toBe(false);
    expect(see(seen, [before])).toBe(seen);
  });

  it("moves a space to where it is dropped", () => {
    expect(moveSpace(["a", "b", "c"], "c", "a")).toEqual(["c", "a", "b"]);
    expect(moveSpace(["a", "b", "c"], "a", "c")).toEqual(["b", "c", "a"]);
    expect(moveSpace(["a", "b"], "x", "a")).toEqual(["a", "b"]);
  });

  it("starts a conversation with the last agent used, or with veronica", () => {
    const list = [agent({ path: "a" }), agent({ path: "veronica", fixed: true })];
    expect(startAgent(list, "a")?.path).toBe("a");
    expect(startAgent(list, "apagado")?.path).toBe("veronica");
    expect(startAgent([agent({ path: "a" })], null)?.path).toBe("a");
    expect(startAgent([], null)).toBeUndefined();
  });

  it("previews what matters most about an agent", () => {
    expect(preview(agent({ state: "esperando você", last: "Qual formato?" }))).toEqual({ text: "Qual formato?", attention: true });
    expect(preview(agent({ state: "trabalhando", last: "Lendo", lastTool: "read_file" }))).toEqual({ text: "Lendo", attention: false });
    expect(preview(agent({ state: "aguardando vaga" })).text).toBe("Na fila");
    expect(preview(agent({ description: "Escreve" })).text).toBe("Escreve");
    expect(preview(agent({ responsabilidade: "Textos" })).text).toBe("Pronto para começar");
    expect(preview(agent({ state: "com falha" })).text).toBe("com falha");
  });

  it("says that an agent is open elsewhere", () => {
    expect(preview(agent({ state: "ocupado (outra Veronica)", last: "antes" })).text).toBe("Aberto em outra Veronica");
  });

  it("knows when an agent can be stopped", () => {
    expect(["trabalhando", "aguardando vaga", "em espera"].map(busy)).toEqual([true, true, true]);
    expect(["parado", "terminou", "com falha", "esperando você", "ocupado (outra Veronica)"].map(busy)).toEqual([false, false, false, false, false]);
  });

  it("gathers the tool calls in a row", () => {
    const e: Entry[] = [
      { kind: "user", text: "oi" },
      { kind: "tool", name: "read_file", text: '{"path":"vendas/semana.csv"}' },
      { kind: "tool", name: "read_file", text: "modelos/resumo.md" },
      { kind: "toolError", text: "read_file: não existe" },
      { kind: "text", text: "pronto" },
    ];
    const b = blocks(e);
    expect(b.map((x) => x.kind)).toEqual(["entry", "tools", "entry"]);
    expect(b[1].kind === "tools" && b[1].items.length).toBe(3);
  });

  const read = (p: string): Entry => ({ kind: "tool", name: "read_file", text: `{"path":"${p}"}` });
  const shell = (command: string): Entry => ({ kind: "tool", name: "shell", text: JSON.stringify({ command }) });

  it("says what the tools did", () => {
    expect(toolsSummary([read("a/x.csv")])).toEqual({ icon: "file", title: "Leu", detail: "x.csv", failures: 0 });
    expect(toolsSummary([read("a/x.csv"), read("y.md")])).toEqual({ icon: "file", title: "Leu 2 arquivos", detail: "x.csv, y.md", failures: 0 });
    expect(toolsSummary([read("x"), shell("ls -la")]).title).toBe("Leu 1 arquivo e rodou 1 comando");
    expect(toolsSummary([read("x"), shell("ls"), { kind: "tool", name: "remember", text: "{}" }]).title).toBe("3 ações");
  });

  it("gives a failure to its call only when it is clear whose it is", () => {
    const failed: Entry = { kind: "toolError", text: "read_file: read_file: não existe" };
    expect(toolSteps([read("a/x.csv"), failed])).toMatchObject([{ action: "Não conseguiu ler", target: "x.csv", error: "não existe" }]);
    expect(toolSteps([read("x"), read("y"), failed]).map((s) => [s.action, s.error])).toEqual([["Leu", ""], ["Leu", ""], ["Não conseguiu ler arquivo", "não existe"]]);
    expect(toolsSummary([{ kind: "toolError", text: "shell: saiu 1" }])).toEqual({ icon: "code", title: "Não conseguiu rodar comando", detail: "saiu 1", failures: 1 });
  });

  it("never shows the raw name or input of a tool on the line", () => {
    const app: Entry = { kind: "tool", name: "mcp-acme-1a2b__search_issues", text: '{"limit":5}' };
    expect(toolSteps([app])).toMatchObject([{ action: "Acme: search issues", target: "", full: '{\n  "limit": 5\n}' }]);
    expect(toolRunning("read_file")).toBe("Lendo arquivo…");
    expect(toolRunning("grafana__query")).toBe("Usando Grafana…");
    expect(toolRunning("outra")).toBe("Usando uma ferramenta…");
    expect(toolRunning("linear_2__list_issues")).toBe(toolRunning("linear__list_issues"));
    expect(toolRunning("kafka_10__list")).toBe(toolRunning("kafka__list"));
  });

  it("tells what the running tool was given", () => {
    const run = (name: string, input: object) => toolRunning(name, JSON.stringify(input));
    expect(run("shell", { command: "npm test", description: "Rodando os testes" })).toBe("Rodando os testes · npm test");
    expect(run("shell", { command: "npm test\n  -- login" })).toBe("Rodando npm test -- login");
    expect(run("read_file", { path: "src/lib/view.ts" })).toBe("Lendo view.ts");
    expect(run("fetch_url", { url: "https://a.com/b" })).toBe("Acessando a.com/b");
    expect(run("grafana__query_logs", { query: "erro" })).toBe("Usando Grafana: query logs · erro");
    expect(run("list_team", {})).toBe("Consultando equipe…");
    expect(run("create_card", { title: "Login", description: "longo" })).toBe("Criando cartão · Login");
    expect(toolRunning("esperando o provedor até 14:30", "{}")).toBe("Esperando o provedor até 14:30");
  });

  it("tells the last thing the model finished thinking", () => {
    expect(thoughtLine("")).toBe("");
    expect(thoughtLine("\n")).toBe("");
    expect(thoughtLine("Vou ver o lo")).toBe("Vou ver o lo");
    expect(thoughtLine("Vou ver o login. Depois a ses")).toBe("Vou ver o login.");
    expect(thoughtLine("Abri view.ts e li. Agora o `chat.rs`.")).toBe("Agora o chat.rs.");
    expect(thoughtLine("**Medindo a pasta**")).toBe("Medindo a pasta");
    expect(thoughtLine("**Medindo a pasta**\n\nPreciso d")).toBe("Medindo a pasta");
  });

  it("names a card being built, and one that was refused", () => {
    const call: Entry = { kind: "tool", name: "show_ui", text: '{"title":"Planos","blocks":[]}' };
    expect(toolRunning("show_ui")).toBe("Montando interface…");
    expect(toolsSummary([call])).toEqual({ icon: "blocks", title: "Montou", detail: "Planos", failures: 0 });
    expect(toolsSummary([call, { kind: "toolError", text: "show_ui: show_ui: a interface está vazia" }])).toEqual({
      icon: "blocks", title: "Não conseguiu montar", detail: "Planos", failures: 1,
    });
    expect(toolsSummary([{ kind: "tool", name: "show_ui", text: '{"blocks":[]}' }]).title).toBe("Montou interface");
  });

  it("keeps a card as an entry of its own, between runs of tools", () => {
    const tool: Entry = { kind: "tool", name: "shell", text: "ls" };
    const card: Entry = { kind: "ui", blocks: [{ type: "text", text: "a" }] };
    expect(blocks([tool, card, tool]).map((b) => (b.kind === "tools" ? "tools" : b.entry.kind))).toEqual(["tools", "ui", "tools"]);
  });

  it("keeps the whole command when the line cannot hold it", () => {
    expect(toolSteps([shell("cargo test\ncargo build")])).toMatchObject([{ target: "cargo test cargo build", full: "cargo test\ncargo build" }]);
  });

  it("leads with what the agent said it was doing", () => {
    const told: Entry = { kind: "tool", name: "shell", text: JSON.stringify({ command: "ls", description: "Vendo o que há na pasta" }) };
    expect(toolsSummary([told])).toEqual({ icon: "code", title: "Vendo o que há na pasta", detail: "Rodou · ls", failures: 0 });
    expect(toolsSummary([told, read("y.md")])).toMatchObject({ title: "Vendo o que há na pasta", detail: "Rodou 1 comando e leu 1 arquivo · ls, y.md" });
    expect(toolsSummary([told, { kind: "toolError", text: "shell: saiu 1" }]).detail).toBe("Não conseguiu rodar · ls");
    // What another tool writes is not what is said of it.
    expect(toolSteps([{ kind: "tool", name: "create_card", text: '{"title":"a","description":"texto do cartão"}' }])[0].note).toBe("");
  });

  it("tells a skill by its name", () => {
    const skill = (input: object): Entry => ({ kind: "tool", name: "read_skill", text: JSON.stringify(input) });
    expect(toolsSummary([skill({ name: "resumo" })]).detail).toBe("resumo");
    expect(toolsSummary([skill({ name: "resumo" }), skill({ name: "agenda", file: "ref/nota.txt" })])).toEqual({ icon: "book", title: "Leu 2 skills", detail: "resumo, agenda (ref/nota.txt)", failures: 0 });
    const asked: Entry = { kind: "tool", name: "install_skill", text: '{"source":"https://github.com/dono/repo"}' };
    expect(toolsSummary([asked])).toMatchObject({ title: "Pediu a instalação de", detail: "repo" });
  });

  it("shortens a time", () => {
    const now = new Date("2026-03-10T15:00:00");
    expect(shortTime("2026-03-10T09:05:00", now)).toBe("09:05");
    expect(shortTime("2026-03-09T23:00:00", now)).toBe("ontem");
    expect(shortTime("2026-01-02T23:00:00", now)).toBe("2 de jan.");
    expect(shortTime("2025-12-30T10:00:00", now)).toBe("30/12/25");
    expect(shortTime(undefined, now)).toBe("");
  });


  it("answers every question, or none", () => {
    expect(answersFor([[1], []], ["", "outra"])).toEqual([{ picked: [1], other: "" }, { picked: [], other: "outra" }]);
    expect(answersFor([[1], []], ["", "  "])).toBeNull();
  });

  it("says how to fix each failure", () => {
    expect(failureText({ kind: "place", distro: "Ubuntu", detail: "sem resposta" }).title).toContain("Ubuntu");
    expect(failureText({ kind: "stopped", detail: "panic: boom" }).detail).toContain("panic: boom");
  });
});

it("diz se o agente age sem perguntar", () => {
  expect(access(agent({ liberado: true }))).toBe("Acesso total");
  expect(access(agent({}))).toBe("Pede permissão");
  expect(access(undefined)).toBe("Pede permissão");
});

it("mostra só o nome da pasta, no Linux e no Windows", () => {
  expect(folderName("/home/ana/projetos/loja/")).toBe("loja");
  expect(folderName("C:\\Users\\ana\\loja")).toBe("loja");
  expect(folderName("/")).toBe("/");
  expect(folderName("")).toBe("Pasta padrão");
});

describe("comandos em segundo plano", () => {
  it("diz há quanto tempo roda", () => {
    const since = "2026-12-23T10:00:00Z";
    const after = (s: number) => elapsed(since, Date.parse(since) + s * 1000);
    expect([after(-3), after(45), after(185), after(4320)]).toEqual(["0 s", "45 s", "3 min 05 s", "1 h 12 min"]);
  });

  it("aparece na lista de agentes de quem não está ocupado com o chat", () => {
    const agent = { path: "ana", name: "ana", state: "terminou", last: "ok" } as Agent;
    expect(preview({ ...agent, commands: 2 }).text).toBe("2 comandos em segundo plano");
    expect(preview({ ...agent, commands: 1, state: "esperando você", last: "?" }).text).toBe("?");
  });
});

describe("starters", () => {
  const list = [agent({ path: "a" }), agent({ path: "b" }), agent({ path: "c" })];

  it("offers only the favorites, in the order of the list", () => {
    expect(starters(list, ["c", "a"]).map((a) => a.path)).toEqual(["a", "c"]);
  });

  it("offers everyone when no favorite is among the agents", () => {
    expect(starters(list, [])).toEqual(list);
    expect(starters(list, ["gone"])).toEqual(list);
  });
});
