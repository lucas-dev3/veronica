<!-- Who answers and the greeting of the empty conversation. The box to write in
     stands under them and the suggestions under the box, laid out by the parent. -->
<script lang="ts">
  import Avatar from "./Avatar.svelte";

  let { path, name, avatar, avatarColor }: { path: string; name: string; avatar?: string; avatarColor?: string } = $props();
</script>

<div>
  <Avatar {path} {name} size={72} {avatar} {avatarColor} />
  <h1>O que está na agenda hoje?</h1>
</div>

<style>
  /* The margin here and the one under the suggestions center the three. */
  div { flex: none; display: flex; flex-direction: column; align-items: center; margin-top: auto; padding: 24px 24px 28px; }
  h1 { margin: 16px 0 0; font-size: 30px; font-weight: 500; letter-spacing: -0.02em; text-align: center; text-wrap: balance; }
</style>
