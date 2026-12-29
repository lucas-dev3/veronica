/** Where a list opened by a button goes: below it, or above when only there it fits. */
export function place(button: HTMLElement, list: HTMLElement) {
  const box = button.getBoundingClientRect();
  const below = innerHeight - box.bottom - 12;
  const tall = list.offsetHeight;
  return {
    width: box.width,
    left: Math.max(8, Math.min(box.left, innerWidth - list.offsetWidth - 8)),
    top: tall > below ? Math.max(8, box.top - tall - 4 > 8 ? box.top - tall - 4 : innerHeight - tall - 8) : box.bottom + 4,
  };
}
