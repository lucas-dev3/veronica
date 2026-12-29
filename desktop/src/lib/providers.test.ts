import { expect, test, vi } from "vitest";
import { modelName, newAccount, signIn, stateText } from "./providers";
import { initial, reduce } from "./state";

test("the first account of a provider takes its name", () => {
  expect(newAccount("claude-code", [])).toEqual({ id: "claude", label: "Claude" });
  expect(newAccount("codex", ["codex"])).toEqual({ id: "codex-2", label: "ChatGPT 2" });
  expect(newAccount("muse", [])).toEqual({ id: "muse", label: "Muse" });
});

test("says where each account stands", () => {
  expect(stateText(undefined)).toBe("Conferindo…");
  expect(stateText({ state: "logada", email: "eu@x.com" })).toBe("Pronto · eu@x.com");
  expect(stateText({ state: "logada" })).toBe("Pronto");
  expect(stateText({ state: "sem login" })).toBe("Falta entrar");
  expect(stateText({ state: "erro", detail: "sem rede" })).toBe("sem rede");
});

test("keeps what a download and a login are saying", () => {
  let s = reduce(initial(), { type: "provider", kind: "codex", line: "Baixando" });
  s = reduce(s, { type: "login", id: "claude", url: "https://x", code: "", paste: true });
  expect(s.downloads.codex).toBe("Baixando");
  expect(s.logins.claude).toEqual({ url: "https://x", code: "", paste: true });
});

test("a login that does not end still says where the account stands", async () => {
  const call = vi.fn(async (method: string) => {
    if (method === "account.login") throw new Error("login cancelado");
    return { state: "sem login" };
  }) as never;
  const seen: unknown[] = [];
  await expect(signIn(call, "claude", (s) => seen.push(s))).rejects.toThrow("cancelado");
  expect(seen).toEqual([{ state: "sem login" }]);
});

test("names a model as people say it", () => {
  expect(modelName({ id: "claude-opus-5-5", enabled: true })).toEqual({ name: "Opus 5.5", detail: "claude-opus-5-5", alias: false });
  expect(modelName({ id: "claude-fable-5", enabled: true }).name).toBe("Fable 5");
  expect(modelName({ id: "sonnet", name: "alias: sonnet", enabled: true })).toEqual({ name: "Sonnet", detail: "sempre a versão mais nova", alias: true });
  expect(modelName({ id: "claude-opus-5-5", name: "Claude Opus", enabled: true }).name).toBe("Claude Opus");
  expect(modelName({ id: "meu-modelo", enabled: true })).toEqual({ name: "meu-modelo", detail: "", alias: false });
});
