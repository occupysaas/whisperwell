import { expect, request, test } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

test('hides the messages of someone, and shows them again', async ({ page, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const name = `Iris ${unique()}`
  const iris = await invite(ada, baseURL!, name, `iris-${unique()}@example.com`)
  const { user_id: id } = await call(iris, 'get', '/users/me', {})
  const { user_id: me } = await call(ada, 'get', '/users/me', {})
  const word = `lantern${unique()}`
  const send = (content: string) => call(iris, 'post', '/messages', { type: 'direct', to: JSON.stringify([me]), content })
  await send(`First ${word}`)

  await open(page, `/direct/${String(id)}`)
  const main = page.getByRole('main')
  const list = page.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name })
  await expect(main.getByText(`First ${word}`)).toBeVisible()
  await main.getByRole('article').getByRole('button', { name }).click()
  const card = page.getByRole('dialog', { name })
  await card.getByRole('button', { name: 'Hide messages' }).click()
  await expect(card.getByText('You don’t see this person’s messages. They aren’t told.')).toBeVisible()
  await expect(card.getByRole('button', { name: 'Show messages' })).toBeFocused()
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('card.png') })
  await card.getByRole('button', { name: 'Close' }).click()

  // New ones are hidden too, and count as read. One can be looked at.
  await send(`Second ${word}`)
  await expect(main.getByText('You hid this person’s messages.')).toHaveCount(2)
  await expect(main.getByText(word)).toHaveCount(0)
  await page.screenshot({ path: test.info().outputPath('hidden.png') })
  await main.getByRole('button', { name: 'Show message' }).last().click()
  await expect(main.getByText(`Second ${word}`)).toBeVisible()
  await expect(main.getByText(`First ${word}`)).toHaveCount(0)
  await expect(main.getByRole('article').last()).toBeFocused()
  await checkPage(page)

  // Only what can be seen can be quoted. Hiding again hides everything.
  await main.getByRole('article').first().hover()
  await main.getByRole('article').first().getByRole('button', { name: 'Message options' }).click()
  await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: 'Quote' })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await call(ada, 'delete', `/users/me/muted_users/${String(id)}`, {})
  await expect(main.getByText(`First ${word}`)).toBeVisible()
  await call(ada, 'post', `/users/me/muted_users/${String(id)}`, {})
  await expect(main.getByText('You hid this person’s messages.')).toHaveCount(2)

  // The open conversation stays in the list. Elsewhere it's gone, and search hides it too.
  await expect(list).toBeVisible()
  await open(page, `/search?q=${word}`)
  await expect(main.getByText('You hid this person’s messages.')).toHaveCount(2)
  await expect(list).toHaveCount(0)
  await main.getByRole('button', { name: 'Show message' }).first().click()
  await expect(main.getByText(`Second ${word}`)).toBeVisible()

  await call(ada, 'delete', `/users/me/muted_users/${String(id)}`, {})
  await expect(main.getByText('You hid this person’s messages.')).toHaveCount(0)
  await expect(list).toBeVisible()
})
