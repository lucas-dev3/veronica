<!-- How far along a status is, by its place among the others: nothing done in
     the first, more of the circle filled further on, a check where it ends. -->
<script lang="ts">
  import type { Status } from "../lib/protocol";

  let { statuses, id, size = 14 }: { statuses: Status[]; id: string; size?: number } = $props();

  const index = $derived(statuses.findIndex((s) => s.id === id));
  const done = $derived(!!statuses[index]?.done);
  // The open ones share the way; the first has none of it walked.
  const part = $derived(index / Math.max(1, statuses.filter((s) => !s.done).length));
  const around = 2 * Math.PI * 2.5;
</script>

<svg aria-hidden="true" width={size} height={size} viewBox="0 0 16 16" fill="none" class={[done ? "done" : index > 0 && "going"]}>
  {#if done}
    <circle cx="8" cy="8" r="7" fill="currentColor" />
    <path d="M5 8.2l2.1 2.1L11.2 6" stroke="var(--canvas)" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
  {:else}
    <circle cx="8" cy="8" r="6.25" stroke="currentColor" stroke-width="1.5" stroke-dasharray={index === 0 ? "2.4 2.1" : undefined} />
    {#if index > 0}
      <circle cx="8" cy="8" r="2.5" stroke="currentColor" stroke-width="5" stroke-dasharray="{Math.min(part, 0.85) * around} {around}" transform="rotate(-90 8 8)" />
    {/if}
  {/if}
</svg>

<style>
  svg { flex: none; color: var(--muted); }
  .going { color: var(--warn); }
  .done { color: var(--ok); }
</style>
