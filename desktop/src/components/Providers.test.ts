// @vitest-environment happy-dom
// The page of the providers: the button that updates one that is behind.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { ProviderUpdate } from "../lib/protocol";
import { running, seen } from "../lib/running.svelte";
import Providers from "./Providers.svelte";

const calls: [string, any][] = [];
let updates: () => Promise<ProviderUpdate[]>;
let install: () => Promise<unknown>;

const call = async (method: string, params?: any): Promise<any> => {
  calls.push([method, params]);
  if (method === "provider.list") return [{ kind: "claude-code", installed: true }, { kind: "codex", installed: true }];
  if (method === "account.list") return [];
  if (method === "provider.updates") return updates();
  if (method === "provider.install") return install();
  return null;
};
const behind = (more: Partial<ProviderUpdate> = {}): ProviderUpdate[] => [{ kind: "claude-code", installed: true, version: "2.1.0", latest: "2.1.5", update: true, ...more }];
const ofMethod = (m: string) => calls.filter((c) => c[0] === m);

let shown: ReturnType<typeof mount> | undefined;
const settle = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
const open = async () => {
  shown = mount(Providers, { target: document.body, props: { call, agents: [], downloads: {}, logins: {} } as any });
  await settle();
};
const update = () => Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent!.trim() === "Atualizar");

beforeEach(() => {
  seen.installed = null;
  seen.accounts = [];
  updates = async () => behind();
  install = async () => ({});
});
afterEach(async () => {
  if (shown) await unmount(shown);
  shown = undefined;
  document.body.innerHTML = "";
  calls.length = 0;
  for (const k of Object.keys(running.busy)) delete running.busy[k];
  for (const k of Object.keys(running.failed)) delete running.failed[k];
});

describe("atualizar um provedor", () => {
  it("com update: true aparece Atualizar com a versão instalada e a nova", async () => {
    await open();
    expect(update()).toBeTruthy();
    expect(document.body.textContent).toContain("2.1.0 → 2.1.5");
  });

  it("com update: false, com latest null ou sem o provedor instalado, não aparece", async () => {
    for (const more of [{ update: false }, { latest: null, update: false }, { latest: null, update: true }, { installed: false }]) {
      updates = async () => behind(more);
      await open();
      expect(update(), JSON.stringify(more)).toBeUndefined();
      await unmount(shown!);
      shown = undefined;
      document.body.innerHTML = "";
    }
  });

  it("o clique chama provider.install com o kind e, depois do sucesso, provider.updates de novo", async () => {
    await open();
    expect(ofMethod("provider.updates")).toHaveLength(1);
    let finish!: () => void;
    install = () => new Promise((r) => (finish = () => r({})));
    update()!.click();
    await settle();
    expect(ofMethod("provider.install")).toEqual([["provider.install", { kind: "claude-code" }]]);
    // On the way: the choice is to cancel, and the list still shows the provider.
    expect(update()).toBeUndefined();
    expect(Array.from(document.querySelectorAll("button")).some((b) => b.textContent!.trim() === "Cancelar")).toBe(true);
    updates = async () => behind({ version: "2.1.5", update: false });
    finish();
    await settle();
    expect(ofMethod("provider.updates")).toHaveLength(2);
    expect(update()).toBeUndefined();
    expect(document.body.textContent).not.toContain("2.1.0 → 2.1.5");
  });

  it("se a atualização falha, o erro aparece como o da instalação e o botão fica", async () => {
    await open();
    install = async () => {
      throw new Error("sem rede");
    };
    update()!.click();
    await settle();
    expect(document.querySelector('[role="alert"]')!.textContent).toContain("sem rede");
    expect(update()).toBeTruthy();
    expect(ofMethod("provider.updates")).toHaveLength(1);
  });

  it("se provider.updates falha, a tela continua normal e sem erro", async () => {
    updates = async () => {
      throw new Error("sem site");
    };
    await open();
    expect(document.querySelectorAll("section.card").length).toBeGreaterThan(0);
    expect(update()).toBeUndefined();
    expect(document.querySelector('[role="alert"]')).toBeNull();
    expect(document.body.textContent).not.toContain("sem site");
  });

  it("a lista aparece sem esperar provider.updates", async () => {
    updates = () => new Promise(() => {});
    await open();
    expect(document.querySelectorAll("section.card").length).toBeGreaterThan(0);
    expect(update()).toBeUndefined();
  });
});
