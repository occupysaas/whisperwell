import { expect, request, test, type APIRequestContext, type Page } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

// Ada, an administrator, moves messages. Noam is a member.
let ada: APIRequestContext
let noam: APIRequestContext
let channel: number
const id = unique()
const name = `Moving ${id}`

test.beforeAll(async ({ baseURL }) => {
  ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  noam = await invite(ada, baseURL!, `Noam ${id}`, `noam-${id}@example.com`)
  for (const who of [ada, noam]) await call(who, 'post', '/users/me/subscriptions', { subscriptions: JSON.stringify([{ name }]) })
  channel = (await call(ada, 'get', '/get_stream_id', { stream: name })).stream_id as number
})
test.afterAll(async () => {
  await ada.dispose()
  await noam.dispose()
})

const say = async (who: APIRequestContext, topic: string, content: string) => (await call(who, 'post', '/messages', { type: 'channel', to: String(channel), topic, content })).id as number
const topic = (name: string) => `/channel/${channel}?topic=${encodeURIComponent(name)}`
const row = (page: Page, id: number) => page.locator(`[data-message="${id}"]`)
async function choose(page: Page, id: number, action: string) {
  await row(page, id).hover()
  await row(page, id).getByRole('button', { name: 'Message options' }).click()
  await page.getByRole('menuitem', { name: action, exact: true }).click()
}

async function moveTo(page: Page, name: string) {
  const dialog = page.getByRole('dialog')
  const move = dialog.getByRole('button', { name: 'Move', exact: true })
  await expect(move).toBeDisabled()
  await dialog.getByLabel('Topic', { exact: true }).fill(name)
  await checkPage(page)
  await move.click()
  await expect(dialog).toBeHidden()
}

test('moves just one message and keeps its text', async ({ page, context }) => {
  const first = await say(ada, 'Lunch', 'Soup')
  const second = await say(noam, 'Lunch', 'Bread')
  const later = await say(ada, 'Menu', 'Dessert')
  const destination = await context.newPage()
  await open(destination, topic('Menu'))
  await expect(row(destination, later)).toBeVisible()
  await open(page, topic('Lunch'))
  await choose(page, first, 'Move')
  await moveTo(page, 'Menu')
  await expect(row(page, first)).toHaveCount(0)
  await expect(row(page, second)).toContainText('Bread')
  await expect(row(destination, first)).toContainText('Soup')
  await expect(row(destination, first).getByText('Moved')).toBeVisible()
  await expect(destination.locator('[data-message]').first()).toHaveAttribute('data-message', String(first))
})

test('the dialog closes when someone else moves its message first', async ({ page }) => {
  const sent = await say(noam, 'Early', 'Which one?')
  await say(ada, 'Early', 'Stays')
  await open(page, topic('Early'))
  await choose(page, sent, 'Move')
  await expect(page.getByRole('dialog')).toBeVisible()
  await call(noam, 'patch', `/messages/${sent}`, { topic: 'Late' })
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(row(page, sent)).toHaveCount(0)
})

test('the other reader follows a whole topic with their draft', async ({ page, browser, baseURL }) => {
  const sent = await say(ada, 'Planning', 'Saturday')
  const other = await browser.newPage({ baseURL, storageState: await noam.storageState() })
  try {
    await open(other, topic('planning'))
    await expect(row(other, sent)).toBeVisible()
    const draft = other.getByRole('textbox', { name: /^Message to/ })
    await draft.fill('How about Sunday?')
    await open(page, topic('Planning'))
    await page.getByRole('button', { name: 'Topic options', exact: true }).click()
    await page.getByRole('menuitem', { name: 'Move topic' }).click()
    await moveTo(page, 'Weekend')
    for (const reader of [page, other]) {
      await expect(reader).toHaveURL(/topic=Weekend/)
      await expect(row(reader, sent)).toContainText('Saturday')
    }
    await expect(draft).toHaveValue('How about Sunday?')
  } finally {
    await other.close()
  }
})

test('resolves and reopens without marking the message moved', async ({ page }) => {
  const sent = await say(ada, 'Question', 'Ready?')
  await open(page, topic('Question'))
  await page.getByRole('button', { name: 'Mark as resolved' }).click()
  await expect(page.locator('h1')).toHaveText('✔ Question')
  await expect(row(page, sent)).toHaveText(/Ready\?/)
  await expect(row(page, sent)).not.toContainText(/Moved|Edited/)
  await page.getByRole('button', { name: 'Mark as unresolved' }).click()
  await expect(page.locator('h1')).toHaveText('Question')
  await expect(row(page, sent)).toContainText('Ready?')
})

test('a member without permission gets neither action', async ({ browser, baseURL }) => {
  const sent = await say(ada, 'Restricted', 'Stay here')
  const page = await browser.newPage({ baseURL, storageState: await noam.storageState() })
  try {
    // Keep the shared organization's permissions intact for the other tests.
    await page.route('**/json/register*', async (route) => {
      const response = await route.fetch()
      const state = await response.json()
      const nobody = { direct_members: [], direct_subgroups: [] }
      state.realm_can_move_messages_between_topics_group = nobody
      state.realm_can_move_messages_between_channels_group = nobody
      state.realm_can_resolve_topics_group = nobody
      await route.fulfill({ response, json: state })
    })
    await open(page, topic('Restricted'))
    await row(page, sent).hover()
    await row(page, sent).getByRole('button', { name: 'Message options' }).click()
    await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: 'Move' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: /Topic options|Mark as resolved/ })).toHaveCount(0)
  } finally {
    await page.close()
  }
})

test('an administrator deletes a topic', async ({ page }) => {
  const gone = [await say(noam, 'Doomed', 'first'), await say(ada, 'Doomed', 'second')]
  const stays = await say(noam, 'Kept', 'stays')
  await open(page, topic('Doomed'))
  await expect(row(page, gone[1]!)).toBeVisible()
  await page.getByRole('button', { name: 'Topic options' }).click()
  await page.getByRole('menuitem', { name: 'Delete topic' }).click()
  await checkPage(page)
  await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  for (const id of gone) await expect(row(page, id)).toBeHidden()
  await open(page, topic('Kept'))
  await expect(row(page, stays)).toBeVisible()
})

test('the question closes when someone else empties the topic', async ({ page }) => {
  const id = await say(noam, 'Emptied', 'only one')
  await open(page, topic('Emptied'))
  await expect(row(page, id)).toBeVisible()
  await page.getByRole('button', { name: 'Topic options' }).click()
  await page.getByRole('menuitem', { name: 'Delete topic' }).click()
  await expect(page.getByRole('dialog')).toBeVisible()
  await call(ada, 'delete', `/messages/${id}`, {})
  await expect(page.getByRole('dialog')).toBeHidden()
})

test('a deletion that runs out of time asks again', async ({ page }) => {
  const id = await say(noam, 'Long', 'stays')
  let asked = 0
  await page.route('**/delete_topic', async (route) => {
    asked++
    await route.fulfill({ json: { result: 'success', msg: '', complete: false } })
  })
  await open(page, topic('Long'))
  await expect(row(page, id)).toBeVisible()
  await page.getByRole('button', { name: 'Topic options' }).click()
  await page.getByRole('menuitem', { name: 'Delete topic' }).click()
  const button = page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true })
  const answered = page.waitForResponse('**/delete_topic')
  await button.click()
  await answered
  await expect(button).toBeEnabled()
  expect(asked).toBe(1)
})

test('the question closes after a failure if the topic was empty meanwhile', async ({ page }) => {
  const id = await say(noam, 'Failed', 'only one')
  await page.route('**/delete_topic', async (route) => {
    await call(ada, 'delete', `/messages/${id}`, {})
    await expect(row(page, id)).toBeHidden()
    await expect(row(page, await say(noam, 'Failed', 'something new'))).toBeVisible()
    await route.abort()
  })
  await open(page, topic('Failed'))
  await expect(row(page, id)).toBeVisible()
  await page.getByRole('button', { name: 'Topic options' }).click()
  await page.getByRole('menuitem', { name: 'Delete topic' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
})
