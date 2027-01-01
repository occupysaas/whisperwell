import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Ada uses no mouse. Kim writes to her.
let ada: APIRequestContext
let kim: APIRequestContext
let channel: number
let ids: number[]
const name = `Keys ${unique()}`

test.describe.configure({ mode: 'serial' })
test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  kim = await invite(ada, baseURL!, 'Kim Lee', `kim-${unique()}@example.com`)
  for (const who of [ada, kim]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
})
test.afterAll(async () => {
  await ada.dispose()
  await kim.dispose()
})
const send = async (who: APIRequestContext, content: string, topic = 'Plan') => (await call(who, 'post', '/messages', { type: 'channel', to: String(channel), topic, content })).id as number
const row = (page: Page, id: number) => page.locator(`[data-message="${id}"]`)
const writing = (page: Page) => page.getByRole('textbox', { name: /^Message to/ })
const plan = () => `/channel/${channel}?topic=Plan`

test('reads and answers', async ({ page }) => {
  ids = [await send(kim, 'First'), await send(kim, 'Long. ' + 'word '.repeat(1800)), await send(kim, 'Third'), await send(ada, 'Mine')]
  await call(ada, 'post', '/mark_all_as_read', {})
  await open(page, plan())
  await expect(row(page, ids[3]!)).toBeVisible()
  await page.keyboard.press('j')
  await expect(row(page, ids[3]!)).toBeFocused()
  await page.keyboard.press('k')
  await expect(row(page, ids[2]!)).toBeFocused()
  await expect(row(page, ids[2]!)).toHaveAccessibleDescription('Third')
  await page.keyboard.press('ArrowUp')
  const long = row(page, ids[1]!)
  await expect(long).toBeFocused()
  // It scrolls through a long message before it goes on.
  await page.keyboard.press('j')
  await expect(long).toBeFocused()
  for (let i = 0; i < 20 && await long.evaluate((e) => e === document.activeElement); i++) await page.keyboard.press('j')
  await expect(row(page, ids[2]!)).toBeFocused()

  await page.keyboard.press('+')
  await expect(row(page, ids[2]!).getByRole('button', { name: /👍|\+1|thumbs/i })).toBeVisible()
  await page.keyboard.press(':')
  await expect(page.getByRole('dialog')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(row(page, ids[2]!)).toBeFocused()
  await page.keyboard.press('i')
  await expect(page.getByRole('menuitem').first()).toBeFocused()
  await page.keyboard.press('Escape')

  await page.keyboard.press('r')
  await expect(writing(page)).toBeFocused()
  await page.keyboard.type('jk? A draft')
  await expect(writing(page)).toHaveValue('jk? A draft')
  await page.keyboard.press('Escape')
  await expect(row(page, ids[2]!)).toBeFocused()
  await page.keyboard.press('>')
  await expect(writing(page)).toHaveValue(/quote\nThird/)
  await expect(writing(page)).toBeFocused()
  await writing(page).fill('')
  await page.keyboard.press('Escape')
  await page.keyboard.press('End')
  await expect(row(page, ids[3]!)).toBeFocused()
  await page.keyboard.press('e')
  await expect(page.getByRole('textbox', { name: 'Edit message' })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(row(page, ids[3]!)).toBeFocused()
})

test('gets around', async ({ page }) => {
  const other = await send(kim, 'Elsewhere', 'Food')
  await open(page, plan())
  await expect(row(page, ids[3]!)).toBeVisible()
  await page.keyboard.press('n')
  await expect(page.getByRole('heading', { name: 'Food', level: 1 })).toBeFocused()
  await expect(row(page, other)).toBeVisible()
  await page.keyboard.press('j')
  await page.keyboard.press('s')
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(row(page, ids[3]!)).toBeAttached()
  // It goes on at the message that it came from.
  await page.keyboard.press('j')
  await expect(row(page, other)).toBeFocused()
  await page.keyboard.press('r')
  await expect(writing(page)).toBeFocused()
  await expect(page.locator('form[data-writing]').getByRole('combobox', { name: 'Topic', exact: true })).toHaveValue('Food')
  await page.keyboard.press('Escape')
  await page.keyboard.press('s')
  await expect(page.getByRole('heading', { name: 'Food', level: 1 })).toBeVisible()
  await page.keyboard.press('Shift+M')
  await expect(page.locator('[aria-live=polite].sr-only').first()).toHaveText('This topic is muted now.')
  await page.keyboard.press('Shift+M')
  await expect(page.locator('[aria-live=polite].sr-only').first()).toHaveText('This topic isn’t muted any more.')
  await page.keyboard.press('Shift+I')
  await expect(page.getByRole('heading', { name: 'Inbox', level: 1 })).toBeFocused()
  await page.keyboard.press('c')
  await expect(page.getByRole('dialog', { name: 'New message' })).toBeVisible()
  await page.keyboard.press('Escape')
  await page.keyboard.press('/')
  await expect(page.getByRole('heading', { name: 'Search', level: 1 })).toBeVisible()
})

test('mutes and unmutes also when events are late', async ({ page }) => {
  await send(kim, 'Quiet', 'Late')
  await page.route(/\/events\?/, async (route) => {
    const answer = await route.fetch().catch(() => undefined)
    await new Promise((done) => setTimeout(done, 3000))
    await (answer ? route.fulfill({ response: answer }) : route.abort()).catch(() => {}) // the page may be gone
  })
  // The state comes late too. A key before it does nothing.
  let release = () => {}
  const held = new Promise<void>((done) => (release = done))
  await page.route('**/json/register', async (route) => {
    const answer = await route.fetch()
    await held
    await route.fulfill({ response: answer })
  })
  let asked = 0
  page.on('request', (r) => { if (r.url().endsWith('/user_topics')) asked++ })
  await open(page, `/channel/${channel}?topic=Late`)
  await page.keyboard.press('Shift+M')
  await expect(page.getByRole('heading', { level: 1 })).toContainText('Late')
  await expect(page.getByRole('button', { name: 'Follow or mute' })).toHaveCount(0)
  release()
  await expect(page.getByRole('button', { name: 'Follow or mute' })).toBeVisible()
  await expect(page.getByText('Quiet', { exact: true })).toBeVisible()
  expect(asked).toBe(0)
  const said = page.locator('[aria-live=polite].sr-only').first()
  await page.keyboard.press('Shift+M')
  await expect(said).toHaveText('This topic is muted now.')
  await page.keyboard.press('Shift+M')
  await expect(said).toHaveText('This topic isn’t muted any more.', { timeout: 2000 })
  await page.unrouteAll({ behavior: 'ignoreErrors' })
})

test('keeps its place', async ({ page }) => {
  await call(ada, 'post', '/mark_all_as_read', {})
  const many: number[] = []
  for (let i = 0; i < 12; i++) many.push(await send(ada, `Row ${i}. ${'word '.repeat(120)}`, 'Place'))
  await open(page, `/channel/${channel}?topic=Place&near=${many[5]}`)
  await expect(row(page, many[5]!)).toBeInViewport()
  await page.keyboard.press('j')
  await expect(row(page, many[5]!)).toBeFocused()
  await page.keyboard.press('s')
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(row(page, many[5]!)).toBeInViewport()
  await page.keyboard.press('j')
  await expect(row(page, many[5]!)).toBeFocused()
  // Someone else's program deletes it.
  await call(ada, 'delete', `/messages/${many[5]}`, {})
  await expect(row(page, many[6]!)).toBeFocused()

  // The end of a topic, without having read what is between.
  const unread: number[] = []
  for (let i = 0; i < 12; i++) unread.push(await send(kim, `New ${i}. ${'word '.repeat(150)}`, 'Jump'))
  await page.keyboard.press('n')
  await expect(page.getByRole('heading', { name: 'Jump', level: 1 })).toBeVisible()
  await expect(row(page, unread[0]!)).toBeInViewport()
  await page.keyboard.press('End')
  await expect(row(page, unread[11]!)).toBeFocused()
  const flags = async () => (await call(ada, 'get', '/messages', { anchor: 'newest', num_before: '100', num_after: '0', narrow: JSON.stringify([['channel', name], ['topic', 'Jump'], ['is', 'unread']]) })).messages as { id: number }[]
  await expect.poll(async () => (await flags()).some((m) => m.id === unread[11])).toBe(false)
  expect((await flags()).map((m) => m.id)).toContain(unread[6])
})

test('announces what others write', async ({ page }) => {
  await open(page, plan())
  await expect(row(page, ids[3]!)).toBeVisible()
  const said = page.locator('[aria-live=polite].sr-only').first()
  await page.bringToFront()
  await send(ada, 'My own')
  await send(kim, 'Hello **Ada**')
  await expect(said).toHaveText('Kim Lee: Hello Ada')
  await send(kim, 'One')
  await send(kim, 'Two')
  await expect(page.getByText('Two', { exact: true })).toBeVisible()
  await expect(said).toHaveText('Kim Lee: Hello Ada')
  await expect(said).toHaveText('New messages: 2', { timeout: 15_000 })
})

test('says which topic, in a whole channel', async ({ page }) => {
  await open(page, `/channel/${channel}`)
  await expect(page.locator('[data-message]').first()).toBeAttached()
  await page.bringToFront()
  await send(kim, 'Over there', 'Food')
  await expect(page.locator('[aria-live=polite].sr-only').first()).toHaveText('Kim Lee, Food: Over there')
})

test('lists the keys, and turns them off', async ({ page }) => {
  for (const [theme, width] of [['light', 1280], ['dark', 320]] as const) {
    await page.setViewportSize({ width, height: 700 })
    await open(page, '/', 'en', theme)
    await page.keyboard.press('?')
    await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeVisible()
    await checkPage(page)
    await page.keyboard.press('Escape')
  }
  await page.setViewportSize({ width: 1280, height: 700 })
  await page.getByRole('button', { name: 'Your account' }).click()
  await page.getByRole('menuitem', { name: 'Keyboard shortcuts' }).click()
  await page.getByRole('checkbox', { name: 'Shortcuts with a single key' }).uncheck()
  await page.keyboard.press('Escape')
  await page.keyboard.press('?')
  await page.keyboard.press('/')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page).toHaveURL(/\/$/)
  await page.reload()
  await page.getByRole('heading', { name: 'Inbox', level: 1 }).waitFor()
  await page.keyboard.press('?')
  await page.keyboard.press('Control+k')
  await expect(page.getByRole('dialog', { name: 'Go to a conversation' })).toBeVisible()
})
