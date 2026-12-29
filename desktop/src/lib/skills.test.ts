import { describe, expect, it } from "vitest";
import { complete, matches, menuAction, move, slashAt, type Skill, sourceOf } from "./skills";

const skill = (name: string, problem = ""): Skill => ({ name, description: `faz ${name}`, problem });
const at = (text: string) => slashAt(text, text.length);

describe("quando o menu / abre", () => {
  it("abre com a barra no começo, com o que foi digitado", () => {
    expect(at("/")).toEqual({ start: 0, end: 1, query: "" });
    expect(at("/res")).toEqual({ start: 0, end: 4, query: "res" });
    expect(at("  \n/res")?.query).toBe("res");
  });

  it("abre depois de menções, separadas como o motor lê", () => {
    for (const before of ["@redator ", "@redator\n", "@redator, ", "@redator;", "@redator: ", "@redator:", "@a @b ", "@todos ", "@empresa/redator "]) {
      expect(slashAt(`${before}/re`, before.length + 3), before).toEqual({ start: before.length, end: before.length + 3, query: "re" });
    }
  });

  it("não abre no meio do texto, depois do nome ou sem barra", () => {
    for (const text of ["", "oi", "oi /res", "@redator oi /res", "@redator/res", "/resumo ", "/resumo pedido", "a/b"]) {
      expect(at(text), text).toBeNull();
    }
  });

  it("segue o cursor: fecha antes da barra e vale o nome inteiro", () => {
    expect(slashAt("/resumo", 0)).toBeNull();
    expect(slashAt("/resumo da semana", 3)).toEqual({ start: 0, end: 7, query: "re" });
    expect(slashAt("/resumo da semana", 10)).toBeNull();
  });
});

describe("o que o menu mostra", () => {
  const list = [skill("agenda"), skill("code-review"), skill("resumo"), skill("revisar"), skill("quebrada", "falta o arquivo SKILL.md")];

  it("só as válidas, filtradas, as que começam com o digitado antes", () => {
    expect(matches(list, "").map((s) => s.name)).toEqual(["agenda", "code-review", "resumo", "revisar"]);
    expect(matches(list, "re").map((s) => s.name)).toEqual(["resumo", "revisar", "code-review"]);
    expect(matches(list, "RES").map((s) => s.name)).toEqual(["resumo"]);
  });

  it("nada para um caminho ou um nome desconhecido", () => {
    expect(matches(list, "home/x")).toEqual([]);
    expect(matches(list, "quebrada")).toEqual([]);
  });
});

describe("as teclas do menu", () => {
  const key = (k: string, more: Partial<KeyboardEvent> = {}) => menuAction({ key: k, shiftKey: false, ctrlKey: false, metaKey: false, altKey: false, isComposing: false, ...more });

  it("setas andam, Tab e Enter completam, Esc fecha", () => {
    expect(["ArrowUp", "ArrowDown", "Tab", "Enter", "Escape"].map((k) => key(k))).toEqual(["up", "down", "pick", "pick", "close"]);
  });

  it("o resto segue para o campo: letras, atalhos e composição", () => {
    expect(key("a")).toBeNull();
    for (const more of [{ shiftKey: true }, { ctrlKey: true }, { metaKey: true }, { altKey: true }, { isComposing: true }]) {
      expect(key("Enter", more)).toBeNull();
    }
  });

  it("as setas dão a volta", () => {
    expect([move(0, 1, 3), move(2, 1, 3), move(0, -1, 3), move(1, -1, 3)]).toEqual([1, 0, 2, 0]);
  });
});

describe("completar", () => {
  it("troca o nome digitado e acrescenta um espaço, com o cursor depois dele", () => {
    expect(complete("/re", slashAt("/re", 3)!, "resumo")).toEqual({ text: "/resumo ", caret: 8 });
    expect(complete("@ana /re", slashAt("@ana /re", 8)!, "resumo")).toEqual({ text: "@ana /resumo ", caret: 13 });
  });

  it("mantém o que vem depois, sem dobrar o espaço", () => {
    expect(complete("/re da semana", slashAt("/re da semana", 3)!, "resumo")).toEqual({ text: "/resumo da semana", caret: 8 });
    expect(complete("/re\nsegunda", slashAt("/re\nsegunda", 3)!, "resumo")).toEqual({ text: "/resumo\nsegunda", caret: 8 });
  });
});

describe("sourceOf", () => {
  it("takes a link or a path to be read", () => {
    for (const t of ["https://github.com/a/b", " /home/ana/resumo ", "C:\\skills\\resumo", "\\\\servidor\\skills", "~/skills/resumo", "./resumo"])
      expect(sourceOf(t)).toBe(t.trim());
    expect(sourceOf("github.com/a/b")).toBe("https://github.com/a/b");
  });
  it("leaves a name, even with the slash of the call, to the search", () => {
    for (const t of ["", "resumo", "/resumo", "/", "relatório de vendas", "e/ou"]) expect(sourceOf(t)).toBeNull();
  });
});
