<!-- An image of a card or of a message, small: its bytes are asked once and drawn from a blob,
     let go of with the thumbnail. -->
<script lang="ts">
  import { onMount } from "svelte";
  import type { Client } from "../lib/client";
  import { dataBytes } from "../lib/notes";
  import Icon from "./Icon.svelte";

  // With a path it is of a message of that conversation; without, of a card.
  let { client, id, path, type, name, open }: { client: Client; id: string; path?: string; type: string; name: string; open: (url: string) => void } = $props();

  let url = $state("");
  let failed = $state("");

  onMount(() => {
    let made = "";
    let gone = false;
    client.call<{ data: string }>(path ? "file.get" : "attachment.get", { path, id }).then(
      ({ data }) => {
        // Off the screen before the answer: nothing to draw, nothing to keep.
        if (!gone) url = made = URL.createObjectURL(new Blob([dataBytes(data)], { type }));
      },
      (e: Error) => (failed = e.message),
    );
    return () => {
      gone = true;
      if (made) URL.revokeObjectURL(made);
    };
  });
</script>

<button type="button" disabled={!url || !!failed} title={failed || "Ampliar"} aria-label="Ampliar {name}" onclick={() => open(url)}>
  <!-- Not draggable: dragged over the card, it would be attached again. -->
  {#if url && !failed}<img src={url} alt="" draggable="false" onerror={() => (failed = "A imagem não abre")} />{:else}<Icon name="file" size={20} />{/if}
</button>

<style>
  button { flex: none; width: 56px; height: 56px; display: grid; place-items: center; overflow: hidden; padding: 0; border: 1px solid var(--line); border-radius: 9px; background: var(--canvas); color: var(--muted); }
  button:disabled { cursor: default; opacity: 1; }
  button:not(:disabled) { cursor: zoom-in; }
  img { width: 100%; height: 100%; object-fit: cover; }
</style>
