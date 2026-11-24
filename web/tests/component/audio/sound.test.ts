import { afterEach, expect, it, vi } from 'vitest'
import manifest from '../../../../audio/local-selected.json'
class Media extends EventTarget {
  preload = ''; volume = 0; currentTime = 0; paused = 0; calls = 0
  constructor(readonly src?: string) { super(); if (src) all.push(this) }
  load() {}
  pause() { this.paused++ }
  play() { this.calls++; return Promise.resolve() }
}
let all: Media[] = []
afterEach(() => { vi.unstubAllGlobals(); vi.unstubAllEnvs(); vi.resetModules(); all = [] })
for (const mode of ['legacy', manifest.set_id]) it(`preloads bounded ${mode} routes and mutes every cue`, async () => {
  const selected=mode!=='legacy'
  vi.stubEnv('VITE_BOMBERS_AUDIO_SET',mode)
  const events = new EventTarget(), stored = new Map<string,string>()
  vi.stubGlobal('window', events); vi.stubGlobal('localStorage', { getItem: (key:string) => stored.get(key) ?? null, setItem: (key:string, value:string) => stored.set(key,value) }); vi.stubGlobal('Audio', Media)
  const sound = await import('../../../src/ui/original/sound')
  const { getAudioPreferences, setAudioLevel, toggleAudioChannel, audioPreferencesKey } = await import('../../../src/ui/original/audioPreferences')
  sound.prepareExplosionSounds(); sound.prepareExplosionSounds()
  expect(all).toHaveLength(selected ? manifest.assets.length * 2 : 16)
  expect(all.every(value => value.volume === .35 && value.preload === 'auto')).toBe(true)
  for (const kind of Object.keys(sound.soundURLs)) { sound.playSound(kind); sound.playSound(kind); sound.playSound(kind) }
  expect(all.every(value => value.calls === 1)).toBe(true)
  setAudioLevel('effects', 24); sound.syncSoundLevel()
  expect(all.every(value => value.volume === .105)).toBe(true)
  toggleAudioChannel('effects'); sound.syncSoundLevel()
  expect(all.every(value => value.paused === 1)).toBe(true)
  sound.playExplosion('ordinary'); sound.playSound('smoke')
  expect(all.every(value => value.calls === 1)).toBe(true)
  expect(JSON.parse(stored.get(audioPreferencesKey)!).effects).toEqual({level: 0, lastAudible: 24})
  expect(getAudioPreferences().music.level).toBe(60)
  toggleAudioChannel('effects'); sound.syncSoundLevel()
  sound.playExplosion('ordinary'); expect(all[0]!.calls).toBe(2)
  expect(all[0]!.volume).toBe(.105)
  expect(sound.soundURLs.smoke).toBe(selected ? '/sfx/local-selected/smoke-v02.mp3' : undefined)
  if (selected) for (const asset of manifest.assets) {
    expect(sound.soundURLs[asset.kind]).toBe('/sfx/local-selected/' + asset.output)
  }
})

it('honors a legacy mute on both channels and restores previously audible levels independently', async () => {
  const stored = new Map([['bombers-sound-enabled', 'false']])
  vi.stubGlobal('localStorage', { getItem: (key: string) => stored.get(key), setItem: (key: string, value: string) => stored.set(key, value) })
  const { getAudioPreferences, setAudioLevel, toggleAudioChannel } = await import('../../../src/ui/original/audioPreferences')
  expect(getAudioPreferences()).toEqual({music: {level: 0,lastAudible: 60}, effects: {level: 0,lastAudible: 80}})
  toggleAudioChannel('music')
  setAudioLevel('music', 23)
  toggleAudioChannel('music')
  toggleAudioChannel('effects')
  expect(getAudioPreferences()).toEqual({music: {level: 0,lastAudible: 23}, effects: {level: 80,lastAudible: 80}})
  vi.resetModules()
  const fresh = await import('../../../src/ui/original/audioPreferences')
  fresh.toggleAudioChannel('music')
  expect(fresh.getAudioPreferences().music.level).toBe(23)
})
