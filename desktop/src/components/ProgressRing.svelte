<!-- How many of the boxes of a description are ticked. -->
<script lang="ts">
  let { done, total, size = 14 }: { done: number; total: number; size?: number } = $props();

  const around = 2 * Math.PI * 6;
</script>

<svg aria-hidden="true" width={size} height={size} viewBox="0 0 16 16" fill="none" class={[done === total && "full"]}>
  <circle class="track" cx="8" cy="8" r="6" stroke-width="2" />
  {#if done}
    <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-dasharray="{(done / total) * around} {around}" transform="rotate(-90 8 8)" />
  {/if}
</svg>

<style>
  svg { flex: none; color: var(--accent); }
  .full { color: var(--ok); }
  .track { stroke: light-dark(#00000024, #ffffff24); }
</style>
