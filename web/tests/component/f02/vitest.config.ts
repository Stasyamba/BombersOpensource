import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    exclude: ['tests/component/f02/**/*.spec.ts'],
  },
})
