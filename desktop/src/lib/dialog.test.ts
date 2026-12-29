import { expect, it, vi } from "vitest";
import { modal } from "./dialog";

function fake() {
  const handlers: Record<string, (e: object) => void> = {};
  const close = vi.fn();
  const classes = new Set<string>();
  let finish = () => {};
  const finished = new Promise<void>((r) => (finish = r));
  const dialog = {
    close,
    classList: { add: (c: string) => classes.add(c), contains: (c: string) => classes.has(c) },
    getAnimations: () => [{ finished }],
    getBoundingClientRect: () => ({ left: 100, right: 300, top: 100, bottom: 300 }),
    addEventListener: (type: string, fn: (e: object) => void) => (handlers[type] = fn),
    removeEventListener: (type: string) => delete handlers[type],
  };
  modal(dialog as unknown as HTMLDialogElement);
  const at = (x: number, target: object = dialog) => ({ target, clientX: x, clientY: 200 });
  const click = (down: object, up: object) => (handlers.pointerdown(down), handlers.click(up));
  const cancel = () => {
    const event = { target: dialog, preventDefault: vi.fn() };
    handlers.cancel(event);
    return event;
  };
  const press = (key: string, target: object = { closest: () => null }, defaultPrevented = false) => {
    const event = { key, target, defaultPrevented, preventDefault: vi.fn() };
    handlers.keydown(event);
    return event;
  };
  // Lets the animation end and what waits for it run.
  const settle = () => (finish(), new Promise((r) => setTimeout(r)));
  return { dialog, close, classes, at, click, cancel, press, settle };
}

it("fecha quando o clique começa e termina fora da janela", async () => {
  const { close, at, click, settle } = fake();
  click(at(10), at(10));
  await settle();
  expect(close).toHaveBeenCalledOnce();
});

it("não fecha no respiro, no conteúdo nem ao arrastar uma seleção para fora", () => {
  const { classes, at, click } = fake();
  click(at(110), at(110));
  click(at(10, {}), at(10, {}));
  click(at(200, {}), at(10));
  expect(classes.has("closing")).toBe(false);
});

it("só fecha depois da animação de saída, também pelo Esc, e uma vez só", async () => {
  const { dialog, close, classes, cancel, settle } = fake();
  expect(cancel().preventDefault).toHaveBeenCalled();
  dialog.close();
  expect(classes.has("closing")).toBe(true);
  expect(close).not.toHaveBeenCalled();
  await settle();
  expect(close).toHaveBeenCalledOnce();
});

it("segura o Esc na tecla, antes de o navegador decidir fechar por conta própria", () => {
  const { classes, press } = fake();
  const event = press("Escape");
  expect(event.preventDefault).toHaveBeenCalled();
  expect(classes.has("closing")).toBe(true);
});

it("deixa o Esc para a lista aberta por cima, e para quem já o usou", () => {
  const { classes, press } = fake();
  expect(press("Escape", { closest: () => ({}) }).preventDefault).not.toHaveBeenCalled();
  press("Escape", undefined, true);
  press("Enter");
  expect(classes.has("closing")).toBe(false);
});
