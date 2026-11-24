// Opt-in must fail closed before the frontend can select unavailable media.
import { cpSync, lstatSync, readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { relative, sep } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
const root = new URL('../../', import.meta.url)
const manifest = JSON.parse(readFileSync(new URL('audio/local-selected.json', root)))
const music = JSON.parse(readFileSync(new URL('audio/battle-music.json', root)))

function validateCustomMusic() {
  const { default_level: level, tracks } = JSON.parse(readFileSync(new URL('audio/custom-battle-music.json', root)))
  if (!Number.isInteger(level) || level < 1 || level > 100 || !Array.isArray(tracks) || !tracks.length) {
    throw new Error('Custom battle music needs a default_level from 1 to 100 and at least one track')
  }
  const names = new Set()
  for (const track of tracks) {
    const { output, default_gain_db: gain, start_seconds: start, end_seconds: end, match_start_seconds: initial = start, intro_preroll_seconds: preroll = 0 } = track ?? {}
    if (typeof output !== 'string' || !/^[a-z0-9_-]+\.(mp3|ogg|wav)$/i.test(output) || names.has(output)
      || !Number.isFinite(gain) || gain > 0 || !Number.isFinite(start) || start < 0 || !Number.isFinite(end)
      || end - start < 1 || !Number.isFinite(initial) || initial < 0 || end - initial < 1
      || !Number.isFinite(preroll) || preroll < 0 || preroll > (end - start) / 3) {
      throw new Error('Invalid or duplicate track in audio/custom-battle-music.json')
    }
    const media = lstatSync(new URL(`web/public/music/battle/${output}`, root))
    if (!media.isFile() || !media.size) throw new Error('Custom battle music needs a nonempty track file: ' + output)
    names.add(output)
  }
  return names
}

export function validateAudioSet(set = 'legacy') {
  if (set === 'legacy') return { effects: new Set(), music: new Set() }
  if (set === 'custom-music') return { effects: new Set(), music: validateCustomMusic() }
  if (set !== manifest.set_id) throw new Error('Unsupported audio set')
  const selected = { effects: new Set(), music: new Set() }
  for (const [directory, assets, names] of [['sfx/local-selected', manifest.assets, selected.effects], ['music/battle', music.tracks, selected.music]]) {
    for (const asset of assets) {
      const bytes = readFileSync(fileURLToPath(new URL(`web/public/${directory}/${asset.output}`, root)))
      if (bytes.length !== asset.bytes || createHash('sha256').update(bytes).digest('hex') !== asset.sha256) throw new Error('Selected audio hash mismatch: ' + asset.output)
      names.add(asset.output)
    }
  }
  return selected
}

export function copyPublicAssets(publicDir, outDir, selected) {
  cpSync(publicDir, outDir, {
    recursive: true,
    filter: source => {
      const [directory, subdirectory, name, ...rest] = relative(publicDir, source).split(sep)
      const allowed = directory === 'sfx' && subdirectory === 'local-selected' ? selected.effects
        : directory === 'music' && subdirectory === 'battle' ? selected.music : undefined
      if (!allowed) return true
      return name ? rest.length === 0 && allowed.has(name) : allowed.size > 0
    },
  })
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) validateAudioSet(process.env.VITE_BOMBERS_AUDIO_SET)
