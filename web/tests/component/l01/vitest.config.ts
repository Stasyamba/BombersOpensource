import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: { include: ['tests/component/l01/**/*.contract.test.ts'] },
})
