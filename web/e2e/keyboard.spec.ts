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
  await page.keyboard.press('j')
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
