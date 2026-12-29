<script lang="ts">
  import { modal } from "../lib/dialog";
  import { onMount } from "svelte";

  let {
    title,
    text,
    action,
    extra,
    run,
    close,
  }: { title: string; text: string; action: string; extra?: string; run: (extra: boolean) => void; close: () => void } = $props();

  let dialog: HTMLDialogElement;
  let checked = $state(false);

  onMount(() => dialog.showModal());
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="confirm-title">
  <h2 id="confirm-title">{title}</h2>
  <p class="muted">{text}</p>
  {#if extra}
    <label><input type="checkbox" bind:checked /> {extra}</label>
  {/if}
  <div class="actions">
    <!-- Cancelling comes first: it is what Enter does without a look. -->
    <button class="pill" onclick={() => dialog.close()}>Cancelar</button>
    <button
      class="primary"
      onclick={() => {
        run(checked);
        dialog.close();
      }}>{action}</button
    >
  </div>
</dialog>

<style>
  dialog { width: min(420px, calc(100vw - 32px)); padding: 20px 22px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  h2 { margin: 0 0 8px; font-size: 16px; overflow-wrap: anywhere; }
  p { margin: 0 0 14px; }
  label { display: flex; align-items: center; gap: 8px; margin-bottom: 16px; accent-color: var(--accent); }
  .actions { display: flex; justify-content: flex-end; gap: 10px; }
</style>
