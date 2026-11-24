import { defineConfig } from '@playwright/test'
export default defineConfig({
  testDir:'./tests/arena',testMatch:'**/*.spec.ts',workers:1,timeout:90_000,
  outputDir:'../.local/arena-runtime/browser',reporter:[['list'],['json',{outputFile:'../.local/arena-runtime/browser-report.json'}]],
  use:{baseURL:'http://127.0.0.1:4371',browserName:'chromium',channel:'chrome',headless:true,launchOptions:{args:['--disable-updater-scheduler']}},
  webServer:{command:'npm run dev -- --port 4371 --strictPort',url:'http://127.0.0.1:4371',reuseExistingServer:false},
})
