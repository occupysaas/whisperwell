import { execFileSync } from 'node:child_process'
import { request, type FullConfig } from '@playwright/test'

export const password = 'correct horse battery'

/** Adds an administrator, whose address the tests read from E2E_EMAIL, and signs them in. */
export default async function setup(config: FullConfig) {
  // A new address each time, so the tests can run again on the same database.
  const email = `ada-${Date.now()}@example.com`
  execFileSync('../whisperwell', ['add-user', '-email', email, '-name', 'Ada Bello', '-admin'], { input: password })
  process.env.E2E_EMAIL = email

  const context = await request.newContext({ baseURL: config.projects[0]!.use.baseURL })
  const reply = await context.post('/whisperwell/1/session', { data: { email, password } })
  if (!reply.ok()) throw new Error(`signing in gave ${reply.status()}`)
  await context.storageState({ path: 'e2e/.session.json' })
  await context.dispose()
}
