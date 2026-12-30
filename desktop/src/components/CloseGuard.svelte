<!-- The app asks before it ends (src-tauri/src/main.rs). -->
<script lang="ts">
  import { onMount } from "svelte";
  import { closing } from "../transport";
  import Confirm from "./Confirm.svelte";

  let asking = $state(false);

  onMount(() => {
    const stop = closing.onAsk(() => {
      asking = true;
      void closing.heard();
    });
    return () => void stop.then((fn) => fn());
  });
</script>

{#if asking}
  <Confirm title="Fechar a Veronica?" text="Os agentes que estiverem trabalhando serão interrompidos." action="Fechar" run={() => void closing.quit()} close={() => (asking = false)} />
{/if}
