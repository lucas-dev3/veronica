<!-- Three bars, as many lit as the priority is high. -->
<script lang="ts">
  import type { Priority } from "../lib/protocol";

  let { level }: { level: Priority } = $props();
</script>

<span class={[["", "low", "medium", "high"][level]]} aria-hidden="true">
  {#each [1, 2, 3] as bar (bar)}<i class={[bar <= level && "on"]} style:height="{3 + bar * 3}px"></i>{/each}
</span>

<style>
  span { flex: none; display: inline-flex; align-items: flex-end; gap: 2px; height: 12px; }
  i { width: 3px; border-radius: 1px; background: light-dark(#00000024, #ffffff1f); }
  .low i.on { background: var(--ok); }
  .medium i.on { background: var(--warn); }
  .high i.on { background: var(--danger); }
</style>
