<!-- The fields an agent asked for (show_ui), filled and sent at once. -->
<script lang="ts">
  import type { UiForm } from "../lib/protocol";
  import { canSend, formValues, initialDrafts } from "../lib/ui";

  let {
    form,
    send,
    dismiss,
  }: {
    form: UiForm;
    /** Why the engine refused; "" when it took the answer. */
    send: (values: object) => Promise<string>;
    dismiss: () => Promise<boolean>;
  } = $props();

  const uid = $props.id();
  // svelte-ignore state_referenced_locally (the parent keys this by form id)
  let drafts = $state(initialDrafts(form.fields));
  // Errors are told after the first try, and then follow what is typed.
  let tried = $state(false);
  // A date half typed reads as empty: only the control knows.
  let partial = $state<boolean[]>([]);
  // The same, followed key by key: it is something to send, though not yet told.
  let half = $state<boolean[]>([]);
  let refused = $state("");
  let sending = $state(false);

  const checked = $derived(formValues(form.fields, drafts));
  const errors = $derived(form.fields.map((_, i) => (partial[i] ? "precisa ser uma data completa" : tried ? checked.errors[i] : "")));
  const ready = $derived(canSend(form.fields, drafts, half));

  const described = (i: number) => [form.fields[i].help && `${uid}-${i}-help`, errors[i] && `${uid}-${i}-error`].filter(Boolean).join(" ") || undefined;

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!ready || sending) return;
    const node = event.currentTarget as HTMLFormElement;
    tried = true;
    refused = "";
    partial = form.fields.map((f, i) => f.type === "date" && !!node.querySelector<HTMLInputElement>(`#${uid}-${i}`)?.validity.badInput);
    const wrong = form.fields.findIndex((_, i) => partial[i] || checked.errors[i]);
    if (wrong >= 0) {
      node.querySelector<HTMLElement>(`[data-field="${wrong}"] :is(input, textarea)`)?.focus();
      return;
    }
    sending = true;
    refused = await send(checked.values!);
    sending = false;
  }

  // Typing part of a date changes no value, so no input event tells of it.
  function typed(i: number, control: HTMLInputElement) {
    half[i] = control.validity.badInput;
    if (!half[i]) partial[i] = false;
  }

  async function giveUp() {
    if (sending) return;
    sending = true;
    await dismiss();
    sending = false;
  }

  // A form taller than the conversation is read from its top.
  const arrive = (node: HTMLElement) => {
    const frame = requestAnimationFrame(() => {
      const view = node.closest(".scroll");
      if (view && node.offsetHeight > view.clientHeight) node.scrollIntoView({ block: "start" });
    });
    return () => cancelAnimationFrame(frame);
  };
</script>

{#snippet tag(required?: boolean)}
  {#if !required}<span class="optional">opcional</span>{/if}
{/snippet}

{#snippet notes(i: number)}
  {#if form.fields[i].help}<p class="help" id="{uid}-{i}-help">{form.fields[i].help}</p>{/if}
  {#if errors[i]}<p class="error" id="{uid}-{i}-error">{errors[i]}</p>{/if}
{/snippet}

<form novalidate aria-labelledby="{uid}-title" onsubmit={submit} {@attach arrive}>
  <div class="head">
    <h3 id="{uid}-title">{form.title}</h3>
    <button type="button" class="dismiss" disabled={sending} onclick={giveUp}>Não responder</button>
  </div>

  <fieldset class="all" disabled={sending}>
    {#each form.fields as field, i}
      {#if field.type === "boolean" || field.type === "choice" || field.type === "multichoice"}
        <fieldset data-field={i} aria-describedby={described(i)}>
          <legend>{field.label} {@render tag(field.required)}</legend>
          <div class={["options", { short: field.type === "boolean" }]}>
            {#if field.type === "boolean"}
              {#each [true, false] as yes}
                <label class="option"><input type="radio" name="{uid}-{i}" value={yes} bind:group={drafts[i]} />{yes ? "Sim" : "Não"}</label>
              {/each}
            {:else}
              {#each field.options ?? [] as option}
                <label class="option">
                  {#if field.type === "choice"}
                    <input type="radio" name="{uid}-{i}" value={option} bind:group={drafts[i]} />
                  {:else}
                    <input type="checkbox" name="{uid}-{i}" value={option} bind:group={drafts[i] as string[]} />
                  {/if}
                  {option}
                </label>
              {/each}
            {/if}
          </div>
          <!-- A radio once picked cannot be unpicked, and this answer may be left out. -->
          {#if !field.required && field.type !== "multichoice" && drafts[i] !== null && drafts[i] !== ""}
            <button type="button" class="clear" aria-label="Limpar {field.label}" onclick={() => (drafts[i] = field.type === "boolean" ? null : "")}>Limpar</button>
          {/if}
          {@render notes(i)}
        </fieldset>
      {:else}
        <div class="one" data-field={i}>
          <label for="{uid}-{i}">{field.label} {@render tag(field.required)}</label>
          {#if field.type === "longtext"}
            <textarea id="{uid}-{i}" class="field" rows="3" aria-required={field.required} aria-invalid={!!errors[i]} aria-describedby={described(i)} bind:value={drafts[i]}></textarea>
          {:else if field.type === "date"}
            <input id="{uid}-{i}" class="field date" type="date" max="9999-12-31" aria-required={field.required} aria-invalid={!!errors[i]} aria-describedby={described(i)} bind:value={drafts[i]} oninput={() => (partial[i] = false)} onchange={(e) => typed(i, e.currentTarget)} onkeyup={(e) => typed(i, e.currentTarget)} />
          {:else}
            <input id="{uid}-{i}" class={["field", { number: field.type === "number" }]} type="text" inputmode={field.type === "number" ? "decimal" : "text"} spellcheck={field.type !== "number"} autocomplete="off" aria-required={field.required} aria-invalid={!!errors[i]} aria-describedby={described(i)} bind:value={drafts[i]} />
          {/if}
          {@render notes(i)}
        </div>
      {/if}
    {/each}
  </fieldset>

  {#if refused}<p class="error" role="alert">{refused}</p>{/if}
  <div class="actions">
    <button type="submit" class="primary" disabled={sending || !ready}>{sending ? "Enviando…" : "Enviar"}</button>
  </div>
</form>

<style>
  form { align-self: flex-start; width: min(520px, 100%); display: flex; flex-direction: column; gap: 14px; background: var(--raised); border: 1px solid var(--edge); border-radius: 16px; padding: 16px; scroll-margin-top: 12px; }
  p, h3 { margin: 0; overflow-wrap: anywhere; }
  .head { display: flex; align-items: flex-start; gap: 12px; }
  h3 { flex: 1; min-width: 0; font-size: 15px; font-weight: 600; line-height: 1.4; text-wrap: balance; }
  .dismiss, .clear { flex: none; min-height: 28px; padding: 0 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-size: 12px; }
  .dismiss { margin: -3px -6px 0 0; }
  .dismiss:hover:not(:disabled), .clear:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .clear { align-self: flex-start; }
  fieldset { border: 0; padding: 0; margin: 0; min-width: 0; }
  .all { display: flex; flex-direction: column; gap: 16px; }
  .one, .all fieldset { display: flex; flex-direction: column; gap: 6px; }
  label:not(.option), legend { padding: 0; font-weight: 600; overflow-wrap: anywhere; }
  /* A legend is not a flex item: the gap under it is its own. */
  legend { margin-bottom: 6px; }
  .optional { margin-left: 4px; color: var(--muted); font-size: 12px; font-weight: 400; }
  .field { background: var(--canvas); }
  textarea { resize: vertical; }
  .date { width: auto; align-self: flex-start; min-width: 180px; }
  .number { max-width: 220px; font-variant-numeric: tabular-nums; }
  [aria-invalid="true"] { border-color: var(--danger); }
  .options { display: flex; flex-direction: column; gap: 6px; }
  .short { flex-direction: row; }
  .option { display: flex; gap: 10px; align-items: center; min-height: 40px; padding: 8px 12px; border: 1px solid var(--line); border-radius: 12px; overflow-wrap: anywhere; cursor: pointer; }
  .short .option { min-width: 96px; }
  .option:hover { background: var(--active); }
  .option:has(:checked) { border-color: color-mix(in srgb, var(--accent) 60%, transparent); background: color-mix(in srgb, var(--accent) 10%, transparent); }
  .option input { flex: none; width: 16px; height: 16px; margin: 0; accent-color: var(--accent); }
  .help { color: var(--muted); font-size: 12.5px; }
  .error { font-size: 12.5px; }
  .actions { display: flex; justify-content: flex-end; }
</style>
