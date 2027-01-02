import { expect, request, test, type APIRequestContext } from '@playwright/test'
import { call, checkPage, open, unique } from './helpers'

interface Click { user: { name: string }; message: { ts: string }; channel: { id: string }; actions: { action_id: string; selected_option?: { value: string }; selected_date?: string }[]; state: { values: Record<string, Record<string, unknown>> } }

// A program made for Slack asks for a decision, and hears it over its connection.
let ada: APIRequestContext
let bot: APIRequestContext
let socket: WebSocket
let channel: number
let place: string
const clicks: Click[] = []
const name = `Releases ${unique()}`
const slack = async (who: APIRequestContext, method: string, data: unknown = {}) => {
  const out = await (await who.post(`/slack/api/${method}`, { data })).json() as { ok: boolean; url: string; ts: string; error?: string }
  expect(out.ok, out.error).toBe(true)
  return out
}
test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const made = await call(ada, 'post', '/bots', { full_name: `Robo ${name}`, short_name: unique() })
  await call(ada, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]), principals: JSON.stringify([made.user_id]) })
  await call(ada, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
  place = `C${String(channel).padStart(9, '0')}`
  const as = (key: string) => request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${key}` } })
  bot = await as(made.api_key as string)
  const keys = await (await ada.post(`/whisperwell/1/bots/${made.user_id as number}/slack`, { data: { events: [] } })).json() as { appToken: string }
  const app = await as(keys.appToken)
  socket = new WebSocket((await slack(app, 'apps.connections.open')).url)
  socket.onmessage = ({ data }) => {
    const e = JSON.parse(data as string) as { type: string; envelope_id: string; payload: Click }
    if (e.type !== 'interactive') return
    clicks.push(e.payload)
    socket.send(JSON.stringify({ envelope_id: e.envelope_id }))
  }
  await new Promise((done) => { socket.onopen = done })
  await app.dispose()
})
test.afterAll(async () => {
  socket.close()
  await ada.dispose()
  await bot.dispose()
})
const text = (text: string) => ({ type: 'plain_text', text })
const decision = (title: string) => [
  { type: 'section', text: { type: 'mrkdwn', text: `*${title}* is ready` } },
  { type: 'actions', block_id: 'b', elements: [
    { type: 'static_select', action_id: 'where', placeholder: text('Where to'), options: [{ text: text('Test'), value: 't' }, { text: text('Live'), value: 'l' }] },
    { type: 'datepicker', action_id: 'day' },
    { type: 'button', action_id: 'yes', text: text('Approve'), style: 'primary' },
    { type: 'button', action_id: 'no', text: text('Reject'), style: 'danger', confirm: { title: text('Reject it?'), text: text('The release stops.'), confirm: text('Stop it'), deny: text('Back') } },
  ] },
  { type: 'actions', block_id: 'c', elements: [
    { type: 'multi_static_select', action_id: 'teams', placeholder: text('Teams'), max_selected_items: 2, options: ['Web', 'Docs', 'Ops'].map((name) => ({ text: text(name), value: name })) },
    { type: 'multi_users_select', action_id: 'people', placeholder: text('Reviewers') },
    { type: 'overflow', action_id: 'rest', options: [{ text: text('Ask later'), value: 'later' }] },
  ] },
  { type: 'context', elements: [{ type: 'mrkdwn', text: 'Asked by the build' }] },
]

test('people answer a program with buttons and lists', async ({ page }) => {
  const sent = await slack(bot, 'chat.postMessage', { channel: place, text: 'A release', blocks: decision('Release 12') })
  await open(page, `/channel/${channel}`)
  const message = page.getByRole('article').filter({ hasText: 'Release 12' })
  await expect(message).toContainText('Asked by the build')
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('buttons.png') })

  // Each choice is told at once, and the next click says them all.
  await message.getByRole('combobox', { name: 'Where to' }).selectOption('Live')
  await expect.poll(() => clicks.at(-1)?.actions[0]?.selected_option?.value).toBe('l')
  await message.getByRole('checkbox', { name: 'Web' }).check()
  await expect.poll(() => clicks.length).toBe(2)
  await message.getByRole('checkbox', { name: 'Ops' }).check()
  await expect.poll(() => clicks.length).toBe(3)
  await expect(message.getByRole('checkbox', { name: 'Docs' })).toBeDisabled()
  await message.getByRole('button', { name: 'Reviewers' }).click()
  await page.getByRole('combobox', { name: 'Reviewers' }).fill('ada')
  await checkPage(page)
  await page.keyboard.press('Enter')
  await expect(message.getByRole('button', { name: /^Remove Ada/ })).toBeVisible()
  await expect.poll(() => clicks.length).toBe(4)

  // A question comes first, and "no" sends nothing. All of it with the keyboard.
  await message.getByRole('button', { name: 'Reject' }).press('Enter')
  const question = page.getByRole('dialog', { name: 'Reject it?' })
  await expect(question).toContainText('The release stops.')
  await checkPage(page)
  await question.getByRole('button', { name: 'Back' }).press('Enter')
  await expect(message.getByRole('button', { name: 'Reject' })).toBeFocused()
  expect(clicks).toHaveLength(4)
  await message.getByRole('button', { name: 'Reject' }).press('Enter')
  await question.getByRole('button', { name: 'Stop it' }).press('Enter')
  await expect.poll(() => clicks.at(-1)?.actions[0]?.action_id).toBe('no')
  const values = JSON.stringify(clicks.at(-1)!.state.values)
  for (const one of ['"value":"l"', '"value":"Web"', '"value":"Ops"', 'selected_users":["U']) expect(values).toContain(one)

  // The program changes the message, and the buttons go.
  await slack(bot, 'chat.update', { channel: place, ts: sent.ts, text: 'Release 12 was stopped' })
  await expect(message).toContainText('was stopped')
  await expect(message.getByRole('button', { name: 'Approve' })).toHaveCount(0)
})

test('a program that is gone, from right to left and on a small window', async ({ page }) => {
  await slack(bot, 'chat.postMessage', { channel: place, text: 'A release', blocks: decision('Release 13') })
  await page.setViewportSize({ width: 360, height: 740 })
  await open(page, `/channel/${channel}`, 'he', 'dark')
  const message = page.getByRole('article').filter({ hasText: 'Release 13' })
  await expect(message.getByRole('button', { name: 'Approve' })).toBeVisible()
  socket.close()
  await message.getByRole('button', { name: 'Approve' }).click()
  await expect(message.getByRole('alert')).not.toBeEmpty({ timeout: 10_000 })
  await expect(message.getByRole('button', { name: 'Approve' })).toBeEnabled()
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('small.png') })
})
