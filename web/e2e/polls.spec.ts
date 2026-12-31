import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Ada makes a poll. Noam votes with another program.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
const name = `Polls ${unique()}`
test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  noam = await invite(ada, baseURL!, 'Noam Levy', `noam-${unique()}@example.com`)
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})
const change = (who: APIRequestContext, id: string, data: unknown) => call(who, 'post', '/submessage', { message_id: id, msg_type: 'widget', content: JSON.stringify(data) })
const writing = (page: Page) => page.getByRole('textbox', { name: /^Message to/ })

test('people make a poll, vote and add options', async ({ page }) => {
  await open(page, `/channel/${channel}?topic=Food`)
  await writing(page).fill('Half a thought')
  await page.getByRole('button', { name: 'New poll' }).click()
  const dialog = page.getByRole('dialog', { name: 'New poll' })
  await expect(dialog.getByLabel('Question')).toBeFocused()
  await dialog.getByRole('button', { name: 'Send' }).click()
  await expect(dialog.getByText('Enter a question.')).toBeVisible()
  await dialog.getByLabel('Question').fill('Lunch?')
  await dialog.getByLabel('Options').fill('Soup\n\nRice <b>')
  await checkPage(page)
  // A refused poll stays in its dialog, and what was being written stays out of it.
  await page.route('**/messages', (route) => (route.request().method() === 'POST' ? route.fulfill({ status: 400, json: { result: 'error', code: 'BAD_REQUEST', msg: 'Not now' } }) : route.fallback()))
  await dialog.getByRole('button', { name: 'Send' }).click()
  await expect(dialog.getByText('Not now')).toBeVisible()
  await expect(writing(page)).toHaveValue('Half a thought')
  await page.unroute('**/messages')
  await dialog.getByRole('button', { name: 'Send' }).click()
  await expect(dialog).toBeHidden()
  await expect(writing(page)).toHaveValue('Half a thought')

  const poll = page.locator('[data-message]').last()
  await expect(poll.getByText('Lunch?', { exact: true })).toBeVisible()
  await poll.getByRole('button', { name: 'Soup 0' }).click()
  const soup = poll.getByRole('button', { name: /^Soup / })
  await expect(soup).toHaveAttribute('aria-pressed', 'true')
  const id = (await poll.getAttribute('data-message'))!
  await change(noam, id, { type: 'vote', key: 'canned,0', vote: 1 })
  await expect(soup).toHaveAccessibleName(/^Soup .+ and Noam Levy 2$/)
  await change(noam, id, { type: 'new_option', idx: 1, option: 'Bread' })
  await expect(poll.getByRole('button', { name: 'Bread 0' })).toBeVisible()
  await soup.click()
  await expect(soup).toHaveAccessibleName('Soup Noam Levy 1')

  await poll.getByRole('button', { name: 'Add an option' }).click()
  const option = page.getByRole('dialog', { name: 'Add an option' })
  await option.getByLabel('Option').fill('Bread')
  await option.getByRole('button', { name: 'Save' }).click()
  await expect(option.getByText('already has this option')).toBeVisible()
  await option.getByLabel('Option').fill('Cake')
  await option.getByLabel('Option').press('Enter')
  await poll.getByRole('button', { name: 'Cake 0' }).click()
  await poll.getByRole('button', { name: 'Change the question' }).click()
  await page.getByRole('dialog', { name: 'Change the question' }).getByLabel('Question').fill('Lunch today?')
  await page.keyboard.press('Enter')
  await expect(poll.getByText('Lunch today?')).toBeVisible()
  await checkPage(page)

  // It is the same after coming back, and can't be edited as text.
  await page.reload()
  await expect(poll.getByRole('button')).toContainText([/Soup.*Noam Levy.*1/s, /Rice <b>.*0/s, /Bread.*0/s, /Cake.*1/s])
  await poll.hover()
  await poll.getByRole('button', { name: 'Message options' }).click()
  await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: 'Edit' })).toHaveCount(0)
})

test('someone else’s poll', async ({ page }) => {
  const { id } = await call(noam, 'post', '/messages', { type: 'channel', to: String(channel), topic: 'Trip', content: '/poll\nPark\nLake' })
  await open(page, `/channel/${channel}?topic=Trip`, undefined, 'dark')
  const poll = page.locator(`[data-message="${String(id)}"]`)
  await expect(poll.getByText('Poll', { exact: true })).toBeVisible()
  await expect(poll.getByRole('button', { name: 'Change the question' })).toHaveCount(0)
  await poll.getByRole('button', { name: 'Park 0' }).click()
  await expect(poll.getByRole('button', { name: /^Park .+ 1$/ })).toHaveAttribute('aria-pressed', 'true')
  await checkPage(page)
  // Votes that don't get through are not shown.
  await page.route('**/submessage', (route) => route.abort())
  await poll.getByRole('button', { name: 'Lake 0' }).click()
  await expect(poll.getByRole('alert')).toBeVisible()
  await expect(poll.getByRole('button', { name: 'Lake 0' })).toHaveAttribute('aria-pressed', 'false')
})

test('someone who reads along without being in the channel votes too', async ({ page }) => {
  const other = `Open ${unique()}`
  await call(noam, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name: other }]) })
  const { stream_id: to } = await call(noam, 'get', '/get_stream_id', { stream: other })
  const { id } = await call(noam, 'post', '/messages', { type: 'channel', to: String(to), topic: 'Trip', content: '/poll Where?\nPark\nLake' })
  await open(page, `/channel/${String(to)}?topic=Trip`)
  const poll = page.locator(`[data-message="${String(id)}"]`)
  await poll.getByRole('button', { name: 'Park 0' }).click()
  await expect(poll.getByRole('button', { name: /^Park .+ 1$/ })).toHaveAttribute('aria-pressed', 'true')
  // The first answer comes after the second one.
  let held: (() => void) | undefined
  await page.route(`**/messages/${String(id)}*`, async (route) => {
    if (held) return route.continue()
    const answer = await route.fetch()
    await new Promise<void>((go) => (held = go))
    await route.fulfill({ response: answer })
  })
  await poll.getByRole('button', { name: /^Park/ }).click()
  await expect.poll(() => !!held).toBe(true)
  await poll.getByRole('button', { name: 'Lake 0' }).click()
  await expect(poll.getByRole('button', { name: /^Lake .+ 1$/ })).toHaveAttribute('aria-pressed', 'true')
  const late = page.waitForResponse((r) => r.url().includes(`/messages/${String(id)}`))
  held!()
  await (await late).finished()
  await expect(poll.getByRole('button', { name: /^Lake .+ 1$/ })).toHaveAttribute('aria-pressed', 'true')
  await expect(poll.getByRole('button', { name: 'Park 0' })).toBeVisible()
  await page.unroute(`**/messages/${String(id)}*`)
  await poll.hover()
  await poll.getByRole('button', { name: 'Add a reaction' }).click()
  await page.getByRole('dialog', { name: 'Emoji' }).getByRole('combobox').fill('birthday')
  await page.keyboard.press('Enter')
  await expect(poll.getByRole('button', { name: /^birthday: Ada/ })).toHaveAttribute('aria-pressed', 'true')
})
