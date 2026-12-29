<!-- The mark of VS Code, on the button that opens it (material-icon-theme, MIT). -->
<script lang="ts">
  import mark from "../../node_modules/material-icon-theme/icons/vscode.svg?raw";

  let { size = 17 }: { size?: number } = $props();
</script>

<span aria-hidden="true" style:width="{size}px" style:height="{size}px">{@html mark}</span>

<style>
  span { flex: none; display: grid; }
  span :global(svg) { width: 100%; height: 100%; }
</style>
