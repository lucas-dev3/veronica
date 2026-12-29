<!-- The rail's seven, drawn as one family: a 24×24 outline with one softly filled
     mass, which grows stronger on the section that is open. -->
<script module lang="ts">
  export const drawings = {
    agents: {
      fill: "M8 7h8a4 4 0 0 1 4 4v5a4 4 0 0 1-4 4H8a4 4 0 0 1-4-4v-5a4 4 0 0 1 4-4z",
      line: "M12 7V4M10.500 4h3M9 12.500v2M15 12.500v2",
    },
    boards: {
      fill: "M4.500 4h3A1.500 1.500 0 0 1 9 5.500v13A1.500 1.500 0 0 1 7.500 20h-3A1.500 1.500 0 0 1 3 18.500v-13A1.500 1.500 0 0 1 4.500 4z",
      line: "M10.500 4h3A1.500 1.500 0 0 1 15 5.500v7a1.500 1.500 0 0 1-1.500 1.500h-3A1.500 1.500 0 0 1 9 12.500v-7A1.500 1.500 0 0 1 10.500 4zM16.500 4h3A1.500 1.500 0 0 1 21 5.500v10a1.500 1.500 0 0 1-1.500 1.500h-3a1.500 1.500 0 0 1-1.500-1.500v-10A1.500 1.500 0 0 1 16.500 4z",
    },
    library: {
      fill: "M4.500 4h3A1.500 1.500 0 0 1 9 5.500v13A1.500 1.500 0 0 1 7.500 20h-3A1.500 1.500 0 0 1 3 18.500v-13A1.500 1.500 0 0 1 4.500 4z",
      line: "M10.500 4h3A1.500 1.500 0 0 1 15 5.500v13a1.500 1.500 0 0 1-1.500 1.500h-3A1.500 1.500 0 0 1 9 18.500v-13A1.500 1.500 0 0 1 10.500 4zM3 8.500h12M16 6l2.700-.700a1 1 0 0 1 1.200.700l3 12.200a1 1 0 0 1-.700 1.200l-2.700.700a1 1 0 0 1-1.200-.700z",
    },
    workflows: {
      fill: "M4.500 4h4A1.500 1.500 0 0 1 10 5.500v3A1.500 1.500 0 0 1 8.500 10h-4A1.500 1.500 0 0 1 3 8.500v-3A1.500 1.500 0 0 1 4.500 4z",
      line: "M10 7h4a3 3 0 0 1 3 3v4M15.500 14h4a1.500 1.500 0 0 1 1.500 1.500v3a1.500 1.500 0 0 1-1.500 1.500h-4a1.500 1.500 0 0 1-1.500-1.500v-3a1.500 1.500 0 0 1 1.500-1.500z",
    },
    usage: {
      fill: "M3 17a9 9 0 0 1 18 0 2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z",
      line: "M12 15l4-4M6.500 15H7M12 11v-.500",
    },
    apps: {
      fill: "M17 2.800l4.200 4.200L17 11.200 12.800 7z",
      line: "M5 4h3.500a1 1 0 0 1 1 1v3.500a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1zM5 14.500h3.500a1 1 0 0 1 1 1V19a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1v-3.500a1 1 0 0 1 1-1zM15.500 14.500H19a1 1 0 0 1 1 1V19a1 1 0 0 1-1 1h-3.500a1 1 0 0 1-1-1v-3.500a1 1 0 0 1 1-1z",
    },
    settings: {
      fill: "M10.500 3a3 3 0 0 1 3 0l5 2.900A3 3 0 0 1 20 8.500v7a3 3 0 0 1-1.500 2.600l-5 2.900a3 3 0 0 1-3 0l-5-2.900A3 3 0 0 1 4 15.500v-7a3 3 0 0 1 1.500-2.600z",
      line: "M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z",
    },
  };
</script>

<script lang="ts">
  let { name }: { name: keyof typeof drawings } = $props();
</script>

<svg aria-hidden="true" width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">
  <path class="mass" d={drawings[name].fill} />
  <path d={drawings[name].line} />
</svg>

<style>
  .mass { fill: currentColor; fill-opacity: 0.16; }
  :global([aria-current]) .mass { fill-opacity: 0.38; }
</style>
