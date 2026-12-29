<!-- One drawing of lib/icons, at the size asked. -->
<script lang="ts">
  import { icons } from "../lib/icons";

  let { name, size = 16, label }: { name: keyof typeof icons; size?: number; label?: string } = $props();
</script>

<svg role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : "true"} width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
  <path d={icons[name]} />
</svg>

<style>
  svg { flex: none; }
</style>
