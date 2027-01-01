// @vitest-environment happy-dom
// The page of an agent against an engine that answers from here.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RpcError, type Client } from "../lib/client";
import AgentPage from "./AgentPage.svelte";

// No sound in the tests.
vi.mock("../lib/callAudio", () => ({ callPlayer: () => ({ play: () => {}, close: () => {} }) }));

const calls: [string, any][] = [];
/** What the engine keeps of the voice of the agent. */
const kept = { vozGenero: "", voz: "" };
const client = {
  call: async (method: string, params: any) => {
    calls.push([method, params]);
    if (method === "form") return { models: [{ provider: "c", backend: "claude-code", model: "m1", label: "Conta · m1" }], efforts: ["low"] };
    if (method === "agent.get") return { name: "ana", space: "", instructions: "faça", mcp: ["linear"], ...kept };
    if (method === "call.status") return { speaker: "eleven", key: true, login: false, installed: false };
    if (method === "call.voices") return { voices: [{ id: "v1", name: "Bella", gender: "f" }, { id: "v2", name: "Adam", gender: "m" }] };
    // The engine picks and keeps a voice when the agent has none.
    if (method === "call.sample") return (kept.voz ||= "v1"), { audio: "" };
    if (method === "app.list")
      return [
        { id: "linear", name: "Linear", state: "connected", reason: "" },
        { id: "linear_2", name: "Linear", of: "linear", account: "Pessoal", state: "connected", reason: "" },
        { id: "notion", name: "Notion", state: "disconnected", reason: "" },
      ];
    if (method === "agent.kept") return { text: "## Memória" };
    if (method === "skill.list") return { skills: [{ name: "resumo", description: "resume", problem: "" }] };
    return {};
  },
} as unknown as Client;

let shown: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (shown) await unmount(shown);
  document.body.innerHTML = "";
  calls.length = 0;
  Object.assign(kept, { vozGenero: "", voz: "" });
});

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const open = async (path: string | null) => {
  const props = { client, path, spaces: [], tasks: [], agents: [{ path: "time/lia", name: "lia", state: "ocioso", responsabilidade: "Revisa" }], cancel: () => {}, done: () => {}, openApps: () => {} };
  shown = mount(AgentPage, { target: document.body, props });
  await settle();
};
const press = async (label: string) => {
  const all = Array.from(document.querySelectorAll<HTMLButtonElement>("button"));
  all.find((b) => (b.getAttribute("aria-label") ?? b.textContent!.trim()) === label)!.click();
  await settle();
};
const type = async (label: string, value: string) => {
  const box = document.querySelector<HTMLInputElement>(`[aria-label="${label}"]`)!;
  box.value = value;
  box.dispatchEvent(new Event("input", { bubbles: true }));
  box.dispatchEvent(new Event("change", { bubbles: true }));
  await settle();
};
const sent = (method: string) => calls.filter((c) => c[0] === method).map((c) => c[1]);

describe("the page of an agent", () => {
  it("adds another account of an app and saves only the apps", async () => {
    await open("ana");
    await press("Adicionar app");
    // What is not connected is not offered.
    expect(document.body.textContent).not.toContain("Notion");
    await press("Adicionar Linear · Pessoal");
    expect(sent("agent.update")).toEqual([{ path: "ana", agent: { mcp: ["linear", "linear_2"] } }]);
  });

  it("removes an app", async () => {
    await open("ana");
    await press("Remover Linear");
    expect(sent("agent.update")).toEqual([{ path: "ana", agent: { mcp: [] } }]);
  });

  it("saves the instructions only once they change, after a look at them", async () => {
    await open("ana");
    await press("Editar");
    const save = () => Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent!.trim() === "Salvar")!;
    expect(save().disabled).toBe(true);
    await press("Mostrar");
    expect(document.querySelector(".kept h2")!.textContent).toBe("Memória");
    await type("Instruções", "# Regras");
    expect(document.body.textContent).toContain("8 caracteres");
    await press("Pré-visualizar");
    expect(document.querySelector(".preview h1")!.textContent).toBe("Regras");
    await press("Salvar");
    expect(sent("agent.update")).toEqual([{ path: "ana", agent: { instructions: "# Regras" } }]);
  });

  it("mentions an agent and a skill in the instructions", async () => {
    await open(null);
    const box = () => document.querySelector<HTMLTextAreaElement>('[aria-label="Instruções"]')!;
    const typing = async (value: string) => {
      box().focus();
      box().value = value;
      box().setSelectionRange(value.length, value.length);
      box().dispatchEvent(new Event("input", { bubbles: true }));
      await settle();
    };
    const enter = async () => {
      box().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      await settle();
    };
    await typing("peça ao @li");
    await enter();
    expect(box().value).toBe("peça ao @time/lia ");
    await typing(`${box().value}com /res`);
    await enter();
    expect(box().value).toBe("peça ao @time/lia com /resumo ");
  });

  it("keeps a new agent here until it is created", async () => {
    await open(null);
    await type("Nome", "bia");
    await type("Instruções", "ajude");
    await press("Adicionar app");
    await press("Adicionar Linear");
    expect(sent("agent.update")).toEqual([]);
    await press("Criar agente");
    expect(sent("agent.create")[0].agent).toMatchObject({ name: "bia", instructions: "ajude", mcp: ["linear"], model: "m1", provider: "c" });
  });

  const select = (label: string) => document.querySelector<HTMLSelectElement>(`select[aria-label="${label}"]`)!;

  it("VOZ-01 salva o gênero sem reenviar a voz", async () => {
    await open("ana");
    await type("Gênero da voz", "f");
    expect(sent("agent.update")).toEqual([{ path: "ana", agent: { vozGenero: "f" } }]);
  });

  it("VOZ-01 outro gênero deixa a voz na automática", async () => {
    kept.voz = "v1";
    await open("ana");
    expect(select("Voz").value).toBe("v1");
    await type("Gênero da voz", "m");
    expect(select("Voz").value).toBe("");
  });

  it("VOZ-01 ouvir mostra a voz que o motor gravou, e nada apaga depois", async () => {
    await open("ana");
    await press("Ouvir");
    expect(sent("call.sample")).toEqual([{ path: "ana" }]);
    expect(select("Voz").value).toBe("v1");
    expect(sent("agent.update")).toEqual([]);
  });

  it("VOZ-01 a voz escolhida vai para o agente", async () => {
    await open("ana");
    await type("Voz", "v2");
    expect(sent("agent.update")).toEqual([{ path: "ana", agent: { voz: "v2" } }]);
  });

  it("RES-04 a página do agente não mostra escolha de ferramentas", async () => {
    await open("ana");
    expect(document.body.textContent).not.toContain("Ferramentas");
    expect(document.body.textContent).not.toContain("Ler arquivos");
    expect(document.querySelectorAll('input[type="checkbox"]').length).toBe(1); // only "Conferir se o pedido foi terminado"
    expect(document.body.textContent).toContain("Para tirar ferramentas: Restrições: ler, escrever, terminal, internet");
  });

  it("RES-04 o erro da linha Restrições aparece no campo das instruções", async () => {
    await open("ana");
    const failing = client.call;
    client.call = async (method: string, params: any) => {
      if (method === "agent.update") throw new RpcError('restrição desconhecida "voar": use ler, escrever, terminal ou internet', [{ field: "instructions", message: 'restrição desconhecida "voar": use ler, escrever, terminal ou internet' }]);
      return failing(method, params);
    };
    await press("Editar");
    await type("Instruções", "Restrições: voar");
    await press("Salvar");
    expect(document.querySelector("section")!.parentElement!.textContent).toContain('restrição desconhecida "voar"');
    expect(document.querySelector('[role="alert"].banner')).toBeNull();
    client.call = failing;
  });
});
