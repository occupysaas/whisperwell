import { defineConfig, devices } from '@playwright/test'

// Runs against the real Go binary with the built web app inside it, and the
// database that WHISPERWELL_DATABASE_URL names. Tests start signed in.
// WHISPERWELL_ADDR chooses another address, if something else uses this one.
const address = process.env.WHISPERWELL_ADDR ?? '127.0.0.1:8080'

export default defineConfig({
  testDir: 'e2e',
  globalSetup: './e2e/setup.ts',
  forbidOnly: !!process.env.CI,
  reporter: [['list'], ['html', { open: 'never' }]],
  use: { ...devices['Desktop Chrome'], baseURL: `http://${address}`, storageState: 'e2e/.session.json', trace: 'retain-on-failure' },
  webServer: { command: '../whisperwell', url: `http://${address}/healthz` },
})
