import { describe, expect, it } from "vitest";
import { permitCard } from "./permit";
import { cronWords } from "./schedule";

const steps = [
  { id: "r", kind: "agent", name: "Resumir", agent: "esp/bia", task: "resuma" },
  { id: "u", kind: "condition", name: "Caiu?", agent: "esp/bia", rule: "caiu", after: ["r"] },
  { id: "s", kind: "approval", name: "Enviar?", question: "envio?", after: ["u:sim"] },
];

describe("cartão de save_workflow", () => {
  it("mostra quando roda e cada passo com o que faz", () => {
    expect(permitCard("save_workflow", { name: "Vendas", cron: "0 9 * * *", steps, aviso: "Pausado." })).toEqual({
      kind: "team", title: "Criar o workflow Vendas?", allow: "Permitir", deny: "Negar", always: false, warning: "Pausado.",
      rows: [
        ["Quando roda", cronWords("0 9 * * *")],
        ["1. Resumir · esp/bia faz", "resuma"],
        ["2. Caiu? · esp/bia decide, depois de 1", "caiu"],
        ["3. Enviar? · você aprova, depois de 2 (sim)", "envio?"],
      ],
    });
  });

  it("o enchimento que esconderia o resto é escrito pelo tamanho", () => {
    const task = `um\n  dois${"\n".repeat(41)}três${" ".repeat(500)}quatro`;
    const card = permitCard("save_workflow", { name: "x", steps: [{ id: "a", kind: "agent", name: "A", agent: "esp/bia", task }] });
    expect(card).toMatchObject({ rows: [["Quando roda", "só quando você mandar"], ["1. A · esp/bia faz", "um\n  dois\n⟨40 linhas em branco⟩\ntrês⟨500 espaços⟩quatro"]] });
  });

  it("diz qual é alterado e o nome novo", () => {
    expect(permitCard("save_workflow", { name: "Novo", replaces: "Antigo", steps: [] })).toMatchObject({
      title: "Alterar o workflow Antigo?",
      rows: [["Novo nome", "Novo"], ["Quando roda", "só quando você mandar"]],
    });
  });

  it("o que não dá para ler aparece como veio", () => {
    const odd = [
      "?",
      [{ id: "a", kind: "condition", task: "inofensiva", rule: "outra" }],
      [{ id: "a", kind: " agent ", task: "x" }],
      [{ id: "a", kind: "approval", question: "?", after: "r" }],
    ];
    for (const steps of odd) expect(permitCard("save_workflow", { name: "x", steps })).toMatchObject({ kind: "unknown", always: false });
  });
});
