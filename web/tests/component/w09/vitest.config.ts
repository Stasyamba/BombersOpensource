import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    include: [
      'src/telemetry/movement/**/*.test.ts',
      'tests/component/w09/**/*.test.ts',
    ],
  },
})
