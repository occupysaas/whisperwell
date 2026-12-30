import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { checkPage, invite, open, unique } from './helpers'

// Ada reads what Noam wrote: 1,200 messages of different heights in one topic, of
// which the first 800 are read.
const total = 1200
const readBefore = 800
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
let ids: number[]
const name = `Lobby ${unique()}`

async function call(who: APIRequestContext, method: 'get' | 'post', path: string, values: Record<string, string>) {
  const answer = await (await who[method](`/json${path}`, method === 'get' ? { params: values } : { form: values })).json() as Record<string, unknown>
  expect(answer, path).toMatchObject({ result: 'success' })
  return answer
}
const send = async (content: string, topic = 'Plan') => (await call(noam, 'post', '/messages', { type: 'channel', to: String(channel), topic, content })).id as number
const text = (i: number) => `Message ${i}.${' Some more words to make it longer.'.repeat((i * 7) % 23)}`
const unread = async (topic = 'Plan') => (await call(ada, 'get', '/messages', {
  anchor: 'newest', num_before: '5000', num_after: '0', narrow: JSON.stringify([['channel', name], ['topic', topic], ['is', 'unread']]),
})).messages as { id: number }[]

test.describe.configure({ mode: 'serial' })
test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  noam = await invite(ada, baseURL!, 'Noam Levy', `noam-${unique()}@example.com`)
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
  ids = []
  for (let i = 0; i < total; i += 20) ids.push(...(await Promise.all(Array.from({ length: 20 }, (_, k) => send(text(i + k))))))
  ids.sort((a, b) => a - b)
  await call(ada, 'post', '/messages/flags/narrow', { anchor: String(ids[readBefore - 1]), num_before: '5000', num_after: '0', narrow: JSON.stringify([['channel', name]]), op: 'add', flag: 'read' })
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})

const readAll = () => call(ada, 'post', '/mark_all_as_read', {})
const plan = () => `/channel/${channel}?topic=Plan`
const box = (page: Page) => page.getByRole('region', { name: 'Plan' })
const row = (page: Page, id: number) => page.locator(`[data-message="${id}"]`)
const shown = (page: Page) => page.locator('[data-message]').evaluateAll((all) => all.map((e) => Number((e as HTMLElement).dataset.message)))
/** Opens a view and waits until its messages are there. */
async function read(page: Page, path: string, locale?: string, theme?: string) {
  await open(page, path, locale, theme)
  await expect(page.locator('[data-message]').first()).toBeVisible()
}
/** The first message whose top is on the screen, and where it is. */
const place = (page: Page) => box(page).evaluate((b) => {
  const top = b.getBoundingClientRect().top
  const e = [...b.querySelectorAll<HTMLElement>('[data-message]')].find((m) => m.getBoundingClientRect().top >= top)!
  return { id: Number(e.dataset.message), y: e.getBoundingClientRect().top }
})
const yOf = (page: Page, id: number) => row(page, id).evaluate((e) => e.getBoundingClientRect().top)
const atEnd = (page: Page) => expect.poll(() => box(page).evaluate((b) => b.scrollHeight - b.scrollTop - b.clientHeight)).toBeLessThan(2)

test('opens at the first unread message, and reads only what was on the screen', async ({ page }) => {
  await read(page, plan())
  const first = row(page, ids[readBefore]!)
  await expect(first).toBeInViewport()
  await expect(row(page, ids[readBefore - 1]!)).toBeInViewport()
  await expect(page.getByText('New messages', { exact: true })).toBeInViewport()
  await expect.poll(async () => (await unread()).length).toBeLessThan(total - readBefore)
  const left = new Set((await unread()).map((m) => m.id))
  const bottom = await box(page).evaluate((b) => b.getBoundingClientRect().bottom)
  for (const id of ids.slice(readBefore, readBefore + 40)) {
    const end = await row(page, id).evaluate((e) => e.getBoundingClientRect().bottom)
    expect(left.has(id), `message ${id}, whose end is at ${end} of ${bottom}`).toBe(end > bottom + 1)
  }
})

test('nothing moves when older messages load, new ones arrive or the window changes', async ({ page }) => {
  await read(page, `${plan()}&near=${ids[600]}`)
  await expect(row(page, ids[600]!)).toBeInViewport()
  for (let i = 0; i < 4; i++) {
    const before = (await shown(page))[0]!
    // Both are read in one step, before the answer can come.
    const at = await box(page).evaluate((b) => {
      b.scrollTop = 150
      const top = b.getBoundingClientRect().top
      const e = [...b.querySelectorAll<HTMLElement>('[data-message]')].find((m, i) => i > 0 && m.getBoundingClientRect().top >= top)!
      return { id: Number(e.dataset.message), y: e.getBoundingClientRect().top }
    })
    await expect.poll(async () => (await shown(page))[0]).toBeLessThan(before)
    expect(Math.abs(await yOf(page, at.id) - at.y)).toBeLessThanOrEqual(1)
  }
  await box(page).evaluate((b) => b.scrollBy(0, 5000))
  await page.waitForTimeout(300)
  const at = await place(page)
  const size = page.viewportSize()!
  await page.setViewportSize({ width: size.width - 300, height: size.height })
  await expect.poll(async () => Math.abs(await yOf(page, at.id) - at.y)).toBeLessThanOrEqual(1)
  await page.setViewportSize(size)
  await expect.poll(async () => Math.abs(await yOf(page, at.id) - at.y)).toBeLessThanOrEqual(1)
})

test('goes through all messages, up and down, without gaps', async ({ page }) => {
  await read(page, `${plan()}&near=${ids.at(-1)}`)
  const seen = new Set<number>()
  for (const down of [false, true]) {
    for (let i = 0; i < 400; i++) {
      const now = await shown(page)
      expect(now.length).toBeLessThanOrEqual(400)
      const start = ids.indexOf(now[0]!)
      expect(now).toEqual(ids.slice(start, start + now.length))
      now.forEach((id) => seen.add(id))
      if (now.includes(down ? ids.at(-1)! : ids[0]!)) break
      await box(page).evaluate((b, by) => b.scrollBy(0, by), down ? 2500 : -2500)
      await page.waitForTimeout(15)
    }
    await expect(row(page, down ? ids.at(-1)! : ids[0]!)).toBeAttached()
  }
  expect(seen.size).toBe(total)
  await page.getByRole('button', { name: 'Go to the newest message' }).click()
  await atEnd(page)
})

test('follows new messages at the end, and keeps the place elsewhere', async ({ page }) => {
  await readAll()
  await read(page, plan())
  await atEnd(page)
  const one = await send('One more')
  await expect(row(page, one)).toBeInViewport()
  await atEnd(page)
  await expect.poll(() => unread()).toEqual([])

  await box(page).evaluate((b) => b.scrollBy(0, -900))
  await expect(page.getByRole('button', { name: 'Go to the newest message' })).toBeVisible()
  const at = await place(page)
  const two = await send('And another')
  await expect(page.getByRole('button', { name: 'New messages below: 1' })).toBeVisible()
  expect(Math.abs(await yOf(page, at.id) - at.y)).toBeLessThanOrEqual(1)
  expect((await unread()).map((m) => m.id)).toEqual([two])
  await page.getByRole('button', { name: 'New messages below: 1' }).click()
  await expect(row(page, two)).toBeInViewport()
  await expect.poll(() => unread()).toEqual([])
})

test('catches up after a break', async ({ page, context }) => {
  await readAll()
  await read(page, plan())
  await atEnd(page)
  await context.setOffline(true)
  const missed = await send('While away')
  await expect(page.getByText('No connection. Trying again…')).toBeVisible({ timeout: 15_000 })
  await context.setOffline(false)
  await expect(row(page, missed)).toBeInViewport()
  await expect(page.getByText('No connection. Trying again…')).toBeHidden()
})

test('says that the connection is back, also when nothing happened', async ({ page, context }) => {
  await readAll()
  await read(page, plan())
  await context.setOffline(true)
  await expect(page.getByText('No connection. Trying again…')).toBeVisible({ timeout: 15_000 })
  await context.setOffline(false)
  await expect(page.getByText('No connection. Trying again…')).toBeHidden()
})

test('starts again when its event queue is gone', async ({ page }) => {
  await readAll()
  let queue = ''
  let missed = 0
  await page.route('**/json/register', async (route) => {
    // The second time, something is sent before the new queue begins.
    if (queue) missed = await send('Between two queues')
    const response = await route.fetch()
    queue = (await response.json() as { queue_id: string }).queue_id
    await route.fulfill({ response })
  })
  await read(page, plan())
  await atEnd(page)
  expect((await page.request.delete('/json/events', { form: { queue_id: queue } })).ok()).toBe(true)
  await expect.poll(() => missed).toBeGreaterThan(0)
  await expect(row(page, missed)).toBeInViewport()
  const later = await send('And live again')
  await expect(row(page, later)).toBeInViewport()
})

test('reads the first message of an empty topic', async ({ page }) => {
  await open(page, `/channel/${channel}?topic=Fresh`)
  await expect(page.getByText('No messages here yet')).toBeVisible()
  const first = await send('Hello', 'Fresh')
  await expect(row(page, first)).toBeInViewport()
  await expect.poll(() => unread('Fresh')).toEqual([])
})

test('a channel shows its topics, and opens from the side and by old links', async ({ page }) => {
  await readAll()
  const other = await send('Something else', 'Lunch / dinner?')
  await open(page, '/')
  await page.getByRole('navigation').getByRole('link', { name }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(row(page, other)).toBeInViewport()
  await page.getByRole('heading', { name: 'Lunch / dinner?' }).getByRole('link').click()
  await expect(page.getByRole('heading', { level: 1, name: 'Lunch / dinner?' })).toBeFocused()
  expect(await shown(page)).toEqual([other])

  // A link to a message in its topic doesn't keep what the channel had.
  await page.goBack()
  await expect(row(page, ids.at(-1)!)).toBeAttached()
  await row(page, other).getByRole('link').click()
  await expect(page.getByRole('heading', { level: 1, name: 'Lunch / dinner?' })).toBeVisible()
  await expect.poll(() => shown(page)).toEqual([other])

  await page.goto(`/#narrow/channel/${channel}-x/topic/Plan/near/${ids[300]}`)
  await expect(row(page, ids[300]!)).toBeInViewport()
  await page.goto('/channel/999999')
  await expect(page.getByText('This conversation doesn’t exist, or you can’t open it')).toBeVisible()
})

for (const [locale, theme, width] of [['en', 'light', 1280], ['he', 'dark', 1280], ['de', 'light', 390]] as const) {
  test(`fits and is accessible in ${locale}, ${theme}, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    for (const path of [plan(), `/channel/${channel}`]) {
      await read(page, path, locale, theme)
      await checkPage(page)
    }
  })
}
