<!-- What the fixed agent is: it has no file, so nothing to change. -->
<script lang="ts">
  import type { Agent } from "../lib/protocol";

  let { agent }: { agent: Agent } = $props();

  const rows = $derived(
    [
      ["Responsabilidade", agent.responsabilidade],
      ["Descrição", agent.description],
      ["Modelo", agent.model],
      ["Conta", agent.account],
    ].filter((r) => r[1]),
  );
</script>

<div class="overview">
  <div class="column">
    <dl>
      {#each rows as [name, value] (name)}
        <dt class="muted">{name}</dt>
        <dd>{value}</dd>
      {/each}
    </dl>
  </div>
</div>

<style>
  .overview { flex: 1; overflow-y: auto; }
  .column { max-width: 820px; margin: 0 auto; padding: 20px 24px; }
  dl { display: grid; grid-template-columns: 160px 1fr; gap: 12px 20px; margin: 0; }
  dt, dd { margin: 0; }
  dd { white-space: pre-wrap; overflow-wrap: anywhere; user-select: text; }
</style>
