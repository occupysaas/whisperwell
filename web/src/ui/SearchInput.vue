<script setup lang="ts">
import { computed, inject, nextTick, ref, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import { useUnsaved } from '../app/unsaved'
import { lower } from '../i18n'
import AppButton from './AppButton.vue'
import IconButton from './IconButton.vue'
import LoadingSpinner from './LoadingSpinner.vue'
import { controlClass, fieldKey } from './field'
import { dialogSearch, type Choice, type Search } from './search'

const props = defineProps<{
  options?: readonly Choice[]
  search?: Search
  people?: boolean
  disabled?: boolean
  clearable?: boolean
}>()
const model = defineModel<string>({ default: '' })
const emit = defineEmits<{ choose: [option: Choice] }>()
const field = inject(fieldKey)
const dialog = inject(dialogSearch, undefined)
const { t } = useI18n()
const id = useId()
const box = useTemplateRef<HTMLInputElement>('box')
const popup = useTemplateRef<HTMLElement>('popup')
const open = ref(false)
const text = ref<string>()
const last = ref<Choice>()
const active = ref(-1)
const refused = ref(false)
const loading = ref(false)
const failed = ref(false)
const attempt = ref(0)
const results = ref<Awaited<ReturnType<Search>>>({ options: [] })
const chosen = computed(() => props.options?.find(o => o.value === model.value)
  ?? (model.value && last.value?.value === model.value ? last.value : undefined))
const blank = computed(() => props.options?.find(o => !o.value && !o.disabled))
const pending = computed(() => text.value !== undefined && (!!text.value || !!model.value))
const invalid = computed(() => refused.value || field?.invalid.value)
const options = computed(() => {
  if (props.search) return results.value.options
  const query = lower(text.value?.trim() ?? '')
  return (props.options ?? []).filter(o => lower(o.label).includes(query))
})

function reset() {
  text.value = undefined
  refused.value = open.value = false
}
watch(model, reset)
watch(() => dialog?.open.value, reset)
watch(() => props.disabled, reset)
useUnsaved(() => pending.value && !!box.value?.form && (!dialog || dialog.open.value))
watch(pending, (dirty, _, cleanup) => {
  if (!dirty) return
  dialog?.pending.add(id)
  const form = box.value?.form
  // Most of our forms use novalidate. Stop submission before their save handler.
  function check(event: Event) {
    if (event.target !== form) return
    event.preventDefault()
    event.stopImmediatePropagation()
    refused.value = true
    void focusError(form ?? null)
  }
  form?.addEventListener('submit', check, true)
  cleanup(() => {
    dialog?.pending.delete(id)
    form?.removeEventListener('submit', check, true)
  })
}, { flush: 'sync' })

watch([open, text, attempt, () => props.search], ([shown, typed, , search], _, cleanup) => {
  active.value = -1
  results.value = { options: [] }
  failed.value = loading.value = false
  if (!shown || !search) return
  loading.value = true
  const controller = new AbortController()
  const { signal } = controller
  async function request() {
    try {
      const query = typed?.trim() ?? ''
      if (query.includes('\0')) throw new Error()
      const found = await search!(query, signal)
      if (!signal.aborted) results.value = found
    } catch {
      if (!signal.aborted) failed.value = true
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }
  const timer = typed ? setTimeout(request, 200) : undefined
  if (!timer) void request()
  cleanup(() => { clearTimeout(timer); controller.abort() })
}, { flush: 'sync' })

// Keep the list in the modal's focus scope, outside its scrolling layout.
const position = ref({})
watch(open, (shown, _, cleanup) => {
  if (!shown) return
  function place() {
    const rect = box.value!.getBoundingClientRect()
    const viewport = window.visualViewport
    const top = viewport?.offsetTop ?? 0
    const bottom = top + (viewport?.height ?? innerHeight)
    const below = bottom - rect.bottom
    const above = rect.top - top
    const up = below < 220 && above > below
    position.value = {
      left: rect.left + 'px', width: rect.width + 'px',
      top: (up ? rect.top : rect.bottom) + 'px', transform: up ? 'translateY(-100%)' : undefined,
      maxHeight: Math.max(0, Math.min(320, (up ? above : below) - 4)) + 'px',
    }
  }
  place()
  // The field gets narrower when the button that clears it appears.
  const size = new ResizeObserver(place)
  size.observe(box.value!)
  window.addEventListener('scroll', place, true)
  window.addEventListener('resize', place)
  window.visualViewport?.addEventListener('resize', place)
  cleanup(() => {
    size.disconnect()
    window.removeEventListener('scroll', place, true)
    window.removeEventListener('resize', place)
    window.visualViewport?.removeEventListener('resize', place)
  })
})

function choose(option: Choice) {
  if (option.disabled) return
  last.value = option
  reset()
  model.value = option.value
  emit('choose', option)
  box.value?.focus()
  // Typing again replaces the name.
  void nextTick(() => { if (document.activeElement === box.value) box.value?.select() })
  box.value?.parentElement?.dispatchEvent(new Event('input', { bubbles: true }))
}
function type(event: Event) {
  text.value = (event.target as HTMLInputElement).value
  refused.value = false
  open.value = true
}
function show() {
  if (text.value === undefined) box.value?.select()
  open.value = true
}
function keys(event: KeyboardEvent) {
  if (event.isComposing || event.ctrlKey || event.metaKey) return
  const key = event.key
  if (key === 'Escape' && open.value) open.value = false
  else if (key === 'Enter' && open.value && options.value[active.value]) choose(options.value[active.value]!)
  else if (key === 'ArrowDown' || key === 'ArrowUp') {
    open.value = true
    const size = options.value.length
    const step = key === 'ArrowDown' ? 1 : -1
    let index = active.value < 0 && step < 0 ? size : active.value
    for (let i = 0; i < size; i++) {
      index = (index + step + size) % size
      if (!options.value[index]?.disabled) {
        active.value = index
        void nextTick(() => popup.value?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' }))
        break
      }
    }
  } else return
  event.preventDefault()
}
function leave(event: FocusEvent) {
  if ((event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) return
  open.value = false
  // Without a form or dialog there is nothing to save, so what was chosen stands.
  if (pending.value && (dialog || box.value?.form)) refused.value = true
  else reset()
}
</script>

<template>
  <div class="min-w-0" @focusout="leave">
    <div class="flex min-w-0">
      <input ref="box" :id="field?.id" role="combobox" aria-autocomplete="list" autocomplete="off" dir="auto"
        :value="text ?? chosen?.label ?? ''" :data-value="model" :data-unchosen="pending || undefined" :disabled="disabled"
        :aria-expanded="open" :aria-controls="open ? id : undefined"
        :aria-activedescendant="open && active >= 0 ? id + '-' + active : undefined"
        :aria-invalid="invalid || undefined"
        :aria-describedby="[field?.describedBy.value, refused && id + '-error'].filter(Boolean).join(' ') || undefined"
        :class="[controlClass, 'min-w-0', invalid ? 'border-accent' : 'border-rule']"
        @focus="text === undefined && box?.select()" @click="show" @input="type" @keydown="keys" />
      <IconButton v-if="!disabled && (pending || (model && (blank || clearable)))" icon="close"
        :label="t('picker.clear', { field: field?.label.value })"
        @click="pending ? (reset(), box?.focus()) : choose(blank ?? { value: '', label: '' })" />
    </div>
    <p v-if="refused" :id="id + '-error'" role="alert" class="font-bold text-accent wrap-anywhere">{{ t('picker.choose') }}</p>
    <div v-if="open" ref="popup" class="fixed z-50 overflow-y-auto overscroll-contain rounded border border-rule bg-bg text-ink shadow-lg wrap-anywhere"
      :style="position" @mousedown.prevent>
      <LoadingSpinner v-if="loading" />
      <div v-else-if="failed" role="alert" class="p-2">
        {{ t('picker.failed') }}
        <AppButton @click="box?.focus(); attempt++">{{ t('error.retry') }}</AppButton>
      </div>
      <ul :id="id" role="listbox" :aria-label="field?.label.value">
        <li v-for="(o, index) in options" :id="id + '-' + index" :key="o.value" role="option"
          :data-value="o.value" :aria-selected="active === index" :aria-disabled="o.disabled || undefined"
          class="flex min-h-11 cursor-pointer items-center px-3 hover:bg-accent-soft aria-disabled:text-muted aria-selected:bg-selected aria-selected:text-selected-ink aria-selected:outline-2 aria-selected:-outline-offset-2"
          @click="choose(o)"><bdi>{{ o.label }}</bdi></li>
      </ul>
      <div v-if="!loading && !failed" aria-live="polite">
        <p v-if="!options.length" class="p-2">{{ t(people ? 'picker.nobody' : 'picker.none') }}</p>
        <span v-else class="sr-only">{{ t('picker.suggested', { count: options.length }) }}</span>
        <p v-if="results.more" class="p-2">{{ t('picker.more') }}</p>
      </div>
    </div>
  </div>
</template>
