import { expect, request, test } from '@playwright/test'
import { call, checkPage, invite, open, unique } from './helpers'

test('someone changes their preferences', async ({ browser, baseURL }) => {
  const id = unique()
  const admin = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const mei = await invite(admin, baseURL!, `Mei ${id}`, `mei-${id}@example.com`)
  const context = await browser.newContext({ baseURL, storageState: await mei.storageState() })
  const page = await context.newPage()
  await open(page, '/account')
  await page.getByRole('tab', { name: 'Preferences' }).click()
  await page.getByLabel('Always use the 24-hour clock').check()
  await page.getByLabel('Show others which messages you have read').uncheck()
  await page.getByLabel('Who can see your email address').selectOption({ label: 'Nobody' })
  await checkPage(page)
  await expect.poll(async () => (await call(mei, 'post', '/register', { event_types: '["user_settings"]', client_capabilities: '{"user_settings_object":true}' })).user_settings)
    .toMatchObject({ twenty_four_hour_time: true, send_read_receipts: false, email_address_visibility: 4 })

  // What the server refuses goes back to what it was.
  await page.route('**/json/settings', (route) => route.fulfill({ status: 400, json: { result: 'error', msg: '', code: 'BAD_REQUEST' } }))
  await page.getByLabel('Always use the 24-hour clock').click()
  await expect(page.getByText('This could not be saved.')).toBeVisible()
  await expect(page.getByLabel('Always use the 24-hour clock')).toBeChecked()
  await context.close()
  await mei.dispose()
  await admin.dispose()
})

test('an administrator sets the rules for messages', async ({ page }) => {
  await open(page, '/administration/messages')
  const history = page.getByLabel('What others see of an edited message’s earlier versions')
  await expect(page.getByLabel('How long people can edit them')).toHaveValue('600')
  await history.selectOption({ label: 'Nothing' })
  await expect(history).toHaveValue('none')
  await checkPage(page)
  await page.reload()
  await expect(history).toHaveValue('none')
  await history.selectOption({ label: 'All earlier versions' })
  const saved = async () => (await call(page.request, 'post', '/register', { event_types: '["realm"]' })).realm_message_edit_history_visibility_policy
  await expect.poll(saved).toBe('all')
  await open(page, '/administration/permissions')
  await expect(page.getByRole('tabpanel').getByText('Delete all messages that they can read')).toBeVisible()
  await expect(page.getByRole('tabpanel')).not.toContainText('_group')
})

test('an administrator lets only some write in a channel', async ({ page }) => {
  const id = unique()
  await open(page, '/')
  const { id: channel } = await call(page.request, 'post', '/channels/create', { name: `News ${id}`, subscribers: '[]' }) as { id: number }
  await open(page, `/channels/${channel}`)
  await page.getByRole('button', { name: 'Change', exact: true, description: 'Who can write here' }).click()
  const dialog = page.getByRole('dialog', { name: 'Who can write here' })
  await dialog.getByLabel('Who can do this').selectOption({ label: 'Administrators and owners' })
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('paragraph').filter({ hasText: /^Administrators and owners$/ })).toBeVisible()
  const usual = page.getByLabel('Add new people to this channel')
  const saved = async () => (await call(page.request, 'get', '/streams', { include_default: 'true' }) as { streams: { stream_id: number; is_default: boolean }[] }).streams.find((c) => c.stream_id === channel)?.is_default
  await usual.check()
  await expect.poll(saved).toBe(true)
  await expect(usual).toBeEnabled()
  await expect(usual).toBeChecked()
  await checkPage(page)
  // A refusal puts the box back.
  await page.route(`**/json/streams/${channel}`, (route) => route.request().method() === 'PATCH' ? route.fulfill({ status: 400, json: { result: 'error', msg: 'Refused', code: 'BAD_REQUEST' } }) : route.continue())
  await usual.click()
  await expect(page.getByText('Refused')).toBeVisible()
  await expect(usual).toBeChecked()

  // Another administrator changes it.
  await call(page.request, 'patch', `/streams/${channel}`, { is_default_stream: 'false' })
  await expect(usual).not.toBeChecked()
})

test('someone who is no longer an administrator leaves the administration', async ({ browser, baseURL }) => {
  const id = unique()
  const admin = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const kim = await invite(admin, baseURL!, `Kim ${id}`, `kim-${id}@example.com`)
  const me = String((await call(kim, 'get', '/users/me', {})).user_id)
  await call(admin, 'patch', `/users/${me}`, { role: '200' })
  const context = await browser.newContext({ baseURL, storageState: await kim.storageState() })
  const page = await context.newPage()
  await open(page, '/administration/messages')
  await expect(page.getByLabel('People can edit their own messages')).toBeVisible()
  await call(admin, 'patch', `/users/${me}`, { role: '400' })
  await expect(page).toHaveURL('/')
  await expect(page.getByRole('link', { name: 'Administration' })).toHaveCount(0)
  await context.close()
  await kim.dispose()
  await admin.dispose()
})
