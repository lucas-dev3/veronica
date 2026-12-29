<!-- The tile that tells one app from another. -->
<script lang="ts">
  import { marks } from "../lib/app-marks";
  import { baseOf } from "../lib/apps";

  let { id, name, size = 38 }: { id: string; name: string; size?: number } = $props();

  const mark = $derived(marks[baseOf(id)]);
</script>

{#if mark && "path" in mark}
  <span class="logo" style:--size="{size}px" style:background={mark.back} style:color={mark.ink}><svg aria-hidden="true" viewBox="0 0 24 24" fill="currentColor"><path d={mark.path} /></svg></span>
{:else if mark}
  <img class="logo" style:--size="{size}px" src={mark.image} alt="" />
{:else}
  <span class="logo" style:--size="{size}px" aria-hidden="true">{name[0]}</span>
{/if}

<style>
  .logo { width: var(--size); height: var(--size); flex: none; display: grid; place-items: center; border-radius: calc(var(--size) / 4); background: var(--raised); object-fit: cover; font-weight: 600; box-shadow: inset 0 0 0 1px var(--line); }
  /* An inset shadow does not draw over an image: a white tile needs its edge. */
  img.logo { outline: 1px solid var(--line); outline-offset: -1px; }
  svg { width: 58%; height: 58%; }
</style>
