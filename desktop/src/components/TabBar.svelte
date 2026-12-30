<script lang="ts">
  import { icons } from "../lib/icons";
  import type { Agent } from "../lib/protocol";
  import type { Tab, Tabs } from "../lib/tabs";
  import { displayName } from "../lib/view";
  import { hostOf, type Page } from "../lib/web";
  import { draftKey, drafts } from "../lib/edits.svelte";
  import Avatar from "./Avatar.svelte";
  import FileIcon from "./FileIcon.svelte";
  import Icon from "./Icon.svelte";

  let {
    tabs,
    pages,
    agents,
    select,
    close,
    add,
    terminal,
    terminals = [],
  }: { tabs: Tabs; pages: Record<number, Page>; agents: Agent[]; select: (id: number) => void; close: (id: number) => void; add: () => void; terminal: () => void; terminals?: { id: number; title: string }[] } = $props();

  let strip: HTMLDivElement;

  const agentOf = (tab: Tab) => (tab.kind === "agent" ? agents.find((a) => a.path === tab.path) : undefined);
  const title = (tab: Tab) => {
    if (tab.kind === "empty") return "Nova aba";
    if (tab.kind === "terminal") return terminals.find((t) => String(t.id) === tab.path)?.title ?? "Terminal";
    if (tab.kind === "web") return pages[tab.id]?.title || hostOf(pages[tab.id]?.url ?? tab.path);
    if (tab.kind === "form") return tab.path ? `Editar ${tab.path}` : "Novo agente";
    if (tab.kind === "channel") return displayName(tab.path);
    if (tab.kind === "file") return tab.file.name;
    if (tab.kind === "source") return `${tab.file.slice(tab.file.lastIndexOf("/") + 1)}${tab.part === "files" ? "" : " ±"}`;
    return displayName(agentOf(tab)?.name ?? tab.path);
  };

  // With many tabs, the active one stays in sight.
  $effect(() => {
    void tabs;
    strip.querySelector(".tab.active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
</script>

<div class="strip" bind:this={strip} data-tauri-drag-region>
  <div class="list" role="tablist" data-tauri-drag-region>
    {#each tabs.list as tab (tab.id)}
      {const agent = $derived(agentOf(tab))}
      {const on = $derived(tab.id === tabs.active)}
      <div class={["tab", on && "active"]} role="presentation" onauxclick={(e) => e.button === 1 && close(tab.id)}>
        <button class="pick" role="tab" aria-selected={on} onclick={() => select(tab.id)} title={title(tab)}>
          {#if agent}<Avatar path={agent.path} name={agent.name} size={20} avatar={agent.avatar} avatarColor={agent.avatarCor} state={agent.state} dot={false} />{/if}
          {#if tab.kind === "web"}
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="12" cy="12" r="9" /><path d="M3 12h18M12 3c3 3.5 3 14.5 0 18M12 3c-3 3.5-3 14.5 0 18" /></svg>
          {/if}
          {#if tab.kind === "terminal"}
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 7l5 5-5 5M13 17h6" /></svg>
          {/if}
          {#if tab.kind === "source"}
            <FileIcon path={tab.file} />
          {/if}
          {#if tab.kind === "file"}<Icon name="file" size={16} />{/if}
          {#if tab.kind === "channel"}
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d={icons.group} /></svg>
          {/if}
          <span class="name">{title(tab)}</span>
          {#if tab.kind === "source" && tab.part === "files" && drafts[draftKey(tab.path, tab.file)]}<span class="dot unsaved" aria-label="não salvo"></span>{/if}
          {#if agent?.waiting}
            <span class="dot waiting" aria-label="esperando você"></span>
          {:else if agent?.state === "trabalhando"}
            <span class="dot" aria-label="trabalhando"></span>
          {/if}
        </button>
        <button class="x" aria-label="Fechar a aba {title(tab)}" title="Fechar (Ctrl+W)" onclick={() => close(tab.id)}>
          <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
        </button>
      </div>
    {/each}
  </div>
  <button class="add" aria-label="Nova aba" title="Nova aba" onclick={add}>+</button>
  <button class="term" aria-label="Terminal" title="Terminal (Ctrl+J)" onclick={terminal}>
    <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 7l5 5-5 5M13 17h6" /></svg>
  </button>
</div>

<style>
  .dot.unsaved { background: var(--warn); }
  .strip { flex: 1; min-width: 0; display: flex; align-items: center; gap: 4px; height: 100%; }
  .list { flex: 0 1 auto; display: flex; align-items: center; gap: 4px; min-width: 0; overflow-x: auto; scrollbar-width: none; }
  .tab { flex: 0 1 auto; width: 220px; min-width: 96px; height: 32px; display: flex; align-items: center; gap: 2px; padding: 0 5px 0 3px; border-radius: 9px; color: var(--muted); }
  .tab:hover { background: var(--on-frame); }
  .tab.active { background: var(--on-frame); color: var(--text); }
  button { border: 0; background: none; }
  .pick { flex: 1 1 auto; min-width: 0; height: 100%; display: flex; align-items: center; gap: 7px; padding: 0 4px 0 6px; white-space: nowrap; overflow: hidden; }
  .name { overflow: hidden; text-overflow: ellipsis; min-width: 0; }
  .dot { width: 7px; height: 7px; border-radius: 4px; background: var(--accent); flex: none; }
  .dot.waiting { background: var(--warn); }
  .x { width: 22px; height: 22px; flex: none; display: grid; place-items: center; border-radius: 7px; color: var(--muted); opacity: 0; }
  .tab:hover .x, .active .x, .x:focus-visible { opacity: 1; }
  .x:hover { background: var(--active); color: var(--text); }
  .add { width: 30px; height: 30px; flex: none; border-radius: 9px; color: var(--muted); font-size: 19px; }
  .add:hover { background: var(--on-frame); color: var(--text); }
  .term { width: 30px; height: 30px; flex: none; margin-left: auto; display: grid; place-items: center; border-radius: 9px; color: var(--muted); }
  .term:hover { background: var(--on-frame); color: var(--text); }
</style>
