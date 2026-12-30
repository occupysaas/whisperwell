<script setup lang="ts">
import { computed, inject } from 'vue'
import { tabsKey } from './tabs'

// What one tab shows. It stays mounted, so nothing typed is lost when another
// tab opens.
const props = defineProps<{ tab: string }>()
const { id, tabs, active } = inject(tabsKey)!
const index = computed(() => tabs.value.findIndex(tab => tab.key === props.tab))
</script>

<template>
  <div v-show="active === tab" :id="`${id}-panel-${index}`" role="tabpanel" :aria-labelledby="`${id}-tab-${index}`" tabindex="0"><slot /></div>
</template>
