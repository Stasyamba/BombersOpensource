import { defineConfig, loadEnv, type Plugin, type ResolvedConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { copyPublicAssets, validateAudioSet } from '../tools/audio/validate-build.mjs'

function selectedAudioAssets(): Plugin {
  let config: ResolvedConfig
  let selected: ReturnType<typeof validateAudioSet>

  return {
    name: 'selected-audio-assets',
    configResolved(resolved) {
      config = resolved
      selected = validateAudioSet(config.env.VITE_BOMBERS_AUDIO_SET)
    },
    writeBundle(output) {
      if (config.publicDir && output.dir) copyPublicAssets(config.publicDir, output.dir, selected)
    },
  }
}

export default defineConfig(({ mode }) => {
  const apiOrigin = loadEnv(mode, '.', 'BOMBERS_').BOMBERS_API_ORIGIN ?? 'http://127.0.0.1:18102'
  const wsOrigin = apiOrigin.replace(/^http/, 'ws')
  return {
    plugins: [react(), selectedAudioAssets()],
    build: { copyPublicDir: false },
    server: {
      proxy: {
        '/api': apiOrigin,
        '/healthz': apiOrigin,
        '/ws': { target: wsOrigin, ws: true },
        '/c/': { target: apiOrigin, ws: true },
      },
    },
  }
})
