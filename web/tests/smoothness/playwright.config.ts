import { defineConfig } from '@playwright/test'
export default defineConfig({ testDir: '.', testMatch: '*.spec.ts', workers: 1, retries: 0, timeout: 90_000,
  outputDir: process.env.SMOOTHNESS_ARTIFACT_DIR,
  reporter: [['list'], ['json', { outputFile: process.env.SMOOTHNESS_REPORT_FILE }]],
  use: { baseURL: process.env.PLAYABLE_BASE_URL, browserName: 'chromium', channel: 'chrome', headless: true, screenshot: 'only-on-failure',
    launchOptions: { args: process.platform === 'darwin' ? ['--disable-updater-scheduler'] : [] } },
})
