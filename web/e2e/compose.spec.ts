import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'
import { password } from './setup'

// Ada writes, and Noam is there too.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
let noamId: number
const id = unique()
const name = `Kitchen ${id}`
const person = `Noam ${id}`

test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  noam = await invite(ada, baseURL!, person, `noam-${id}@example.com`)
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
  await call(ada, 'post', '/user_groups/create', { name: `Cooks ${id}`, description: '', members: JSON.stringify([(await call(ada, 'get', '/users/me', {})).user_id]) })
  noamId = (await call(noam, 'get', '/users/me', {})).user_id as number
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})

const topic = (name: string) => `/channel/${channel}?topic=${encodeURIComponent(name)}`
const field = (page: Page) => page.getByRole('textbox', { name: /^Message to/ })
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
const stored = async (name_: string) => (await call(ada, 'get', '/messages', { anchor: 'newest', num_before: '50', num_after: '0', apply_markdown: 'false', narrow: JSON.stringify([['channel', name], ['topic', name_]]) })).messages as { content: string }[]

test('writes with keys, buttons and suggestions', async ({ page }) => {
  await open(page, topic('Lunch'))
  await field(page).click()
  await page.keyboard.type('Hello')
  await page.keyboard.press('Enter')
  await expect(page.locator('[data-message]').getByText('Hello', { exact: true })).toBeVisible()
  await expect(page.locator('[data-sending]')).toHaveCount(0)
  await expect(field(page)).toHaveValue('')
  await expect(field(page)).toBeFocused()

  await page.keyboard.type(`@${person.toLowerCase()}`)
  await expect(page.getByRole('option', { name: person })).toBeVisible()
  await checkPage(page)
  await page.keyboard.press('Enter')
  await expect(field(page)).toHaveValue(`@**${person}** `)
  await page.keyboard.type('@cooks')
  await expect(page.getByRole('option', { name: `Cooks ${id}` })).toBeVisible()
  await page.keyboard.press('Escape')
  for (let i = 0; i < 6; i++) await page.keyboard.press('Backspace')
  await page.keyboard.type(`see #${name.toLowerCase()}`)
  await page.getByRole('option', { name }).click()
  await page.keyboard.type(':tada')
  await expect(page.getByRole('option', { name: 'tada' })).toBeVisible()
  await page.keyboard.press('Tab')
  await expect(field(page)).toHaveValue(`@**${person}** see #**${name}** :tada: `)
  await page.keyboard.press('Shift+Enter')
  await page.keyboard.press('Control+b')
  await page.keyboard.type('bold')
  await button(page, 'Preview').click()
  await expect(page.getByRole('region', { name: 'Preview' }).locator('strong')).toHaveText('bold')
  await button(page, 'Preview').click()
  await page.keyboard.press('Control+z')
  await button(page, 'Send').click()
  await expect(page.locator('[data-message] .user-mention')).toHaveText(`@${person}`)
  await expect.poll(() => stored('Lunch').then((all) => all.length)).toBe(2)
})

test('keeps a draft, and gives back what the server refused', async ({ page }) => {
  await open(page, topic('Draft'))
  await field(page).fill('Not finished')
  await page.reload()
  await expect(field(page)).toHaveValue('Not finished')
  await page.route('**/json/messages', (route) => (route.request().method() === 'POST' ? route.fulfill({ status: 400, json: { result: 'error', msg: 'Not today.', code: 'BAD_REQUEST' } }) : route.continue()))
  await field(page).press('Enter')
  await expect(page.getByRole('alert')).toContainText('Not today.')
  await expect(field(page)).toHaveValue('Not finished')
  await page.unroute('**/json/messages')
  await field(page).press('Enter')
  await expect(page.locator('[data-message]').getByText('Not finished')).toBeVisible()
})

test('finds a message whose answer was lost, and never sends it twice', async ({ page }) => {
  await open(page, topic('Lost'))
  await expect(field(page)).toBeVisible()
  await page.route('**/json/messages', async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    await route.fetch()
    await route.abort()
  })
  await field(page).fill('Once')
  await field(page).press('Enter')
  await expect(page.locator('[data-message]').getByText('Once')).toBeVisible()
  await expect(page.locator('[data-sending]')).toHaveCount(0)
  expect((await stored('Lost')).map((m) => m.content)).toEqual(['Once'])
})

test('uploads a file, and quotes', async ({ page }) => {
  await call(noam, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'Files', content: 'Which `one`?' })
  await open(page, topic('Files'))
  await page.locator('[data-message]').hover()
  await button(page, 'Message options').click()
  await page.getByRole('menuitem', { name: 'Quote and reply' }).click()
  await expect(field(page)).toHaveValue(/^@_\*\*Noam .*\*\* \[wrote\]\(.*\):\n```quote\nWhich `one`\?\n```\n$/)
  await page.locator('input[type=file]').setInputFiles({ name: 'plan.txt', mimeType: 'text/plain', buffer: Buffer.from('a plan') })
  await expect(field(page)).toHaveValue(/\[plan\.txt\]\(\/user_uploads\/.*\) $/)
  await field(page).press('Enter')
  await expect(page.locator('[data-message]').last().getByRole('link', { name: 'plan.txt' })).toBeVisible()
  await expect(page.locator('[data-message]').last().locator('blockquote code')).toHaveText('one')
})

test('starts a conversation and a topic from the sidebar', async ({ page }) => {
  await open(page, '/')
  await page.getByRole('navigation').getByRole('button', { name: 'New message' }).click()
  const dialog = page.getByRole('dialog', { name: 'New message' })
  await checkPage(page)
  await dialog.getByRole('tab', { name: 'People' }).click()
  await dialog.getByRole('combobox', { name: 'Person' }).fill(person)
  await dialog.getByRole('option', { name: person }).click()
  await dialog.getByRole('button', { name: 'Write' }).click()
  await expect(page).toHaveURL(new RegExp(`/direct/${noamId}$`))
  await expect(field(page)).toBeFocused()
  await page.keyboard.type('Hi')
  await page.keyboard.press('Enter')
  await expect(page.locator('[data-message]').getByText('Hi')).toBeVisible()

  await page.goto(`/channel/${channel}`)
  const about = page.locator('[data-writing]').getByLabel('Topic', { exact: true })
  await field(page).fill('First here')
  await about.fill('New one')
  await about.press('Enter')
  await expect(field(page)).toBeFocused()
  await expect(field(page)).toHaveValue('First here')
  await field(page).press('Enter')
  await expect(page.getByRole('heading', { name: 'New one' })).toBeVisible()
  await page.getByRole('navigation').getByRole('link', { name: 'New one' }).click()
  await expect(page.locator('[data-message]').getByText('First here')).toBeVisible()
})

test('fits a phone from right to left, and says why someone can’t write', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  await open(page, topic('Lunch'), 'he', 'dark')
  await expect(page.locator('[data-writing]')).toBeVisible()
  await checkPage(page)
  await page.setViewportSize({ width: 360, height: 640 }) // the smallest with our name at the top
  await checkPage(page)
  await call(ada, 'delete', '/users/me/subscriptions', { subscriptions: JSON.stringify([name]) })
  await expect(page.locator('[data-writing]')).toHaveCount(0)
  await checkPage(page)
  await call(ada, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  await expect(page.locator('[data-writing]')).toBeVisible()
})

test('reacts, and sees others react', async ({ page }) => {
  const sent = (await call(noam, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'React', content: 'Cake?' })).id as number
  await open(page, topic('React'))
  const message = page.locator(`[data-message="${sent}"]`)
  await message.hover()
  await message.getByRole('button', { name: 'Add a reaction' }).click()
  await page.getByRole('dialog', { name: 'Emoji' }).getByRole('combobox').fill('birthday')
  await page.keyboard.press('Enter')
  const mine = message.getByRole('button', { name: /^birthday: Ada/ })
  await expect(mine).toHaveAttribute('aria-pressed', 'true')
  await call(noam, 'post', `/messages/${sent}/reactions`, { emoji_name: 'birthday' })
  await expect(message.getByRole('button', { name: new RegExp(`^birthday: Ada.* and ${person}$`) })).toBeVisible()
  await checkPage(page)
  await message.getByRole('button', { name: /^birthday/ }).click()
  await expect(message.getByRole('button', { name: `birthday: ${person}` })).toHaveAttribute('aria-pressed', 'false')
  // Leaving closes the picker, as its message is gone.
  await page.locator('nav').getByRole('link', { name: 'Inbox' }).first().click()
  await page.goBack()
  await message.hover()
  await message.getByRole('button', { name: 'Add a reaction' }).click()
  await expect(page.getByRole('dialog', { name: 'Emoji' })).toBeVisible()
  await page.goBack()
  await expect(page.getByRole('dialog', { name: 'Emoji' })).toHaveCount(0)
})

test('sends nothing for someone else who signed in meanwhile', async ({ browser, baseURL }) => {
  const mei = await invite(ada, baseURL!, `Mei ${id}`, `mei-${id}@example.com`)
  await call(mei, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  const context = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const page = await context.newPage()
  // This tab hears nothing of it by itself.
  await page.route(/\/events\?/, () => {})
  await open(page, topic('Shared'))
  await field(page).fill('From Noam')
  expect((await context.request.post('/whisperwell/1/session', { data: { email: `mei-${id}@example.com`, password } })).ok()).toBe(true)
  const refused = page.waitForResponse((r) => r.url().endsWith('/json/messages') && r.request().method() === 'POST')
  await field(page).press('Enter')
  expect((await refused).status()).toBe(401)
  expect(await stored('Shared')).toEqual([])
  // Signing out there leaves the new person signed in, and shows their page.
  await page.getByRole('button', { name: /^Your account/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect.poll(() => page.evaluate(async () => (await (await fetch('/whisperwell/1/session')).json() as { user?: { displayName: string } }).user?.displayName).catch(() => '')).toBe(`Mei ${id}`)
  await expect(field(page)).toHaveValue('')
  await context.close()

  // One that hears of it loads itself again, with nothing of the person before.
  const other = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const tab = await other.newPage()
  await open(tab, topic('Shared'))
  await field(tab).fill('Noam’s draft')
  await tab.evaluate(() => Object.assign(window, { before: true }))
  await tab.waitForTimeout(500)
  await other.request.post('/whisperwell/1/session', { data: { email: `mei-${id}@example.com`, password } })
  await call(ada, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'Shared', content: 'News' })
  await expect.poll(() => tab.evaluate(() => 'before' in window).catch(() => true)).toBe(false)
  await expect(field(tab)).toHaveValue('')
  await other.close()
  await mei.dispose()
})
