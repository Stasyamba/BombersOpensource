import { createGameAudioContext } from './battleMusic'

/** Keeps the two-voice cue limit on browsers that ignore HTMLMediaElement.volume. */
export class BufferEffects {
  private context?: AudioContext
  private bus?: GainNode
  private level = 0
  private readonly buffers = new Map<string, AudioBuffer>()
  private readonly voices = new Map<string, Set<AudioBufferSourceNode>>()

  constructor(private readonly urls: Record<string, string>) {}

  unlock(): void {
    try {
      if (!this.context) {
        const context = createGameAudioContext()
        this.context = context
        this.bus = context.createGain()
        this.bus.gain.value = this.level
        this.bus.connect(context.destination)
        const byURL = new Map<string, Promise<AudioBuffer>>()
        for (const [kind, url] of Object.entries(this.urls)) {
          let buffer = byURL.get(url)
          if (!buffer) {
            buffer = fetch(url).then(response => {
              if (!response.ok) throw new Error('Sound effect unavailable')
              return response.arrayBuffer()
            }).then(bytes => context.decodeAudioData(bytes))
            byURL.set(url, buffer)
          }
          void buffer.then(value => this.buffers.set(kind, value), () => {})
        }
      }
      if (this.context.state !== 'running') void this.context.resume().catch(() => {})
    } catch { /* Effects can be unavailable while the game continues. */ }
  }

  setVolume(level: number): void {
    this.level = level
    if (this.bus) this.bus.gain.value = level
  }

  play(kind: string): void {
    const context = this.context
    const buffer = this.buffers.get(kind)
    if (context?.state !== 'running' || !buffer || !this.bus) return
    let voices = this.voices.get(kind)
    if (!voices) {
      voices = new Set()
      this.voices.set(kind, voices)
    }
    if (voices.size >= 2) return
    const source = context.createBufferSource()
    const release = () => {
      source.onended = null
      source.disconnect()
      voices.delete(source)
    }
    source.buffer = buffer
    source.connect(this.bus)
    source.onended = release
    voices.add(source)
    try { source.start() } catch { release() }
  }

  stop(kinds?: readonly string[]): void {
    for (const kind of kinds ?? this.voices.keys()) {
      const voices = this.voices.get(kind)
      for (const source of voices ?? []) {
        source.onended = null
        source.disconnect()
        source.stop()
      }
      voices?.clear()
    }
  }
}
