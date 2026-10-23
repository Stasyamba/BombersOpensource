import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    include: ['src/input/**/*.contract.test.ts'],
  },
})
