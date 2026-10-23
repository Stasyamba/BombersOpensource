import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const apiOrigin = loadEnv(mode, '.', 'BOMBERS_').BOMBERS_API_ORIGIN ?? 'http://127.0.0.1:18102'
  const wsOrigin = apiOrigin.replace(/^http/, 'ws')
  return {
  plugins: [react()],
  server: {
    port: 4303,
    proxy: {
      '/api': apiOrigin,
      '/healthz': apiOrigin,
      '/ws': { target: wsOrigin, ws: true },
      '/c/': { target: apiOrigin, ws: true },
    },
  },
  }
})
