type Attempt = { release: () => void; ended: () => void; error: () => void }
type Voice = { audio: HTMLAudioElement; attempt?: Attempt }

/** Two preloaded voices per known cue; saturation drops, never queues. */
export class ExplosionPool {
  private readonly voices: Map<string, Voice[]>
  constructor(urls: Record<string, string>, create: (url: string) => HTMLAudioElement = url => new Audio(url)) {
    const prepare = (url: string): Voice[] => Array.from({ length: 2 }, () => {
      const audio = create(url)
      audio.preload = 'auto'; audio.volume = .35
      try { audio.load() } catch { /* Unavailable media never delays the game. */ }
      return { audio }
    })
    this.voices = new Map(Object.entries(urls).map(([kind, url]) => [kind, prepare(url)]))
  }
  setVolume(volume: number): void {
    for (const voices of this.voices.values())
      for (const { audio } of voices) audio.volume = volume
  }
  play(kind: string): void {
    const voice = this.voices.get(kind)?.find(value => !value.attempt)
    if (!voice) return
    const { audio } = voice
    const attempt: Attempt = { ended: () => { if (audio.ended) attempt.release() }, error: () => { if (audio.error) attempt.release() }, release: () => {
      if (voice.attempt !== attempt) return
      audio.removeEventListener('ended', attempt.ended)
      audio.removeEventListener('error', attempt.error)
      voice.attempt = undefined
    } }
    voice.attempt = attempt
    audio.addEventListener('ended', attempt.ended)
    audio.addEventListener('error', attempt.error)
    try {
      // Native state disambiguates an old queued media task delivered to new listeners.
      audio.currentTime = 0
      void audio.play().then(() => {
        // A canceled pending play may start late. Never pause a newer attempt.
        if (!voice.attempt) audio.pause()
      }, attempt.release)
    } catch { attempt.release() }
  }
  stop(kinds?: readonly string[]): void {
    for (const voice of (kinds ? kinds.flatMap(kind => this.voices.get(kind) ?? []) : [...this.voices.values()].flat())) {
      voice.attempt?.release()
      voice.audio.pause()
      try { voice.audio.currentTime = 0 } catch { /* Media metadata may be unavailable. */ }
    }
  }
}
