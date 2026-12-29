<!-- The form of an app that is set up with keys or a command, and of a server
     of the user's own. -->
<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { baseOf, filled, visible, type Field } from "../lib/apps";
  import type { Client } from "../lib/client";

  let {
    id,
    title,
    fields,
    own,
    call,
    saved,
    close,
  }: {
    /** The app, or `custom` for a new server. */
    id: string;
    title: string;
    fields: Field[];
    /** A server of the user's own has a name too. */
    own: boolean;
    call: Client["call"];
    saved: (id: string, browser: boolean) => void;
    close: () => void;
  } = $props();

  let dialog: HTMLDialogElement;
  // What is on screen starts from what is kept; the keys never come back.
  let values = $state(untrack(() => Object.fromEntries(fields.map((f) => [f.key, f.value || f.options[0]?.[0] || ""]))));
  let name = $state(untrack(() => (own && id !== "custom" ? title : "")));
  let busy = $state(false);
  let failed = $state("");

  onMount(() => dialog.showModal());

  const shown = $derived(visible(fields, values));
  const ready = $derived((!own || !!name.trim()) && filled(shown, values));

  async function save(event: Event) {
    event.preventDefault();
    if (busy || !ready) return;
    busy = true;
    failed = "";
    try {
      const done = await call<{ id: string }>("app.save", { id, name, values: Object.fromEntries(shown.map((f) => [f.key, values[f.key]])) });
      saved(done.id, ["gitlab", "meta"].includes(baseOf(id)) || (values.kind === "url" && values.auth === "login"));
    } catch (e) {
      failed = (e as Error).message;
    }
    busy = false;
  }
</script>

<dialog bind:this={dialog} onclose={close} aria-label={id === "custom" ? "Adicionar servidor" : `Configurar ${title}`}>
  <form onsubmit={save}>
    <h2>{id === "custom" ? "Adicionar servidor MCP" : title}</h2>
    {#if own}
      <label>Nome<input class="field" bind:value={name} maxlength="40" placeholder="Meu banco de dados" /></label>
    {/if}
    {#each shown as f (f.key)}
      <label>
        {f.label}
        {#if f.options.length}
          <select class="field" bind:value={values[f.key]}>
            {#each f.options as [value, label] (value)}<option {value}>{label}</option>{/each}
          </select>
        {:else if f.key === "env"}
          <textarea class="field" rows="3" spellcheck="false" bind:value={values[f.key]} placeholder={f.kept ? "Guardadas. Escreva para trocar." : f.hint}></textarea>
        {:else}
          <input class="field" type={f.secret ? "password" : "text"} autocomplete="off" spellcheck="false" bind:value={values[f.key]} placeholder={f.kept ? "Guardado. Escreva para trocar." : f.key === "url" || f.key === "command" || f.key === "brokers" ? f.hint.split(". ")[0] : ""} />
        {/if}
        {#if f.hint && !f.options.length && f.key !== "url" && f.key !== "command" && f.key !== "env"}<span class="muted">{f.hint}</span>{/if}
        {#if f.key === "command"}<span class="muted">O programa roda onde os agentes rodam, com o seu usuário. Só use um comando em que você confia.</span>{/if}
      </label>
    {/each}
    {#if failed}<p class="error" role="alert">{failed}</p>{/if}
    <div class="foot">
      <span class="muted">{busy ? "Testando… na primeira vez pode baixar o programa." : ""}</span>
      <button type="button" class="pill" onclick={() => dialog.close()}>Cancelar</button>
      <button class="primary" disabled={busy || !ready}>{busy ? "Testando…" : "Salvar"}</button>
    </div>
  </form>
</dialog>

<style>
  dialog { width: min(460px, calc(100vw - 32px)); max-height: calc(100vh - 64px); padding: 20px; border: 1px solid var(--edge); border-radius: 16px; background: var(--canvas); color: var(--text); }
  dialog::backdrop { background: light-dark(#0006, #000000a0); }
  form { display: flex; flex-direction: column; gap: 12px; }
  h2 { margin: 0; font-size: 16px; }
  label { display: flex; flex-direction: column; gap: 4px; font-size: 13px; font-weight: 600; }
  label span { font-weight: 400; font-size: 12px; }
  .field { font-weight: 400; }
  textarea { resize: vertical; }
  .error { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 13px; }
  .foot { display: flex; align-items: center; gap: 8px; }
  .foot span { flex: 1; font-size: 12px; }
</style>
