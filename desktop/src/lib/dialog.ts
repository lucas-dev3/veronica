/**
 * What every modal `<dialog>` of the app does: a click on the backdrop closes
 * it, and it leaves animated (`.closing` in app.css) however it is closed.
 */
export function modal(dialog: HTMLDialogElement) {
  const now = dialog.close.bind(dialog);
  // `onclose` takes the dialog off the screen, so the way out is played first.
  dialog.close = () => {
    if (dialog.classList.contains("closing")) return;
    dialog.classList.add("closing");
    Promise.allSettled(dialog.getAnimations().map((a) => a.finished)).then(() => now());
  };
  // Esc closes at once on its own.
  const cancel = (e: Event) => {
    if (e.target !== dialog) return;
    e.preventDefault();
    dialog.close();
  };
  // Taken at the key: asked again with no click in between, Chromium stops
  // obeying `cancel` and closes with what was typed. An open popover keeps its
  // own Esc.
  const escape = (e: KeyboardEvent) => {
    if (e.key !== "Escape" || e.defaultPrevented || (e.target as Element).closest?.("[popover]:popover-open")) return;
    e.preventDefault();
    dialog.close();
  };
  // The backdrop reports the dialog itself as the target, and so does its
  // padding: only the position tells them apart.
  const outside = (e: MouseEvent) => {
    if (e.target !== dialog) return false;
    const box = dialog.getBoundingClientRect();
    return e.clientX < box.left || e.clientX > box.right || e.clientY < box.top || e.clientY > box.bottom;
  };
  // A selection dragged from inside and released outside is not a click outside.
  let began = false;
  const down = (e: MouseEvent) => (began = outside(e));
  const click = (e: MouseEvent) => began && outside(e) && dialog.close();
  dialog.addEventListener("pointerdown", down);
  dialog.addEventListener("click", click);
  dialog.addEventListener("cancel", cancel);
  dialog.addEventListener("keydown", escape);
  return () => {
    dialog.removeEventListener("pointerdown", down);
    dialog.removeEventListener("click", click);
    dialog.removeEventListener("cancel", cancel);
    dialog.removeEventListener("keydown", escape);
  };
}
