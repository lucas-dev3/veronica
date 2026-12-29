<!-- Who a card is for, drawn: you, one of the agents, or no one. -->
<script lang="ts">
  import { USER } from "../lib/boards";
  import type { Agent } from "../lib/protocol";
  import { lastName } from "../lib/view";
  import Avatar from "./Avatar.svelte";
  import Icon from "./Icon.svelte";

  let { who, agents, size = 20 }: { who: string; agents: Agent[]; size?: number } = $props();

  const agent = $derived(agents.find((a) => a.path === who));
</script>

{#if who && who !== USER}
  <Avatar path={who} name={lastName(who)} {size} avatar={agent?.avatar} avatarColor={agent?.avatarCor} />
{:else}
  <span class={[who ? "you" : "nobody"]} style:width="{size}px" style:height="{size}px" aria-hidden="true"><Icon name="person" size={Math.round(size * 0.6)} /></span>
{/if}

<style>
  span { flex: none; display: grid; place-items: center; border-radius: 50%; }
  .you { background: var(--accent); color: var(--on-accent); }
  .nobody { border: 1px dashed var(--edge); color: var(--muted); }
</style>
