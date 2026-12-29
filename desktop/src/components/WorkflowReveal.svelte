<!-- Brings the chosen step into sight when it is out of it: a new one, or one
     the panel came over. Lives inside the board, where its view is known. -->
<script lang="ts">
  import { useSvelteFlow } from "@xyflow/svelte";
  import { untrack } from "svelte";

  /** `arranged` counts the times the board was put in order. */
  let { id, board, arranged = 0 }: { id: string | null; board: HTMLElement; arranged?: number } = $props();
  const flow = useSvelteFlow();

  // Put in order, the whole drawing comes into sight.
  $effect(() => {
    if (!arranged) return;
    const later = setTimeout(() => void flow.fitView({ maxZoom: 1, duration: 200 }), 60);
    return () => clearTimeout(later);
  });

  $effect(() => {
    const wanted = id;
    if (!wanted) return;
    // After the board took its new size and the step was measured.
    const later = setTimeout(() =>
      untrack(() => {
        const node = flow.getNode(wanted);
        if (!node) return;
        const box = board.getBoundingClientRect();
        const from = flow.flowToScreenPosition(node.position);
        const to = flow.flowToScreenPosition({ x: node.position.x + 220, y: node.position.y + 90 });
        if (from.x >= box.left && to.x <= box.right && from.y >= box.top && to.y <= box.bottom) return;
        void flow.setCenter(node.position.x + 110, node.position.y + 45, { zoom: flow.getZoom(), duration: 200 });
      }), 60);
    return () => clearTimeout(later);
  });
</script>
