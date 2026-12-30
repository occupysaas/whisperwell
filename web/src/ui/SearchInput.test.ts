import { createApp, h, nextTick, ref, type App } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { i18n } from '../i18n'
import FormField from './FormField.vue'
import SearchInput from './SearchInput.vue'
import type { Search } from './search'

let app: App
const root = document.createElement('div')
const saved = vi.fn()
function mount(search: Search) {
  document.body.append(root)
  const value = ref('')
  app = createApp(() => h('form', { onSubmit: saved }, [
    h(FormField, { label: 'Person', hint: 'Name' }, () => h(SearchInput, {
      search, people: true, modelValue: value.value, 'onUpdate:modelValue': (v: string) => { value.value = v },
    })),
  ]))
  app.use(i18n).mount(root)
  const input = root.querySelector('input')!
  input.focus()
  input.click()
  return input
}
afterEach(() => {
  app.unmount()
  root.remove()
  vi.useRealTimers()
})

it('ignores a late answer and refuses unconfirmed text even in a form without native validation', async () => {
  vi.useFakeTimers()
  let finish!: (value: Awaited<ReturnType<Search>>) => void
  const input = mount((q) => q ? Promise.resolve({ options: [{ value: 'm', label: 'Mei' }] }) : new Promise(resolve => { finish = resolve }))
  await nextTick()
  await vi.runAllTimersAsync()
  input.value = 'Me'
  input.dispatchEvent(new Event('input'))
  await nextTick()
  await vi.runAllTimersAsync()
  finish({ options: [{ value: 'a', label: 'Ada' }] })
  await nextTick()
  await nextTick()
  expect(root.querySelector('[role=option]')?.textContent).toBe('Mei')
  input.form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await nextTick()
  expect(saved).not.toHaveBeenCalled()
  expect(input.getAttribute('aria-invalid')).toBe('true')
  expect(input.labels?.[0]?.textContent).toBe('Person')
  for (const key of ['ArrowDown', 'Enter']) input.dispatchEvent(new KeyboardEvent('keydown', { key }))
  await nextTick()
  expect(input.value).toBe('Mei')
  expect(input.hasAttribute('aria-invalid')).toBe(false)
})

it('offers retry after failure and does not reveal absent people', async () => {
  const search = vi.fn().mockRejectedValueOnce(new Error()).mockResolvedValue({ options: [] })
  const input = mount(search)
  await vi.waitFor(() => expect(root.textContent).toContain('Try again'))
  root.querySelector('button')!.click()
  await vi.waitFor(() => expect(root.textContent).toContain('Nobody found that you can see'))
  expect(document.activeElement).toBe(input)
})
