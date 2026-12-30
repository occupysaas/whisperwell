import { createApp, h, type App } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { i18n } from '../i18n'
import SendEmail from './SendEmail.vue'

vi.mock('../api/client', () => ({ api: { POST: vi.fn() } }))

let app: App
let root: HTMLElement
/** Lets an answer arrive and the page show it. */
const settle = () => new Promise((resolve) => setTimeout(resolve))
const button = () => root.querySelector('button')!
const status = () => root.querySelector('[role=status]')!.textContent
const alert = () => root.querySelector('[role=alert]')!.textContent

function show(props: { address: string; token?: string; account?: number }) {
  app = createApp({ render: () => h(SendEmail, props) })
  app.use(i18n).mount(root)
}
/** What the server says to the next message. */
function answer(code: number, message?: string) {
  const error = message === undefined ? undefined : { errorMessages: [message], errors: {} }
  vi.mocked(api.POST).mockResolvedValueOnce({ response: { ok: code < 300, status: code }, error } as never)
}
async function send() {
  button().click()
  await settle()
}

beforeEach(() => {
  root = document.body.appendChild(document.createElement('div'))
})

afterEach(() => {
  app.unmount()
  root.remove()
  vi.resetAllMocks()
})

it('sends an invitation to the account and says that the mail server took it', async () => {
  show({ address: 'mei@example.com', account: 7 })
  expect(button().textContent).toBe('Send by email')
  expect(api.POST).not.toHaveBeenCalled()
  answer(204)
  await send()
  expect(api.POST).toHaveBeenCalledTimes(1)
  expect(api.POST).toHaveBeenCalledWith('/whisperwell/1/people/{userId}/invitation', { params: { path: { userId: 7 } } })
  expect(status()).toBe('The mail server accepted the message to mei@example.com.')
  expect(alert()).toBe('')
})

it.each([
  [502, '550 mailbox unavailable'],
  [409, 'Email isn’t set up.'],
  [409, 'Passwords are turned on. Send a password link instead.'],
  [404, 'The person was not found.'],
  [403, 'Only server administrators can manage accounts.'],
])('says why an invitation was not sent: %i %s', async (code, message) => {
  show({ address: 'mei@example.com', account: 7 })
  answer(code, message)
  await send()
  expect(status()).toBe('')
  expect(alert()).toContain('The message was not sent. The reason, in English:')
  expect(root.querySelector('[role=alert] [lang=en]')?.textContent).toBe(message)
  // The next try starts without the old answer.
  answer(204)
  await send()
  expect(alert()).toBe('')
  expect(status()).toContain('accepted the message')
})

it('says that an invitation was not sent when nothing says why', async () => {
  show({ address: 'mei@example.com', account: 7 })
  vi.mocked(api.POST).mockRejectedValueOnce(new Error())
  await send()
  expect(alert()).toBe('This could not be saved. Try again.')
  answer(500)
  await send()
  expect(alert()).toBe('This could not be saved. Try again.')
  expect(status()).toBe('')
})

it('still sends a password link, or a test message when there is neither', async () => {
  show({ address: 'mei@example.com', token: 'secret' })
  expect(button().textContent).toBe('Send by email')
  answer(204)
  await send()
  expect(api.POST).toHaveBeenLastCalledWith('/whisperwell/1/email/password-link', { body: { token: 'secret' } })
  app.unmount()

  show({ address: 'ada@example.com' })
  expect(button().textContent).toBe('Send yourself a test message')
  answer(204)
  await send()
  expect(api.POST).toHaveBeenLastCalledWith('/whisperwell/1/email/test')
  expect(status()).toBe('The mail server accepted the message to ada@example.com.')
})
