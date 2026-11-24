import { battleMusicManifest as manifest } from './audioPreferences'

type Track = typeof manifest.tracks[number]
type Cursor = { index: number; offset: number }
type Voice = Cursor & { source: AudioBufferSourceNode; gain: GainNode; startAt: number; endAt: number; blendAt: number; fadeOutAt: number }
type Loading = { abort: AbortController }

const crossfadeSeconds = 1.5
const lookaheadSeconds = 12
const startFade = 0.36
const exitFade = 0.24
const schedulingLead = 0.015

export function battleMusicMatch(phase: string | undefined, match: string | undefined, frame: { match_id: string; phase: string } | null, online: boolean, connection: string): string | undefined {
  if (!online || connection === 'conflict' || connection === 'incompatible') return undefined
  if (phase === 'playing' && frame?.phase === 'playing' && (!match || match === frame.match_id)) return frame.match_id
  return undefined
}

function shuffledOrder(count: number, previous: number | undefined, random: () => number): number[] {
  const indexes = Array.from({ length: count }, (_, index) => index)
  const firstChoices = count > 1 ? indexes.filter(index => index !== previous) : indexes
  const first = firstChoices[Math.floor(random() * firstChoices.length)]
  const order = indexes.filter(index => index !== first)
  for (let index = order.length - 1; index > 0; index--) {
    const other = Math.floor(random() * (index + 1))
    const track = order[index]
    order[index] = order[other]
    order[other] = track
  }
  return [first, ...order]
}

export function createGameAudioContext(): AudioContext {
  const Context = window.AudioContext ?? (window as Window & { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!Context) throw new Error('Web Audio is unavailable')
  return new Context()
}

async function loadTrack(ctx: AudioContext, track: Track, signal: AbortSignal): Promise<AudioBuffer> {
  const response = await fetch('/music/battle/' + track.output, { signal })
  if (!response.ok) throw new Error('Battle music could not be loaded')
  const bytes = await response.arrayBuffer()
  if (signal.aborted) throw signal.reason
  return ctx.decodeAudioData(bytes)
}

function fadeCurve(gain: number, rising: boolean, floor = 0): Float32Array<ArrayBuffer> {
  return Float32Array.from({ length: 33 }, (_, index) => {
    const position = (rising ? index : 32 - index) / 32
    return floor + (gain - floor) * Math.sin(position * Math.PI / 2)
  })
}

/** Fades use the audio clock. At most two decoded tracks and one decode request are held. */
export class BattleMusic {
  private context?: AudioContext
  private bus?: GainNode
  private resuming?: Promise<void>
  private foreground = true
  private match?: string
  private playlistMatch?: string
  private order: number[] = []
  private level = 0
  private cursor: Cursor
  private current?: Voice
  private next?: Voice
  private retiring: Voice[] = []
  private timer?: number
  private loading?: Loading
  private buffers = new Map<number, AudioBuffer>()
  private failed = new Set<number>()

  constructor(
    private readonly tracks: Track[] = manifest.tracks,
    private readonly makeContext: () => AudioContext = createGameAudioContext,
    private readonly load: (ctx: AudioContext, track: Track, signal: AbortSignal) => Promise<AudioBuffer> = loadTrack,
    private readonly random: () => number = Math.random,
  ) {
    this.cursor = this.startOf(0)
  }

  unlock(): void {
    try {
      if (!this.context || this.context.state === 'closed') {
        this.context?.removeEventListener('statechange', this.onContextState)
        this.context = this.makeContext()
        this.bus = this.context.createGain()
        this.bus.gain.value = 0
        this.bus.connect(this.context.destination)
        this.context.addEventListener('statechange', this.onContextState)
      }
      this.resume(true)
      this.update()
    } catch { /* A blocked audio device cannot interrupt match admission. */ }
  }

  setMatch(match: string | undefined): void {
    if (this.match === match) return
    this.pause(!match)
    if (match && this.playlistMatch !== match) {
      this.playlistMatch = match
      this.order = shuffledOrder(this.tracks.length, this.order[0], this.random)
      const index = this.order[0]
      const track = this.tracks[index]
      this.cursor = { index, offset: track.match_start_seconds ?? track.start_seconds }
      this.buffers.clear()
    }
    if (match) this.failed.clear()
    this.match = match
    this.update()
  }

  setForeground(foreground: boolean): void {
    if (this.foreground === foreground) return
    this.foreground = foreground
    if (!foreground) this.pause(false)
    else {
      if (this.match && this.level) this.resume()
      this.update()
    }
  }

  setLevel(level: number): void {
    if (this.level === level) return
    this.level = level
    if (!level) this.pause(false)
    else {
      if (this.current) this.rampLevel()
      this.update()
    }
  }

  dispose(): void {
    this.pause(false)
    this.match = undefined
    this.playlistMatch = undefined
    this.order = []
    this.failed.clear()
    this.buffers.clear()
    this.context?.removeEventListener('statechange', this.onContextState)
    this.bus?.disconnect()
    void this.context?.close().catch(() => {})
    this.context = undefined
    this.bus = undefined
    this.resuming = undefined
  }

  private onContextState = (): void => {
    if (this.context?.state === 'running') this.update()
    else this.pause(false)
  }

  private resume(fromGesture = false): void {
    const context = this.context
    if (!context || context.state === 'running' || context.state === 'closed' || (!fromGesture && this.resuming)) return
    const attempt = context.resume()
    this.resuming = attempt
    void attempt.then(() => {
      if (context === this.context) this.update()
    }, () => {}).finally(() => {
      if (this.resuming === attempt) this.resuming = undefined
    })
  }

  private startOf(index: number): Cursor {
    return { index, offset: this.tracks[index].start_seconds }
  }

  private nextIndex(index: number): number {
    return this.order[(this.order.indexOf(index) + 1) % this.order.length]
  }

  private get playable(): boolean {
    return !!this.match && this.foreground && this.level > 0 && this.context?.state === 'running'
  }

  private pause(fade: boolean): void {
    const context = this.context
    const now = context?.currentTime ?? 0
    window.clearTimeout(this.timer)
    this.timer = undefined
    this.loading?.abort.abort()

    if (this.current) {
      const voice = this.next && this.next.blendAt <= now ? this.next : this.current
      const available = voice.endAt - now
      this.cursor = available > 0.025
        ? { index: voice.index, offset: voice.offset + Math.max(0, now - voice.startAt) }
        : this.startOf(this.nextIndex(voice.index))
    }

    const voices = [...this.retiring, this.current, this.next].filter((voice): voice is Voice => !!voice)
    this.current = undefined
    this.next = undefined
    this.retiring = []
    for (const key of this.buffers.keys()) if (key !== this.cursor.index) this.buffers.delete(key)

    if (fade && context?.state === 'running' && this.bus) {
      const gain = this.bus.gain
      gain.cancelScheduledValues(now)
      gain.setTargetAtTime(0, now, exitFade / 6)
      for (const voice of voices) {
        if (voice.startAt > now) { this.stopVoice(voice); continue }
        this.retiring.push(voice)
        voice.source.onended = () => {
          this.releaseVoice(voice)
          this.retiring = this.retiring.filter(value => value !== voice)
        }
        voice.source.stop(now + exitFade)
      }
    } else {
      if (this.bus) {
        this.bus.gain.cancelScheduledValues(now)
        this.bus.gain.setValueAtTime(0, now)
      }
      for (const voice of voices) this.stopVoice(voice)
    }
  }

  private releaseVoice(voice: Voice): void {
    voice.source.onended = null
    voice.source.disconnect()
    voice.gain.disconnect()
  }

  private stopVoice(voice: Voice): void {
    this.releaseVoice(voice)
    voice.source.stop()
  }

  private prepare(index: number): void {
    if (this.loading) return
    const abort = new AbortController()
    const request = { abort }
    this.loading = request
    const timeout = window.setTimeout(() => {
      if (this.loading === request) {
        this.failed.add(index)
        abort.abort()
      }
    }, 15_000)

    void this.load(this.context!, this.tracks[index], abort.signal).then(buffer => {
      if (!abort.signal.aborted) this.buffers.set(index, buffer)
    }).catch(() => {
      if (!abort.signal.aborted) this.failed.add(index)
    }).finally(() => {
      window.clearTimeout(timeout)
      this.loading = undefined
      this.update()
    })
  }

  private startVoice(cursor: Cursor, startAt: number, fadeInAt = startAt, fadeIn = 0): Voice {
    const context = this.context!
    const track = this.tracks[cursor.index]
    const buffer = this.buffers.get(cursor.index)!
    const length = Math.min(buffer.duration, track.end_seconds) - cursor.offset
    const endAt = startAt + length
    const source = context.createBufferSource()
    source.buffer = buffer
    const gain = context.createGain()
    const calibratedGain = 10 ** (track.default_gain_db / 20)
    const preroll = fadeInAt - startAt
    const fadeOut = Math.min(crossfadeSeconds, (length - preroll - fadeIn) / 2)
    const fadeOutAt = endAt - fadeOut
    gain.gain.value = calibratedGain
    if (fadeIn) {
      // Let the quiet v07 introduction play under the end of the outgoing track. The main blend runs at its entrance.
      const introGain = preroll > 0.04 ? calibratedGain * 0.65 : 0
      if (introGain) {
        gain.gain.setValueAtTime(0, startAt)
        gain.gain.linearRampToValueAtTime(introGain, startAt + Math.min(startFade, preroll / 2))
      }
      gain.gain.setValueCurveAtTime(fadeCurve(calibratedGain, true, introGain), fadeInAt, fadeIn)
    }
    gain.gain.setValueCurveAtTime(fadeCurve(calibratedGain, false), fadeOutAt, fadeOut)
    source.connect(gain)
    gain.connect(this.bus!)
    const voice = { ...cursor, source, gain, startAt, endAt, fadeOutAt, blendAt: fadeInAt + fadeIn / 2 }
    source.onended = () => {
      this.releaseVoice(voice)
      if (voice !== this.current) return
      this.current = this.next
      this.next = undefined
      if (this.current?.index !== voice.index) this.buffers.delete(voice.index)
      this.cursor = this.current ?? this.startOf(this.nextIndex(voice.index))
      this.update()
    }
    try { source.start(startAt, cursor.offset, length) } catch (error) {
      this.releaseVoice(voice)
      throw error
    }
    return voice
  }

  private rampLevel(starting = false): void {
    const now = this.context!.currentTime
    const gain = this.bus!.gain
    const target = this.level / manifest.default_level
    gain.cancelScheduledValues(now)
    if (starting) {
      gain.setValueAtTime(0, now)
      gain.linearRampToValueAtTime(target, now + startFade)
    } else {
      gain.setTargetAtTime(target, now, 0.02)
    }
  }

  private update(): void {
    if (!this.playable) return
    window.clearTimeout(this.timer)
    this.timer = undefined
    const now = this.context!.currentTime
    if (!this.current) {
      while (this.failed.has(this.cursor.index) && this.failed.size < this.tracks.length)
        this.cursor = this.startOf(this.nextIndex(this.cursor.index))
      const { index, offset } = this.cursor
      if (this.failed.has(index)) return
      const buffer = this.buffers.get(index)
      if (!buffer) { this.prepare(index); return }
      for (const voice of this.retiring) this.stopVoice(voice)
      this.retiring = []
      try {
        if (Math.min(buffer.duration, this.tracks[index].end_seconds) <= offset) throw new Error('Track has no playable audio')
        this.current = this.startVoice(this.cursor, now + schedulingLead)
        this.rampLevel(true)
      } catch {
        this.buffers.delete(index)
        this.failed.add(index)
        this.update()
        return
      }
    }

    if (this.next) return
    const { index, endAt, fadeOutAt } = this.current
    const next = this.nextIndex(index)
    if (this.failed.has(next)) return
    const preroll = this.tracks[next].intro_preroll_seconds ?? 0
    const preloadIn = fadeOutAt - preroll - now - lookaheadSeconds
    if (preloadIn > 0) {
      this.timer = window.setTimeout(() => this.update(), preloadIn * 1000)
      return
    }
    const buffer = this.buffers.get(next)
    if (!buffer) { this.prepare(next); return }
    const cursor = this.startOf(next)
    const length = Math.min(buffer.duration, this.tracks[next].end_seconds) - cursor.offset
    if (length <= 0.025) {
      this.buffers.delete(next)
      this.failed.add(next)
      return
    }
    const startAt = Math.max(now + schedulingLead, fadeOutAt - Math.min(preroll, length / 3))
    const fadeInAt = Math.max(startAt, fadeOutAt)
    const remaining = endAt - fadeInAt
    if (remaining <= 0.025) return
    try { this.next = this.startVoice(cursor, startAt, fadeInAt, Math.min(remaining, length / 3)) } catch {
      this.buffers.delete(next)
      this.failed.add(next)
    }
  }
}
