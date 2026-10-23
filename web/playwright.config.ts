import { defineConfig } from '@playwright/test'

const baseURL = 'http://127.0.0.1:4191'

export default defineConfig({
  testDir: './tests/component',
  testMatch: '**/*.spec.ts',
  timeout: 30_000,
  use: {
    baseURL,
    browserName: 'chromium',
    channel: 'chrome',
    headless: true,
    launchOptions: { args: ['--disable-updater-scheduler'] },
  },
  webServer: {
    command: 'npm run dev -- --port 4191 --strictPort',
    cwd: '.',
    reuseExistingServer: false,
    timeout: 30_000,
    url: baseURL,
  },
})
