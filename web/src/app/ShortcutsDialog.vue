<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import { shortcuts, useShortcutStore } from './shortcuts'

const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const store = useShortcutStore()
const command = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl'
const signs: Record<string, string> = { ArrowDown: '↓', ArrowUp: '↑', Escape: 'Esc', Control: command }
const parts = (key: string) => (key.length > 1 ? key.split('+') : [key]).map((part) => signs[part] ?? part)
</script>

<template>
  <AppDialog v-model:open="open" wide :title="t('keys.title')">
    <CheckBox v-model="store.on" :label="t('keys.on')" :hint="t('keys.onHint')" class="mb-3" />
    <div class="gap-x-8 sm:columns-2">
      <section v-for="(list, group) in shortcuts" :key="group" class="mb-5 break-inside-avoid">
        <h3 class="mb-1 text-base font-bold">{{ t(group) }}</h3>
        <dl>
          <div v-for="one in list" :key="one.action" class="flex min-h-9 items-center justify-between gap-3 border-b border-hair py-1">
            <dt class="min-w-0 wrap-anywhere">{{ t(one.label) }}</dt>
            <dd class="flex shrink-0 gap-2" dir="ltr" translate="no"><span v-for="key in one.keys" :key="key" class="flex gap-1"><kbd v-for="part in parts(key)" :key="part" class="min-w-6 rounded border border-rule bg-tag px-1.5 text-center text-sm">{{ part }}</kbd></span></dd>
          </div>
        </dl>
      </section>
    </div>
  </AppDialog>
</template>
