<!-- One name asked: of a board or of a status. A refusal keeps what was typed. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { modal } from "../lib/dialog";

  let {
    title,
    value = "",
    action,
    max,
    save,
    close,
  }: { title: string; value?: string; action: string; max: number; save: (name: string) => Promise<unknown>; close: () => void } = $props();

  let dialog: HTMLDialogElement;
  // svelte-ignore state_referenced_locally (only where it starts)
  let name = $state(value);
  let error = $state("");
  let saving = $state(false);

  onMount(() => dialog.showModal());

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (saving) return;
    saving = true;
    error = "";
    try {
      await save(name);
      dialog.close();
    } catch (e) {
      error = (e as Error).message;
    }
    saving = false;
  }
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="name-title">
  <h2 id="name-title">{title}</h2>
  <form onsubmit={submit}>
    <!-- svelte-ignore a11y_autofocus (the dialog opens to be typed in) -->
    <input class="field" bind:value={name} maxlength={max} autocomplete="off" aria-label="Nome" placeholder="Nome" autofocus />
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="pill" onclick={() => dialog.close()}>Cancelar</button>
      <button type="submit" class="primary" disabled={saving}>{action}</button>
    </div>
  </form>
</dialog>

<style>
  dialog { width: min(420px, calc(100vw - 32px)); padding: 20px 22px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  h2 { margin: 0 0 14px; font-size: 16px; }
  form { display: flex; flex-direction: column; gap: 12px; }
  p { margin: 0; }
  .actions { display: flex; justify-content: flex-end; gap: 10px; }
</style>
