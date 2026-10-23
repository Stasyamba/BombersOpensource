import { defineConfig } from '@playwright/test'
export default defineConfig({ testDir:'.',testMatch:'delayed-websocket.spec.ts',timeout:60_000,use:{baseURL:process.env.PLAYABLE_BASE_URL,browserName:'chromium',channel:'chrome',headless:true} })
