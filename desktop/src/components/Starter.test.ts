// @vitest-environment happy-dom
// The empty window: the agent, the model and the first message; no choice of tools.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, expect, it } from "vitest";
import type { Client } from "../lib/client";
import Starter from "./Starter.svelte";

const calls: [string, any][] = [];
const client = {
  call: async (method: string, params: any) => {
    calls.push([method, params]);
    if (method === "form") return { models: [{ provider: "c", backend: "claude-code", model: "m1", label: "Conta · m1" }], efforts: ["low"] };
    if (method === "agent.get") return { name: "ana", model: "m1", provider: "c", backend: "claude-code", instructions: "faça" };
    return {};
  },
} as unknown as Client;

let shown: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (shown) await unmount(shown);
  shown = undefined;
  document.body.innerHTML = "";
  calls.length = 0;
});
const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};

it("RES-04 o assistente de criação não mostra escolha de ferramentas", async () => {
  const agents = [{ path: "ana", name: "ana", state: "ocioso", responsabilidade: "Ajuda" }];
  shown = mount(Starter, { target: document.body, props: { agents, favorites: [], client, send: async () => "", drafts: new Map(), visit: () => {}, view: () => {} } as any });
  await settle();
  const chips = Array.from(document.querySelectorAll<HTMLButtonElement>("button.chip")).map((b) => b.textContent!.trim());
  // The model is still there, to be changed; the tools are not.
  expect(chips.some((c) => c.includes("m1"))).toBe(true);
  expect(document.body.textContent).not.toMatch(/ferramenta/i);
  Array.from(document.querySelectorAll<HTMLButtonElement>("button.chip")).forEach((b) => b.click());
  await settle();
  expect(document.body.textContent).not.toMatch(/ferramenta|Ler arquivos|Escrever arquivos|Editar arquivos/i);
});
