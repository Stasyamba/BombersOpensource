import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import manifest from '../../../../audio/battle-music.json'
import { BattleMusic, battleMusicMatch } from '../../../src/ui/original/battleMusic'

class Param {
  value = 0
  curves: { values: Float32Array; time: number; duration: number }[] = []
  cancelScheduledValues() {}
  setValueAtTime(value: number) { this.value = value }
  setTargetAtTime(value: number) { this.value = value }
  linearRampToValueAtTime(value: number) { this.value = value }
  setValueCurveAtTime(values: Float32Array, time: number, duration: number) { this.curves.push({ values, time, duration }) }
}

class Gain {
  gain = new Param()
  connect() {}
  disconnect() {}
}

class Source {
  disconnected = false
  gain?: Gain
  starts?: number
  offset?: number
  duration?: number
  onended?: () => void
  private timer?: ReturnType<typeof setTimeout>
  connect(gain: Gain) { this.gain = gain }
  disconnect() { this.disconnected = true }
  start(at: number, offset: number, duration: number) {
    this.starts = at
    this.offset = offset
    this.duration = duration
    this.stop(at + duration)
  }
  stop(at = 0) {
    clearTimeout(this.timer)
    this.timer = setTimeout(() => this.onended?.(), Math.max(0, Math.ceil(at * 1000 - Date.now())))
  }
}

class Context extends EventTarget {
  sources: Source[] = []
  state = 'suspended'
  run = true
  resumes = 0
  destination = {}
  get currentTime() { return Date.now() / 1000 }
  createGain() { return new Gain() }
  createBufferSource() { const source = new Source(); this.sources.push(source); return source }
  setState(state: string) { this.state = state; this.dispatchEvent(new Event('statechange')) }
  resume() {
    this.resumes++
    if (!this.run) return new Promise<void>(() => {})
    this.setState('running')
    return Promise.resolve()
  }
  close() { this.setState('closed'); return Promise.resolve() }
}

const buffer = (duration = 200) => ({ duration }) as AudioBuffer
async function step(seconds = 0) { await vi.advanceTimersByTimeAsync(seconds * 1000) }
function setup(load = vi.fn(async (_ctx: AudioContext, _track: typeof manifest.tracks[number], _signal: AbortSignal) => buffer()),
               random = vi.fn().mockReturnValue(0.999).mockReturnValueOnce(0)) {
  const context = new Context()
  const music = new BattleMusic(manifest.tracks, () => context as unknown as AudioContext, load, random)
  music.setLevel(manifest.default_level)
  return { context, load, music, random }
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(0)
  vi.stubGlobal('window', { setTimeout, clearTimeout })
})
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals() })

describe('battle soundtrack', () => {
  it('opens only for authoritative playing including spectators', () => {
    const playing = { phase: 'playing', match_id: 'A', players: [{ alive: false }] }
    expect(battleMusicMatch('playing', 'A', playing, true, 'connected')).toBe('A')
    for (const phase of ['rooms', 'gathering', 'countdown', 'result'])
      expect(battleMusicMatch(phase, 'A', playing, true, 'connected')).toBeUndefined()
    expect(battleMusicMatch('playing', 'B', playing, true, 'connected')).toBeUndefined()
    expect(battleMusicMatch('playing', 'A', { ...playing, phase: 'result' }, true, 'connected')).toBeUndefined()
    for (const connection of ['conflict', 'incompatible'])
      expect(battleMusicMatch('playing', 'A', playing, true, connection)).toBeUndefined()
    expect(battleMusicMatch('playing', 'A', playing, false, 'connected')).toBeUndefined()
  })

  it('follows the audio clock through each overlap including the 12 to 07 wrap', async () => {
    const { context, load, music } = setup()
    music.setMatch('A')
    await step()
    expect(load).not.toHaveBeenCalled()
    music.unlock()
    await step()
    for (const index of Array.from({ length: 4 }, (_, value) => value)) {
      const current = context.sources[index]
      await step(current.starts! + current.duration! - context.currentTime - 0.7)
      const incoming = context.sources[index + 1]
      const [incomingFade, outgoingFade] = [incoming.gain!.gain.curves[0], current.gain!.gain.curves.at(-1)!]
      expect(incomingFade.time).toBeCloseTo(outgoingFade.time, 5)
      expect(incomingFade.duration).toBeCloseTo(1.5, 5)
      expect(outgoingFade.duration).toBeCloseTo(1.5, 5)
      expect(incomingFade.values.at(-1)).toBeGreaterThan(incomingFade.values[0])
      expect(outgoingFade.values.at(-1)).toBe(0)
      expect(incoming.starts).toBeCloseTo(outgoingFade.time - (index === 3 ? 5.8 : 0), 5)
      expect(context.sources.filter(voice => !voice.disconnected)).toHaveLength(2)
      await step(0.8)
      expect(current.disconnected).toBe(true)
    }
    expect(load.mock.calls.map(call => call[1].output)).toEqual([
      'battle-v07.mp3', 'battle-v09.mp3', 'battle-v11.mp3', 'battle-v12.mp3', 'battle-v07.mp3',
    ])
    music.dispose()
  })

  it('fades out, resumes the same match on recovery and stops synchronously when hidden or muted', async () => {
    const { context, music, random } = setup()
    music.unlock()
    music.setMatch('A')
    await step(9)
    music.setMatch(undefined)
    expect(context.sources[0].disconnected).toBe(false)
    await step(0.25)
    expect(context.sources[0].disconnected).toBe(true)
    music.setMatch('A')
    expect(random).toHaveBeenCalledTimes(3)
    expect(context.sources[1].offset).toBeCloseTo(8.985, 3)
    await step(2)
    music.setForeground(false)
    expect(context.sources[1].disconnected).toBe(true)
    music.setForeground(true)
    expect(context.sources[2].offset).toBeGreaterThan(10)
    music.setLevel(0)
    expect(context.sources[2].disconnected).toBe(true)
    music.setLevel(60)
    expect(context.sources[3].offset).toBe(context.sources[2].offset)
    music.dispose()
  })

  it('shuffles on a new match and starts the next match at zero without the previous starter', async () => {
    const values = [0.3, 0, 0, 0.6, 0.999, 0.999]
    const random = vi.fn(() => values.shift() ?? 0.999)
    const { context, music, load } = setup(undefined, random)
    music.unlock()
    music.setMatch('A')
    await step(9)
    expect(load.mock.calls[0][1].output).toBe('battle-v09.mp3')
    expect(context.sources[0].offset).toBe(0)
    music.setMatch('A')
    music.setForeground(false)
    music.setForeground(true)
    expect(random).toHaveBeenCalledTimes(3)
    music.setMatch('B')
    await step()
    expect(load.mock.calls[1][1].output).toBe('battle-v11.mp3')
    expect(context.sources.at(-1)?.offset).toBe(0)
    expect(random).toHaveBeenCalledTimes(6)
    music.dispose()
  })

  it('retries delivery of a temporarily unavailable playlist without reshuffling the match', async () => {
    const load = vi.fn().mockRejectedValue(new Error('not connected'))
    const { context, music, random } = setup(load)
    music.unlock()
    music.setMatch('A')
    await step()
    expect(load).toHaveBeenCalledTimes(4)
    expect(context.sources).toHaveLength(0)
    music.setMatch(undefined)
    load.mockResolvedValue(buffer())
    music.setMatch('A')
    await step()
    expect(random).toHaveBeenCalledTimes(3)
    expect(context.sources).toHaveLength(1)
    music.dispose()
  })

  it('uses the configured start and keeps one decoded track across repeated loops', async () => {
    const context = new Context()
    const load = vi.fn().mockResolvedValue(buffer(5))
    const track = { ...manifest.tracks[0], start_seconds: 1, intro_preroll_seconds: 0, end_seconds: 5 }
    const music = new BattleMusic([track], () => context as unknown as AudioContext, load)
    music.setLevel(manifest.default_level)
    music.unlock()
    music.setMatch('A')
    await step(10)
    expect(context.sources.length).toBeGreaterThan(2)
    expect(context.sources.every(source => source.offset === 1)).toBe(true)
    expect(load).toHaveBeenCalledTimes(1)
    music.dispose()
  })

  it('cancels stale loading and starts only the latest eligible match when decode finishes', async () => {
    const pending: { signal: AbortSignal; finish: (value: AudioBuffer) => void }[] = []
    const load = vi.fn((_ctx, _track, signal: AbortSignal) => new Promise<AudioBuffer>(finish => pending.push({ signal, finish })))
    const { context, music } = setup(load)
    music.unlock()
    music.setMatch('A')
    music.setMatch(undefined)
    music.setMatch('B')
    music.setForeground(false)
    expect(pending).toHaveLength(1)
    expect(pending[0].signal.aborted).toBe(true)
    pending[0].finish(buffer())
    await step()
    expect(context.sources).toHaveLength(0)
    music.setForeground(true)
    expect(pending).toHaveLength(2)
    pending[1].finish(buffer())
    await step()
    expect(context.sources).toHaveLength(1)
    expect(load.mock.calls[0][1].output).not.toBe(load.mock.calls[1][1].output)
    music.dispose()
  })

  it('lets a later gesture recover from a suspended context with a pending resume', async () => {
    const { context, music } = setup()
    music.unlock()
    music.setMatch('A')
    await step()
    music.setForeground(false)
    context.setState('suspended')
    context.run = false
    music.setForeground(true)
    const count = context.resumes
    await step()
    expect(context.state).toBe('suspended')
    context.run = true
    music.unlock()
    expect(context.resumes).toBe(count + 1)
    expect(context.state).toBe('running')
    expect(context.sources).toHaveLength(2)
    music.dispose()
  })

  it('skips an unavailable track with no retry spin', async () => {
    const load = vi.fn().mockRejectedValueOnce(new Error('decode failed')).mockResolvedValue(buffer())
    const { music, context } = setup(load)
    music.unlock()
    music.setMatch('A')
    await step()
    expect(load).toHaveBeenCalledTimes(2)
    expect(context.sources).toHaveLength(1)
    expect(context.sources[0].offset).toBe(0.35)
    music.dispose()
  })
})
