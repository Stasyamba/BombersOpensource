import { describe, expect, it } from 'vitest'
import { TraceBuffer, type TraceHeader } from '../../../src/telemetry/playable/traceBuffer'
import { POLICY_ID, SCHEMA_ID } from '../../../src/telemetry/playable/types'

const header: TraceHeader = { schema_id: SCHEMA_ID, policy_id: POLICY_ID, client_run_id: 'test-run-123456789', match_id: 'test-match', server_epoch_id: 'epoch', client_version: 'test', server_version: 'test' }
const limits = { beforeMS: 5000, afterMS: 3000, intervalMS: 60_000, memoryBytes: 32_000, maxEvents: 200, decodedBytes: 24_000 }

describe('threshold trace ring and throttle', () => {
  it('keeps the pre-trigger checkpoint and post-trigger evidence', () => {
    const ring = new TraceBuffer(limits)
    ring.record({ at_ms: 0, kind: 'checkpoint', data: { world: 0 } })
    ring.record({ at_ms: 2000, kind: 'render', data: [1, 2] })
    expect(ring.trigger(header, 2200, ['stale_world'])).toBe(true)
    ring.record({ at_ms: 4400, kind: 'snapshot', data: [1, 50_000] })
    const trace = ring.record({ at_ms: 5200, kind: 'render', data: [1, 3] })!
    expect(trace).toMatchObject({ replayable: true, start_ms: 0, end_ms: 5200, dropped_events: 0 })
    expect(trace.events.map(item => item.kind)).toEqual(['checkpoint', 'render', 'incident', 'snapshot', 'render'])
    expect(ring.trigger(header, 5201, ['visible_jump'])).toBe(false)
    expect(ring.trigger(header, 62_200, ['visible_jump'])).toBe(true)
  })
  it('caps a storm and reports lost evidence without claiming replayability', () => {
    const ring = new TraceBuffer({ ...limits, maxEvents: 10 })
    ring.record({ at_ms: 0, kind: 'checkpoint', data: 0 })
    for (let i = 1; i < 100; i++) ring.record({ at_ms: i, kind: 'render', data: i })
    expect(ring.eventCount).toBe(10)
    expect(ring.memoryBytes).toBeLessThan(limits.memoryBytes)
    ring.trigger(header, 100, ['frame_gap'])
    ring.noteDropped(3)
    const trace = ring.finish(true)!
    expect(trace.partial).toBe(true)
    expect(trace.replayable).toBe(false)
    expect(trace.dropped_events).toBeGreaterThanOrEqual(3)
  })
  it('merges concurrent reasons without spawning additional captures', () => {
    const ring = new TraceBuffer(limits)
    ring.record({ at_ms: 0, kind: 'checkpoint', data: 0 })
    expect(ring.trigger(header, 1000, ['visible_jump'])).toBe(true)
    expect(ring.trigger(header, 1001, ['frame_gap'])).toBe(false)
    expect(ring.finish()!.incident.reasons).toEqual(['visible_jump', 'frame_gap'])
  })
})
