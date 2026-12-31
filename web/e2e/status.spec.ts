import { expect, request, test } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

test('says what someone is doing, and others see it', async ({ page, browser, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const noam = await invite(ada, baseURL!, 'Noam Levy', `noam-${unique()}@example.com`)
  const { user_id: id } = await call(noam, 'get', '/users/me', {})
  await call(noam, 'post', '/messages', { type: 'direct', to: JSON.stringify([(await call(ada, 'get', '/users/me', {})).user_id]), content: 'It is me' })
  await open(page, `/direct/${String(id)}`)
  const message = page.getByRole('article').filter({ hasText: 'It is me' })
  await expect(message).toBeVisible()

  const context = await browser.newContext({ baseURL, storageState: await noam.storageState() })
  const own = await context.newPage()
  await open(own, '/')
  const start = async () => {
    await own.getByRole('button', { name: 'Your account' }).click()
    await own.getByRole('menuitem', { name: 'Set a status' }).click()
  }
  await start()
  const dialog = own.getByRole('dialog', { name: 'Set a status' })
  const field = dialog.getByRole('textbox', { name: 'What are you doing?' })
  await expect(field).toBeFocused()
  await field.fill('x'.repeat(61))
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByText('Too long. Characters over the limit: 1')).toBeVisible()
  await field.fill('at lunch')
  await dialog.getByRole('button', { name: 'Choose an emoji' }).click()
  const emoji = own.getByRole('dialog', { name: 'Emoji' })
  await emoji.getByRole('combobox').or(emoji.getByRole('searchbox')).or(emoji.getByRole('textbox')).first().fill('pizza')
  await own.getByRole('option', { name: 'pizza' }).first().click()
  await expect(dialog.getByRole('button', { name: 'pizza' })).toBeVisible()
  await checkPage(own)
  await own.screenshot({ path: test.info().outputPath('dialog.png') })
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()

  // Others see it at once.
  await expect(message.getByText('🍕')).toBeVisible()
  await expect(message.getByText('Status: pizza, at lunch')).toBeAttached()
  await expect(page.getByRole('main').getByText('at lunch', { exact: true })).toBeVisible()
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('message.png') })

  await start()
  await expect(field).toHaveValue('at lunch')
  await dialog.getByRole('button', { name: 'Clear status' }).click()
  await expect(dialog).toBeHidden()
  await expect(message.getByText('🍕')).toHaveCount(0)
  await context.close()
})
