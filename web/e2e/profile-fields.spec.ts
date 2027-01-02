import { expect, request, test } from '@playwright/test'
import { call, checkPage, open, unique } from './helpers'

test('sets up profile fields', async ({ page, baseURL }) => {
  const ada = await request.newContext({ baseURL, storageState: 'e2e/.session.json' })
  const tag = unique()
  type Field = { id: number; name: string; field_data: string; required: boolean; editable_by_user: boolean }
  const all = async () => ((await call(ada, 'get', '/realm/profile_fields', {})).custom_fields as Field[])
  const row = (name: string) => page.getByRole('listitem').filter({ hasText: `${name} ${tag}` })

  await open(page, '/administration/profiles')
  const add = page.getByRole('button', { name: 'Add field' }).first()
  await add.click()
  const form = page.getByRole('dialog', { name: 'Add field' })
  await form.getByRole('button', { name: 'Add field' }).click()
  await expect(form.getByText('Enter a name for the field.')).toBeVisible()
  await form.getByLabel('Kind').selectOption('One of several options')
  await form.getByLabel('Name').fill(`Team ${tag}`)
  await form.getByLabel('Option 1').fill('Red')
  await form.getByRole('button', { name: 'Add an option' }).click()
  await expect(form.getByLabel('Option 2')).toBeFocused()
  await form.getByLabel('Option 2').fill('Red')
  await form.getByRole('button', { name: 'Add field' }).click()
  await expect(form.getByText('Enter at least one option, and each only once.')).toBeVisible()
  await form.getByLabel('Option 2').fill('Blue')
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('add.png') })
  await form.getByRole('button', { name: 'Add field' }).click()
  await expect(form).toBeHidden()
  await expect(row('Team')).toContainText('One of several options')

  // An account on another site needs an address with a place for the name.
  await add.click()
  await form.getByLabel('Kind').selectOption('Account on another site')
  await form.getByLabel('Site', { exact: true }).selectOption('Another site')
  await form.getByLabel('Name').fill(`Wiki ${tag}`)
  await form.getByLabel('Address of the accounts').fill('https://wiki.example.com/')
  await form.getByRole('button', { name: 'Add field' }).click()
  await expect(form.getByText('Enter an address that has %(username)s once.')).toBeVisible()
  await form.getByLabel('Address of the accounts').fill('https://wiki.example.com/%(username)s')
  await form.getByLabel('People can change it themselves').uncheck()
  await form.getByRole('button', { name: 'Add field' }).click()
  await expect(row('Wiki')).toContainText('Only administrators can change this.')

  // A name can be used once.
  await add.click()
  await form.getByLabel('Name').fill(`Team ${tag}`)
  await form.getByRole('button', { name: 'Add field' }).click()
  await expect(form.getByText('Another field has this name.')).toBeVisible()
  await form.getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('button', { name: 'Discard' }).click()

  // Options keep their keys, so that answers stay with them. A new one gets a new key, and
  // what another administrator added meanwhile stays.
  await row('Team').getByRole('button', { name: 'Edit field' }).click()
  const edit = page.getByRole('dialog', { name: 'Edit field' })
  const id = (await all()).find((f) => f.name === `Team ${tag}`)!.id
  await call(ada, 'patch', `/realm/profile_fields/${id}`, { field_data: JSON.stringify({ 0: { text: 'Red', order: '1' }, 1: { text: 'Blue', order: '2' }, 2: { text: 'Pink', order: '3' } }) })
  await edit.getByLabel('Option 1').fill('Scarlet')
  await edit.getByRole('button', { name: 'Remove 2' }).click()
  await edit.getByRole('button', { name: 'Add an option' }).click()
  await edit.getByLabel('Option 2').fill('Green')
  await edit.getByLabel('Ask people to fill this in').check()
  await edit.getByRole('button', { name: 'Save' }).click()
  await expect(edit).toBeHidden()
  const team = (await all()).find((f) => f.name === `Team ${tag}`)!
  expect(JSON.parse(team.field_data)).toEqual({ 0: { text: 'Scarlet', order: '1' }, 3: { text: 'Green', order: '2' }, 2: { text: 'Pink', order: '3' } })
  expect(team.required).toBe(true)

  // Another test adds fields too, and one of them can stand between these two.
  const order = async () => (await all()).map((f) => f.name).filter((n) => n.endsWith(tag))
  await expect(async () => {
    if ((await order())[0] !== `Wiki ${tag}`) await row('Wiki').getByRole('button', { name: 'Move up' }).click({ timeout: 2000 })
    expect(await order()).toEqual([`Wiki ${tag}`, `Team ${tag}`])
  }).toPass({ timeout: 15_000 })
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('list.png') })
  await page.setViewportSize({ width: 390, height: 800 })
  await checkPage(page)
  await page.screenshot({ path: test.info().outputPath('narrow.png') })

  for (const name of ['Wiki', 'Team']) {
    await row(name).getByRole('button', { name: 'Delete' }).click()
    const sure = page.getByRole('dialog', { name: 'Delete' })
    await expect(sure.getByText('This also deletes what people wrote in it.')).toBeVisible()
    await sure.getByRole('button', { name: 'Delete' }).click()
    await expect(row(name)).toHaveCount(0)
    await expect(add).toBeFocused()
  }
})
