import { describe, expect, it } from "vitest";
import { teamCard } from "./team";

describe("teamCard", () => {
  it("diz o que vai mudar", () => {
    expect(teamCard("create_agent", { name: "duda", space: "esp", instructions: "Revise.", tools: ["shell", "read_file"], falaComAgentes: false })).toEqual({
      title: "Criar o agente duda?",
      warning: undefined,
      rows: [["Espaço", "esp"], ["Instruções", "Revise."], ["Ferramentas", "shell, read_file"], ["Fala com outros agentes", "não"]],
    });
    expect(teamCard("delete_channel", { name: "obra", aviso: "O histórico some." })).toEqual({ title: "Excluir o canal obra?", warning: "O histórico some.", rows: [] });
  });

  it("mostra o que foi apagado de um campo", () => {
    expect(teamCard("update_space", { path: "esp", context: "" })?.rows).toEqual([["Contexto", "(vazio)"]]);
  });

  it("não é para as ferramentas de arquivo e comando", () => {
    expect(teamCard("shell", { command: "ls" })).toBeNull();
  });
});
