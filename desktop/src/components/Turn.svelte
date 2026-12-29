<!-- One entry of a conversation: who said it in the gutter, and what. -->
<script lang="ts">
  import type { Snippet } from "svelte";
  import { shortTime } from "../lib/view";

  let {
    head = false,
    name = "",
    at,
    to = "",
    marked = false,
    face,
    action,
    children,
  }: { head?: boolean; name?: string; at?: string; to?: string; marked?: boolean; face?: Snippet; action?: Snippet; children: Snippet } = $props();
</script>

<div class={["turn", head && "head", marked && "marked"]}>
  <div class="gutter">{#if head}{@render face?.()}{/if}</div>
  <div class="body">
    {#if head}
      <div class="by"><b>{name}</b>{#if to}<span class="muted">para {to}</span>{/if}<time class="muted">{shortTime(at)}</time></div>
    {/if}
    {@render children()}
  </div>
  {#if action}<div class="action">{@render action()}</div>{/if}
</div>

<style>
  .turn { position: relative; display: flex; gap: 12px; margin: 0 -8px; padding: 2px 8px; border-radius: 10px; }
  /* The message whose thread is open. */
  .turn.marked { background: color-mix(in srgb, var(--accent) 10%, transparent); }
  /* What can be done with a message shows when it is under the pointer or has the focus. */
  .action { position: absolute; z-index: 1; top: -14px; right: 8px; opacity: 0; pointer-events: none; }
  .turn:hover > .action, .action:focus-within { opacity: 1; pointer-events: auto; }
  .turn:hover:not(.marked) { background: light-dark(#00000008, #ffffff06); }
  .turn.head:not(:first-child) { margin-top: 14px; }
  .gutter { width: 36px; flex: none; display: flex; justify-content: center; align-items: flex-start; }
  .body { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 6px; }
  .by { display: flex; align-items: baseline; gap: 8px; line-height: 1.35; }
  b { font-weight: 650; }
  .by span, time { font-size: 12.5px; }
  time { font-variant-numeric: tabular-nums; }
</style>
