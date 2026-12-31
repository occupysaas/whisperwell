import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Noam reads in the browser. Ada, an administrator, writes.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
let reader: number
const id = unique()
const name = `Notices ${id}`

test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  noam = await invite(ada, baseURL!, `Noam ${id}`, `noam-${id}@example.com`)
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
  reader = (await call(noam, 'get', '/users/me', {})).user_id as number
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})
test.beforeEach(async ({ context }) => {
  await context.clearCookies()
  await context.addCookies((await noam.storageState()).cookies)
})

interface Shown { title: string; body: string; closed: boolean }
/** Keeps what the page shows, since a test can't see the system's notifications. */
async function pretend(page: Page, permission = 'granted') {
  await page.addInitScript((start) => {
    const all: (EventTarget & Shown)[] = []
    class Fake extends EventTarget {
      static permission = start
      static async requestPermission() { return (Fake.permission = 'granted') }
      closed = false
      title: string
      body: string
      constructor(title: string, options: NotificationOptions = {}) {
        super()
        this.title = title
        this.body = options.body ?? ''
        if (Fake.permission === 'granted') all.push(this)
      }
      close() { this.closed = true }
    }
    Object.assign(window, { Notification: Fake, shown: all })
  }, permission)
}
const shown = (page: Page) => page.evaluate(() => (window as unknown as { shown: Shown[] }).shown.map(({ title, body, closed }) => ({ title, body, closed })))
const say = async (topic: string, content: string) => (await call(ada, 'post', '/messages', { type: 'channel', to: String(channel), topic, content })).id as number
const write = async (content: string) => (await call(ada, 'post', '/messages', { type: 'direct', to: JSON.stringify([reader]), content })).id as number
const ready = (page: Page) => expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name })).toBeVisible()

test('tells about a direct message, opens it, and takes it away once it was read', async ({ page }) => {
  await pretend(page)
  await open(page, '/')
  await ready(page)
  await say('Plan', 'Not for anyone')
  const sent = await write('Lunch at **noon**?')
  await expect.poll(() => shown(page)).toEqual([expect.objectContaining({ body: 'Lunch at noon?', closed: false })])
  await page.evaluate(() => (window as unknown as { shown: EventTarget[] }).shown[0]!.dispatchEvent(new Event('click')))
  await expect(page.locator(`[data-message="${sent}"]`)).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`near=${sent}$`))
  // The conversation is open now, so the next one needs no notice. The mention after it does.
  const next = await write('Or at one?')
  await expect(page.locator(`[data-message="${next}"]`)).toBeVisible()
  await say('Plan', `Ask @**Noam ${id}**`)
  await expect.poll(async () => (await shown(page)).map((one) => one.body)).toEqual(['Lunch at noon?', `Ask @Noam ${id}`])
  expect((await shown(page))[1]!.title).toMatch(new RegExp(` · ${name}, Plan$`))
  await call(noam, 'post', '/mark_all_as_read', {})
  await expect.poll(async () => (await shown(page))[1]!.closed).toBe(true)
})

test('takes away what was moved, and says nothing of someone who is muted', async ({ page }) => {
  await pretend(page)
  await open(page, '/')
  await ready(page)
  await say('Early', `First @**Noam ${id}**`)
  const second = await say('Early', `Second @**Noam ${id}**`)
  await expect.poll(async () => (await shown(page)).length).toBe(2)
  await call(ada, 'patch', `/messages/${second}`, { topic: 'Late', send_notification_to_new_thread: 'false' })
  await expect.poll(async () => (await shown(page)).map((one) => one.closed)).toEqual([true, true])
  const writer = (await call(ada, 'get', '/users/me', {})).user_id as number
  await call(noam, 'post', `/users/me/muted_users/${writer}`, {})
  await write('Not told')
  await call(noam, 'delete', `/users/me/muted_users/${writer}`, {})
  await write('Told')
  await expect.poll(async () => (await shown(page)).at(-1)!.body).toBe('Told')
  expect(await shown(page)).toHaveLength(3)
})

test('two tabs tell once', async ({ page, context }) => {
  const other = await context.newPage()
  for (const one of [page, other]) {
    await pretend(one)
    await open(one, '/')
    await ready(one)
  }
  await write('Once')
  await expect.poll(async () => [...await shown(page), ...await shown(other)].length).toBe(1)
  await write('Twice')
  await expect.poll(async () => [...await shown(page), ...await shown(other)].filter((one) => one.body === 'Twice').length).toBe(1)
  expect([...await shown(page), ...await shown(other)]).toHaveLength(2)
})

test('asks once, and follows the settings', async ({ page }) => {
  await pretend(page, 'default')
  await open(page, '/')
  await checkPage(page)
  await page.getByRole('button', { name: 'Turn on' }).click()
  await expect(page.getByRole('button', { name: 'Not now' })).toBeHidden()
  await page.reload()
  await ready(page)
  await expect(page.getByRole('button', { name: 'Turn on' })).toHaveCount(0)

  await page.goto('/account')
  await page.getByRole('tab', { name: 'Notifications' }).click()
  await page.getByRole('button', { name: 'Turn on' }).click()
  await checkPage(page)
  await page.getByRole('button', { name: 'Send a test' }).click()
  await expect.poll(async () => (await shown(page)).length).toBe(1)
  const direct = page.getByRole('checkbox', { name: 'Direct messages and mentions Screen' })
  await expect(direct).toBeChecked()
  const saved = page.waitForResponse((answer) => answer.url().endsWith('/json/settings'))
  await page.getByRole('checkbox', { name: 'Show the text of direct messages' }).uncheck()
  await saved
  await write('A secret')
  await expect.poll(async () => (await shown(page)).at(-1)!.body).toBe('New direct message')
  await call(noam, 'patch', '/settings', { pm_content_in_desktop_notifications: 'true' })
})

test('watches for words', async ({ page }) => {
  await pretend(page)
  await open(page, '/account')
  await page.getByRole('tab', { name: 'Notifications' }).click()
  await page.getByLabel('Word or phrase').fill('Picnic')
  await page.getByLabel('Word or phrase').press('Enter')
  const list = page.getByRole('list', { name: 'Words to watch for' })
  await expect(list.getByText('Picnic')).toBeVisible()
  await expect(page.getByLabel('Word or phrase')).toHaveValue('')
  await checkPage(page)
  await say('Words', 'No picnics')
  const id = await say('Words', 'Who joins the picnic?')
  await expect.poll(async () => (await shown(page)).map((one) => one.body)).toEqual(['Who joins the picnic?'])
  await page.goto(`/channel/${channel}?topic=Words&near=${id}`)
  await expect(page.locator('mark')).toHaveText(['picnic'])
  await checkPage(page)
  await page.goto('/account')
  await page.getByRole('tab', { name: 'Notifications' }).click()
  await page.getByRole('button', { name: 'Remove Picnic' }).click()
  await expect(list).toHaveCount(0)
  await expect(page.getByLabel('Word or phrase')).toBeFocused()
})

test('a channel can tell about every message', async ({ page }) => {
  await pretend(page)
  await open(page, `/channels/${channel}`)
  const every = page.getByRole('checkbox', { name: 'Notify me about every message here' })
  await expect(every).not.toBeChecked()
  await every.click()
  await expect(every).toBeChecked()
  await expect(every).toBeEnabled()
  await checkPage(page)
  await say('Plan', 'For everyone')
  await expect.poll(async () => (await shown(page)).map((one) => one.body)).toEqual(['For everyone'])
})

/** The server of these tests has no email. The app believes that it has. */
async function withEmail(page: Page) {
  await page.route('**/whisperwell/1/session', async (route) => {
    const answer = await route.fetch()
    await route.fulfill({ response: answer, json: { ...await answer.json(), email: true } })
  })
}

test('chooses what comes by email', async ({ page }) => {
  await pretend(page)
  await open(page, '/account')
  await page.getByRole('tab', { name: 'Notifications' }).click()
  await expect(page.getByRole('checkbox', { name: /Screen$/ })).toHaveCount(3)
  await expect(page.getByRole('checkbox', { name: /Email$/ })).toHaveCount(0)
  await withEmail(page)
  await page.reload()
  await page.getByRole('tab', { name: 'Notifications' }).click()
  await expect(page.getByRole('checkbox', { name: 'Direct messages and mentions Email' })).toBeChecked()
  await page.getByRole('checkbox', { name: 'Direct messages and mentions Email' }).click()
  await page.getByLabel('Send emails about missed messages after').selectOption({ label: '1 hour' })
  await page.getByRole('checkbox', { name: 'Show the text of messages in emails' }).click()
  await expect.poll(async () => (await call(noam, 'post', '/register', { fetch_event_types: '["user_settings"]' })).user_settings)
    .toMatchObject({ enable_offline_email_notifications: false, email_notifications_batching_period_seconds: 3600, message_content_in_email_notifications: false })
  await checkPage(page)
  await page.goto(`/channels/${channel}`)
  const every = page.getByRole('checkbox', { name: 'Email me about every message here' })
  await expect(every).not.toBeChecked()
  await every.click()
  await expect(every).toBeEnabled()
  await page.reload()
  await expect(every).toBeChecked()
})

test('the link in an email asks before it stops them', async ({ page, context }) => {
  await context.clearCookies()
  const link = `/email/stop/${'0'.repeat(64)}`
  await open(page, link)
  await checkPage(page)
  await page.getByRole('button', { name: 'Stop these emails' }).click()
  await expect(page.getByRole('alert')).toContainText('This link doesn’t work any more.')
  await page.route(`**${link}`, (route) => route.request().method() === 'POST' ? route.fulfill({ status: 204 }) : route.fallback())
  await page.getByRole('button', { name: 'Stop these emails' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'You no longer get emails' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Stop these emails' })).toHaveCount(0)
})

for (const [locale, width] of [['he', 320], ['de', 390]] as const) {
  test(`the settings fit in ${locale}, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await pretend(page)
    await withEmail(page)
    await open(page, '/account', locale, 'dark')
    await page.getByRole('tab').nth(2).click()
    await expect(page.getByRole('table')).toBeVisible()
    await checkPage(page)
  })
}
