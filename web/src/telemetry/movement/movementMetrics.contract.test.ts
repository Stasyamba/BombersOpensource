import { describe, expect, expectTypeOf, it } from 'vitest'

import {
  createMovementMetrics,
  MovementMetricsError,
  type CounterName,
  type MetricName,
  type MovementMetricConfig,
  type MovementMetricSnapshot,
  type MovementObservation,
} from './movementMetrics'
import {
  browserHarnessContract,
  candidateConfig,
  expectedSnapshots,
  invalidHistogramDefinitions,
  movementMetricsContract,
  rawScenarios,
  samplingConfig,
} from '../../../../tests/fixtures/W09/movement-metrics-contract'

function collector(config: MovementMetricConfig = candidateConfig) {
  return createMovementMetrics({ ...config, detailPolicy: { ...config.detailPolicy } })
}

function observeAll(observations: readonly MovementObservation[], config: MovementMetricConfig = candidateConfig) {
  const instance = collector(config)
  for (const observation of observations) instance.observeBatch({ actorId: observation.actorId, updateId: observation.updateId, observations: [observation] })
  return instance.snapshot()
}

function counter(snapshot: MovementMetricSnapshot, name: CounterName): number {
  return snapshot.counters.find((item) => item.name === name)?.value ?? 0
}

function histogram(snapshot: MovementMetricSnapshot, name: MetricName) {
  return snapshot.histograms.find((item) => item.name === name) ?? { name, unit: 'cells' as const, bounds: [], bucketCounts: [], count: 0, sum: 0, max: 0 }
}

function expectHistogram(snapshot: MovementMetricSnapshot, name: MetricName, values: readonly number[]) {
  const actual = histogram(snapshot, name)
  expect(actual.count).toBe(values.length)
  expect(actual.sum).toBeCloseTo(values.reduce((sum, value) => sum + value, 0))
  expect(actual.max).toBeCloseTo(values.length === 0 ? 0 : Math.max(...values))
}

describe('W09 client movement metrics public contract', () => {
  it('publishes raw world, frame, input, and network observations with local snapshot outputs', () => {
    expect(movementMetricsContract.version).toBe('w09-movement-metrics/v2')
    expect(movementMetricsContract.units).toEqual({
      coordinates: 'world_units',
      coordinateUnitsPerCell: 40_000n,
      logicalTime: 'microseconds',
      browserTime: 'milliseconds-monotonic',
      distances: 'cells',
      network: 'milliseconds-local-or-estimate-with-uncertainty',
    })
    expect(movementMetricsContract.limits).toMatchObject({
      noProductionThreshold: true,
      noProductionFrameBudget: true,
      noTransportOrDelivery: true,
      inputToRenderIsPhysicalPixelLatency: false,
    })
    expectTypeOf<MovementObservation>().toMatchTypeOf<{ actorId: string; updateId: string; kind: string }>()
    expectTypeOf<MovementMetricSnapshot>().toMatchTypeOf<{
      histograms: readonly unknown[]
      counters: readonly unknown[]
      classifications: readonly unknown[]
      incidents: readonly unknown[]
    }>()
  })

  it('W09 histogram boundary contract keeps zero, exact bounds, overflow, units, and non-cumulative counts observable', () => {
    const snapshot = observeAll(rawScenarios.histogramBoundaries)
    const expected = expectedSnapshots.histogramBoundaries
    const actual = histogram(snapshot, 'prediction_error_cells')
    expect(actual).toEqual(expected.aggregate)
    expect(actual.bucketCounts.reduce((sum, value) => sum + value, 0)).toBe(actual.count)
    expect(snapshot.classifications).toContainEqual(expected.unknown)
  })

  it('W09-K01 MET-01 measures raw comparable prediction error, smooth correction, and rebase from actual inputs', () => {
    const snapshot = observeAll(rawScenarios.ownPredictionAndRebase)
    const expected = expectedSnapshots.ownPredictionAndRebase
    expectHistogram(snapshot, 'prediction_error_cells', expected.histograms.prediction_error_cells)
    expectHistogram(snapshot, 'prediction_rebase_cells', expected.histograms.prediction_rebase_cells)
    expectHistogram(snapshot, 'render_correction_cells', expected.histograms.render_correction_cells)
    expect(counter(snapshot, 'render_correction_total')).toBe(expected.counters.render_correction_total)
    expect(snapshot.classifications).toContainEqual(expected.classifications[0])
  })

  it('W09-K01 MET-06 marks mismatched time/cursor unknown without a zero error, then measures a corrected comparable history', () => {
    const snapshot = observeAll(rawScenarios.incomparableThenComparable)
    const expected = expectedSnapshots.incomparableThenComparable
    expect(counter(snapshot, 'prediction_comparison_unknown_total')).toBe(expected.counters.prediction_comparison_unknown_total)
    expectHistogram(snapshot, 'prediction_error_cells', expected.histograms.prediction_error_cells)
    expect(snapshot.classifications).toEqual(expect.arrayContaining([...expected.classifications]))
  })

  it('W09-K01 MET-02 measures wrong opponent discontinuity/residual and a shared incident without an authoritative correction', () => {
    const snapshot = observeAll(rawScenarios.wrongOpponentRender)
    const expected = expectedSnapshots.wrongOpponentRender
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
    for (const [name, bucket] of Object.entries(expected.buckets) as Array<[MetricName, { unit: 'cells'; bounds: readonly number[]; bucketCounts: readonly number[] }]>) {
      const actual = histogram(snapshot, name)
      expect({ unit: actual.unit, bounds: actual.bounds, bucketCounts: actual.bucketCounts }).toEqual(bucket)
      expect(actual.bucketCounts.reduce((sum, value) => sum + value, 0)).toBe(actual.count)
    }
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expect(snapshot.incidents).toHaveLength(1)
    expect(snapshot.incidents[0]).toMatchObject(expected.incident)
  })

  it('W09-K01/K02 MET-03 detects an injected diagonal through the supplied blocked topology', () => {
    const snapshot = observeAll(rawScenarios.diagonalCorner)
    const expected = expectedSnapshots.diagonalCorner
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expect(snapshot.incidents).toHaveLength(1)
    expect(snapshot.incidents[0]).toMatchObject(expected.incident)
  })

  it('W09-A2 detects an open-topology diagonal chord that departs from the supplied L path while preserving zero endpoint residual', () => {
    const snapshot = observeAll(rawScenarios.openTopologyChord)
    const expected = expectedSnapshots.openTopologyChord
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
  })

  it('W09-A2 does not flag the two legal axis segments of the supplied open-topology L path', () => {
    const snapshot = observeAll(rawScenarios.openTopologyLegalL)
    const expected = expectedSnapshots.openTopologyLegalL
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
  })

  it('W09-C2-1 accepts one straight chord covered by two adjacent collinear allowed segments', () => {
    const snapshot = observeAll(rawScenarios.collinearAllowedRun)
    const expected = expectedSnapshots.collinearAllowedRun
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
    expect(snapshot.incidents).toEqual(expected.incidents)
  })

  it('W09-C2-T1 rejects a collinear allowed-segment set that leaves the middle of the chord uncovered', () => {
    const snapshot = observeAll(rawScenarios.disconnectedCollinearRun)
    const expected = expectedSnapshots.disconnectedCollinearRun
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
    expect(snapshot.incidents).toHaveLength(expected.incidents.length)
    expect(snapshot.incidents).toMatchObject(expected.incidents)
  })

  it('W09-K02 MET-08 keeps axis corner, bomb stop, and camera/scale/resize/background world-anchor transitions error-free', () => {
    const snapshot = observeAll(rawScenarios.legalRenderAndTransitions)
    const expected = expectedSnapshots.legalRenderAndTransitions
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
  })

  it.each([
    ['two-axis corner', rawScenarios.legalTwoAxisCorner],
    ['visible camera motion', rawScenarios.visibleCameraMotion],
    ['visible resize and scale', rawScenarios.visibleResizeScale],
    ['background entry', rawScenarios.backgroundEntry],
    ['background return', rawScenarios.backgroundReturn],
  ] as const)('W09-K02 MET-08 keeps a legal %s out of jump and path-violation output', (_name, observations) => {
    const snapshot = observeAll(observations)
    const expected = expectedSnapshots.legalIndependentTransition
    expect(counter(snapshot, 'render_path_violation_total')).toBe(expected.counters.render_path_violation_total)
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
  })

  it('W09-K01 MET-04/MET-05 records a 100 ms frame gap without LoAF plus underflow, extrapolation, hold, and recovery', () => {
    const snapshot = observeAll(rawScenarios.frameAndRecovery)
    const expected = expectedSnapshots.frameAndRecovery
    for (const [name, values] of Object.entries(expected.histograms) as Array<[MetricName, readonly number[]]>) {
      expectHistogram(snapshot, name, values)
    }
    for (const [name, value] of Object.entries(expected.counters) as Array<[CounterName, number]>) {
      expect(counter(snapshot, name)).toBe(value)
    }
  })

  it('W09-K01 MET-04 keeps base frame measurement and also records a positive LoAF observation', () => {
    const snapshot = observeAll(rawScenarios.positiveLoAF)
    const expected = expectedSnapshots.positiveLoAF
    for (const [name, values] of Object.entries(expected.histograms) as Array<[MetricName, readonly number[]]>) {
      expectHistogram(snapshot, name, values)
    }
    for (const [name, value] of Object.entries(expected.counters) as Array<[CounterName, number]>) {
      expect(counter(snapshot, name)).toBe(value)
    }
  })

  it('W09-K03 preserves counts and histograms when the detail cap suppresses the second distinct incident', () => {
    const snapshot = observeAll(rawScenarios.detailCap)
    const expected = expectedSnapshots.detailCap
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
    for (const [name, bucket] of Object.entries(expectedSnapshots.detailSamplingBuckets) as Array<[MetricName, { unit: 'cells'; bounds: readonly number[]; bucketCounts: readonly number[] }]>) {
      const actual = histogram(snapshot, name)
      expect({ unit: actual.unit, bounds: actual.bounds, bucketCounts: actual.bucketCounts }).toEqual(bucket)
      expect(actual.bucketCounts.reduce((sum, value) => sum + value, 0)).toBe(actual.count)
    }
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expect(counter(snapshot, 'telemetry_dropped_details_total')).toBe(expected.counters.telemetry_dropped_details_total)
    expect(snapshot.incidents).toHaveLength(expected.incidents.length)
    for (const incident of expected.incidents) expect(snapshot.incidents).toContainEqual(expect.objectContaining(incident))
    expect(new Set(snapshot.incidents.map((incident) => incident.id)).size).toBe(expected.incidents.length)
  })

  it('W09-K03 preserves all totals and detector histograms when sampling alone suppresses the middle detail', () => {
    const snapshot = observeAll(rawScenarios.detailCap, samplingConfig)
    const expected = expectedSnapshots.detailSamplingOnly
    expectHistogram(snapshot, 'render_discontinuity_cells', expected.histograms.render_discontinuity_cells)
    expectHistogram(snapshot, 'render_residual_cells', expected.histograms.render_residual_cells)
    for (const [name, bucket] of Object.entries(expectedSnapshots.detailSamplingBuckets) as Array<[MetricName, { unit: 'cells'; bounds: readonly number[]; bucketCounts: readonly number[] }]>) {
      const actual = histogram(snapshot, name)
      expect({ unit: actual.unit, bounds: actual.bounds, bucketCounts: actual.bucketCounts }).toEqual(bucket)
      expect(actual.bucketCounts.reduce((sum, value) => sum + value, 0)).toBe(actual.count)
    }
    expect(counter(snapshot, 'visible_jump_total')).toBe(expected.counters.visible_jump_total)
    expect(counter(snapshot, 'telemetry_dropped_details_total')).toBe(expected.counters.telemetry_dropped_details_total)
    expect(snapshot.incidents).toHaveLength(expected.incidents.length)
    for (const incident of expected.incidents) expect(snapshot.incidents).toContainEqual(expect.objectContaining(incident))
    expect(new Set(snapshot.incidents.map((incident) => incident.id)).size).toBe(expected.incidents.length)
  })

  it('W09-K04 records handler-to-first-rAF proxy and local/estimated network observations without selecting production thresholds', () => {
    const snapshot = observeAll(rawScenarios.inputAndNetwork)
    const expected = expectedSnapshots.inputAndNetwork
    for (const [name, values] of Object.entries(expected.histograms) as Array<[MetricName, readonly number[]]>) {
      expectHistogram(snapshot, name, values)
    }
    expect(counter(snapshot, 'snapshot_epoch_unknown_total')).toBe(expected.counters.snapshot_epoch_unknown_total)
    expect(snapshot.classifications).toContainEqual(expected.classifications[0])
    expect(browserHarnessContract).toMatchObject({
      provenance: 'programmatic-input-to-rAF-proxy',
      intentionalStallMS: 100,
      overheadSampleCount: 20,
    })
  })

  it.each(invalidHistogramDefinitions)('$id', ({ value }) => {
    const definitions = value as unknown as MovementMetricConfig['histogramDefinitions']
    expect(() => createMovementMetrics({ ...candidateConfig, histogramDefinitions: definitions })).toThrowError(MovementMetricsError)
    try {
      createMovementMetrics({ ...candidateConfig, histogramDefinitions: definitions })
    } catch (error) {
      expect(error).toMatchObject({ code: 'invalid_config', field: 'histogramDefinitions' })
    }
  })
})
