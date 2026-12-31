import { createPinia } from 'pinia'
import { createApp, type App } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { i18n } from '../i18n'
import ApiTokens from './ApiTokens.vue'

vi.mock('../api/client', () => ({ api: { GET: vi.fn(), POST: vi.fn(), DELETE: vi.fn(), use: vi.fn() } }))

let app: App
let root: HTMLElement
const settle = () => new Promise((resolve) => setTimeout(resolve))
const path = '/whisperwell/1/tokens'

beforeEach(async () => {
  root = document.body.appendChild(document.createElement('div'))
  const token = { created: '2026-01-01', lastUsed: null }
  vi.mocked(api.GET).mockResolvedValue({ data: [
    { ...token, id: '1', name: 'Phone', program: true },
    { ...token, id: '2', name: 'Build', program: false },
  ] } as never)
  app = createApp(ApiTokens, { passwords: true })
  app.use(createPinia()).use(i18n).mount(root)
  await settle()
})

afterEach(() => {
  app.unmount()
  root.remove()
  vi.resetAllMocks()
})

it('shows which keys expire and asks before ending other access', async () => {
  const rows = root.querySelectorAll('li')
  expect(rows[0]!.textContent).toContain('90 days')
  expect(rows[1]!.textContent).toContain('No time limit')
  root.querySelectorAll('section > div button')[1]!.dispatchEvent(new MouseEvent('click'))
  await settle()
  expect(api.DELETE).not.toHaveBeenCalled()
  vi.mocked(api.DELETE).mockResolvedValueOnce({ response: { ok: true } } as never)
  const buttons = root.querySelectorAll<HTMLButtonElement>('dialog[open] button')
  buttons[buttons.length - 1]!.click()
  await settle()
  expect(api.DELETE).toHaveBeenCalledWith(path)
})

it('sends proof and explains a refusal', async () => {
  root.querySelector('button')!.click()
  await settle()
  const form = root.querySelector('form')!
  const fields = form.querySelectorAll('input')
  for (const [index, value] of ['Script', 'wrong'].entries()) {
    fields[index]!.value = value
    fields[index]!.dispatchEvent(new Event('input'))
  }
  vi.mocked(api.POST).mockResolvedValueOnce({ response: { status: 400 } } as never)
  form.dispatchEvent(new Event('submit'))
  await settle()
  expect(api.POST).toHaveBeenCalledWith(path, { body: { name: 'Script', current: 'wrong' } })
  expect(form.textContent).toContain('Check your current password')
})

it('deletes a key that arrives after someone cancelled', async () => {
  root.querySelector('button')!.click()
  await settle()
  const form = root.querySelector('form')!
  const field = form.querySelector('input')!
  field.value = 'Script'
  field.dispatchEvent(new Event('input'))
  let answer = (_: unknown) => {}
  vi.mocked(api.POST).mockReturnValueOnce(new Promise((resolve) => (answer = resolve)) as never)
  vi.mocked(api.DELETE).mockResolvedValueOnce({ response: { ok: true } } as never)
  form.dispatchEvent(new Event('submit'))
  await settle()
  root.querySelector<HTMLButtonElement>('dialog[open] footer button')!.click()
  await settle()
  answer({ data: { id: '3', name: 'Script', token: 'secret' }, response: { status: 201 } })
  await settle()
  expect(api.DELETE).toHaveBeenCalledWith(`${path}/{tokenId}`, { params: { path: { tokenId: '3' } } })
})
