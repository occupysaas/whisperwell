<script setup lang="ts">
import { onBeforeUnmount, ref, watchPostEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useDates } from '../app/dates'
import { emojiAt } from '../writing/emoji'
import { fromZulip } from './addresses'
import { markWords } from './alerts'
import { forPage } from './embeds'
import { picture, pictureAt, preparePictures } from './pictures'

const props = defineProps<{ html: string; me: number; words?: readonly string[] }>()
const root = ref<HTMLElement>()
const router = useRouter()
const { formatTime } = useDates()
const { t } = useI18n()

// What is wider than its place can be scrolled with the keyboard. Safari needs this.
const scrolls = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver((all) => {
  if (all.some((one) => one.target === root.value)) fitFormulas(root.value!)
  for (const { target } of all) {
    if (target === root.value) continue
    if (target.scrollWidth > target.clientWidth) target.setAttribute('tabindex', '0')
    else target.removeAttribute('tabindex')
  }
})
onBeforeUnmount(() => scrolls?.disconnect())

/** A formula in a line gets a line of its own if it doesn't fit. */
function fitFormulas(place: HTMLElement) {
  const all = [...place.querySelectorAll('.katex')].filter((one) => !one.closest('.katex-display'))
  for (const one of all) one.classList.remove('wide')
  const wide = new Set(all.filter((one) => one.getBoundingClientRect().width > place.clientWidth))
  for (const one of all) {
    one.classList.toggle('wide', wide.has(one))
    if (wide.has(one)) one.setAttribute('tabindex', '0')
    else one.removeAttribute('tabindex')
  }
}

// Vue replaces the server's HTML when a row is reused.
watchPostEffect(() => {
  if (!props.html || !root.value) return
  for (const span of root.value.querySelectorAll<HTMLElement>('[data-user-id]')) {
    span.classList.toggle('mine', span.dataset.userId === String(props.me))
  }
  for (const time of root.value.querySelectorAll('time')) time.textContent = formatTime(time.dateTime)
  for (const emoji of root.value.querySelectorAll('.emoji')) {
    const code = [...emoji.classList].find(c => c.startsWith('emoji-'))
    if (code) emoji.textContent = emojiAt(code.slice(6))
  }
  for (const header of root.value.querySelectorAll('.spoiler-header')) {
    const body = header.nextElementSibling
    if (!body) continue
    let button = header.querySelector('button')
    if (!button) {
      button = document.createElement('button')
      button.type = 'button'
      button.setAttribute('aria-expanded', 'false')
      button.onclick = () => {
        const open = body.getAttribute('aria-hidden') === 'true'
        body.setAttribute('aria-hidden', String(!open))
        button!.setAttribute('aria-expanded', String(open))
      }
      header.prepend(button)
    }
    button.textContent = t('messages.spoiler')
  }
  preparePictures(root.value)
  // Someone may have deleted it, or the session ended.
  for (const img of root.value.querySelectorAll<HTMLImageElement>('.message_embed_image img')) img.onerror = () => img.parentElement?.remove()
  scrolls?.disconnect()
  for (const one of root.value.querySelectorAll('pre, table, .katex-display')) scrolls?.observe(one)
  if (root.value.querySelector('math')) scrolls?.observe(root.value)
  markWords(root.value, props.words ?? [])
})

function follow(event: MouseEvent) {
  if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const shown = pictureAt(event.target as Element)
  if (shown) {
    event.preventDefault()
    picture.value = shown
    return
  }
  const link = (event.target as Element).closest('a')
  if (!link || link.origin !== location.origin) return
  const path = fromZulip(link.hash)
  if (path) {
    event.preventDefault()
    void router.push(path)
  }
}
</script>

<template>
  <div ref="root" class="content wrap-anywhere" dir="auto" @click="follow" v-html="forPage(html)" />
</template>

<style scoped>
.content :deep(> * + *) { margin-block-start: 0.5rem; }
.content :deep(a) { color: var(--accent-hover); text-decoration: underline; }
.content :deep(:is(.stream, .stream-topic, .message-link)) { font-weight: 600; }
.content :deep(:is(.user-mention, .user-group-mention, .topic-mention, code, time)) {
  background: var(--tag);
  border-radius: 0.25rem;
  padding-inline: 0.2em;
}
.content :deep(.mine) { color: light-dark(#fff, #111); background: var(--accent-hover); font-weight: bold; }
.content :deep(:is(.highlight, .alert-word)) { color: var(--selected-ink); background: var(--selected); border-radius: 0.125rem; font-weight: bold; }
.content :deep(blockquote) { padding-inline-start: 1rem; border-inline-start: 3px solid var(--muted); }
.content :deep(ul) { list-style: disc; padding-inline-start: 1.5rem; }
.content :deep(ol) { list-style: decimal; padding-inline-start: 1.5rem; }
.content :deep(table) { display: block; overflow-x: auto; }
/* A table scrolls before its words break. */
.content :deep(:is(th, td)) { overflow-wrap: break-word; padding: 0.25rem 0.5rem; border: 1px solid var(--muted); }
.content :deep(pre) { overflow-x: auto; background: var(--tag); padding: 0.75rem; }
.content :deep(.codehilite :is(.k, .kd, .kn, .kt, .kc, .o)) { color: light-dark(#762085, #efabff); }
.content :deep(.codehilite :is(.s, .s1, .s2, .mi, .mf)) { color: light-dark(#005934, #89e6af); }
.content :deep(.codehilite :is(.nb, .nf, .nc, .na)) { color: light-dark(#124ca1, #9ec9ff); }
.content :deep(.codehilite :is(.c, .c1, .cm)) { color: var(--muted); font-style: italic; }
.content :deep(.spoiler-header) { display: grid; grid-template-columns: auto 1fr; gap: 0.5rem; }
.content :deep(button) { cursor: pointer; text-decoration: underline; font-weight: bold; }
.content :deep(button::before) { content: '+ '; }
.content :deep(button[aria-expanded=true]::before) { content: '− '; }
.content :deep(.spoiler-content[aria-hidden=true]) { display: none; }
.content { counter-reset: equation; }
.content :deep(:is(.katex-display, .katex.wide)) { display: block; overflow-x: auto; overflow-y: hidden; padding-block: 0.25rem; }
.content :deep(.mml-eqn-num)::before { counter-increment: equation; content: '(' counter(equation) ')'; }
.content :deep(math) { font-family: math, 'STIX Two Math', 'Cambria Math', 'Latin Modern Math', 'Noto Sans Math', serif; font-size: 1.15em; }
/* The browser's own spacing, which our reset takes away. */
.content :deep(mtd) { padding: 0.5ex 0.4em; }
.content :deep(mfrac) { padding-inline: 1px; }
/* Browsers don't draw these by themselves. */
.content :deep(menclose[notation='box']) { border: 1px solid; padding: 0.2em; }
.content :deep(menclose) {
  --up: linear-gradient(to top left, transparent calc(50% - 0.6px), currentcolor calc(50% - 0.6px) calc(50% + 0.6px), transparent calc(50% + 0.6px));
  --down: linear-gradient(to top right, transparent calc(50% - 0.6px), currentcolor calc(50% - 0.6px) calc(50% + 0.6px), transparent calc(50% + 0.6px));
}
.content :deep(menclose[notation='updiagonalstrike']) { background: var(--up); }
.content :deep(menclose[notation='downdiagonalstrike']) { background: var(--down); }
.content :deep(menclose[notation='updiagonalstrike downdiagonalstrike']) { background: var(--up), var(--down); }
.content :deep(menclose[notation='horizontalstrike']) { background: linear-gradient(currentcolor, currentcolor) center / 100% 1px no-repeat; }
.content :deep(.tex-error) { color: var(--accent); font-family: monospace; white-space: pre-wrap; }
.content :deep(.message_inline_image) { display: inline-block; max-width: 100%; margin-inline-end: 0.5rem; vertical-align: top; }
.content :deep(.picture) { display: inline-block; max-width: 100%; vertical-align: middle; }
.content :deep(.picture img) { display: block; max-width: 100%; height: auto; border: 1px solid var(--hair); border-radius: 0.25rem; background: var(--tag); }
/* The text that links to it is still there, or its name is shown. */
.content :deep(.missing img) { display: none; }
.content :deep(.missing::after) { content: attr(aria-label); }
.content :deep(.message_inline_image .missing) { display: none; }
/* What a linked page is about. */
.content :deep(.message_embed) { display: flex; gap: 0.75rem; max-width: 36rem; padding-inline-start: 0.75rem; border-inline-start: 3px solid var(--muted); }
.content :deep(.message_embed_image) { flex: none; width: 5rem; height: 5rem; }
.content :deep(.message_embed_image img) { width: 100%; height: 100%; object-fit: cover; border-radius: 0.25rem; background: var(--tag); }
.content :deep(.data-container) { min-width: 0; }
.content :deep(:is(.message_embed_title, .message_embed_description)) { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
.content :deep(.message_embed_title) { font-weight: 600; }
.content :deep(.message_embed_description) { color: var(--muted); }
.content :deep(.emoji) { font-size: 1.15em; }
.content :deep(img.emoji) { display: inline; height: 1.5em; vertical-align: text-bottom; }
</style>
