import musicManifest from '../../../../audio/battle-music.json'
import selectedSounds from '../../../../audio/local-selected.json'

export const selectedAudio = import.meta.env.VITE_BOMBERS_AUDIO_SET === selectedSounds.set_id
const customMusic = import.meta.glob<typeof musicManifest>('../../../../audio/custom-battle-music.json', { eager: true, import: 'default' })
export const battleMusicManifest = (import.meta.env.VITE_BOMBERS_AUDIO_SET === 'custom-music' ? Object.values(customMusic)[0] : undefined) ?? musicManifest
export const battleMusicEnabled = selectedAudio || import.meta.env.VITE_BOMBERS_AUDIO_SET === 'custom-music'
export const audioPreferencesKey = 'bombers-audio-preferences'
const legacyKey = 'bombers-sound-enabled'
const defaultLevels = { music: battleMusicManifest.default_level, effects: 80 }
export const audioChannels = ['music', 'effects'] as const
export type AudioChannel = typeof audioChannels[number]
export type ChannelPreference = { level: number; lastAudible: number }
type Preferences = Record<AudioChannel, ChannelPreference>

function validLevel(value: unknown, min: number): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= 100
}

function readPreferences(): Preferences {
  let legacyMuted = false
  let parsed: Partial<Preferences> | null = null
  try {
    legacyMuted = localStorage.getItem(legacyKey) === 'false'
    parsed = JSON.parse(localStorage.getItem(audioPreferencesKey) ?? 'null')
  } catch { /* Private or unavailable storage can still use the in-memory settings. */ }
  function channel(name: AudioChannel): ChannelPreference {
    const preferred = parsed?.[name]
    const fallback = defaultLevels[name]
    const level = validLevel(preferred?.level, 0) ? preferred.level : legacyMuted ? 0 : fallback
    const lastAudible = level || (validLevel(preferred?.lastAudible, 1) ? preferred.lastAudible : fallback)
    return { level, lastAudible }
  }
  return { music: channel('music'), effects: channel('effects') }
}

let preferences: Preferences | undefined
const listeners = new Set<() => void>()

export function getAudioPreferences(): Preferences {
  return preferences ??= readPreferences()
}

function apply(value: Preferences): void {
  preferences = value
  for (const listener of listeners) listener()
}

function sync(event: StorageEvent): void {
  if (event.key === null || event.key === audioPreferencesKey || event.key === legacyKey) apply(readPreferences())
}

export function subscribeAudioPreferences(listener: () => void): () => void {
  if (listeners.size === 0) window.addEventListener('storage', sync)
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0) window.removeEventListener('storage', sync)
  }
}

export function setAudioLevel(channel: AudioChannel, level: number): void {
  const current = getAudioPreferences()
  if (!validLevel(level, 0) || level === current[channel].level) return
  const next = { ...current, [channel]: { level, lastAudible: level || current[channel].lastAudible } }
  try { localStorage.setItem(audioPreferencesKey, JSON.stringify(next)) } catch { /* Keep current-tab settings. */ }
  apply(next)
}

export function toggleAudioChannel(channel: AudioChannel): void {
  const { level, lastAudible } = getAudioPreferences()[channel]
  setAudioLevel(channel, level ? 0 : lastAudible)
}
