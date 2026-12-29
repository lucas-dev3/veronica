import { describe, expect, it } from "vitest";
import { permitCard } from "./permit";

const skill = { source: "https://github.com/dono/repo", name: "resumo", description: "Resume textos.", files: ["SKILL.md", "ref/nota.txt"], exists: false };

describe("permitCard", () => {
  it("shows a skill with its source, name, description and every file", () => {
    const files = Array.from({ length: 200 }, (_, i) => `ref/${i}.txt`);
    expect(permitCard("install_skill", { ...skill, files })).toEqual({
      kind: "skill", title: "Instalar a skill?", allow: "Instalar", deny: "Agora não", always: false,
      name: "resumo", description: "Resume textos.", source: "https://github.com/dono/repo", files, warning: undefined,
    });
  });

  it("warns that the installed skill will be replaced", () => {
    expect(permitCard("install_skill", { ...skill, exists: true })).toMatchObject({ kind: "skill", warning: "Já existe uma skill resumo: instalar substitui a que está lá." });
  });

  it("keeps each text of a skill from breaking a line or turning around", () => {
    const hostile = { ...skill, name: "a\u202Eb", description: "um\ndois\u2066", source: "/tmp/x\ny", files: ["a.md\nSKILL.md"], exists: true };
    expect(permitCard("install_skill", hostile)).toMatchObject({
      name: "a⟨U+202E⟩b", description: "um dois⟨U+2066⟩", source: "/tmp/x⟨U+000A⟩y", files: ["a.md⟨U+000A⟩SKILL.md"],
      warning: "Já existe uma skill a⟨U+202E⟩b: instalar substitui a que está lá.",
    });
  });

  it("shows as it came a tool it does not know, or a skill it cannot read", () => {
    for (const [tool, input] of [["apagar_tudo", { path: "a", content: "b" }], ["constructor", {}], ["install_skill", { source: "x" }]] as const) {
      expect(permitCard(tool, input)).toEqual({ kind: "unknown", title: `Usar ${tool}?`, allow: "Permitir", deny: "Negar", always: false, raw: JSON.stringify(input, null, 2) });
    }
  });

  it("keeps the cards of the files, of the commands and of the team", () => {
    expect(permitCard("write_file", { path: "a", content: "b" })).toMatchObject({ kind: "file", title: "Gravar este arquivo?", always: true });
    expect(permitCard("delete_file", { path: "a" })).toMatchObject({ kind: "file", title: "Apagar este arquivo?" });
    expect(permitCard("shell", { command: "ls" })).toMatchObject({ kind: "command", title: "Executar este comando?", allow: "Permitir", deny: "Negar" });
    expect(permitCard("start_background", { command: "ls" })).toMatchObject({ kind: "command" });
    expect(permitCard("delete_space", { path: "obra" })).toMatchObject({ kind: "team", title: "Excluir o espaço obra?", rows: [] });
  });

  it("shows the app, the tool and the arguments of a call to an app", () => {
    expect(permitCard("linear__create_issue", { title: "a\u202Eb" })).toEqual({
      kind: "app", title: "Alterar pelo Linear?", allow: "Permitir", deny: "Negar", always: true,
      app: "Linear", tool: "create_issue", raw: '{\n  "title": "a⟨U+202E⟩b"\n}',
    });
    expect(permitCard("outro__apagar", {})).toMatchObject({ kind: "unknown" });
  });
});

it("asks about attachments by name, and never offers to allow them for good", () => {
  expect(permitCard("attach_file", { cardId: "c", path: "a.txt" })).toMatchObject({ kind: "file", title: "Anexar este arquivo ao cartão?", always: false });
  expect(permitCard("get_attachment", { attachmentId: "a" })).toMatchObject({ kind: "file", title: "Gravar este anexo na pasta?", always: false });
});

it("o executar das CLIs não se libera para sempre", () => {
  expect(permitCard("gh__executar", { argumentos: ["pr", "merge"] })).toMatchObject({ kind: "app", app: "GitHub CLI", always: false });
  expect(permitCard("github__create_issue", {}).always).toBe(true);
});

describe("o cartão da escrita na biblioteca", () => {
  const input = { library: "Produto", path: "api/rotas.md", content: "# Rotas\r\n\tGET /saude", base: null };

  it("mostra a biblioteca, o caminho e o conteúdo inteiro, sem permitir para sempre", () => {
    expect(permitCard("library_write", input)).toEqual({
      kind: "document", title: "Criar este documento na Biblioteca?", allow: "Gravar", deny: "Negar", always: false,
      library: "Produto", path: "api/rotas.md", content: "# Rotas\n    GET /saude", target: undefined,
    });
  });

  it("diz quando substitui e qual arquivo um atalho grava", () => {
    expect(permitCard("library_write", { ...input, base: "abc", target: "/docs/real.md" })).toMatchObject({ title: "Substituir este documento da Biblioteca?", target: "/docs/real.md" });
  });

  it("escreve o que não se vê", () => {
    expect(permitCard("library_write", { ...input, content: "a\u202Eb\u200B" })).toMatchObject({ content: "a⟨U+202E⟩b⟨U+200B⟩" });
  });

  it("mostra como veio o que não tem a forma esperada", () => {
    expect(permitCard("library_write", { path: "a.md" })).toMatchObject({ kind: "unknown", always: false });
  });
});

it("a call of an app says the account the engine names", () => {
  expect(permitCard("linear_2__create_issue", {}, "Linear · Pessoal")).toMatchObject({ title: "Alterar pelo Linear · Pessoal?", app: "Linear · Pessoal" });
});
