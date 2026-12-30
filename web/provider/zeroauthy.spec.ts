import { expect, test, type Page } from '@playwright/test'

/** Goes to zeroauthy from Whisperwell's sign-in page and signs in there. */
async function signIn(page: Page, person: string) {
  await page.goto('/account')
  await page.getByRole('link', { name: 'Sign in with zeroauthy' }).click()
  await expect(page).toHaveURL(/^https:\/\/localhost:8443\//)
  await page.locator('#username').fill(`${person}@example.test`)
  await page.locator('#password').fill('Only-For-The-Check-1')
  await page.locator('button[type=submit]').first().click()
}

/** Signs out of Whisperwell, and of zeroauthy, which asks first. */
async function signOut(page: Page) {
  await page.goto('/')
  await page.getByRole('button', { name: 'Your account' }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/^https:\/\/localhost:8443\//)
  await page.locator('button[type=submit]').first().click()
  await expect(page.getByText('You are signed out of Whisperwell and at the provider.')).toBeVisible()
  await expect(page).toHaveURL('/sign-in')
}

test('a verified address links the account, and the link works again', async ({ page }) => {
  await signIn(page, 'ada')
  await expect(page).toHaveURL('/account')
  await expect(page.getByText('Linked', { exact: true })).toBeVisible()
  await signOut(page)

  // zeroauthy asks for the password again, or signIn would find no field for it.
  await signIn(page, 'ada')
  await expect(page).toHaveURL('/account')
  await expect(page.getByText('Linked', { exact: true })).toBeVisible()
})

test('groups come from a claim inside another one', async ({ page }) => {
  await signIn(page, 'ada')
  await expect(page).toHaveURL('/account')
  const made = await page.request.post('/json/user_groups/create', { form: { name: 'Support', description: '', members: '[]' } })
  expect(made.status()).toBe(200)
  const { group_id: groupId } = await made.json()
  const settings = { passwords: true, accountDomains: [], groups: [{ providerGroup: 'Team A', groupId }] }
  expect((await page.request.put('/whisperwell/1/sign-in-settings', { data: settings })).status()).toBe(204)
  await signOut(page)

  await signIn(page, 'ada')
  await expect(page).toHaveURL('/account')
  await page.goto('/administration/groups')
  await page.getByRole('listitem').filter({ hasText: 'Support' }).getByRole('button', { name: 'Open' }).click()
  await expect(page.getByRole('dialog', { name: 'Support' }).getByRole('listitem').filter({ hasText: 'ada' })).toBeVisible()
  await page.goto('/administration/sign-in')
  await expect(page.getByText('https://whisperwell.example/access.teams')).toBeVisible()
  await expect(page.getByText(/^Last problem/)).toHaveCount(0)
})

for (const [person, message] of [
  ['bob', 'The provider could not verify your email address.'],
  ['carol', 'No matching account was found.'],
] as const) {
  test(`${person} is refused: ${message}`, async ({ page }) => {
    await signIn(page, person)
    await expect(page.getByRole('alert').filter({ hasText: message })).toBeVisible()
    await expect(page).toHaveURL(/^http:\/\/127\.0\.0\.1:8080\/sign-in/)
    expect((await page.request.get('/whisperwell/1/me')).status()).toBe(401)
  })
}

// Last, because it changes who gets in.
test('an administrator lets a domain in and turns passwords off', async ({ page, browser }) => {
  await signIn(page, 'ada')
  await expect(page).toHaveURL('/account')
  await page.goto('/administration/sign-in')
  await page.getByRole('button', { name: 'Edit settings' }).click()
  await page.getByLabel('Email domains whose people get an account').fill('example.test')
  await page.getByRole('checkbox', { name: 'Allow signing in with a password' }).uncheck()
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Settings saved.')).toBeVisible()

  const other = await browser.newPage({ baseURL: 'http://127.0.0.1:8080', ignoreHTTPSErrors: true })
  await other.goto('/sign-in')
  await expect(other.getByRole('link', { name: 'Sign in with zeroauthy' })).toBeVisible()
  await expect(other.getByLabel('Password')).toHaveCount(0)
  await signIn(other, 'carol')
  await expect(other).toHaveURL('/account')
  await expect(other.getByRole('dialog').getByText('Carol Elsewhere')).toBeVisible()
})
