import { readFileSync } from 'node:fs'
import tailwindcss from '@tailwindcss/vite'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'
import { licenses } from './licenses.ts'

const server = 'http://127.0.0.1:8080'

export default defineConfig({
  // The only message needed if even the English chunk fails to load.
  define: { __LOAD_ERROR__: JSON.stringify(JSON.parse(readFileSync(new URL('./src/locales/en.json', import.meta.url), 'utf8'))['language.failed']) },
  plugins: [vue(), tailwindcss(), licenses],
  // `npm run dev` expects the Go server on its default address.
  server: { proxy: { '/whisperwell': server, '/healthz': server } },
  build: { modulePreload: { polyfill: false }, assetsInlineLimit: 0 },
  test: { setupFiles: ['./src/setupTests.ts'], environment: 'happy-dom', include: ['src/**/*.test.ts'] },
})
