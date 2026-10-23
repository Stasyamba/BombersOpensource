import { describe, expect, it } from 'vitest'
import { QualityTimeline } from '../../../src/telemetry/playable/quality'

describe('quality seconds', () => {
  it('counts overlapping defects once and retains each reason', () => {
    const q = new QualityTimeline(0)
    q.advance(400, { eligible: true, known: true })
    q.incident(['visible_jump', 'path_violation'])
    q.advance(1000, { eligible: true, known: true })
    const result = q.take()
    expect(result.bad_ms).toBe(1000)
    expect(result.good_ms).toBe(0)
    expect(result.reason_counts.visible_jump).toBe(1)
    expect(result.reason_counts.path_violation).toBe(1)
  })
  it('accounts for all seconds crossed by a stalled main thread', () => {
    const q = new QualityTimeline(0)
    q.advance(600, { eligible: true, known: true })
    q.advance(2800, { eligible: true, known: true, reasons: ['frame_gap'] })
    q.advance(3000, { eligible: true, known: true })
    const result = q.take()
    expect(result.bad_ms).toBe(3000)
    expect(result.reason_counts.frame_gap).toBe(3)
  })
  it('does not classify missing observations or hidden time as smooth', () => {
    const q = new QualityTimeline(100)
    q.advance(1000, { eligible: true, known: false })
    q.advance(2000, { eligible: false, known: true })
    q.advance(2500, { eligible: true, known: true })
    const result = q.finish()
    expect(result).toMatchObject({ unknown_ms: 900, hidden_ms: 1000, good_ms: 500, bad_ms: 0, eligible_ms: 1400 })
  })
  it('keeps a partial second across upload windows', () => {
    const q = new QualityTimeline(100)
    q.advance(990, { eligible: true, known: true })
    expect(q.take().eligible_ms).toBe(0)
    q.incident(['input_late'])
    q.advance(1000, { eligible: true, known: false })
    expect(q.take()).toMatchObject({ bad_ms: 900, unknown_ms: 0, eligible_ms: 900 })
  })
  it('handles an hours-long pause without per-frame or per-second work', () => {
    const q = new QualityTimeline(0)
    q.advance(3_600_000, { eligible: true, known: false, reasons: ['frame_gap'] })
    const result = q.take()
    expect(result.bad_ms).toBe(3_600_000)
    expect(result.reason_counts.frame_gap).toBe(3600)
  })
})
