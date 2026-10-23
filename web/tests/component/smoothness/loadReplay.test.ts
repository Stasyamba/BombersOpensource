import { readFileSync } from 'node:fs'
import { gunzipSync } from 'node:zlib'
import { describe, expect, it } from 'vitest'
import { PlayableMotionRuntime, type MotionFrame, type MotionObservation } from '../../../src/game/runtime/playableMotion'

type Event = { kind: string; at_ms: number; sequence: number; at_us: number; grid: number; bombs: number[][]; players: [string, number, number, number, number, string[], boolean, number][]; direction: 'left' | 'right' | 'up' | 'down'; pressed: boolean; cursor: number }
type Case = { case_id: string; source_sha256: string; grids: [number, number, string][][]; events: Event[] }
const corpus = JSON.parse(gunzipSync(readFileSync(new URL('../../../../tests/fixtures/smoothness/load-cases.json.gz', import.meta.url))).toString()) as { cases: Case[] }

describe('preserved load scenarios through the working movement runtime', () => {
  for (const fixture of corpus.cases) it(fixture.case_id, () => {
    const observations: MotionObservation[] = []
    const runtime = new PlayableMotionRuntime('p0', value => observations.push(value))
    let frame: MotionFrame | undefined
    let renderCount = 0, inputs = 0, previousSnapshot = 0, maximumGap = 0
    for (const event of fixture.events) {
      if (event.kind === 'snapshot') {
        frame = { matchID: fixture.case_id, sequence: event.sequence, atUS: event.at_us,
          tiles: fixture.grids[event.grid]!.map(([x, y, kind]) => ({ x, y, kind })), bombs: event.bombs.map(([x, y]) => ({ x: x!, y: y! })),
          players: event.players.map(([name, x, y, speed, cursor, held, alive, carry]) => ({ name, x, y, speed, cursor, held, alive, carry })) }
        runtime.ingest(frame, event.at_ms)
        if (previousSnapshot) maximumGap = Math.max(maximumGap, event.at_ms - previousSnapshot)
        previousSnapshot = event.at_ms
      } else if (event.kind === 'input' && frame) {
        const accepted = runtime.input({ direction: event.direction, pressed: event.pressed }, frame, event.at_ms)
        expect(accepted?.cursor, `${fixture.case_id} cursor at ${event.at_ms}`).toBe(event.cursor)
        inputs++
      } else if (event.kind === 'render' && frame) {
        const rendered = runtime.render(frame, event.at_ms)
        for (const point of [rendered.own, ...rendered.opponents.values()]) if (point) {
          expect(Number.isFinite(point.x) && Number.isFinite(point.y)).toBe(true)
          expect(point.x).toBeGreaterThanOrEqual(0); expect(point.x).toBeLessThanOrEqual(16)
          expect(point.y).toBeGreaterThanOrEqual(0); expect(point.y).toBeLessThanOrEqual(10)
        }
        runtime.commit(rendered)
        renderCount++
      }
    }
    expect(renderCount).toBeGreaterThan(20); expect(inputs).toBeGreaterThan(0)
    expect(fixture.source_sha256).toMatch(/^[a-f0-9]{64}$/)
    if (fixture.case_id === 'transient-snapshot-gap') {
      expect(maximumGap).toBeGreaterThan(2200)
      expect(observations.some(value => value.kind === 'clock-reanchor')).toBe(true)
    }
    const now = fixture.events.at(-1)!.at_ms + 1
    const input = fixture.events.filter(event => event.kind === 'input').at(-1)!
    runtime.input({ direction: input.direction, pressed: false }, frame!, now)
    const stop = runtime.render(frame!, now + 1).own
    expect(runtime.render(frame!, now + 200).own).toEqual(stop)
  })
})
