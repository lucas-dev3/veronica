<script lang="ts">
  // The line between the list and the conversation: dragged, or moved by the arrows.
  let {
    width,
    min,
    max,
    initial,
    resize,
    mirrored = false,
    label = "Largura da lista",
  }: { width: number; min: number; max: number; initial: number; resize: (width: number) => void; /** The panel is at the right of the line. */ mirrored?: boolean; label?: string } = $props();
  const way = $derived(mirrored ? -1 : 1);

  let from = $state<{ x: number; width: number } | null>(null);
  const to = (w: number) => resize(Math.round(Math.min(max, Math.max(min, w))));

  function down(event: PointerEvent) {
    if (event.button !== 0) return;
    event.preventDefault();
    (event.currentTarget as Element).setPointerCapture(event.pointerId);
    from = { x: event.clientX, width };
  }

  function key(event: KeyboardEvent) {
    const next = { ArrowLeft: width - 16 * way, ArrowRight: width + 16 * way, Home: min, End: max }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    to(next);
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (a focusable separator is a control) -->
<div
  class={["handle", from && "dragging"]}
  role="separator"
  aria-orientation="vertical"
  aria-label={label}
  aria-valuenow={width}
  aria-valuemin={min}
  aria-valuemax={max}
  tabindex="0"
  title="Arraste para mudar a largura; clique duas vezes para voltar ao padrão"
  onpointerdown={down}
  onpointermove={(e) => from && to(from.width + (e.clientX - from.x) * way)}
  onlostpointercapture={() => (from = null)}
  ondblclick={() => to(initial)}
  onkeydown={key}
></div>

<style>
  /* Lies over the line between the two, taking no room of its own. */
  .handle { position: relative; z-index: 3; width: 8px; margin: 0 -4px; flex: none; display: flex; justify-content: center; cursor: col-resize; touch-action: none; outline: none; }
  .handle::after { content: ""; width: 2px; margin: 14px 0; border-radius: 1px; background: transparent; transition: background-color 120ms; }
  .handle:hover::after { transition-delay: 100ms; }
  .handle:hover::after, .handle:focus-visible::after, .dragging::after { background: var(--accent); }
</style>
