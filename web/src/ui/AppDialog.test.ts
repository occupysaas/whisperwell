import { createApp, defineComponent, h, nextTick, ref, type App } from 'vue'
import { afterEach, beforeEach, expect, it } from 'vitest'
import { focusError } from '../app/focus'
import { hasUnsaved } from '../app/unsaved'
import { i18n } from '../i18n'
import AppDialog from './AppDialog.vue'
import TabPanel from './TabPanel.vue'

let app: App
let root: HTMLElement
const outer = ref(true)
const inner = ref(false)
const dirty = ref(false)
const innerDirty = ref(false)
const tab = ref('')
const bad = ref<string[]>([])
const settle = () => new Promise((resolve) => setTimeout(resolve))
const get = (selector: string) => root.querySelector<HTMLElement>(selector)!
const tabs = () => [...root.querySelectorAll<HTMLElement>('[role=tab]')]
const selected = () => tabs().findIndex((t) => t.getAttribute('aria-selected') === 'true')
const press = (key: string, target: Element = document.activeElement!, more = {}) => {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...more })
  target.dispatchEvent(event)
  return event
}
const names = ['first', 'second', 'third']
// The outer dialog has a field in each tab. The inner one stands in its content.
const Both = defineComponent(() => () => h(AppDialog, {
  id: 'outer', title: 'Settings', large: true, dirty: dirty.value, open: outer.value, 'onUpdate:open': (v: boolean) => (outer.value = v),
  tab: tab.value, 'onUpdate:tab': (v: string) => (tab.value = v),
  tabs: names.map((key) => ({ key, label: key, error: bad.value.includes(key) })),
}, {
  default: () => [
    ...names.map((key) => h(TabPanel, { tab: key }, () => h('input', { id: key, 'aria-invalid': bad.value.includes(key) || undefined }))),
    h(AppDialog, { id: 'inner', title: 'Add', dirty: innerDirty.value, open: inner.value, 'onUpdate:open': (v: boolean) => (inner.value = v) }, () => h('input', { id: 'name' })),
  ],
}))

beforeEach(async () => {
  outer.value = true
  inner.value = dirty.value = innerDirty.value = false
  tab.value = ''
  bad.value = []
  document.documentElement.dir = 'ltr'
  root = document.body.appendChild(document.createElement('div'))
  app = createApp(Both)
  app.use(i18n).mount(root)
  await settle()
})
afterEach(() => {
  app.unmount()
  root.remove()
  document.documentElement.dir = ''
})

it('connects each tab with its panel and starts at the first field', () => {
  expect(document.activeElement).toBe(get('#first'))
  expect(tabs().map((t) => t.tabIndex)).toEqual([0, -1, -1])
  for (const t of tabs()) expect(document.getElementById(t.getAttribute('aria-controls')!)?.getAttribute('aria-labelledby')).toBe(t.id)
})

it('changes tabs with the keyboard and keeps what was typed', async () => {
  const typed = get('#first') as HTMLInputElement
  typed.value = 'kept'
  tabs()[0]!.focus()
  for (const [key, at] of [['ArrowRight', 1], ['End', 2], ['ArrowRight', 0], ['ArrowLeft', 2], ['Home', 0]] as const) {
    expect(press(key).defaultPrevented).toBe(true)
    await nextTick()
    expect(selected()).toBe(at)
    expect(document.activeElement).toBe(tabs()[at])
    expect(tabs().map((t) => t.tabIndex)).toEqual([0, 1, 2].map((i) => (i === at ? 0 : -1)))
  }
  expect(get('#first')).toBe(typed)
  expect(typed.value).toBe('kept')
  // Alt and an arrow key go back in the browser.
  expect(press('ArrowRight', undefined, { altKey: true }).defaultPrevented).toBe(false)
  document.documentElement.dir = 'rtl'
  press('ArrowLeft')
  await nextTick()
  expect(selected()).toBe(1)
})

it('says which tabs have errors, and a refused form opens the first one', async () => {
  tab.value = 'first'
  bad.value = ['second', 'third']
  await focusError(root)
  expect(selected()).toBe(1)
  expect(document.activeElement).toBe(get('#second'))
  expect(tabs().map((t) => t.textContent!.includes('Check this tab'))).toEqual([false, true, true])
  // It does so again when the same field is still wrong.
  tab.value = 'third'
  await nextTick()
  await focusError(root)
  expect(document.activeElement).toBe(get('#second'))
})

it('leaves events of the inner dialog to it', async () => {
  dirty.value = inner.value = true
  await settle()
  expect(document.activeElement).toBe(get('#name'))
  // The browser closes a clean dialog itself, so neither may stop the key.
  expect(press('Escape').defaultPrevented).toBe(false)
  get('#inner').dispatchEvent(new Event('cancel', { bubbles: true, cancelable: true }))
  await settle()
  expect([inner.value, outer.value]).toEqual([false, true])
  expect(get('#outer').querySelector('[data-keep]')).toBeNull()

  inner.value = innerDirty.value = true
  await settle()
  expect(press('Escape', get('#name')).defaultPrevented).toBe(true)
  await settle()
  expect(root.querySelectorAll('[data-keep]')).toHaveLength(1)
  expect(get('#inner').querySelector('[data-keep]')).toBe(document.activeElement)
})

it('ignores the cancel of a file chooser', async () => {
  get('#first').dispatchEvent(new Event('cancel', { bubbles: true }))
  await settle()
  expect(outer.value).toBe(true)
})

it('asks before it loses changes in another tab, and goes back to a field in view', async () => {
  dirty.value = true
  await nextTick()
  expect(hasUnsaved()).toBe(true)
  press('Escape')
  await settle()
  expect(outer.value).toBe(true)
  tab.value = 'second'
  await nextTick()
  get('[data-keep]').click()
  await settle()
  expect(document.activeElement).toBe(get('#second'))
  get('#outer > header button').click()
  await settle()
  expect(outer.value).toBe(true)
  expect(document.activeElement).toBe(get('[data-keep]'))
})

it('starts at the first tab again after closing', async () => {
  tab.value = 'third'
  await nextTick()
  get('#outer > header button').click()
  await settle()
  expect(outer.value).toBe(false)
  outer.value = true
  await settle()
  expect(selected()).toBe(0)
  expect(document.activeElement).toBe(get('#first'))
})
