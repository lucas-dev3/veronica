<!-- The login of one account while it waits, or what went wrong with it. -->
<script lang="ts">
  import { modal } from "../lib/dialog";
  import { onMount } from "svelte";
  import { logos } from "../lib/logos";
  import type { Account, Login } from "../lib/protocol";
  import { openLink } from "../transport";

  let {
    account,
    provider,
    shown,
    error,
    send,
    retry,
    close,
  }: {
    account: Account;
    provider: { name: string; color: string };
    /** What the program asked for, once it asks. */
    shown: Login | undefined;
    error: string | undefined;
    send: (code: string) => void;
    retry: () => void;
    close: () => void;
  } = $props();

  const keyed = $derived(account.kind === "gemini");
  let dialog: HTMLDialogElement;
  let code = $state("");

  onMount(() => dialog.showModal());
</script>

<dialog bind:this={dialog} {@attach modal} onclose={close} aria-labelledby="login-title" style:--own={provider.color}>
  <header>
    <span class="logo" aria-hidden="true">
      <svg width="22" height="22" viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd"><path d={logos[account.kind]} /></svg>
    </span>
    <div class="who">
      <h2 id="login-title">{keyed ? "Chave do" : "Entrar no"} {provider.name}</h2>
      <span class="muted">{account.label}</span>
    </div>
    <button type="button" class="x" aria-label="Fechar janela" onclick={() => dialog.close()}>
      <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M6 6l12 12M18 6L6 18" /></svg>
    </button>
  </header>

  <div class="body">
    {#if error}
      <p class="error" role="alert">{error}</p>
    {:else if shown}
      <p>{keyed ? "Crie uma chave de API no Google AI Studio e cole aqui. Ela fica guardada neste computador e o uso é cobrado por ela." : "Termine o login na página que abriu no navegador."}</p>
      {#if shown.code}
        <p class="check">Confira se o código é <b class="code">{shown.code}</b></p>
      {/if}
      <button type="button" class="pill open" onclick={() => openLink(shown.url, false)}>Abrir a página</button>
      {#if shown.paste}
        <form
          onsubmit={(e) => {
            e.preventDefault();
            send(code);
          }}
        >
          <label>{keyed ? "Chave de API" : "Se a página mostrar um código, cole aqui"} <input class="field" type={keyed ? "password" : "text"} autocomplete="off" bind:value={code} /></label>
          <button class="pill" disabled={!code.trim()}>Enviar</button>
        </form>
      {/if}
    {:else}
      <p class="progress" role="status"><span class="spinner" aria-hidden="true"></span> Abrindo o login…</p>
    {/if}
  </div>

  <footer>
    <button type="button" class="pill" onclick={() => dialog.close()}>{error ? "Fechar" : "Cancelar"}</button>
    {#if error}<button type="button" class="primary" onclick={retry}>Tentar de novo</button>{/if}
  </footer>
</dialog>

<style>
  dialog { width: min(460px, calc(100vw - 32px)); max-height: calc(100vh - 64px); padding: 0; background: var(--canvas); color: var(--text); border: 1px solid var(--edge); border-radius: 14px; box-shadow: 0 16px 48px light-dark(#00000026, #000a); }
  dialog::backdrop { background: light-dark(#0006, #0009); }
  header { display: flex; align-items: center; gap: 12px; padding: 16px 18px; border-bottom: 1px solid var(--line); }
  .logo { width: 40px; height: 40px; flex: none; display: grid; place-items: center; border-radius: 12px; background: color-mix(in srgb, var(--own) 14%, var(--raised)); color: var(--own); }
  .who { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .who span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; }
  h2 { margin: 0; font-size: 16px; font-weight: 650; }
  .x { width: 32px; height: 32px; flex: none; display: grid; place-items: center; border: 0; border-radius: 9px; background: none; color: var(--muted); }
  .x:hover { background: var(--active); color: var(--text); }
  .body { padding: 18px; display: flex; flex-direction: column; align-items: flex-start; gap: 14px; }
  p { margin: 0; overflow-wrap: anywhere; }
  .code { font-size: 20px; letter-spacing: 0.08em; user-select: text; }
  .progress { display: flex; align-items: center; gap: 8px; color: var(--muted); }
  .spinner { width: 12px; height: 12px; flex: none; border: 2px solid var(--line); border-top-color: var(--accent); border-radius: 50%; animation: turn 800ms linear infinite; }
  @keyframes turn { to { transform: rotate(360deg); } }
  form { align-self: stretch; display: flex; align-items: flex-end; gap: 10px; }
  label { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--muted); }
  label .field { font-size: 14px; color: var(--text); }
  form .pill { min-height: 40px; flex: none; }
  footer { display: flex; justify-content: flex-end; gap: 10px; padding: 12px 18px; border-top: 1px solid var(--line); }
</style>
