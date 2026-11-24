import { afterEach, expect, it, vi } from 'vitest'
import { resolveConfig } from 'vite'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
const dirs: string[] = []
afterEach(() => { vi.unstubAllEnvs(); for (const dir of dirs.splice(0)) rmSync(dir, { recursive: true, force: true }) })
function envDir(file: string) { const dir=mkdtempSync(join(tmpdir(),'bombasters-audio-env-'));dirs.push(dir);writeFileSync(join(dir,file),'VITE_BOMBERS_AUDIO_SET=unapproved-audio-set\n');return dir }
for (const file of ['.env', '.env.local', '.env.production', '.env.production.local']) it(`fails closed for effective audio opt-in from ${file}`, async () => {
  vi.stubEnv('VITE_BOMBERS_AUDIO_SET', undefined)
  await expect(resolveConfig({ configFile: resolve('vite.config.ts'), envDir: envDir(file), logLevel: 'silent' }, 'build', 'production')).rejects.toThrow(/Unsupported audio set/)
})
it('honors explicit process-env priority over mode-local opt-in', async () => {
  vi.stubEnv('VITE_BOMBERS_AUDIO_SET', 'legacy')
  const config = await resolveConfig({ configFile: resolve('vite.config.ts'), envDir: envDir('.env.production.local'), logLevel: 'silent' }, 'build', 'production')
  expect(config.env.VITE_BOMBERS_AUDIO_SET).toBe('legacy')
})
