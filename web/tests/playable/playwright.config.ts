import { defineConfig } from '@playwright/test'
import { readFileSync } from 'node:fs'

const suites: Record<string, { test_match: string | string[] }> = JSON.parse(
  readFileSync(new URL('./suites.json', import.meta.url), 'utf8'),
)
const suite = process.env.PLAYABLE_SUITE ?? 'p1'
if (!Object.hasOwn(suites, suite)) throw new Error(`Unknown playable suite: ${suite}`)

export default defineConfig({
  testDir: '..', testMatch: suites[suite].test_match, timeout: 90_000, workers: 1, retries: 0,
  outputDir: process.env.PLAYABLE_RESULT_DIR,
  grep: process.env.PLAYABLE_GREP ? new RegExp(process.env.PLAYABLE_GREP) : undefined,
  reporter: [['list'], ['json', { outputFile: process.env.PLAYABLE_REPORT_FILE }]],
  use: { baseURL: process.env.PLAYABLE_BASE_URL, browserName: 'chromium', channel: 'chrome', headless: true, screenshot: 'only-on-failure',
    launchOptions: { args: process.platform === 'darwin' ? ['--disable-updater-scheduler'] : [] } },
})
