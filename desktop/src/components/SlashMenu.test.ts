// @vitest-environment happy-dom
// The box one writes in: the list of skills opens by the "/", the choice becomes a chip.
import { flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { Client } from "../lib/client";
import { learn } from "../lib/skillNames.svelte";
import SlashMenu from "./SlashMenu.svelte";
import { typed } from "./typing.svelte";

const skills = [
  { name: "caveman", description: "fala curto", problem: "" },
  { name: "resumo", description: "resume", problem: "" },
];
const client = { call: async (method: string) => (method === "skill.list" ? { skills } : {}) } as unknown as Client;

let shown: ReturnType<typeof mount> | undefined;
let box: HTMLTextAreaElement;

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
  flushSync();
};
/** Types the text with the caret at its end, as the box would tell. */
async function type(text: string, caret = text.length) {
  box.value = typed.draft = text;
  box.setSelectionRange(caret, caret);
  box.dispatchEvent(new Event("input", { bubbles: true }));
  mountAgain();
  await settle();
}
let commands: typeof skills | undefined;
function mountAgain() {
  if (shown) return;
  shown = mount(SlashMenu, {
    target: document.body,
    props: {
      client,
      box,
      commands,
      get draft() {
        return typed.draft;
      },
      set draft(v: string) {
        typed.draft = v;
        box.value = v;
      },
    },
  });
}
const press = (k: string) => (shown as unknown as { key: (e: KeyboardEvent) => boolean }).key(new KeyboardEvent("keydown", { key: k, cancelable: true }));
const options = () => Array.from(document.querySelectorAll('[role="option"]')).map((o) => o.querySelector("b")!.textContent);

beforeEach(() => {
  box = document.createElement("textarea");
  document.body.append(box);
  box.focus();
  typed.draft = "";
  learn(skills);
});
afterEach(async () => {
  if (shown) await unmount(shown);
  shown = undefined;
  commands = undefined;
  document.body.innerHTML = "";
  learn([]);
});

describe("o gatilho", () => {
  it("abre com a barra no meio da frase, filtrada, e fecha em a/b, link e caminho", async () => {
    await type("use /cav");
    expect(options()).toEqual(["/caveman"]);
    await type("a/cav");
    expect(options()).toEqual([]);
    await type("veja https://x.com/cav");
    expect(options()).toEqual([]);
    await type("abra /home/cav");
    expect(options()).toEqual([]);
    await type("linha\n/");
    expect(options()).toEqual(["/caveman", "/resumo"]);
  });

  it("Enter escolhe: o chip entra com um espaço depois, no meio do texto", async () => {
    await type("use /cav agora", 8);
    expect(press("Enter")).toBe(true);
    await settle();
    expect(typed.draft).toBe("use /caveman agora");
    expect(box.selectionStart).toBe(13);
    // The "/caveman" is a chip now: drawn behind the box, the text as typed.
    expect(box.classList.contains("chipped")).toBe(true);
    expect(document.querySelector(".chip-mirror .sk")?.textContent).toBe("/caveman");
  });

  it("vários chips e várias linhas, cada um no seu lugar", async () => {
    await type("/caveman e\n/resumo fim\n/nada");
    const chips = Array.from(document.querySelectorAll(".chip-mirror .sk")).map((c) => c.textContent);
    expect(chips).toEqual(["/caveman", "/resumo"]);
    expect(document.querySelector(".chip-mirror")?.textContent).toBe("/caveman e\n/resumo fim\n/nada\u200b");
  });
});

describe("o chip é um bloco", () => {
  it("Backspace logo depois do chip leva o chip inteiro, e só ele", async () => {
    await type("use /resumo ok", 11);
    expect(press("Backspace")).toBe(true);
    await settle();
    expect(typed.draft).toBe("use  ok");
    expect(box.selectionStart).toBe(4);
    expect(box.classList.contains("chipped")).toBe(false);
  });

  it("Backspace depois do espaço do chip apaga só o espaço; Delete antes do chip o leva", async () => {
    await type("use /resumo ok", 12);
    expect(press("Backspace")).toBe(false);
    await type("use /resumo ok", 4);
    expect(press("Delete")).toBe(true);
    await settle();
    expect(typed.draft).toBe("use  ok");
  });

  it("o cursor que cai dentro do chip vai para a borda", async () => {
    await type("use /resumo ok", 11);
    box.setSelectionRange(7, 7);
    box.dispatchEvent(new Event("click", { bubbles: true }));
    await settle();
    expect(box.selectionStart).toBe(4);
  });

  it("com a caixa só de leitura ou uma skill desconhecida, o Backspace é do campo", async () => {
    await type("use /nada", 9);
    expect(press("Backspace")).toBe(false);
    await type("use /resumo", 11);
    box.readOnly = true;
    expect(press("Backspace")).toBe(false);
  });
});

describe("os comandos da caixa", () => {
  it("entram no começo da mensagem, no lugar da skill de mesmo nome", async () => {
    commands = [{ name: "resumo", description: "comando", problem: "" }];
    await type("/");
    expect(options()).toEqual(["/resumo", "/caveman"]);
    await type("use /");
    expect(options()).toEqual(["/caveman", "/resumo"]);
  });
});
