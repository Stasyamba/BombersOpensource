import { describe, expect, expectTypeOf, it } from 'vitest'
import {
  createMovementMetrics,
  MovementMetricsError,
  type CounterName,
  type InterpolationObservation,
  type MetricAggregate,
  type MovementBatch,
  type MovementMetricSnapshot,
  type MovementMetrics,
  type MovementObservation,
  type RenderCorrection,
  type RenderCorrectionAggregate,
  type RenderObservation,
  type RetentionMetadata,
} from './movementMetrics'
import {
  batchConfig,
  expectedRetention,
  mixedCorrectionExpected,
  renderCorrectionCases,
  resetConfig,
} from '../../../../tests/fixtures/W09/batch-retention-contract'
import { rawScenarios } from '../../../../tests/fixtures/W09/movement-metrics-contract'

const topology = {
  cellUnits: 40_000n,
  cells: [{ col: 0, row: 0, passable: true }],
} as const
const context = {
  cameraWorldAnchor: { x: 0n, y: 0n },
  scale: 1,
  viewportPixels: { width: 1, height: 1 },
  visibility: 'visible' as const,
}

function render(actorId: string, updateId: string, correction?: RenderCorrection, legacy = false): RenderObservation {
  const rendererBefore = correction?.from ?? { x: 0n, y: 0n }
  const rendererAfter = correction?.to ?? { x: 8_000n, y: 0n }
  return {
    kind: 'render-update',
    actorId,
    updateId,
    renderTimeUS: 1n,
    expectedPathPosition: rendererAfter,
    rendererBefore,
    rendererAfter,
    allowedPath: [{ from: { x: 0n, y: 0n }, to: { x: 40_000n, y: 0n } }],
    topology,
    contextBefore: context,
    contextAfter: context,
    authoritativeCorrectionApplied: legacy || correction !== undefined,
    ...(correction === undefined ? {} : { renderCorrection: correction }),
  }
}

function knownRenderJump(actorId: string, updateId: string): RenderObservation {
  return {
    ...render(actorId, updateId, correction('opponent', 'snap')),
    expectedPathPosition: { x: 8_000n, y: 0n },
    rendererBefore: { x: 8_000n, y: 0n },
    rendererAfter: { x: 16_000n, y: 0n },
    renderCorrection: { from: { x: 8_000n, y: 0n }, to: { x: 16_000n, y: 0n }, mode: 'snap', ownership: 'opponent' },
  }
}

function knownRecovery(actorId: string, updateId: string): InterpolationObservation {
  return {
    kind: 'interpolation-state', actorId, updateId, renderTimeUS: 1n,
    underflowMS: 0, extrapolationMS: 0, holdMS: 0,
    recoveryFrom: { x: 8_000n, y: 0n }, recoveryTo: { x: 16_000n, y: 0n },
  }
}

function mismatch(actorId: string, updateId: string): MovementObservation {
  return {
    kind: 'prediction-comparison',
    actorId,
    updateId,
    predictedReference: { atUS: 2n, inputCursor: 2n },
    authoritativeReference: { atUS: 1n, inputCursor: 1n },
    predicted: { x: 0n, y: 0n },
    authoritative: { x: 0n, y: 0n },
  }
}

function correction(ownership: 'own' | 'opponent', mode: 'smooth' | 'snap'): RenderCorrection {
  return { from: { x: 0n, y: 0n }, to: { x: 8_000n, y: 0n }, ownership, mode }
}

function batch(actorId: string, updateId: string, observations: readonly MovementObservation[]): MovementBatch {
  return { actorId, updateId, observations }
}

function retention(snapshot: MovementMetricSnapshot & { retention?: RetentionMetadata }): RetentionMetadata {
  if (snapshot.retention === undefined) throw new Error('W09-C must expose retention metadata')
  return snapshot.retention
}

function counter(snapshot: MovementMetricSnapshot, name: CounterName): number {
  return snapshot.counters.find((item) => item.name === name)?.value ?? 0
}

function histogram(snapshot: MovementMetricSnapshot, name: MetricAggregate['name']): MetricAggregate | undefined {
  return snapshot.histograms.find((item) => item.name === name)
}

function expectAggregate(
  actual: MetricAggregate | RenderCorrectionAggregate | undefined,
  expected: MetricAggregate | RenderCorrectionAggregate,
): void {
  expect(actual).toMatchObject({
    name: expected.name,
    unit: expected.unit,
    bounds: expected.bounds,
    bucketCounts: expected.bucketCounts,
    count: expected.count,
  })
  expect(actual?.sum).toBeCloseTo(expected.sum)
  expect(actual?.max).toBeCloseTo(expected.max)
  expect(actual?.bucketCounts.reduce((sum, value) => sum + value, 0)).toBe(expected.count)
}

function expectInvalidObservation(action: () => void, field: string): void {
  let caught: unknown
  try {
    action()
  } catch (error) {
    caught = error
  }
  expect(caught).toBeInstanceOf(MovementMetricsError)
  expect(caught).toMatchObject({ code: 'invalid_observation', field })
}

function expectRetainedTail(snapshot: MovementMetricSnapshot, lastIndex: number): void {
  expect(snapshot.incidents.map(({ actorId, updateId, detectors, detailStored }) => ({ actorId, updateId, detectors, detailStored }))).toEqual([
    { actorId: 'hero', updateId: `incident-${lastIndex - 1}`, detectors: ['render_discontinuity', 'render_residual', 'visible_jump'], detailStored: false },
    { actorId: 'hero', updateId: `incident-${lastIndex}`, detectors: ['render_discontinuity', 'render_residual', 'visible_jump'], detailStored: false },
  ])
  expect(new Set(snapshot.incidents.map(({ id }) => id)).size).toBe(2)
  expect(snapshot.classifications).toEqual([
    { actorId: 'classifier', updateId: `unknown-${lastIndex - 1}`, state: 'unknown', reason: 'reference_time_or_cursor_mismatch' },
    { actorId: 'classifier', updateId: `unknown-${lastIndex}`, state: 'unknown', reason: 'reference_time_or_cursor_mismatch' },
  ])
}

function observeRichWindow(collector: MovementMetrics): void {
  for (let index = 0; index < 4; index++) {
    const actorId = 'hero'
    const updateId = `reset-${index}`
    const observations: MovementObservation[] = [knownRenderJump(actorId, updateId)]
    if (index === 0) observations.push(knownRecovery(actorId, updateId))
    observations.push(mismatch(actorId, updateId))
    collector.observeBatch(batch(actorId, updateId, observations))
  }
}

describe('W09 approved batch retention and correction contract', () => {
  it('publishes typed bounded correction breakdown and detailed retention output', () => {
    expectTypeOf<MovementMetricSnapshot['renderCorrections']>().toEqualTypeOf<readonly RenderCorrectionAggregate[]>()
    expectTypeOf<RetentionMetadata>().toMatchTypeOf<{
      evictedIncidents: number
      evictedClassifications: number
      storedDetails: number
      sampledOutDetails: number
      capacityDroppedDetails: number
    }>()
  })

  it('A1 retains bounded tails after 1000 then 2000 updates while every aggregate and eviction total stays complete', () => {
    const collector = createMovementMetrics(batchConfig)

    for (let index = 0; index < 1000; index++) {
      collector.observeBatch(batch('hero', `incident-${index}`, [knownRenderJump('hero', `incident-${index}`)]))
      collector.observeBatch(batch('classifier', `unknown-${index}`, [mismatch('classifier', `unknown-${index}`)]))
    }
    const first = collector.snapshot()
    expect(retention(first)).toEqual(expectedRetention.first)
    expectRetainedTail(first, 999)
    expect(counter(first, 'render_correction_total')).toBe(1_000)
    expect(counter(first, 'visible_jump_total')).toBe(1_000)
    expect(counter(first, 'prediction_comparison_unknown_total')).toBe(1_000)
    expect(counter(first, 'telemetry_dropped_details_total')).toBe(999)
    expectAggregate(histogram(first, 'render_correction_cells'), expectedRetention.correctionAt1000)
    expectAggregate(histogram(first, 'render_discontinuity_cells'), expectedRetention.discontinuityAt1000)
    expectAggregate(histogram(first, 'render_residual_cells'), expectedRetention.residualAt1000)
    expect(first.renderCorrections).toHaveLength(1)
    expectAggregate(first.renderCorrections[0], {
      ...expectedRetention.correctionAt1000,
      ownership: 'opponent',
      mode: 'snap',
    })

    for (let index = 1000; index < 2000; index++) {
      collector.observeBatch(batch('hero', `incident-${index}`, [knownRenderJump('hero', `incident-${index}`)]))
      collector.observeBatch(batch('classifier', `unknown-${index}`, [mismatch('classifier', `unknown-${index}`)]))
    }
    const second = collector.snapshot()
    expect(retention(second)).toEqual(expectedRetention.second)
    expectRetainedTail(second, 1_999)
    expect(counter(second, 'render_correction_total')).toBe(2_000)
    expect(counter(second, 'visible_jump_total')).toBe(2_000)
    expect(counter(second, 'prediction_comparison_unknown_total')).toBe(2_000)
    expect(counter(second, 'telemetry_dropped_details_total')).toBe(1_999)
    expectAggregate(histogram(second, 'render_correction_cells'), expectedRetention.correctionAt2000)
    expectAggregate(histogram(second, 'render_discontinuity_cells'), expectedRetention.discontinuityAt2000)
    expectAggregate(histogram(second, 'render_residual_cells'), expectedRetention.residualAt2000)
    expect(second.renderCorrections).toHaveLength(1)
    expectAggregate(second.renderCorrections[0], {
      ...expectedRetention.correctionAt2000,
      ownership: 'opponent',
      mode: 'snap',
    })
  })

  it('A1 coalesces exact detector contributions from render and interpolation in one batch and keeps another update distinct', () => {
    const collector = createMovementMetrics(batchConfig)
    collector.observeBatch(batch('hero', 'same', [knownRenderJump('hero', 'same'), knownRecovery('hero', 'same')]))
    let snapshot = collector.snapshot()
    expect(counter(snapshot, 'visible_jump_total')).toBe(1)
    expect(snapshot.incidents).toHaveLength(1)
    expect(snapshot.incidents[0]).toMatchObject({ actorId: 'hero', updateId: 'same', detailStored: true })
    expect(new Set(snapshot.incidents[0]?.detectors)).toEqual(new Set([
      'render_discontinuity', 'render_residual', 'visible_jump', 'interpolation_recovery',
    ]))
    collector.observeBatch(batch('hero', 'next', [knownRenderJump('hero', 'next')]))
    snapshot = collector.snapshot()
    expect(counter(snapshot, 'visible_jump_total')).toBe(2)
    expect(snapshot.incidents.map(({ actorId, updateId }) => ({ actorId, updateId }))).toEqual([
      { actorId: 'hero', updateId: 'same' },
      { actorId: 'hero', updateId: 'next' },
    ])
  })

  it('A1 validates every member before mutation when duplicate kinds or nested identities are invalid', () => {
    const invalidBatches = [
      {
        field: 'batch.observations.kind',
        value: batch('hero', 'duplicate', [knownRenderJump('hero', 'duplicate'), render('hero', 'duplicate')]),
      },
      {
        field: 'batch.observations.identity',
        value: batch('hero', 'mixed', [knownRenderJump('hero', 'mixed'), mismatch('other', 'mixed')]),
      },
    ] as const

    for (const invalid of invalidBatches) {
      const collector = createMovementMetrics(batchConfig)
      collector.observeBatch(batch('hero', 'before', [knownRenderJump('hero', 'before')]))
      collector.observeBatch(batch('classifier', 'before-unknown', [mismatch('classifier', 'before-unknown')]))
      const before = collector.snapshot()
      expectInvalidObservation(() => collector.observeBatch(invalid.value), invalid.field)
      expect(collector.snapshot()).toEqual(before)
    }
  })

  it('A1 observe is the complete one-observation batch convenience', () => {
    const observation = knownRenderJump('hero', 'single')
    const viaObserve = createMovementMetrics(batchConfig)
    const viaBatch = createMovementMetrics(batchConfig)
    viaObserve.observe(observation)
    viaBatch.observeBatch(batch(observation.actorId, observation.updateId, [observation]))
    expect(viaObserve.snapshot()).toEqual(viaBatch.snapshot())
  })

  it('A1 takeWindow returns the complete rich snapshot, clears all window state, and restarts IDs, sampling and detail capacity', () => {
    const collector = createMovementMetrics(resetConfig)
    observeRichWindow(collector)
    const before = collector.snapshot()
    expect(counter(before, 'render_correction_total')).toBe(4)
    expect(counter(before, 'visible_jump_total')).toBe(4)
    expect(counter(before, 'prediction_comparison_unknown_total')).toBe(4)
    expect(counter(before, 'interpolation_recovery_total')).toBe(1)
    expect(counter(before, 'telemetry_dropped_details_total')).toBe(3)
    expect(before.histograms.length).toBeGreaterThan(0)
    expect(before.incidents).toHaveLength(3)
    expect(before.classifications).toHaveLength(3)
    expect(before.renderCorrections).toHaveLength(1)
    expect(retention(before)).toEqual({
      maxRetainedSummaries: 3,
      retainedIncidents: 3,
      retainedClassifications: 3,
      evictedIncidents: 1,
      evictedClassifications: 1,
      evictedSummaries: 2,
      storedDetails: 1,
      sampledOutDetails: 2,
      capacityDroppedDetails: 1,
      windowSequence: 0,
    })
    expect(collector.snapshot()).toEqual(before)

    const taken = collector.takeWindow()
    expect(taken).toEqual(before)
    const after = collector.snapshot()
    expect(after.histograms).toEqual([])
    expect(after.counters).toEqual(before.counters.map(({ name }) => ({ name, value: 0 })))
    expect(after.classifications).toEqual([])
    expect(after.incidents).toEqual([])
    expect(after.renderCorrections).toEqual([])
    expect(retention(after)).toEqual({
      maxRetainedSummaries: 3,
      retainedIncidents: 0,
      retainedClassifications: 0,
      evictedIncidents: 0,
      evictedClassifications: 0,
      evictedSummaries: 0,
      storedDetails: 0,
      sampledOutDetails: 0,
      capacityDroppedDetails: 0,
      windowSequence: 1,
    })

    observeRichWindow(collector)
    const repeated = collector.snapshot()
    expect(repeated.histograms).toEqual(before.histograms)
    expect(repeated.counters).toEqual(before.counters)
    expect(repeated.classifications).toEqual(before.classifications)
    expect(repeated.renderCorrections).toEqual(before.renderCorrections)
    expect(repeated.incidents.map(({ actorId, updateId, detectors, detailStored }) => ({ actorId, updateId, detectors, detailStored }))).toEqual(
      before.incidents.map(({ actorId, updateId, detectors, detailStored }) => ({ actorId, updateId, detectors, detailStored })),
    )
    expect(retention(repeated)).toEqual({ ...retention(before), windowSequence: 1 })
  })

  it('A3 exposes all own/opponent and smooth/snap correction combinations with exact bounded aggregates', () => {
    const collector = createMovementMetrics(batchConfig)
    for (const sample of renderCorrectionCases) {
      collector.observeBatch(batch(sample.actorId, sample.updateId, [render(sample.actorId, sample.updateId, sample.correction)]))
    }
    collector.observeBatch(batch('hero', 'ordinary', [render('hero', 'ordinary')]))
    const snapshot = collector.snapshot()
    const total = histogram(snapshot, 'render_correction_cells')
    expect(counter(snapshot, 'render_correction_total')).toBe(4)
    expectAggregate(total, {
      name: 'render_correction_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
      bucketCounts: [1, 1, 1, 1], count: 4, sum: 1, max: 0.4,
    })
    expect(snapshot.renderCorrections).toHaveLength(4)
    expect(snapshot.renderCorrections).toHaveLength(renderCorrectionCases.length)
    for (const sample of renderCorrectionCases) {
      const aggregate = snapshot.renderCorrections.find(({ ownership, mode }) => ownership === sample.correction.ownership && mode === sample.correction.mode)
      expectAggregate(aggregate, sample.expected)
      expect(aggregate).toMatchObject({ ownership: sample.expected.ownership, mode: sample.expected.mode })
    }
    expect(snapshot.renderCorrections.reduce((sum, aggregate) => sum + aggregate.count, 0)).toBe(total?.count)
    expect(snapshot.renderCorrections.reduce((sum, aggregate) => sum + aggregate.sum, 0)).toBeCloseTo(total?.sum ?? Number.NaN)
    expect(Math.max(...snapshot.renderCorrections.map((aggregate) => aggregate.max))).toBeCloseTo(total?.max ?? Number.NaN)
  })

  it('W09-C2-2 groups own prediction correction by its mode and conserves a mixed render correction total', () => {
    const collector = createMovementMetrics(batchConfig)
    const ownPrediction = rawScenarios.ownPredictionAndRebase[0]
    const opponentSnap = renderCorrectionCases.find(
      (sample) => sample.correction.ownership === 'opponent' && sample.correction.mode === 'snap',
    )
    if (opponentSnap === undefined) throw new Error('missing opponent snap correction fixture')

    collector.observeBatch(batch(ownPrediction.actorId, ownPrediction.updateId, [ownPrediction]))
    collector.observeBatch(batch(opponentSnap.actorId, opponentSnap.updateId, [render(opponentSnap.actorId, opponentSnap.updateId, opponentSnap.correction)]))

    const snapshot = collector.snapshot()
    const total = histogram(snapshot, 'render_correction_cells')
    expect(counter(snapshot, 'render_correction_total')).toBe(mixedCorrectionExpected.total.count)
    expectAggregate(total, mixedCorrectionExpected.total)
    expect(snapshot.renderCorrections).toHaveLength(mixedCorrectionExpected.groups.length)
    for (const expected of mixedCorrectionExpected.groups) {
      const aggregate = snapshot.renderCorrections.find(({ ownership, mode }) => ownership === expected.ownership && mode === expected.mode)
      expectAggregate(aggregate, expected)
      expect(aggregate).toMatchObject({ ownership: expected.ownership, mode: expected.mode })
    }
    expect(snapshot.renderCorrections.reduce((sum, aggregate) => sum + aggregate.count, 0)).toBe(total?.count)
    expect(snapshot.renderCorrections.reduce((sum, aggregate) => sum + aggregate.sum, 0)).toBeCloseTo(total?.sum ?? Number.NaN)
    expect(Math.max(...snapshot.renderCorrections.map((aggregate) => aggregate.max))).toBeCloseTo(total?.max ?? Number.NaN)
  })

  it('A3 rejects legacy correction=true without raw correction metadata with the public structured error', () => {
    const collector = createMovementMetrics(batchConfig)
    expectInvalidObservation(
      () => collector.observeBatch(batch('hero', 'legacy', [render('hero', 'legacy', undefined, true)])),
      'renderCorrection',
    )
  })
})
