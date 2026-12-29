<script lang="ts">
  import type { Pending } from "../lib/protocol";
  import { answersFor } from "../lib/view";

  let {
    pending,
    answer,
    dismiss,
  }: { pending: Pending; answer: (answers: object[]) => Promise<boolean>; dismiss: () => Promise<boolean> } = $props();

  // svelte-ignore state_referenced_locally (the parent keys this by question)
  let picked = $state(pending.questions.map((): number[] => []));
  // svelte-ignore state_referenced_locally
  let other = $state(pending.questions.map(() => ""));
  let step = $state(0);
  let sending = $state(false);
  // Focus follows the user from question to question, but is not taken from
  // the composer when the card arrives.
  let moved = false;

  const total = $derived(pending.questions.length);
  const question = $derived(pending.questions[step]);
  const last = $derived(step === total - 1);
  // One question with one choice: the choice is the answer.
  const direct = $derived(total === 1 && !pending.questions[0].multiSelect);
  const answered = $derived(picked[step].length > 0 || !!other[step].trim());
  const ready = $derived(answersFor(picked, other));

  function go(to: number) {
    moved = true;
    step = to;
  }

  async function send() {
    const answers = answersFor(picked, other);
    if (!answers || sending) return;
    sending = true;
    await answer(answers);
    sending = false;
  }

  async function giveUp() {
    if (sending) return;
    sending = true;
    await dismiss();
    sending = false;
  }

  function forward() {
    if (!answered) return;
    if (last) send();
    else go(step + 1);
  }

  function pick(o: number, clicks: number) {
    // The second click of a double click would answer the question that just came in.
    if (clicks > 1) return;
    if (question.multiSelect) {
      picked[step] = picked[step].includes(o) ? picked[step].filter((x) => x !== o) : [...picked[step], o];
      return;
    }
    picked[step] = [o];
    other[step] = "";
    // The last of several waits for the button, so there is time to go back.
    if (direct || !last) forward();
  }

  const arrive = (node: HTMLElement) => {
    if (!moved) return;
    (node.querySelector<HTMLElement>('[aria-pressed="true"]') ?? node.querySelector("button"))?.focus({ preventScroll: true });
    // A taller question would leave its buttons under the fold. The buttons
    // are drawn after the question, hence the wait.
    const form = node.closest("form");
    requestAnimationFrame(() => form?.scrollIntoView({ block: "nearest" }));
  };
</script>

<form onsubmit={(e) => (e.preventDefault(), forward())}>
  <div class="progress">
    {#if total > 1}
      <span class="track" aria-hidden="true">
        {#each pending.questions as _, i}<i class={{ done: i <= step }}></i>{/each}
      </span>
      <span class="count" role="status">Pergunta {step + 1} de {total}</span>
    {/if}
    <span class="spacer"></span>
    <button type="button" class="dismiss" disabled={sending} onclick={giveUp}>Não responder</button>
  </div>

  {#key step}
    <fieldset disabled={sending} {@attach arrive}>
      <legend>{question.question}</legend>
      {#if question.multiSelect}<p class="muted hint">Marque uma ou mais opções</p>{/if}
      <div class="options">
        {#each question.options as option, o}
          <button type="button" class={["option", { many: question.multiSelect }]} aria-pressed={picked[step].includes(o)} onclick={(e) => pick(o, e.detail)}>
            <span class="mark" aria-hidden="true">
              <svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 6.5l2.5 2.5 4.5-5.5" /></svg>
            </span>
            <span class="text">
              <b>{option.label}</b>
              {#if option.description}<span class="muted">{option.description}</span>{/if}
            </span>
          </button>
        {/each}
      </div>
      <input class="field" aria-label="Outra resposta para: {question.question}" placeholder="Ou escreva outra resposta" autocomplete="off" bind:value={other[step]} oninput={() => !question.multiSelect && (picked[step] = [])} />
    </fieldset>
  {/key}

  {#if !direct || other[0].trim()}
    <div class="actions">
      {#if step > 0}<button type="button" class="pill" disabled={sending} onclick={() => go(step - 1)}>Voltar</button>{/if}
      <span class="spacer"></span>
      <button type="submit" class="primary" disabled={sending || !(last ? ready : answered)}>{sending ? "Enviando…" : last ? "Responder" : "Próxima"}</button>
    </div>
  {/if}
</form>

<style>
  form { align-self: flex-start; width: min(520px, 100%); display: flex; flex-direction: column; gap: 14px; background: var(--raised); border: 1px solid var(--edge); border-radius: 16px; padding: 16px; }
  .progress { display: flex; align-items: center; gap: 12px; }
  .dismiss { flex: none; min-height: 28px; padding: 0 8px; border: 0; border-radius: 8px; background: none; color: var(--muted); font-size: 12px; }
  .dismiss:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .progress .spacer { flex: 0; }
  .progress:not(:has(.track)) .spacer { flex: 1; }
  .track { flex: 1; display: flex; gap: 4px; }
  .track i { flex: 1; height: 3px; border-radius: 2px; background: var(--active); transition: background-color 200ms; }
  .track i.done { background: var(--accent); }
  .count { font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
  fieldset { border: 0; padding: 0; margin: 0; min-width: 0; animation: step 200ms cubic-bezier(0.22, 1, 0.36, 1); }
  @keyframes step { from { opacity: 0; transform: translateX(8px); } }
  legend { padding: 0; font-size: 15px; font-weight: 600; line-height: 1.4; text-wrap: balance; overflow-wrap: anywhere; }
  .hint { margin: 2px 0 0; font-size: 12.5px; }
  .options { display: flex; flex-direction: column; gap: 6px; margin: 12px 0 8px; }
  .option { display: flex; gap: 12px; align-items: flex-start; min-height: 44px; padding: 11px 12px; border: 1px solid var(--line); border-radius: 12px; background: none; text-align: left; }
  .option:hover:not(:disabled) { background: var(--active); }
  .option[aria-pressed="true"] { border-color: color-mix(in srgb, var(--accent) 60%, transparent); background: color-mix(in srgb, var(--accent) 10%, transparent); }
  .mark { width: 18px; height: 18px; margin-top: 1px; flex: none; display: grid; place-items: center; border: 1.5px solid var(--muted); border-radius: 50%; color: transparent; transition: background-color 120ms, border-color 120ms, color 120ms; }
  .many .mark { border-radius: 5px; }
  [aria-pressed="true"] .mark { border-color: var(--accent); background: var(--accent); color: var(--on-accent); }
  .text { min-width: 0; display: flex; flex-direction: column; overflow-wrap: anywhere; }
  .text b { font-weight: 600; }
  .text .muted { font-size: 13px; }
  .field { background: var(--canvas); }
  .actions { display: flex; align-items: center; gap: 10px; }
</style>
