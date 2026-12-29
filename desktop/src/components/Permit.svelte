<!-- What an agent wants to do and may only do if the user says so. -->
<script lang="ts">
  import type { Permission } from "../lib/protocol";
  import { permitCard } from "../lib/permit";

  let { permit, answer }: { permit: Permission; answer: (answer: "allow" | "always" | "deny") => Promise<boolean> } = $props();

  let sending = $state(false);
  const card = $derived(permitCard(permit.tool, permit.input as Record<string, unknown>, permit.app));
  const always = $derived(permit.always && card.always);

  async function send(said: "allow" | "always" | "deny") {
    if (sending) return;
    sending = true;
    await answer(said);
    sending = false;
  }
</script>

<div class="permit" role="group" aria-label={card.title}>
  <b>{card.title}</b>
  {#if card.kind === "team"}
    {#if card.warning}<span class="error">{card.warning}</span>{/if}
    {#each card.rows as [label, value]}
      <span class="muted">{label}</span>
      <pre>{value}</pre>
    {/each}
  {:else if card.kind === "skill"}
    <strong>{card.name}</strong>
    <span class="about">{card.description}</span>
    <span class="muted">Origem: <code>{card.source}</code></span>
    {#if card.warning}<span class="warning" role="alert">{card.warning}</span>{/if}
    <details>
      <summary>{card.files.length === 1 ? "1 arquivo" : `${card.files.length} arquivos`}</summary>
      <pre>{card.files.join("\n")}</pre>
    </details>
  {:else if card.kind === "document"}
    <span class="muted">{card.library}</span>
    <code>{card.path}</code>
    {#if card.target}<span class="warning" role="alert">É um atalho: quem será gravado é <code>{card.target}</code></span>{/if}
    <pre>{card.content}</pre>
  {:else if card.kind === "file"}
    <code>{permit.target ?? permit.input.path}</code>
    {#if permit.target && !permit.target.replaceAll("\\", "/").endsWith(`/${permit.input.path?.replaceAll("\\", "/")}`) && permit.target !== permit.input.path}
      <span class="muted">O agente pediu por <code>{permit.input.path}</code>.</span>
    {/if}
    {#if permit.outside}<span class="error">Este arquivo está fora da pasta de trabalho do agente.</span>{/if}
    {#if permit.tool === "edit_file"}
      <span class="muted">Sai</span>
      <pre>{permit.input.old}</pre>
      <span class="muted">Entra</span>
      <pre>{permit.input.new}</pre>
    {:else if permit.tool === "write_file"}
      <pre>{permit.input.content}</pre>
    {/if}
  {:else if card.kind === "app"}
    <span class="muted">Ferramenta <code>{card.tool}</code></span>
    <pre>{card.raw}</pre>
  {:else if card.kind === "command"}
    <pre>{permit.input.command}</pre>
    {#if permit.tool === "start_background"}<span class="muted">Limite de {permit.input.minutes ?? 30} min.</span>{/if}
  {:else}
    <pre>{card.raw}</pre>
  {/if}
  {#if always}
    <span class="muted">{card.kind === "file" ? `"Sempre permitir" libera qualquer alteração em ${permit.folder}` : card.kind === "app" ? `"Sempre permitir" libera esta ferramenta do ${card.app}, com quaisquer argumentos` : '"Sempre permitir" libera exatamente este comando'}, só para este agente.</span>
  {/if}
  <div class="buttons">
    <button class="primary" disabled={sending} onclick={() => send("allow")}>{card.allow}</button>
    {#if always}<button class="pill" disabled={sending} onclick={() => send("always")}>Sempre permitir</button>{/if}
    <button class="pill" disabled={sending} onclick={() => send("deny")}>{card.deny}</button>
  </div>
</div>

<style>
  .permit { align-self: flex-start; width: min(620px, 100%); display: flex; flex-direction: column; gap: 8px; background: var(--raised); border-radius: 18px; padding: 14px 16px; }
  strong { font-size: 18px; font-weight: 700; overflow-wrap: anywhere; }
  .about { overflow-wrap: anywhere; }
  code { overflow-wrap: anywhere; }
  .warning { border: 1px solid var(--warn); border-radius: 10px; padding: 8px 12px; color: var(--warn); font-weight: 600; }
  summary { cursor: pointer; color: var(--muted); }
  details pre { margin-top: 8px; }
  /* The whole of it can be read before it is allowed. */
  pre { margin: 0; max-height: 260px; overflow: auto; background: var(--canvas); border-radius: 10px; padding: 10px 12px; white-space: pre-wrap; overflow-wrap: anywhere; }
  .buttons { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 4px; }
</style>
