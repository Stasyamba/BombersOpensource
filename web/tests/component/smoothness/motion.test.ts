import { describe, expect, it } from 'vitest'
import { PlayableMotionRuntime, type MotionFrame, type MotionObservation, type MotionPlayer } from '../../../src/game/runtime/playableMotion'

function player(name: string, x = 5): MotionPlayer { return { name, x, y: 5, speed: 2500, cursor: 0, held: [], alive: true, carry: 0 } }
function frame(atUS = 0, sequence = 1): MotionFrame {
  return { matchID: 'match', sequence, atUS, bombs: [], tiles: Array.from({ length: 187 }, (_, i) => ({ x: i % 17, y: Math.floor(i / 17), kind: 'floor' })), players: [player('Own'), player('Other', 10)] }
}

describe('working motion runtime smoothness regressions', () => {
  it('keeps movement identical with diagnostics enabled and disabled across a stalled world', () => {
    const runtimes = [new PlayableMotionRuntime('Own'), new PlayableMotionRuntime('Own', () => {})]
    const initial = frame()
    for (const runtime of runtimes) {
      runtime.commit(runtime.ingest(initial, 0))
      runtime.input({ direction: 'right', pressed: true }, initial, 10)
    }
    let current = initial
    for (const now of [20, 50, 100, 500, 2200, 2210, 2230, 2280]) {
      if (now === 2210) {
        current = frame(50_000, 2)
        for (const runtime of runtimes) runtime.ingest(current, now)
      }
      const rendered = runtimes.map(runtime => runtime.render(current, now))
      expect(rendered[0]!.own).toEqual(rendered[1]!.own)
      expect(rendered[0]!.opponents).toEqual(rendered[1]!.opponents)
      expect(rendered[0]!.atUS).toBe(rendered[1]!.atUS)
      runtimes.forEach((runtime, index) => runtime.commit(rendered[index]!))
      if (now === 500) for (const runtime of runtimes) runtime.input({ direction: 'right', pressed: false }, current, now)
    }
  })
  it('records comparisons and zero errors at the real confirmation reference', () => {
    const seen: MotionObservation[] = []
    const runtime = new PlayableMotionRuntime('Own', observation => seen.push(observation))
    runtime.ingest(frame(), 0)
    runtime.ingest(frame(50_000, 2), 50)
    const comparison = seen.find(value => value.kind === 'comparison')!
    expect(comparison).toMatchObject({ kind: 'comparison', known: true, atUS: 50_000n, cursor: 0n, targetUS: 50_000n,
      predicted: { x: 200_000n, y: 200_000n }, authoritative: { x: 200_000n, y: 200_000n } })
  })
  it('resumes new local input immediately when the world returns behind the capped prediction', () => {
    const seen: MotionObservation[] = []
    const runtime = new PlayableMotionRuntime('Own', observation => seen.push(observation))
    const initial = frame()
    runtime.ingest(initial, 0)
    runtime.render(initial, 2200)
    const resumed = frame(50_000, 2)
    const before = runtime.ingest(resumed, 2201.4)
    expect(runtime.input({ direction: 'right', pressed: true }, resumed, 2210)).toMatchObject({ cursor: 1 })
    const after = runtime.render(resumed, 2230)
    expect(after.own!.x).toBeGreaterThan(before.own!.x)
    expect(after.generation).toBeGreaterThan(1)
    expect(seen.some(value => value.kind === 'clock-reanchor')).toBe(true)
    expect(seen.find(value => value.kind === 'comparison')).toMatchObject({ known: false, reason: 'clock_generation_changed' })
  })
  it('stops released input during a gap and does not restore the acknowledged old hold', () => {
    const runtime = new PlayableMotionRuntime('Own')
    const initial = frame()
    runtime.ingest(initial, 0)
    runtime.input({ direction: 'right', pressed: true }, initial, 10)
    runtime.render(initial, 500)
    const release = runtime.input({ direction: 'right', pressed: false }, initial, 1800)!
    const stopped = runtime.render(initial, 1900).own
    expect(runtime.render(initial, 2200).own).toEqual(stopped)
    const resumed = frame(50_000, 2)
    resumed.players[0] = { ...player('Own', 5.125), cursor: release.cursor, held: [] }
    const atReturn = runtime.ingest(resumed, 2201)
    expect(runtime.render(resumed, 2240).own).toEqual(atReturn.own)
  })
  it('accepts a server cursor applied before the client estimated time without fabricating a raw zero', () => {
    const seen: MotionObservation[] = []
    const runtime = new PlayableMotionRuntime('Own', observation => seen.push(observation))
    const initial = frame()
    runtime.ingest(initial, 0)
    runtime.input({ direction: 'right', pressed: true }, initial, 100)
    const confirmed = frame(50_000, 2)
    confirmed.players[0] = { ...player('Own', 5.125), cursor: 1, held: ['right'] }
    runtime.ingest(confirmed, 120)
    expect(seen.find(value => value.kind === 'comparison')).toMatchObject({ known: false, reason: 'input_application_time_unknown' })
    expect(runtime.render(confirmed, 150).own!.x).toBeGreaterThan(5.125)
  })
  it('interpolates the actual two-leg corner path', () => {
    const runtime = new PlayableMotionRuntime('Own')
    const initial = frame()
    initial.players[1] = player('Other', 5)
    runtime.ingest(initial, 0)
    const next = frame(200_000, 2)
    next.players[1] = { ...player('Other', 6), y: 6, held: ['down'], path_complete: true, path: [
      { from_us: 0, to_us: 100_000, from_x: 200_000, from_y: 200_000, to_x: 240_000, to_y: 200_000 },
      { from_us: 100_000, to_us: 200_000, from_x: 240_000, from_y: 200_000, to_x: 240_000, to_y: 240_000 },
    ] }
    const rendered = runtime.ingest(next, 200)
    expect(rendered.opponents.get('Other')).toEqual({ x: 6, y: 5 })
    expect(runtime.render(next, 250).opponents.get('Other')).toEqual({ x: 6, y: 5.5 })
  })
  it('rejects malformed path fields without freezing the client or claiming known history', () => {
    const seen: MotionObservation[] = []
    const runtime = new PlayableMotionRuntime('Own', value => seen.push(value))
    const first = runtime.ingest(frame(), 0)
    runtime.commit(first)
    const next = frame(50_000, 2)
    next.players[1] = { ...player('Other', 10.125), held: ['right'], path_complete: true, path: [{}] as MotionPlayer['path'] }
    expect(() => runtime.ingest(next, 50)).not.toThrow()
    expect(seen.some(value => value.kind === 'path-rejected')).toBe(true)
    expect(runtime.render(next, 60).opponentDiagnostics.get('Other')?.pathKnown).toBe(false)
  })
  it('does not expose names or unrelated wire fields in checkpoints', () => {
    const runtime = new PlayableMotionRuntime('Own')
    const initial = { ...frame(), winner: 'Own', bombs: [{ x: 1, y: 1, owner: 'Other' }] }
    runtime.ingest(initial, 0)
    const serialized = JSON.stringify(runtime.checkpoint(), (_key, value) => typeof value === 'bigint' ? String(value) : value)
    expect(serialized).not.toContain('Own')
    expect(serialized).not.toContain('Other')
    expect(serialized).not.toContain('winner')
    expect(serialized).not.toContain('owner')
  })
})
