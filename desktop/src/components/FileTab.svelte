<!-- An attachment in a tab of its own: an image drawn, a text read. -->
<script lang="ts">
  import type { Client } from "../lib/client";
  import { dataBytes, imageType } from "../lib/notes";
  import type { Viewed } from "../lib/tabs";

  let { client, path, file }: { client: Client; path: string; file: Viewed } = $props();

  let url = $state("");
  let text = $state<string | null>(null);
  let error = $state("");

  $effect(() => {
    const { name, id, blob } = file;
    const type = imageType(name);
    let made = "";
    let gone = false;
    url = error = "";
    text = null;
    const read = async () => {
      const bytes = blob ?? new Blob([dataBytes((await client.call<{ data: string }>("file.get", { path, id })).data)]);
      if (type) {
        if (!gone) url = made = URL.createObjectURL(new Blob([bytes], { type }));
      } else {
        // Shown as text, never as a page: nothing in it runs.
        const read = await bytes.text();
        if (!gone) text = read;
      }
    };
    read().catch((e: Error) => (error = e.message));
    return () => {
      gone = true;
      if (made) URL.revokeObjectURL(made);
    };
  });
</script>

<section aria-label={file.name}>
  <header><b>{file.name}</b></header>
  <div class="body">
    {#if error}
      <p class="error" role="alert">{error}</p>
    {:else if url}
      <img src={url} alt={file.name} onerror={() => (error = "A imagem não abre")} />
    {:else if text !== null}
      <pre>{text}</pre>
    {/if}
  </div>
</section>

<style>
  section { flex: 1; min-height: 0; display: flex; flex-direction: column; }
  header { flex: none; padding: 14px 20px; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
  .body { flex: 1; min-height: 0; overflow: auto; display: flex; padding: 20px; }
  /* The margin centres it, and lets what does not fit be scrolled to. */
  img { margin: auto; max-width: 100%; max-height: 100%; object-fit: contain; }
  pre { width: 100%; margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 13px; line-height: 1.6; }
</style>
