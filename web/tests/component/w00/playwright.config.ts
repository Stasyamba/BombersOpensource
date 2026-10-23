import { defineConfig } from '@playwright/test'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const testDirectory = dirname(fileURLToPath(import.meta.url))
const webDirectory = resolve(testDirectory, '../../..')
const baseURL = 'http://127.0.0.1:4302'

export default defineConfig({
  testDir: testDirectory,
  testMatch: 'shared-components.spec.ts',
  timeout: 30_000,
  expect: {
    timeout: 1_000,
  },
  use: {
    baseURL,
    browserName: 'chromium',
    channel: 'chrome',
    headless: true,
  },
  webServer: {
    command: 'npm run dev -- --port 4302 --strictPort',
    cwd: webDirectory,
    reuseExistingServer: false,
    timeout: 30_000,
    url: baseURL,
  },
})
