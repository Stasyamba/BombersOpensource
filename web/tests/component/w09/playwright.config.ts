import { defineConfig } from '@playwright/test'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const testDirectory = dirname(fileURLToPath(import.meta.url))
const webDirectory = resolve(testDirectory, '../../..')
const baseURL = 'http://127.0.0.1:4299'

export default defineConfig({
  testDir: testDirectory,
  testMatch: 'movement-metrics.browser.spec.ts',
  timeout: 30_000,
  use: {
    baseURL,
    browserName: 'chromium',
    channel: 'chrome',
    headless: true,
  },
  webServer: {
    command: 'npm run dev -- --port 4299 --strictPort',
    cwd: webDirectory,
    reuseExistingServer: false,
    timeout: 30_000,
    url: baseURL,
  },
})
