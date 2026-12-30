<!-- What a new version brings, before installing it. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { modal } from "../lib/dialog";
  import { installUpdate, update } from "../lib/update.svelte";
  import type { Available } from "../transport";
  import Markdown from "./Markdown.svelte";

  let { found, close }: { found: Available; close: () => void } = $props();

  let dialog: HTMLDialogElement;

  onMount(() => dialog.showModal());
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="update-title">
  <h2 id="update-title">Veronica {found.version}</h2>
  <div class="notes">
    {#if found.notes.trim()}<Markdown text={found.notes} />{:else}<p class="muted">Sem descrição para esta versão.</p>{/if}
  </div>
  <p class="muted">O app baixa a versão nova, fecha e abre de novo. Os agentes que estiverem trabalhando serão interrompidos.</p>
  {#if update.failed}<p class="error" role="alert">{update.failed}</p>{/if}
  <div class="actions">
    <button class="pill" onclick={() => dialog.close()}>Depois</button>
    <button class="primary" disabled={update.busy} onclick={() => void installUpdate(found.version)}>{update.busy ? "Atualizando…" : "Atualizar agora"}</button>
  </div>
</dialog>

<style>
  dialog { width: min(520px, calc(100vw - 32px)); padding: 20px 22px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  h2 { margin: 0 0 12px; font-size: 18px; }
  .notes { max-height: min(360px, 45vh); overflow-y: auto; margin-bottom: 14px; }
  p { margin: 0 0 14px; }
  .actions { display: flex; justify-content: flex-end; gap: 10px; }
</style>
