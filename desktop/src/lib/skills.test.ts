import { describe, expect, it } from "vitest";
import { chipsIn, complete, matches, menuAction, move, pieces, skillChips, slashAt, snap, takes, type Skill, sourceOf } from "./skills";

const skill = (name: string, problem = ""): Skill => ({ name, description: `faz ${name}`, problem });
const at = (text: string) => slashAt(text, text.length);

describe("quando o menu / abre", () => {
  it("abre com a barra no começo, com o que foi digitado", () => {
    expect(at("/")).toEqual({ start: 0, end: 1, query: "" });
    expect(at("/res")).toEqual({ start: 0, end: 4, query: "res" });
    expect(at("  \n/res")?.query).toBe("res");
  });

  it("abre no meio do texto, depois de espaço ou de quebra de linha", () => {
    expect(at("use /cav")).toEqual({ start: 4, end: 8, query: "cav" });
    expect(at("use\n/cav")).toEqual({ start: 4, end: 8, query: "cav" });
    expect(at("a\tb /")).toEqual({ start: 4, end: 5, query: "" });
    for (const before of ["@redator ", "@redator\n", "@a @b ", "@todos "]) {
      expect(slashAt(`${before}/re`, before.length + 3), before).toEqual({ start: before.length, end: before.length + 3, query: "re" });
    }
  });

  it("não abre depois de outro caractere, num caminho, num link ou sem barra", () => {
    for (const text of ["", "oi", "@redator/res", "/resumo ", "/resumo pedido", "a/b", "https://x.com/y", "veja https://x.com/y", "x /home/x", "/home/x", "@empresa/redator"]) {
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

describe("os chips das skills no texto", () => {
  const names = new Set(["resumo", "code-review"]);

  it("só o /nome de uma skill que existe, no começo ou depois de espaço ou quebra", () => {
    expect(chipsIn("use /resumo e\n/code-review.", names)).toEqual([{ start: 4, end: 11, name: "resumo" }]);
    expect(chipsIn("/resumo\n/code-review x", names).map((c) => c.name)).toEqual(["resumo", "code-review"]);
    for (const text of ["a/resumo", "https://x.com/resumo", "/outra", "/resumos", "@/resumo"]) expect(chipsIn(text, names), text).toEqual([]);
  });

  it("corta o texto da bolha em pedaços: o texto fica como foi escrito", () => {
    const text = "use /resumo, depois\n/outra já a/resumo";
    expect(pieces("use /resumo e /code-review\nok", names)).toEqual([{ text: "use " }, { chip: "resumo" }, { text: " e " }, { chip: "code-review" }, { text: "\nok" }]);
    expect(pieces(text, names)).toEqual([{ text }]);
    expect(pieces("", names)).toEqual([]);
  });

  it("serializa o chip de volta para /nome, na mesma posição", () => {
    const text = "um /resumo\ne /code-review fim";
    const back = pieces(text, names).map((p) => ("chip" in p ? `/${p.chip}` : p.text)).join("");
    expect(back).toBe(text);
  });

  it("o html da mensagem enviada leva o chip só onde há skill", () => {
    const html = skillChips("use /resumo e /nada em a/resumo", names);
    expect(html).toBe('use <span class="skill" title="Skill resumo"><i aria-hidden="true"></i>resumo</span> e /nada em a/resumo');
    expect(skillChips("/resumo", new Set())).toBe("/resumo");
  });
});

describe("o chip é um bloco: o cursor não entra e o Backspace o leva inteiro", () => {
  const chips = chipsIn("use /resumo ok", new Set(["resumo"])); // 4..11

  it("o cursor dentro vai para a borda para onde andava", () => {
    expect(snap(7, 4, chips)).toBe(11);
    expect(snap(5, 11, chips)).toBe(4);
    expect(snap(4, 2, chips)).toBe(4);
    expect(snap(11, 12, chips)).toBe(11);
    expect(snap(2, 0, chips)).toBe(2);
  });

  it("Backspace logo depois do chip e Delete logo antes o tomam; no meio do texto, não", () => {
    expect(takes("Backspace", 11, chips)?.name).toBe("resumo");
    expect(takes("Delete", 4, chips)?.name).toBe("resumo");
    expect(takes("Backspace", 12, chips)).toBeUndefined();
    expect(takes("Delete", 11, chips)).toBeUndefined();
  });
});
