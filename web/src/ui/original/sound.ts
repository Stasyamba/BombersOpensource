import { ExplosionPool } from './explosionPool'
import type { ExplosionKind } from './explosionCues'
import { getAudioPreferences, selectedAudio } from './audioPreferences'
import selectedSounds from '../../../../audio/local-selected.json'
import { BufferEffects } from './bufferEffects'
export const soundURLs: Record<string, string> = selectedAudio
  ? Object.fromEntries(selectedSounds.assets.map(asset => [asset.kind, '/sfx/local-selected/' + asset.output]))
  : {
  ordinary: '/sfx/explosion.wav', dynamite: '/sfx/explosion.wav',
  ...Object.fromEntries(['bomb-place', 'hurt', 'ready-tick', 'ui-click', 'victory', 'defeat'].map(kind => [kind, `/sfx/${kind}.wav`])),
}
export const explosionURLs: Record<ExplosionKind, string> = { ordinary: soundURLs.ordinary!, dynamite: soundURLs.dynamite! }

const defaultGain = .35
let explosions: ExplosionPool | BufferEffects | undefined
let foreground = true

/** Called during app setup, never from snapshot/input/RAF. */
export function prepareExplosionSounds(): void {
  if (explosions) return
  // iOS sets media element volume from the device. Route through a gain node when the setter is ignored.
  const probe = new Audio()
  try { probe.volume = defaultGain } catch { /* Use the Web Audio path below. */ }
  // Safari also checks autoplay per element. A gesture unlocks the Web Audio effects bus once.
  const needsAudioContext = probe.volume !== defaultGain || navigator.vendor === 'Apple Computer, Inc.'
  explosions = needsAudioContext ? new BufferEffects(soundURLs) : new ExplosionPool(soundURLs)
  syncSoundLevel()
}

export function unlockEffects(): void {
  if (explosions instanceof BufferEffects) explosions.unlock()
}

export function stopExplosionSounds(): void { explosions?.stop(['ordinary', 'dynamite']) }

export function setSoundForeground(visible: boolean): void {
  foreground = visible
  if (!visible) explosions?.stop()
}

export function syncSoundLevel(): void {
  const { level } = getAudioPreferences().effects
  explosions?.setVolume(defaultGain * (level / 80))
  if (!level) explosions?.stop()
}

export function playExplosion(kind: ExplosionKind): void { playSound(kind) }

export function playSound(name: string): void {
  if (foreground && getAudioPreferences().effects.level) explosions?.play(name)
}
