import { expect, test } from '@playwright/test'
import { checkPage, join, open, unique } from './helpers'

test('create a channel, leave, join and add someone', async ({ page }) => {
  const id = unique()
  const name = 'Garden ' + id
  const person = 'Mei ' + id
  await open(page, '/')
  await join(page, person, 'mei-' + id + '@example.com')
  await page.getByRole('link', { name: 'Channels', exact: true }).click()
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  await button('New channel').click()
  const form = page.getByRole('dialog', { name: 'New channel' })
  await form.getByLabel('Name', { exact: true }).fill(name)
  await form.getByRole('button', { name: 'New channel' }).click()
  await expect(page).toHaveURL(/\/channel\/\d+/)
  await page.getByRole('link', { name: 'Channels', exact: true }).click()
  await page.getByRole('dialog').getByLabel('Find by name').fill(name)
  await page.getByRole('dialog').getByRole('link', { name }).click()
  await expect(page).toHaveURL(/\/channels\/\d+$/)
  await checkPage(page)
  await button('Leave').click()
  await button('Join').click()
  await expect(button('Leave')).toBeVisible()
  await button('Add people').click()
  await page.getByRole('combobox', { name: 'Person' }).fill(person)
  await page.getByRole('option', { name: person }).click()
  await page.getByRole('dialog', { name: 'Add people' }).getByRole('button', { name: 'Add people' }).click()
  await expect(page.getByRole('listitem').filter({ hasText: person })).toBeVisible()
})
