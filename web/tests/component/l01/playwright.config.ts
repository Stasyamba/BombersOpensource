import { defineConfig } from '@playwright/test'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const testDirectory = dirname(fileURLToPath(import.meta.url))
const webDirectory = resolve(testDirectory, '../../..')
const reportFile = process.env.BOMBERS_L01_REPORT

export default defineConfig({
  testDir: testDirectory,
  testMatch: 'l01-movement-lab.spec.ts',
  timeout: 60_000,
  workers: 1,
  outputDir: '../../../test-results/l01',
  preserveOutput: 'always',
  reporter: reportFile ? [['list'], ['json', { outputFile: reportFile }]] : 'list',
  use: {
    baseURL: 'http://127.0.0.1:4301',
    browserName: 'chromium',
    channel: 'chrome',
    headless: true,
    launchOptions: { args: process.platform === 'darwin' ? ['--disable-updater-scheduler'] : [] },
  },
  webServer: {
    command: 'npm run dev -- --port 4301 --strictPort',
    cwd: webDirectory,
    reuseExistingServer: false,
    timeout: 30_000,
    url: 'http://127.0.0.1:4301',
  },
})
