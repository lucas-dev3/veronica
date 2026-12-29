<script lang="ts" module>
  /** A space or a group as it is, to be changed: `id` is its path or name. */
  export type Editing = { kind: "space" | "group"; id: string; description?: string; instructions?: string; members?: string[]; lead?: string; context?: string; workdir?: string };
</script>

<script lang="ts">
  import { modal } from "../lib/dialog";
  import { onMount } from "svelte";
  import type { Client } from "../lib/client";
  import { icons } from "../lib/icons";
  import type { Agent } from "../lib/protocol";
  import { displayName, lastName, slug } from "../lib/view";
  import Avatar from "./Avatar.svelte";

  let {
    client,
    agents,
    agent,
    start = "pick",
    editing,
    created,
    close,
  }: {
    client: Client;
    agents: Agent[];
    /** Where it opens: the list of kinds, or straight at a new group. */
    start?: "pick" | "group";
    /** What is changed instead of made. */
    editing?: Editing;
    /** A new agent has its own form, outside this window. */
    agent: () => void;
    created: (kind: "group" | "space", name: string) => void;
    close: () => void;
  } = $props();

  const kinds = [
    { id: "agent", title: "Agente", text: "Alguém novo para conversar e trabalhar.", icon: icons.agent },
    { id: "group", title: "Grupo", text: "Vários agentes na mesma conversa.", icon: icons.group },
    { id: "space", title: "Espaço", text: "Uma pasta para organizar agentes.", icon: icons.folder },
  ] as const;

  let dialog: HTMLDialogElement;
  // svelte-ignore state_referenced_locally (only where it opens)
  const was = editing;
  // svelte-ignore state_referenced_locally
  let step = $state<"pick" | "group" | "space">(was?.kind ?? start);
  // A space is renamed by its last part: moving it is another thing.
  let name = $state(was ? lastName(was.id) : "");
  let description = $state(was?.description ?? "");
  let instructions = $state(was?.instructions ?? "");
  let context = $state(was?.context ?? "");
  let workdir = $state(was?.workdir ?? "");
  let members = $state<string[]>(was?.members ?? []);
  // "" picks nobody; null follows the first member.
  let chosen = $state<string | null>(was ? (was.lead ?? "") : null);
  const lead = $derived(chosen === "" ? "" : chosen && members.includes(chosen) ? chosen : (members[0] ?? ""));
  let error = $state("");
  let saving = $state(false);

  onMount(() => dialog.showModal());

  function pick(id: (typeof kinds)[number]["id"]) {
    if (id !== "agent") return void (step = id);
    dialog.close();
    agent();
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (step === "pick" || saving) return;
    const final = name.replace(/-$/, "");
    if (!final) return void (error = "Dê um nome.");
    if (step === "group" && !members.length) return void (error = "Escolha pelo menos um agente.");
    saving = true;
    error = "";
    try {
      const space = { description: description.trim(), context: context.trim(), workdir: workdir.trim() };
      const group = { name: final, description: description.trim(), instructions: instructions.trim(), members, lead };
      if (step === "space" && was) {
        const parent = was.id.slice(0, was.id.lastIndexOf("/") + 1);
        await client.call("space.update", { path: was.id, new_path: parent + final, ...space });
      } else if (step === "space") await client.call("space.create", { name: final, ...space });
      else await client.call(was ? "channel.update" : "channel.create", { channel: group });
      if (!was) created(step, final);
      dialog.close();
    } catch (e) {
      error = (e as Error).message;
    }
    saving = false;
  }

  const focus = (node: HTMLElement) => node.focus();
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="new-title">
  {#if step === "pick"}
    <h2 id="new-title">Adicionar</h2>
    {#each kinds as k (k.id)}
      <button class="kind" onclick={() => pick(k.id)}>
        <svg aria-hidden="true" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d={k.icon} /></svg>
        <span><b>{k.title}</b><span class="muted">{k.text}</span></span>
      </button>
    {/each}
    <div class="actions"><button class="pill" onclick={() => dialog.close()}>Cancelar</button></div>
  {:else}
    <h2 id="new-title">{was ? `Editar ${step === "group" ? "grupo" : "espaço"}` : step === "group" ? "Novo grupo" : "Novo espaço"}</h2>
    <form onsubmit={save}>
      <label>Nome
        <input class="field" value={name} oninput={(e) => (name = e.currentTarget.value = slug(e.currentTarget.value))} placeholder={step === "group" ? "lancamento" : "marketing"} autocomplete="off" disabled={was?.kind === "group"} {@attach focus} />
      </label>
      <label>Descrição <input class="field" bind:value={description} maxlength="300" autocomplete="off" placeholder="Opcional" /></label>
      {#if step === "space"}
        <label>Contexto para os agentes de dentro <textarea class="field" rows="4" bind:value={context} placeholder="Opcional"></textarea></label>
        <label>Pasta de trabalho <input class="field" bind:value={workdir} autocomplete="off" placeholder="Opcional" /></label>
      {:else}
        <label>Instruções do grupo <textarea class="field" rows="3" bind:value={instructions} maxlength="4000" placeholder="Opcional"></textarea></label>
      {/if}
      {#if step === "group"}
        <fieldset>
          <legend>Participantes</legend>
          <div class="people">
            {#each agents as a (a.path)}
              <label class="person">
                <input type="checkbox" value={a.path} bind:group={members} />
                <Avatar path={a.path} name={a.name} size={24} avatar={a.avatar} avatarColor={a.avatarCor} />
                <span>{displayName(a.name)}</span>
                {#if a.space}<span class="muted">{a.space}</span>{/if}
              </label>
            {/each}
          </div>
        </fieldset>
        {#if members.length > 1}
          <label>Quem responde quando você não chama ninguém
            <select class="field" value={lead} onchange={(e) => (chosen = e.currentTarget.value)}>
              <option value="">Ninguém: sempre chamo com @nome</option>
              {#each members as m (m)}<option value={m}>{displayName(lastName(m))} escolhe</option>{/each}
            </select>
          </label>
        {/if}
      {/if}
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <div class="actions">
        {#if was}
          <button type="button" class="pill" onclick={() => dialog.close()}>Cancelar</button>
        {:else}
          <button type="button" class="pill" onclick={() => ((step = "pick"), (error = ""))}>Voltar</button>
        {/if}
        <button type="submit" class="primary" disabled={saving}>{was ? "Salvar" : "Criar"}</button>
      </div>
    </form>
  {/if}
</dialog>

<style>
  dialog { width: min(440px, calc(100vw - 32px)); max-height: calc(100vh - 64px); padding: 20px 22px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  h2 { margin: 0 0 14px; font-size: 16px; }
  .kind { width: 100%; display: flex; align-items: center; gap: 14px; margin-bottom: 8px; padding: 12px 14px; border: 1px solid var(--line); border-radius: 12px; background: none; text-align: left; }
  .kind:hover { background: var(--raised); }
  .kind svg { flex: none; color: var(--accent); }
  .kind b, .kind .muted { display: block; }
  .kind .muted { font-size: 13px; }
  textarea { resize: vertical; font: inherit; }
  input:disabled { opacity: .55; }
  dialog { overflow-y: auto; }
  form { display: flex; flex-direction: column; gap: 12px; }
  label { display: flex; flex-direction: column; gap: 4px; font-size: 13px; }
  fieldset { margin: 0; padding: 0; border: 0; font-size: 13px; }
  legend { padding: 0; margin-bottom: 4px; }
  .people { max-height: 176px; overflow-y: auto; border: 1px solid var(--line); border-radius: 12px; padding: 4px; }
  .person { flex-direction: row; align-items: center; gap: 9px; padding: 5px 8px; border-radius: 8px; font-size: 14px; accent-color: var(--accent); }
  .person:hover { background: var(--raised); }
  p { margin: 0; }
  .actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 4px; }
</style>
