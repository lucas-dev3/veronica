<!-- When the workflow starts: by hand, or on a schedule said with lists and a
     clock. What it writes is the cron the engine keeps. -->
<script lang="ts">
  import { blankSchedule, dayNames, everyNames, fromCron, HOURS, MINUTES, toCron, type Every, type Schedule } from "../lib/schedule";
  import Picker from "./Picker.svelte";

  let { cron, change }: { cron: string; change: (cron: string) => void } = $props();

  const schedule = $derived<Schedule | null>(cron ? fromCron(cron) : null);
  const time = $derived(schedule && "time" in schedule ? schedule.time : undefined);
  const list = <T extends number>(values: T[], label: (n: T) => string) => values.map((value) => ({ value, label: label(value) }));

  const set = (next: Exclude<Schedule, { every: "custom" }>) => change(toCron(next));
  const every = (next: Every) => set(blankSchedule(next, time) as Exclude<Schedule, { every: "custom" }>);

  function toggle(day: number) {
    if (schedule?.every !== "week") return;
    const days = schedule.days.includes(day) ? schedule.days.filter((d) => d !== day) : [...schedule.days, day];
    // A week with no day would never start.
    if (days.length) set({ ...schedule, days });
  }
</script>

<Picker
  label="Como começa"
  value={cron ? "schedule" : "manual"}
  wide
  options={[{ value: "manual", label: "Manual" }, { value: "schedule", label: "Agendamento" }]}
  pick={(kind) => (kind === "manual" ? change("") : every("day"))}
/>

{#if schedule}
  <Picker
    label="Repetir"
    value={schedule.every}
    wide
    caption={schedule.every === "custom" ? "Personalizado" : undefined}
    options={Object.entries(everyNames).map(([value, label]) => ({ value: value as Schedule["every"], label }))}
    pick={(next) => every(next as Every)}
  />
  {#if schedule.every === "minutes"}
    <Picker label="Intervalo" value={schedule.n} wide options={list(MINUTES, (n) => `A cada ${n} minutos`)} pick={(n) => set({ every: "minutes", n })} />
  {:else if schedule.every === "hours"}
    <Picker label="Intervalo" value={schedule.n} wide options={list(HOURS, (n) => (n === 1 ? "De hora em hora" : `A cada ${n} horas`))} pick={(n) => set({ every: "hours", n })} />
  {:else if schedule.every === "week"}
    <div class="days" role="group" aria-label="Dias">
      {#each dayNames as name, day (day)}
        <button type="button" aria-pressed={schedule.days.includes(day)} onclick={() => toggle(day)}>{name}</button>
      {/each}
    </div>
  {:else if schedule.every === "month"}
    <Picker label="Dia do mês" value={schedule.day} wide options={list(Array.from({ length: 31 }, (_, i) => i + 1), (n) => `No dia ${n}`)} pick={(day) => set({ ...schedule, day })} />
  {:else if schedule.every === "custom"}
    <p class="muted">Escrito como <code>{cron}</code>. Escolha em "Repetir" para trocar.</p>
  {/if}
  {#if "time" in schedule}
    <label class="time">Às
      <input type="time" value={schedule.time} required onchange={(e) => e.currentTarget.value && set({ ...schedule, time: e.currentTarget.value })} />
    </label>
  {/if}
{/if}

<style>
  .days { display: flex; justify-content: space-between; gap: 2px; }
  .days button { flex: 1; min-height: 28px; padding: 0; border: 1px solid var(--line); border-radius: 7px; background: var(--raised); color: var(--muted); font-size: 11px; }
  .days button[aria-pressed="true"] { border-color: var(--accent); background: var(--active); color: var(--text); font-weight: 600; }
  .time { display: flex; align-items: center; gap: 8px; }
  input { flex: 1; min-height: 34px; padding: 0 10px; border: 1px solid var(--line); border-radius: 9px; background: var(--raised); color: var(--text); }
  p { margin: 0; font-size: 12px; }
</style>
