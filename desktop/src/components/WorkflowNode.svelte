<!-- A step on the board: what it does, filled in on the card itself, and the
     dots the arrows tie. In a run the card is only read. -->
<script lang="ts">
  import { Handle, Position, type NodeProps } from "@xyflow/svelte";
  import { getContext } from "svelte";
  import { CARD, type Card } from "../lib/card";
  import { displayName, lastName } from "../lib/view";
  import { cronWords } from "../lib/schedule";
  import { kindNames, lacking, MAX_NAME, MAX_TEXT, STEP_LIMIT, when, type FlowNode } from "../lib/workflows";
  import Icon from "./Icon.svelte";
  import Person from "./Person.svelte";
  import Picker from "./Picker.svelte";
  import ScheduleFields from "./ScheduleFields.svelte";

  let { id, data, selected }: NodeProps = $props();
  const step = $derived((data as FlowNode["data"]).step);
  const who = $derived((data as FlowNode["data"]).who);
  const missing = $derived((data as FlowNode["data"]).missing);
  const standing = $derived((data as FlowNode["data"]).standing);
  const card = getContext<Card | undefined>(CARD);

  const lacks = $derived(lacking(step));
  const warned = (field: string) => missing && lacks.includes(field);
  const detail = $derived(step.kind === "trigger" ? cronWords(step.cron) : step.kind === "approval" ? step.question : who || "sem agente");
  const kindIcons = { trigger: "spark", agent: "agent", condition: "sort", approval: "check" } as const;
  const options = $derived(card?.agents.map((a) => ({ value: a.path, label: displayName(lastName(a.path)), note: a.space })) ?? []);
</script>

{#if step.kind !== "trigger"}
  <Handle type="target" position={Position.Left} style="top: 24px" title="Entrada" />
{/if}
<div class={["step", selected && "selected", missing && "missing", standing?.tone]}>
  <div class="head">
    <span class="kind" title={kindNames[step.kind]}><Icon name={kindIcons[step.kind]} size={14} label={kindNames[step.kind]} /></span>
    {#if card}
      <input class="name nodrag nokey" aria-label="Nome do passo" value={step.name} placeholder={kindNames[step.kind]} maxlength={MAX_NAME} autocomplete="off" oninput={(e) => card.edit(id, { name: e.currentTarget.value })} onchange={() => card.commit()} />
      <!-- A tool does its own thing: the click does not also pick this step. -->
      <!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
      <span class="tools nodrag nokey" onclick={(e) => e.stopPropagation()}>
        <button type="button" aria-label="Ligar a outro passo" title="Ligar" aria-haspopup="menu" onclick={(e) => card.ties(id, e.currentTarget)}><Icon name="link" size={14} /></button>
        {#if step.kind !== "trigger"}
          <button type="button" aria-label="Duplicar passo" title={card.full ? STEP_LIMIT : "Duplicar"} disabled={card.full} onclick={() => card.duplicate(id)}><Icon name="copy" size={14} /></button>
          <button type="button" aria-label="Excluir passo" title="Excluir" onclick={() => card.remove(id)}><Icon name="trash" size={14} /></button>
        {/if}
      </span>
    {:else}
      <b>{step.name || kindNames[step.kind]}</b>
    {/if}
  </div>
  {#if standing}<p class="state">{standing.label}</p>{:else if missing}<p class="state">falta preencher</p>{/if}

  {#if !card}
    <p class="detail">{detail}</p>
  {:else}
    <div class="fields nodrag nokey">
      {#if step.kind === "trigger"}
        <!-- The wheel over its lists scrolls them, not the board. -->
        <div class="schedule nowheel">
          <ScheduleFields cron={step.cron} change={(cron) => card.schedule(cron)} />
        </div>
        {#if step.cron}
          <p class="muted" role="status">{card.paused ? "O horário está pausado." : card.nextDue ? `Próximo disparo: ${when(card.nextDue)}` : ""}</p>
        {/if}
      {/if}

      {#if step.kind === "agent" || step.kind === "condition"}
        <div class={["nowheel", warned("agente") && "warned"]}>
          <Picker label={step.kind === "agent" ? "Agente" : "Quem decide"} value={step.agent} {options} search wide caption={step.agent ? undefined : "Escolha um agente"} pick={(agent) => (card.edit(id, { agent }), card.commit())}>
            {#snippet lead(path)}{#if path}<Person who={path} agents={card.agents} size={18} />{/if}{/snippet}
          </Picker>
        </div>
      {/if}

      {#if step.kind === "agent"}
        <textarea class={["nowheel", warned("tarefa") && "warned"]} aria-label="Tarefa" rows="4" value={step.task} maxlength={MAX_TEXT} placeholder="O que o agente deve fazer" oninput={(e) => card.edit(id, { task: e.currentTarget.value })} onchange={() => card.commit()}></textarea>
      {:else if step.kind === "condition"}
        <textarea class={["nowheel", warned("regra") && "warned"]} aria-label="Regra" rows="3" value={step.rule} maxlength={MAX_TEXT} placeholder="A regra que responde sim ou não" oninput={(e) => card.edit(id, { rule: e.currentTarget.value })} onchange={() => card.commit()}></textarea>
      {:else if step.kind === "approval"}
        <textarea class={["nowheel", warned("pergunta") && "warned"]} aria-label="Pergunta" rows="3" value={step.question} maxlength={MAX_TEXT} placeholder="O que você quer aprovar" oninput={(e) => card.edit(id, { question: e.currentTarget.value })} onchange={() => card.commit()}></textarea>
      {/if}

      <button type="button" class={["run", step.kind === "trigger" && "all"]} disabled={card.busy} title={card.busy ? "Há uma execução aberta" : undefined} onclick={() => (step.kind === "trigger" ? card.runAll() : card.runStep(id))}>
        {step.kind === "trigger" ? "Executar fluxo" : "Executar etapa"}
        <svg aria-hidden="true" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><path d="M7 4l13 8-13 8z" /></svg>
      </button>
    </div>
  {/if}

  {#if step.kind === "condition"}<p class="sides" aria-hidden="true"><span>Se sim</span><span>Se não</span></p>{/if}
</div>
{#if step.kind === "condition"}
  <Handle type="source" id="yes" position={Position.Right} style="top: calc(100% - 27px)" title="Saída do sim" />
  <Handle type="source" id="no" position={Position.Right} style="top: calc(100% - 7px)" title="Saída do não" />
{:else}
  <Handle type="source" position={Position.Right} style="top: 24px" title="Saída" />
{/if}

<style>
  .step { width: 260px; padding: 10px 12px 12px; border: 1px solid var(--edge); border-radius: 12px; background: var(--raised); color: var(--text); text-align: left; --tone: var(--muted); }
  .step.selected { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); }
  .step.missing, .step.approval { --tone: var(--warn); }
  .step.running { --tone: var(--accent); }
  .step.done { --tone: var(--ok); }
  .step.failed { --tone: var(--danger); }
  .step.missing, .step.approval, .step.running, .step.done, .step.failed { border-color: var(--tone); }
  .step.skipped, .step.stopped { opacity: 0.6; border-style: dashed; }
  p { margin: 0; }
  .head { display: flex; align-items: center; gap: 6px; height: 28px; }
  .kind { display: grid; place-items: center; flex: none; width: 24px; height: 24px; border-radius: 7px; background: var(--active); color: var(--muted); }
  .name, b { flex: 1; min-width: 0; font-weight: 600; font-size: 13.5px; }
  .name { height: 28px; padding: 0 6px; border: 1px solid transparent; border-radius: 7px; background: none; color: var(--text); text-overflow: ellipsis; }
  .name:hover { border-color: var(--line); }
  .name:focus { background: var(--canvas); border-color: var(--edge); }
  b { overflow: hidden; padding: 0 2px; text-overflow: ellipsis; white-space: nowrap; }
  .state { margin: 2px 0 0 30px; color: var(--tone); font-size: 11.5px; font-weight: 600; }
  /* The tools wait for the pointer or the keyboard, and do not crowd the name. */
  .tools { display: none; flex: none; gap: 2px; margin-right: -4px; }
  .step:hover .tools, .step:focus-within .tools, .step.selected .tools { display: flex; }
  .tools button { display: grid; place-items: center; width: 24px; height: 24px; padding: 0; border: 0; border-radius: 7px; background: none; color: var(--muted); }
  .tools button:hover:not(:disabled) { background: var(--active); color: var(--text); }
  .tools button:disabled { opacity: 0.4; }
  .detail { overflow: hidden; margin-top: 4px; padding-left: 30px; color: var(--muted); font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
  .schedule { display: flex; flex-direction: column; gap: 6px; }
  .fields { display: flex; flex-direction: column; gap: 6px; margin-top: 10px; cursor: default; font-size: 13px; }
  .fields p { font-size: 12px; }
  textarea { width: 100%; padding: 7px 10px; border: 1px solid var(--line); border-radius: 9px; background: var(--canvas); color: var(--text); line-height: 1.4; resize: none; }
  .warned, .warned :global(.picker) { border-color: var(--warn); }
  .run { display: flex; align-items: center; justify-content: center; gap: 7px; min-height: 32px; margin-top: 4px; border: 1px solid var(--edge); border-radius: 9px; background: none; font-weight: 600; font-size: 12.5px; }
  .run:hover:not(:disabled) { background: var(--active); }
  .run.all { border-color: transparent; background: var(--text); color: var(--canvas); }
  .run.all:hover:not(:disabled) { background: color-mix(in srgb, var(--text) 85%, var(--canvas)); }
  .sides { display: flex; flex-direction: column; align-items: flex-end; margin: 6px -4px -6px 0; color: var(--muted); font-size: 11.5px; line-height: 20px; }
</style>
