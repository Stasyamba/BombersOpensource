import { defineConfig } from '@playwright/test'
export default defineConfig({ testDir: '../playable', testMatch: ['audio.spec.ts', 'battle-music.spec.ts', 'spectating.spec.ts'], timeout: 60000, workers: 1, retries: 0,
  outputDir: process.env.PLAYABLE_RESULT_DIR,
  reporter: [['list'], ['json', { outputFile: process.env.PLAYABLE_REPORT_FILE }]],
  use: { baseURL: process.env.PLAYABLE_BASE_URL, browserName: 'chromium', channel: 'chrome', headless: true,
    launchOptions: { args: ['--autoplay-policy=document-user-activation-required', ...(process.platform === 'darwin' ? ['--disable-updater-scheduler'] : [])] } },
})
