import { createPinia, setActivePinia } from 'pinia'
import { createApp, h, type App } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { zulip } from '../api/zulip'
import { i18n } from '../i18n'
import { useLiveStore } from '../live/live'
import { roles } from '../people/roles'
import KeepMessages from './KeepMessages.vue'

vi.mock('../api/client', () => ({ api: { GET: vi.fn(), use: vi.fn() } }))
vi.mock('../api/zulip', async (original) => ({ ...await original<object>(), zulip: vi.fn().mockResolvedValue({}) }))

let app: App | undefined
let root: HTMLElement
const settle = () => new Promise((resolve) => setTimeout(resolve))
const select = () => root.querySelector('select')!
const dialog = () => document.querySelector('dialog')
/** What waits for an answer, by the days that were asked about. */
let waiting: Map<number, (messages: number) => void>

function choose(value: string) {
  select().value = value
  select().dispatchEvent(new Event('change'))
}

beforeEach(async () => {
  root = document.body.appendChild(document.createElement('div'))
  waiting = new Map()
  vi.mocked(api.GET).mockImplementation(((_: string, o: { params: { query: { days?: number } } }) => new Promise((resolve) => {
    const days = o.params.query.days
    const say = (messages: number) => resolve({ data: { messages, startsAt: null } })
    if (days) waiting.set(days, say)
    else say(0)
  })) as never)
  const pinia = createPinia()
  setActivePinia(pinia)
  useLiveStore().role = roles.owner
  app = createApp({ render: () => h(KeepMessages, { channel: 5, value: -1 }) })
  app.use(pinia).use(i18n).mount(root)
  await settle()
})
afterEach(() => {
  app?.unmount()
  root.remove()
  vi.clearAllMocks()
})

it('asks about the last choice, also if an older answer comes later', async () => {
  choose('365')
  choose('7')
  waiting.get(7)!(1234)
  await settle()
  waiting.get(365)!(1)
  await settle()
  expect(dialog()?.textContent).toContain('7 days')
  expect(dialog()?.textContent).toContain('1,234')
  expect(zulip).not.toHaveBeenCalled()
  const buttons = [...dialog()!.querySelectorAll('button')]
  buttons.find((b) => b.textContent?.trim() === 'Save')!.click()
  await settle()
  expect(zulip).toHaveBeenCalledExactlyOnceWith('patch', '/streams/{stream_id}', { path: { stream_id: 5 }, values: { message_retention_days: 7 } })
})

it('changes nothing after Cancel or without an answer', async () => {
  choose('30')
  waiting.get(30)!(3)
  await settle()
  ;[...dialog()!.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'Cancel')!.click()
  await settle()
  expect(select().value).toBe('unlimited')
  vi.mocked(api.GET).mockResolvedValueOnce({ data: undefined } as never)
  choose('90')
  await settle()
  expect(select().value).toBe('unlimited')
  expect(root.textContent).toContain(i18n.global.t('error.save'))
  expect(zulip).not.toHaveBeenCalled()
})
