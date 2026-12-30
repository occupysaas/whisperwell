<script setup lang="ts">
import { inject } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from './AppButton.vue'
import { tabsKey } from './tabs'

// The tabs of the nearest useTabs. The arrow keys, Home and End open a tab at
// once, and only the active one is in the tab order.
defineProps<{ label: string }>()
const { t } = useI18n()
const { id, tabs, active } = inject(tabsKey)!

function navigate(event: KeyboardEvent, index: number) {
  if (event.isComposing || event.altKey || event.ctrlKey || event.metaKey) return
  const step = document.documentElement.dir === 'rtl' ? -1 : 1
  const count = tabs.value.length
  const next = { ArrowRight: index + step, ArrowLeft: index - step, Home: 0, End: count - 1 }[event.key]
  if (next == null) return
  event.preventDefault()
  const target = (next + count) % count
  active.value = tabs.value[target]!.key
  document.getElementById(`${id}-tab-${target}`)?.focus()
}
</script>

<template>
  <div role="tablist" :aria-label="label" class="flex max-w-full flex-wrap gap-x-1 border-b border-rule">
    <AppButton v-for="(tab, i) in tabs" :id="`${id}-tab-${i}`" :key="tab.key" role="tab" variant="tab"
      :aria-selected="active === tab.key" :aria-controls="`${id}-panel-${i}`" :tabindex="active === tab.key ? 0 : -1"
      class="shrink-0 focus-visible:-outline-offset-3" @click="active = tab.key" @keydown="navigate($event, i)">
      <!-- One run of text, so the note wraps before the name breaks. -->
      <span><bdi>{{ tab.label }}</bdi> <span v-if="tab.error" :class="{ 'text-accent': active !== tab.key }">{{ t('dialog.tabError') }}</span></span>
    </AppButton>
  </div>
</template>
