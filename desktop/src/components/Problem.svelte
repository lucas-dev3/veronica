<script lang="ts">
  import type { Failure } from "../lib/protocol";
  import { failureText } from "../lib/view";
  import { places } from "../transport";

  let { failure, retry }: { failure: Failure; retry: () => void } = $props();
  const text = $derived(failureText(failure));
</script>

<div role="alert">
  <h1>{text.title}</h1>
  <p class="muted">{text.detail}</p>
  <button class="primary" onclick={retry}>{failure.kind === "stopped" ? "Reiniciar o motor" : "Tentar de novo"}</button>
  {#if failure.kind === "place"}
    <button class="pill" onclick={() => places.set(null)}>Usar o Windows</button>
  {/if}
</div>

<style>
  div { max-width: 640px; margin: 0 auto; padding: 18vh 24px 0; display: flex; flex-direction: column; gap: 14px; align-items: flex-start; }
  h1 { margin: 0; font-size: 22px; font-weight: 600; }
  p { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
