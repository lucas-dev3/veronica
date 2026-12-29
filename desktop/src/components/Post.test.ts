// @vitest-environment happy-dom
import { createRawSnippet, flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Answer } from "../lib/protocol";
import Post from "./Post.svelte";

const at = "2026-12-29T10:00:00-03:00";
let mounted: object | null = null;
beforeEach(() => void vi.useFakeTimers());
afterEach(() => {
  vi.runAllTimers();
  if (mounted) unmount(mounted);
  mounted = null;
  document.body.innerHTML = "";
  vi.useRealTimers();
});

function show(more: { kind?: "user" | "text"; asks?: boolean; reactions?: string[]; answers?: Answer[]; text?: string } = {}) {
  const change = vi.fn();
  const root = { kind: more.kind ?? ("text" as const), text: more.text ?? "Posso?", at };
  const face = createRawSnippet(() => ({ render: () => "<i></i>" }));
  mounted = mount(Post, {
    target: document.body,
    props: { entry: root, mark: more.reactions && { id: "m1", root, reactions: more.reactions }, name: "Ana", people: [], face, change, conv: "ana", asks: more.asks, answers: more.answers },
  });
  flushSync();
  return { change, root };
}
const button = (label: string) => document.querySelector<HTMLElement>(`button[aria-label="${label}"]`);
const named = (text: string) => Array.from(document.querySelectorAll("button")).find((b) => b.textContent === text)!;
const click = (b: HTMLElement | null) => (b!.click(), flushSync());

it("answers a question only after the count", () => {
  const { change, root } = show({ asks: true });
  click(button("👍 Sim, pode seguir"));
  expect(document.querySelector(".sending")?.textContent).toContain("Enviando em");
  click(button("👍 Sim, pode seguir"));
  expect(change).not.toHaveBeenCalled();
  vi.advanceTimersByTime(5000);
  flushSync();
  expect(change.mock.calls).toEqual([["", root, { react: "👍", act: true }]]);
  expect(document.querySelector(".sending")).toBeNull();
});

it("sends and keeps nothing when undone", () => {
  const { change } = show({ asks: true });
  click(button("👍 Sim, pode seguir"));
  click(named("Desfazer"));
  vi.advanceTimersByTime(6000);
  expect(change).not.toHaveBeenCalled();
  expect(document.querySelector(".sending")).toBeNull();
});

it("only marks a yes on what is not a question", () => {
  const { change, root } = show({ text: "Feito." });
  click(button("👍 Sim, pode seguir"));
  expect(change.mock.calls).toEqual([["", root, { react: "👍" }]]);
});

it("goes on counting in another tab", () => {
  const { change } = show({ asks: true, text: "Sigo?" });
  click(button("👍 Sim, pode seguir"));
  unmount(mounted!);
  mounted = null;
  vi.advanceTimersByTime(5000);
  expect(change).toHaveBeenCalledTimes(1);
});

it("asks what was missing before a no", () => {
  const { change, root } = show();
  click(button("Reagir"));
  click(button("👎 Não é isso (diga o que faltou)"));
  const box = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="O que faltou?"]')!;
  expect((named("Enviar") as HTMLButtonElement).disabled).toBe(true);
  box.value = " o prazo ";
  box.dispatchEvent(new Event("input", { bubbles: true }));
  flushSync();
  click(named("Enviar"));
  expect(change).not.toHaveBeenCalled();
  vi.advanceTimersByTime(5000);
  expect(change.mock.calls).toEqual([["", root, { react: "👎", reason: "o prazo", act: true }]]);
});

it("says what each of the six means, and takes back the one that is there", () => {
  const { change, root } = show({ reactions: ["❤️"] });
  click(button("Reagir"));
  const titles = Array.from(document.querySelectorAll<HTMLElement>(".tool.emoji")).map((b) => `${b.textContent} ${b.title}`);
  expect(titles).toEqual(["👍 Sim, pode seguir", "👎 Não é isso (diga o que faltou)", "❤️ Quero sempre assim (guarda na memória)", "😂 Gostei do tom (guarda na memória)", "🎉 Deu certo de verdade (guarda na memória)", "🙏 Obrigado, assunto encerrado"]);
  click(button("Tirar a reação ❤️"));
  expect(change.mock.calls).toEqual([["m1", root, { react: "❤️" }]]);
});

it("offers none on the user's own message, and shows what the agents did", () => {
  show({ kind: "user", answers: [{ agent: "esp/ana", emoji: "👀" }, { agent: "esp/bia", emoji: "✅" }] });
  expect(button("Reagir")).toBeNull();
  expect(button("👍 Sim, pode seguir")).toBeNull();
  expect(Array.from(document.querySelectorAll<HTMLElement>(".answers span")).map((s) => `${s.textContent} ${s.title}`)).toEqual(["👀 Ana: Viu, está fazendo", "✅ Bia: Terminou"]);
});
