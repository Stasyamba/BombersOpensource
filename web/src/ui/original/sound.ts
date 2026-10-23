const key = 'bombers-sound-enabled'
export const soundChange = 'bombers:sound-change'
const playing = new Set<HTMLAudioElement>()

export function soundEnabled(): boolean {
  try { return localStorage.getItem(key) !== 'false' } catch { return true }
}
export function setSoundEnabled(enabled: boolean): void {
  try { localStorage.setItem(key, String(enabled)) } catch { /* Storage can be unavailable; update this session below. */ }
  sessionEnabled = enabled
  if (!enabled) stopSounds()
  window.dispatchEvent(new Event(soundChange))
}
let sessionEnabled: boolean | undefined
export function currentSoundEnabled(): boolean { return sessionEnabled ?? soundEnabled() }
function stopSounds(): void { for (const audio of playing) audio.pause(); playing.clear() }
if (typeof window !== 'undefined') window.addEventListener('storage', event => {
  if (event.key !== key) return
  sessionEnabled = soundEnabled()
  if (!sessionEnabled) stopSounds()
  window.dispatchEvent(new Event(soundChange))
})
export function playSound(name: string): void {
  if (!currentSoundEnabled()) return
  const audio = new Audio(`/sfx/${name}.wav`)
  audio.volume = .35; playing.add(audio)
  const release = () => playing.delete(audio)
  audio.addEventListener('ended', release, { once: true })
  audio.addEventListener('error', release, { once: true })
  void audio.play().catch(release)
}
