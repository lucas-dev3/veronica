<!-- The icon of a file's kind. -->
<script lang="ts">
  import { fileIcon, iconName } from "../lib/fileIcons";

  let { path, size = 15 }: { path: string; size?: number } = $props();
</script>

<!-- The drawings come with the app, not from the folder. -->
<span aria-hidden="true" data-icon={iconName(path)} style:width="{size}px" style:height="{size}px">{@html fileIcon(path)}</span>

<style>
  span { flex: none; display: grid; }
  span :global(svg) { width: 100%; height: 100%; }
</style>
