<script setup lang="ts">
// Original line icons on a 24 by 24 grid. Decorative: the control or text
// beside an icon carries its name.
const paths = {
  globe: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M3 12h18M12 3c-5 5-5 13 0 18M12 3c5 5 5 13 0 18',
  theme: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M12 3v18M12 7l5 0M12 12h9M12 17h5',
  menu: 'M4 6h16M4 12h16M4 18h16',
  close: 'M5 5l14 14M19 5L5 19',
  account: 'M12 4a4 4 0 1 0 0 8a4 4 0 1 0 0-8M4 21c0-4 3-6 8-6s8 2 8 6',
  back: 'M20 12H4M10 6l-6 6 6 6',
  check: 'M4 13l5 5L20 6',
  trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13',
  bell: 'M6 17V11a6 6 0 1 1 12 0v6l2 2H4zM10 22h4',
  search: 'M10.5 4a6.5 6.5 0 1 0 0 13a6.5 6.5 0 1 0 0-13M15.5 15.5L21 21',
  bold: 'M7 5h6a3.5 3.5 0 0 1 0 7H7zM7 12h7a3.5 3.5 0 0 1 0 7H7z',
  italic: 'M10 5h8M6 19h8M14 5l-4 14',
  link: 'M10 14a4 4 0 0 0 5.7 0l3-3A4 4 0 0 0 13 5.3l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1',
  list: 'M9 6h11M9 12h11M9 18h11M4 6h.01M4 12h.01M4 18h.01',
  quote: 'M5 5v14M10 8h10M10 12h10M10 16h6',
  code: 'M8 7l-5 5 5 5M16 7l5 5-5 5',
  smile: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M8 14c1 2 2.5 3 4 3s3-1 4-3M9 9.5h.01M15 9.5h.01',
  poll: 'M5 20V11M12 20V4M19 20v-6',
  eye: 'M2 12c2.5-4.5 6-7 10-7s7.5 2.5 10 7c-2.5 4.5-6 7-10 7s-7.5-2.5-10-7M12 9a3 3 0 1 0 0 6a3 3 0 1 0 0-6',
  clip: 'M20 11l-8.5 8.5a5 5 0 0 1-7-7L13 4a3.5 3.5 0 0 1 5 5l-8.5 8.5a1.8 1.8 0 0 1-2.5-2.5L15 7',
  more: 'M5 11.5a.5.5 0 1 0 0 1a.5.5 0 1 0 0-1M12 11.5a.5.5 0 1 0 0 1a.5.5 0 1 0 0-1M19 11.5a.5.5 0 1 0 0 1a.5.5 0 1 0 0-1',
  format: 'M3 18L8 6l5 12M5 14h6M21 12v6M21 15a3 3 0 1 0-6 0a3 3 0 1 0 6 0',
  clock: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M12 7v5l4 2',
  arrow: 'M4 12h16M14 6l6 6-6 6',
}
export type IconName = keyof typeof paths
// These point along the line of text, so they turn around in Hebrew.
const mirrored = new Set<IconName>(['arrow', 'back', 'list', 'quote'])
defineProps<{ name: IconName }>()
</script>

<template>
  <svg :class="{ 'rtl:-scale-x-100': mirrored.has(name) }" viewBox="0 0 24 24" class="size-5 shrink-0" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path :d="paths[name]" />
  </svg>
</template>
