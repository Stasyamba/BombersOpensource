import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    include: ['tests/component/w05/**/*.test.ts', 'tests/component/w05/**/*.test.tsx'],
  },
})
