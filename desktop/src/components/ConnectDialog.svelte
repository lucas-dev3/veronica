<!-- Connecting one app: what is going to happen, the wait for the browser and
     how it ended. -->
<script lang="ts">
  import { modal } from "../lib/dialog";
  import { icons } from "../lib/icons";
  import { onMount } from "svelte";
  import AppLogo from "./AppLogo.svelte";

  let {
    app,
    waiting,
    url,
    problem,
    connect,
    open,
    close,
  }: {
    /** `of` is set on an added account. */
    app: { id: string; name: string; state: string; of?: string };
    waiting: boolean;
    /** The address of the login, once the engine gives it. */
    url: string | undefined;
    problem: string;
    connect: () => void;
    open: (url: string) => void;
    close: () => void;
  } = $props();

  let dialog: HTMLDialogElement;
  let copied = $state("");
  const done = $derived(!waiting && app.state === "connected");
  /** How many of the three things below already happened. */
  const passed = $derived(done ? 3 : url ? 1 : 0);
  const steps = $derived([`O ${app.name} abre no seu navegador`, "Você entra na sua conta e autoriza o acesso", `Esta janela continua quando o ${app.name} terminar`]);

  /** A code to type at the address, which comes with it. */
  const code = $derived(url?.split("#codigo=")[1]);

  onMount(() => dialog.showModal());

  async function copy(address: string) {
    try {
      await navigator.clipboard.writeText(address);
      copied = address;
    } catch {
      copied = "";
    }
  }
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="connect-title">
  <button type="button" class="x" aria-label="Fechar janela" title={waiting ? "Fechar cancela a conexão" : "Fechar"} onclick={() => dialog.close()}>
    <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d={icons.close} /></svg>
  </button>

  <div class={["pair", waiting && "going", done && "done"]}>
    <span class="us" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linejoin="round">
        <path d="m3 15 6-6 3 3 3-3 6 6-6-3-3 3-3-3z" />
        <path d="m4 19 5-4 3 3 3-3 5 4-5-2-3 2-3-2z" />
      </svg>
    </span>
    <span class="wire" aria-hidden="true"></span>
    <AppLogo id={app.id} name={app.name} size={48} />
  </div>

  <h2 id="connect-title">{done ? `O ${app.name} está conectado` : `Conectar o ${app.name}`}</h2>
  <p class="muted">{done ? "Adicione a conta na página de cada agente que vai usar." : "O login fica guardado neste computador, e você pode desconectar quando quiser."}</p>

  <ol>
    {#each steps as step, i (i)}
      {const now = $derived(waiting && i === passed)}
      <li class={[i < passed && "past", now && "now"]} aria-current={now ? "step" : undefined}>
        <span class="mark" aria-hidden="true">
          {#if i < passed}
            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><path d={icons.check} /></svg>
          {:else if !now}
            {i + 1}
          {/if}
        </span>
        {step}
      </li>
    {/each}
  </ol>

  <!-- The browser may give back the account it is already in, and nothing here could tell. -->
  {#if app.of && !done}
    <p class="other" role="note">O navegador pode entrar na conta em que você já está. Se for o caso, não autorize: copie o endereço e abra numa janela anônima.</p>
  {/if}

  {#if problem && !waiting && !done}<p class="problem error" role="alert">{problem}</p>{/if}

  {#if waiting && code}
    <div class="code">
      <span>Digite este código no navegador</span>
      <b>{code}</b>
      <button type="button" class="pill" onclick={() => copy(code)}>{copied === code ? "Copiado" : "Copiar código"}</button>
    </div>
  {/if}

  {#if waiting && url}
    <label>Se o navegador não abriu, copie este endereço e abra nele
      <input class="field" readonly value={url} onfocus={(e) => e.currentTarget.select()} />
    </label>
  {/if}

  <footer>
    {#if done}
      <button type="button" class="primary wide" onclick={() => dialog.close()}>Concluir</button>
    {:else if waiting}
      <button type="button" class="pill" onclick={() => dialog.close()}>Cancelar</button>
      {#if url}
        <button type="button" class="pill" onclick={() => copy(url)}>{copied === url ? "Copiado" : "Copiar endereço"}</button>
        <button type="button" class="primary" onclick={() => open(url)}>Abrir de novo</button>
      {:else}
        <span class="muted" role="status">Abrindo o login…</span>
      {/if}
    {:else}
      <button type="button" class="primary wide" onclick={connect}>
        <svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" /></svg>
        {problem ? "Tentar de novo" : `Conectar pelo ${app.name}`}
      </button>
    {/if}
  </footer>
</dialog>

<style>
  dialog { width: min(440px, calc(100vw - 32px)); max-height: calc(100vh - 64px); padding: 24px 24px 20px; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  .x { position: absolute; top: 10px; right: 10px; width: 32px; height: 32px; display: grid; place-items: center; border: 0; border-radius: 9px; background: none; color: var(--muted); }
  .x:hover { background: var(--active); color: var(--text); }
  .pair { display: flex; justify-content: center; align-items: center; gap: 10px; margin: 6px 0 18px; }
  .us { width: 48px; height: 48px; display: grid; place-items: center; border-radius: 12px; background: var(--accent); color: var(--on-accent); font-size: 22px; font-weight: 700; }
  .wire { width: 56px; height: 4px; background: radial-gradient(circle, var(--muted) 1.8px, transparent 2.2px) 0 0 / 11px 4px; }
  .going .wire { background-image: radial-gradient(circle, var(--accent) 1.8px, transparent 2.2px); animation: flow 700ms linear infinite; }
  .done .wire { background-image: radial-gradient(circle, var(--ok) 1.8px, transparent 2.2px); }
  @keyframes flow { to { background-position: 11px 0; } }
  h2 { margin: 0 0 6px; font-size: 17px; font-weight: 650; text-align: center; text-wrap: balance; }
  h2 + p { margin: 0 auto 16px; max-width: 42ch; text-align: center; text-wrap: balance; }
  ol { margin: 0; padding: 6px 14px; list-style: none; border-radius: 10px; background: var(--raised); }
  li { display: flex; align-items: center; gap: 10px; min-height: 40px; padding: 4px 0; }
  .mark { width: 20px; height: 20px; flex: none; display: grid; place-items: center; border-radius: 50%; box-shadow: inset 0 0 0 1px var(--edge); color: var(--muted); font-size: 11px; font-variant-numeric: tabular-nums; }
  .past .mark { box-shadow: none; background: var(--ok); color: var(--canvas); }
  .now .mark { box-shadow: none; border: 2px solid var(--line); border-top-color: var(--accent); animation: turn 800ms linear infinite; }
  @keyframes turn { to { transform: rotate(360deg); } }
  .other { margin: 12px 0 0; padding: 10px 14px; border-radius: 10px; background: color-mix(in srgb, var(--warn) 14%, transparent); font-size: 13px; }
  .problem { margin: 12px 0 0; overflow-wrap: anywhere; }
  label { display: flex; flex-direction: column; gap: 4px; margin-top: 14px; font-size: 12px; color: var(--muted); }
  label .field { font-size: 13px; color: var(--text); }
  .code { display: flex; flex-direction: column; align-items: center; gap: 6px; margin-top: 14px; font-size: 12px; color: var(--muted); }
  .code b { font: 600 22px ui-monospace, monospace; letter-spacing: 0.08em; color: var(--text); user-select: all; }
  footer { display: flex; justify-content: flex-end; align-items: center; flex-wrap: wrap; gap: 10px; margin-top: 18px; }
  footer button { min-height: 36px; }
  .wide { flex: 1; display: flex; justify-content: center; align-items: center; gap: 8px; }
</style>
