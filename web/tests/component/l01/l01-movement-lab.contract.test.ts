import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { l01Expected, l01Input } from '../../../../tests/fixtures/L01/movement-lab.trace'
import type { AuthoritativeSample, WireInterval } from './protocol'

const decimal = /^(0|-?[1-9][0-9]*)$/

describe('L01 typed experiment contract', () => {
  it('L01-K01 gives A/B the same explicit map, input, and network trace', () => {
    expect(l01Input.identity).toEqual({
      map_id: 'l01-corner-map-v2',
      input_trace_id: 'l01-input-v3',
      network_trace_id: 'l01-delivery-v6',
    })
    expect(l01Input.variants.map(({ id }) => id)).toEqual([
      'a-receive-time-40-20',
      'b-interval-cursor-40-20',
    ])
    expect(l01Input.faulted.delivery.map(({ kind }) => kind)).toEqual([
      'delay', 'batch', 'batch', 'jitter', 'repeat', 'drop', 'disconnect', 'reconnect', 'late', 'normal',
    ])
  })

  it('L01-K01 uses one string-integer JSON shape and identifies every interval', () => {
    const intervals = [...l01Input.baseline.intervals, ...l01Input.faulted.intervals]
    expect(new Set(intervals.map(({ id }) => id)).size).toBe(intervals.length)
    for (const interval of intervals) {
      expect(interval.id).not.toBe('')
      expect(interval.cursor).toMatch(decimal)
      expect(interval.duration_us).toMatch(decimal)
      expect(BigInt(interval.duration_us)).toBeGreaterThan(0n)
    }
    for (const value of numericConfigValues()) expect(value).toMatch(decimal)
    const faultedIDs = new Set(l01Input.faulted.intervals.map(({ id }) => id))
    for (const delivery of l01Input.faulted.delivery) {
      if (delivery.interval_id) expect(faultedIDs.has(delivery.interval_id), delivery.id).toBe(true)
    }
    const batch = l01Input.faulted.delivery.filter(({ batch_id: batchID }) => batchID === 'turn-batch')
    expect(batch.map(({ release_after_ms: release }) => release)).toEqual(['120', '120'])
    const jitter = l01Input.faulted.delivery.find(({ kind }) => kind === 'jitter')!
    expect(Number(jitter.base_after_ms) + Number(jitter.jitter_ms)).toBe(Number(jitter.release_after_ms))
    const baselineIDs = new Set(l01Input.baseline.intervals.map(({ id }) => id))
    for (const delivery of l01Input.constant_rtt.delivery) expect(baselineIDs.has(delivery.interval_id!), delivery.id).toBe(true)
  })

  it('L01-K02/SMT-02 derives a reachable start, wall, two turns, and stop without production movement code', () => {
    const actual = deriveIndependentBaseline(l01Input.baseline.intervals)
    expect(actual).toEqual(l01Expected.baseline.samples)
    expect(sumDurations(l01Input.baseline.intervals).toString()).toBe(l01Expected.calculation.intervalDurationSumUS)
    expect(actual.at(-1)?.position).toEqual(l01Expected.baseline.endpoint)
  })

  it('L01-K02 consistency controls reject impossible duration and endpoint arithmetic', () => {
    const short = l01Input.baseline.intervals.map((item) => ({ ...item }))
    short[0] = { ...short[0]!, duration_us: '50000' }
    expect(consistencyErrors(short, l01Expected.baseline.samples)).toContain('duration-sum')

    const impossible = l01Expected.baseline.samples.map((item) => ({ ...item, position: { ...item.position } }))
    impossible[impossible.length - 1]!.position.x = '999999'
    expect(consistencyErrors(l01Input.baseline.intervals, impossible)).toContain('geometry')
  })

  it('L01-K01 defines causal acknowledgement and reconnect policy without selecting production behavior', () => {
    expect(l01Input.temporal_policy).toEqual({
      id: 'l01-b0-causal-step-v1',
      server_step_us: '25000',
      horizon_us: '500000',
      holdback_us: '0',
      receive_apply_at: 'next-full-server-step',
      interval_cursor: {
        segment_quantum_us: '25000',
        max_pending_remaining_us: '200000',
        empty_head_policy: 'discard-step-budget-no-inferred-held',
        gap_policy: 'wait-without-banking',
        duplicate_policy: 'idempotent-exact-no-requeue',
        conflict_policy: 'same-cursor-content-conflict',
        disconnect_policy: 'cancel-observed-old-epoch-and-clear-held',
        horizon_policy: 'finalize-at-explicit-horizon',
      },
    })
    expect(l01Expected.faulted.intervalCursor.requiredPartial).toEqual({
      input_epoch: 'fault-e1', cursor: '1', interval_id: 'f-right-main', segment_id: 'f-right-main:0', applied_duration_us: '25000', complete: false,
    })
    expect(l01Expected.faulted.intervalCursor.faultedDeliveryEffects).toEqual([
      { deliveryID: 'd-right-delay', effect: 'cancelled_on_disconnect' },
      { deliveryID: 'd-left-batch', effect: 'window_expired' },
      { deliveryID: 'd-down-batch', effect: 'window_expired' },
      { deliveryID: 'd-down-jitter', effect: 'cancelled_on_disconnect' },
      { deliveryID: 'd-left-replay', effect: 'window_expired' },
      { deliveryID: 'd-late-old-epoch', effect: 'stale_epoch_ignored' },
      { deliveryID: 'd-stop-e2', effect: 'applied' },
    ])
    expect(l01Input.temporal_policy.interval_cursor).toMatchObject({
      empty_head_policy: 'discard-step-budget-no-inferred-held',
      gap_policy: 'wait-without-banking',
      disconnect_policy: 'cancel-observed-old-epoch-and-clear-held',
      horizon_policy: 'finalize-at-explicit-horizon',
    })
    expect(l01Input.faulted.input_epochs).toEqual(['fault-e1', 'fault-e2'])
    expect(l01Expected.faulted.common).toMatchObject({
      missingDeliveryID: 'd-up-drop',
      replayDeliveryID: 'd-left-replay',
      staleEpochDeliveryID: 'd-late-old-epoch',
    })
    expect(l01Input.movement.malicious_client_timestamp_us).toBe('9999999')
    expect(BigInt(l01Input.movement.malicious_client_timestamp_us)).toBeGreaterThan(BigInt(l01Input.movement.server_time_limit_us))
  })

  it('L01-K03 keeps 40/20 and buffers as experiment labels', () => {
    for (const variant of l01Input.variants) {
      expect(variant.label).toContain('experiment')
      expect(variant.simulation_hz).toBe('40')
      expect(variant.snapshot_hz).toBe('20')
      expect(variant.opponent_buffer_us).toBe('100000')
      expect(variant.max_extrapolation_us).toBe('40000')
    }
    expect(l01Input.constant_rtt).toMatchObject({
      profile_id: 'l01-constant-rtt-60ms-v1',
      label: expect.stringContaining('experiment'),
      one_way_delay_ms: '30',
      rtt_tolerance_ms: '30',
      input_event_tolerance_ms: '25',
    })
  })

  it('SMT-02 transports every baseline change under one constant-RTT profile', () => {
    let logicalAtMS = 0n
    for (const [index, delivery] of l01Input.constant_rtt.delivery.entries()) {
      expect(delivery.kind).toBe('constant-rtt')
      expect(BigInt(delivery.logical_at_ms!)).toBe(logicalAtMS)
      expect(BigInt(delivery.release_after_ms) - BigInt(delivery.logical_at_ms!)).toBe(30n)
      logicalAtMS += BigInt(l01Input.baseline.intervals[index]!.duration_us) / 1000n
    }
    expect(l01Expected.constantRTT.turnReferenceIDs).toHaveLength(5)
  })

  it('L01-K04 exposes only expectation-free input to the isolated Go test command', () => {
    const main = readFileSync(resolve(import.meta.dirname, '../../../../server/internal/lab/movement/testdata/cmd/l01-lab/main.go'), 'utf8')
    expect(main).toContain('movement-lab.input.json')
    expect(main).not.toContain('movement-lab.trace.ts')
    expect(JSON.stringify(l01Input)).not.toMatch(/expected|success|passed/i)
  })
})

function numericConfigValues(): string[] {
  return [
    l01Input.map.coordinate_units_per_cell,
    l01Input.map.origin_col,
    l01Input.map.origin_row,
    l01Input.map.width_cells,
    l01Input.map.height_cells,
    l01Input.movement.speed_units_per_second,
    l01Input.movement.server_time_limit_us,
    l01Input.temporal_policy.server_step_us,
    l01Input.temporal_policy.horizon_us,
    l01Input.temporal_policy.holdback_us,
    l01Input.temporal_policy.interval_cursor.segment_quantum_us,
    l01Input.temporal_policy.interval_cursor.max_pending_remaining_us,
    l01Input.movement.malicious_client_timestamp_us,
    l01Input.constant_rtt.one_way_delay_ms,
    l01Input.constant_rtt.rtt_tolerance_ms,
    l01Input.constant_rtt.input_event_tolerance_ms,
    l01Input.constant_rtt.settle_after_ms,
    l01Input.faulted.settle_after_ms,
    ...l01Input.variants.flatMap((item) => [item.simulation_hz, item.snapshot_hz, item.opponent_buffer_us, item.max_extrapolation_us]),
    ...l01Input.faulted.delivery.flatMap((item) => [item.release_after_ms, item.base_after_ms, item.jitter_ms].filter((value): value is string => value !== undefined)),
    ...l01Input.constant_rtt.delivery.flatMap((item) => [item.logical_at_ms, item.release_after_ms].filter((value): value is string => value !== undefined)),
  ]
}

function deriveIndependentBaseline(intervals: readonly WireInterval[]): AuthoritativeSample[] {
  const speed = BigInt(l01Input.movement.speed_units_per_second)
  let atUS = 0n
  let x = 0n
  let y = 0n
  const contacts: string[] = []
  const result: AuthoritativeSample[] = [baselineSample('baseline-start', atUS, x, y, '0', [], contacts)]

  for (const interval of intervals) {
    const distance = speed * BigInt(interval.duration_us) / 1_000_000n
    switch (interval.id) {
      case 'b-right-main':
        x += distance
        break
      case 'b-reverse-left':
        x -= distance
        break
      case 'b-turn-down': {
        y += distance
        break
      }
      case 'b-turn-right': {
        const align = 40_000n - y
        y += align
        x += distance - align
        break
      }
      case 'b-stop':
        break
      default:
        throw new Error(`unexpected baseline interval ${interval.id}`)
    }
    atUS += BigInt(interval.duration_us)
    result.push(baselineSample(`baseline-${referenceSuffix(interval.id)}`, atUS, x, y, interval.cursor, interval.held, contacts))
  }
  return result
}

function referenceSuffix(intervalID: string): string {
  return ({
    'b-right-main': 'right',
    'b-reverse-left': 'reverse',
    'b-turn-down': 'turn-down',
    'b-turn-right': 'turn-right',
    'b-stop': 'stop',
  } as const)[intervalID as 'b-right-main']
}

function baselineSample(referenceID: string, atUS: bigint, x: bigint, y: bigint, cursor: string, held: readonly string[], contacts: readonly string[]): AuthoritativeSample {
  return {
    scenario_id: 'baseline', reference_id: referenceID, at_us: atUS.toString(), position: { x: x.toString(), y: y.toString() }, input_epoch: 'baseline-e1', cursor, held: held as AuthoritativeSample['held'], contacts: [...contacts],
  }
}

function consistencyErrors(intervals: readonly WireInterval[], expected: readonly AuthoritativeSample[]): string[] {
  const errors: string[] = []
  if (sumDurations(intervals).toString() !== l01Expected.calculation.intervalDurationSumUS) errors.push('duration-sum')
  if (JSON.stringify(deriveIndependentBaseline(intervals)) !== JSON.stringify(expected)) errors.push('geometry')
  return errors
}

function sumDurations(intervals: readonly WireInterval[]): bigint {
  return intervals.reduce((total, item) => total + BigInt(item.duration_us), 0n)
}

function min(a: bigint, b: bigint): bigint { return a < b ? a : b }
