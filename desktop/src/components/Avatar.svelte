<script lang="ts">
  import { avatarSeed, avatarUrl, colorOf, moodOf } from "../lib/avatar";

  let {
    path,
    size = 44,
    avatar,
    avatarColor,
    state,
    happy = false,
    dot = true,
  }: {
    path: string;
    name: string;
    size?: number;
    avatar?: string;
    avatarColor?: string;
    state?: string;
    /** Has something to tell. */
    happy?: boolean;
    /** Off where the screen already marks the state next to the avatar. */
    dot?: boolean;
  } = $props();

  const mood = $derived(moodOf(state, happy));
  const src = $derived(
    avatarUrl({ seed: avatarSeed(path, avatar), color: colorOf(path, avatar, avatarColor), mood, head: size <= 56 }),
  );
  // At small sizes the face alone is hard to read.
  const marked = $derived(dot && (mood === "working" || mood === "waiting"));
</script>

<span aria-hidden="true" style:width="{size}px" style:height="{size}px">
  <img {src} alt="" width={size} height={size} draggable="false" />
  {#if marked}<i class={[mood]}></i>{/if}
</span>

<style>
  span { flex: none; display: grid; position: relative; }
  img { display: block; border-radius: 50%; }
  i { position: absolute; right: -2px; bottom: -2px; width: 30%; height: 30%; max-width: 12px; max-height: 12px; box-sizing: border-box; border: 1.5px solid var(--panel); border-radius: 50%; background: var(--accent); }
  i.waiting { background: var(--warn); }
</style>
