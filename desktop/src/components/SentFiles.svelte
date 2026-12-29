<!-- The files a message of the user went with. -->
<script lang="ts">
  import { getContext } from "svelte";
  import type { Client } from "../lib/client";
  import { imageType, sizeText } from "../lib/notes";
  import type { SentFile } from "../lib/protocol";
  import type { Viewed } from "../lib/tabs";
  import Icon from "./Icon.svelte";
  import Thumbnail from "./Thumbnail.svelte";

  let { files }: { files: SentFile[] } = $props();

  // Where there is no conversation to ask from, the names are what is shown.
  const from = getContext<{ client: Client; path: () => string; view: (file: Viewed) => void } | undefined>("files");
</script>

<ul aria-label="Anexos">
  {#each files as file (file.id)}
    {const type = $derived(imageType(file.name))}
    {const open = () => from?.view({ id: file.id, name: file.name })}
    <li>
      {#if type && from}
        <Thumbnail client={from.client} id={file.id} path={from.path()} {type} name={file.name} {open} />
      {:else}
        <Icon name="file" size={14} />
      {/if}
      <button type="button" class="name" disabled={!from} title="Abrir em uma aba" onclick={open}>{file.name}</button>
      <span class="muted">{sizeText(file.size)}</span>
    </li>
  {/each}
</ul>

<style>
  ul { display: flex; flex-wrap: wrap; gap: 8px; margin: 4px 0 0; padding: 0; list-style: none; }
  li { display: flex; align-items: center; gap: 6px; font-size: 12.5px; }
  .name { padding: 0; border: 0; background: none; color: inherit; font: inherit; text-align: left; overflow-wrap: anywhere; }
  .name:not(:disabled):hover { text-decoration: underline; }
</style>
