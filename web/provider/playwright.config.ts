import { defineConfig, devices } from '@playwright/test'

// Run by compat/zeroauthy.sh, which starts both servers.
export default defineConfig({
  testDir: '.',
  forbidOnly: !!process.env.CI,
  reporter: 'list',
  // The certificate is made up at each start. Whisperwell's server does check it.
  use: { ...devices['Desktop Chrome'], baseURL: 'http://127.0.0.1:8080', ignoreHTTPSErrors: true },
})
