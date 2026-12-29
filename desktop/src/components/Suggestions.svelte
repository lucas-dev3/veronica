<!-- What to ask in an empty conversation: a list under the box, thought for
     the agent by the model (draft.starters). -->
<script module lang="ts">
  import type { icons } from "../lib/icons";

  type Starter = { icon: keyof typeof icons; label: string; text: string };

  // Kept while the app runs: going back to an agent asks nothing again.
  const asked = new Map<string, Promise<Starter[]>>();

  /** Offered when there is nothing thought for the agent. */
  const fixed: Starter[] = [
    { icon: "file", label: "Resumir esta pasta", text: "Resuma o que mudou nesta pasta" },
    { icon: "columns", label: "Planejar a semana", text: "Monte um plano para a minha semana" },
    { icon: "edit", label: "Revisar um texto", text: "Revise um texto meu" },
  ];
</script>

<script lang="ts">
  import type { Client } from "../lib/client";
  import { prefs } from "../lib/prefs.svelte";
  import Icon from "./Icon.svelte";

  let {
    client,
    path,
    pick,
  }: {
    client: Client;
    path: string;
    /** Puts a request in the box, not sent. */
    pick: (text: string) => void;
  } = $props();

  /** Empty while the model is asked. */
  let list = $state<Starter[]>([]);

  $effect(() => {
    const at = path;
    list = prefs.suggest ? [] : fixed;
    if (!prefs.suggest) return;
    let current = true;
    let entry = asked.get(at);
    if (!entry) {
      entry = client.call<{ starters: Starter[] }>("draft.starters", { path: at }).then(
        (r) => {
          const made = r?.starters ?? [];
          if (!made.length) asked.delete(at);
          return made;
        },
        // What fails is asked again the next time.
        () => (asked.delete(at), []),
      );
      asked.set(at, entry);
    }
    entry.then((made) => current && (list = [...made, ...fixed].slice(0, 3)));
    return () => (current = false);
  });
</script>

<!-- Three rows from the start: the box does not move when they arrive. -->
<ul aria-busy={!list.length}>
  {#each list as { icon, label, text }, i (i)}
    <li><button type="button" title={text} onclick={() => pick(text)}><Icon name={icon} size={17} /><span>{label}</span></button></li>
  {:else}
    {#each [46, 34, 40] as width (width)}
      <li class="waiting" aria-hidden="true"><i></i><i style:width="{width}%"></i></li>
    {/each}
  {/each}
</ul>

<style>
  /* As wide as the box; the icons start where its text does. */
  ul { flex: none; width: calc(100% - 24px); max-width: 720px; margin: 0 auto auto; padding: 0 0 24px; list-style: none; }
  button, .waiting { width: 100%; display: flex; align-items: center; gap: 14px; height: 44px; padding: 0 20px; }
  button { border: 0; border-radius: 12px; background: none; color: var(--muted); font-size: 14px; text-align: left; }
  button:hover { background: var(--raised); color: var(--text); }
  button :global(svg) { flex: none; }
  span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  i { height: 10px; border-radius: 5px; background: var(--raised); animation: pulse 1.2s ease-in-out infinite alternate; }
  i:first-child { flex: none; width: 17px; height: 17px; }
  @keyframes pulse { to { opacity: 0.45; } }
  @media (prefers-reduced-motion: reduce) { i { animation: none; } }
</style>
