<!-- Deleting a status. Its cards go to another one: none is lost. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { modal } from "../lib/dialog";
  import type { Status } from "../lib/protocol";

  let {
    status,
    cards,
    others,
    remove,
    close,
  }: { status: Status; cards: number; others: Status[]; remove: (moveTo?: string) => Promise<unknown>; close: () => void } = $props();

  let dialog: HTMLDialogElement;
  let chosen = $state("");
  const moveTo = $derived(others.some((s) => s.id === chosen) ? chosen : others[0]?.id);
  let error = $state("");
  let saving = $state(false);

  onMount(() => dialog.showModal());

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (saving) return;
    saving = true;
    error = "";
    try {
      await remove(cards ? moveTo : undefined);
      dialog.close();
    } catch (e) {
      error = (e as Error).message;
    }
    saving = false;
  }
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="status-title">
  <h2 id="status-title">Apagar o status {status.name}?</h2>
  <form onsubmit={submit}>
    {#if cards && others.length}
      <label>{cards === 1 ? "Mover o cartão dele para" : `Mover os ${cards} cartões dele para`}
        <select class="field" value={moveTo} onchange={(e) => (chosen = e.currentTarget.value)}>
          {#each others as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
        </select>
      </label>
    {:else if !cards}
      <p class="muted">Ele não tem cartões.</p>
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="pill" onclick={() => dialog.close()}>Cancelar</button>
      <button type="submit" class="primary" disabled={saving}>Apagar</button>
    </div>
  </form>
</dialog>

<style>
  dialog { width: min(420px, calc(100vw - 32px)); padding: 20px 22px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  h2 { margin: 0 0 14px; font-size: 16px; overflow-wrap: anywhere; }
  form { display: flex; flex-direction: column; gap: 12px; }
  label { display: flex; flex-direction: column; gap: 4px; font-size: 13px; }
  p { margin: 0; }
  .actions { display: flex; justify-content: flex-end; gap: 10px; }
</style>
