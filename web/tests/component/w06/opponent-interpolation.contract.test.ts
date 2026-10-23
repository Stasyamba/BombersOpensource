import { describe, expect, expectTypeOf, it } from 'vitest'

import {
  InterpolationError,
  createSnapshotBuffer,
  ingestSnapshot,
  reconfigureSnapshotBuffer,
  renderOpponent,
  type InterpolationConfig,
  type InterpolationDiagnostic,
  type OpponentSnapshot,
  type RenderResult,
  type SnapshotBufferState,
} from '../../../src/game/interpolation/opponentInterpolation'
import {
  adaptiveBufferCandidate,
  bombStopSnapshots,
  bufferTransitionSnapshots,
  conflictingEqualSequenceSnapshot,
  cornerSnapshots,
  duplicateSnapshot,
  emptyState,
  expectedBufferTransition,
  expectedGeometrySamples,
  expectedRecoveryResults,
  fixedBufferCandidate,
  geometryCandidate,
  interpolationContract,
  invalidInputs,
  minimumCapacityCandidate,
  recoveryCandidate,
  recoverySnapshots,
  resultShape,
  staleRecoverySnapshot,
  straightSnapshots,
} from '../../../../tests/fixtures/W06/opponent-interpolation-contract'
import { movementContract } from '../../../../tests/fixtures/W01/movement-model-contract'

describe('W06 opponent movement interpolation public contract', () => {
  it('fixes the local pure buffer boundary without choosing network or production timing policy', () => {
    expect(interpolationContract).toEqual({
      version: 'w06-opponent-interpolation/v1',
      units: { coordinateUnitsPerCell: 40_000n, time: 'microseconds' },
      sources: [
        'specs/tech/implementation.md 5.3, 5.4, 15.2, 16.3',
        'specs/11-smooth-movement-and-corners.md VIEWMOVE-01..04',
        'specs/10-acceptance-scenarios.md SMO-24',
      ],
      limits: { noProductionDefaults: true, noNetworkSnapshotSchema: true, noAcknowledgementPolicy: true },
    })
    expect(interpolationContract.units).toEqual({
      coordinateUnitsPerCell: movementContract.units.coordinateUnitsPerCell,
      time: movementContract.units.time,
    })
    expectTypeOf<InterpolationConfig>().toMatchTypeOf<{ bufferPolicy: 'fixed-delay-candidate' | 'adaptive-delay-candidate'; renderDelayUS: bigint; maxExtrapolationUS: bigint; maxSnapshots: number }>()
    expectTypeOf<SnapshotBufferState>().toMatchTypeOf<{ cursor: { lastRenderTimeUS: bigint | null; lastPosition: { x: bigint; y: bigint } | null } }>()
    expectTypeOf<RenderResult>().toMatchTypeOf<{ diagnostics: readonly InterpolationDiagnostic[] }>()
    expectTypeOf(reconfigureSnapshotBuffer).toEqualTypeOf<(state: SnapshotBufferState, config: InterpolationConfig, nowUS: bigint) => RenderResult>()
  })

  it('preserves every geometry ID, endpoint, segment, render request, and post-bomb stop sample', () => {
    expect({ straightSnapshots, cornerSnapshots, bombStopSnapshots, expectedGeometrySamples }).toEqual({
      straightSnapshots: [
        { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [{ fromUS: 0n, toUS: 100_000n, from: { x: 0n, y: 0n }, to: { x: 10_000n, y: 0n } }] },
        { sequence: 2n, atUS: 100_000n, position: { x: 10_000n, y: 0n }, path: [] },
      ],
      cornerSnapshots: [
        { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [
          { fromUS: 0n, toUS: 40_000n, from: { x: 0n, y: 0n }, to: { x: 4_000n, y: 0n } },
          { fromUS: 40_000n, toUS: 80_000n, from: { x: 4_000n, y: 0n }, to: { x: 4_000n, y: 4_000n } },
        ] },
        { sequence: 2n, atUS: 80_000n, position: { x: 4_000n, y: 4_000n }, path: [] },
      ],
      bombStopSnapshots: [
        { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [{ fromUS: 0n, toUS: 199_990n, from: { x: 0n, y: 0n }, to: { x: 19_999n, y: 0n } }] },
        { sequence: 2n, atUS: 200_000n, position: { x: 19_999n, y: 0n }, path: [] },
      ],
      expectedGeometrySamples: {
        straight: [
          { nowUS: 20_000n, requestedRenderTimeUS: 0n, renderTimeUS: 0n, position: { x: 0n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 70_000n, requestedRenderTimeUS: 50_000n, renderTimeUS: 50_000n, position: { x: 5_000n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 120_000n, requestedRenderTimeUS: 100_000n, renderTimeUS: 100_000n, position: { x: 10_000n, y: 0n }, mode: 'interpolate', diagnostics: [] },
        ],
        corner: [
          { nowUS: 40_000n, requestedRenderTimeUS: 20_000n, renderTimeUS: 20_000n, position: { x: 2_000n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 60_000n, requestedRenderTimeUS: 40_000n, renderTimeUS: 40_000n, position: { x: 4_000n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 80_000n, requestedRenderTimeUS: 60_000n, renderTimeUS: 60_000n, position: { x: 4_000n, y: 2_000n }, mode: 'interpolate', diagnostics: [] },
        ],
        bombStop: [
          { nowUS: 119_995n, requestedRenderTimeUS: 99_995n, renderTimeUS: 99_995n, position: { x: 9_999n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 120_000n, requestedRenderTimeUS: 100_000n, renderTimeUS: 100_000n, position: { x: 10_000n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 220_000n, requestedRenderTimeUS: 200_000n, renderTimeUS: 200_000n, position: { x: 19_999n, y: 0n }, mode: 'interpolate', diagnostics: [] },
          { nowUS: 240_000n, requestedRenderTimeUS: 220_000n, renderTimeUS: 200_000n, position: { x: 19_999n, y: 0n }, mode: 'hold', diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 200_000n, requestedRenderTimeUS: 220_000n, extrapolatedUS: 0n, heldUS: 20_000n }] },
        ],
      },
    })
  })

  it('preserves complete bunching, loss, duplicate, conflict, raw-underflow, recovery, and candidate-transition fixtures', () => {
    expect({ recoveryCandidate, recoverySnapshots, staleRecoverySnapshot, duplicateSnapshot, conflictingEqualSequenceSnapshot, expectedRecoveryResults, fixedBufferCandidate, adaptiveBufferCandidate, minimumCapacityCandidate, bufferTransitionSnapshots, expectedBufferTransition }).toEqual({
      recoveryCandidate: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: 0n, maxExtrapolationUS: 40_000n, maxSnapshots: 4 },
      recoverySnapshots: [
        { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [{ fromUS: 0n, toUS: 100_000n, from: { x: 0n, y: 0n }, to: { x: 10_000n, y: 0n } }] },
        { sequence: 2n, atUS: 100_000n, position: { x: 10_000n, y: 0n }, path: [] },
        { sequence: 4n, atUS: 200_000n, position: { x: 20_000n, y: 0n }, path: [{ fromUS: 100_000n, toUS: 200_000n, from: { x: 10_000n, y: 0n }, to: { x: 20_000n, y: 0n } }] },
      ],
      staleRecoverySnapshot: { sequence: 3n, atUS: 150_000n, position: { x: 15_000n, y: 0n }, path: [{ fromUS: 100_000n, toUS: 150_000n, from: { x: 10_000n, y: 0n }, to: { x: 15_000n, y: 0n } }] },
      duplicateSnapshot: { sequence: 2n, atUS: 100_000n, position: { x: 10_000n, y: 0n }, path: [] },
      conflictingEqualSequenceSnapshot: { sequence: 2n, atUS: 100_000n, position: { x: 11_000n, y: 0n }, path: [] },
      expectedRecoveryResults: {
        extrapolationBoundary: { requestedRenderTimeUS: 140_000n, renderTimeUS: 140_000n, position: { x: 14_000n, y: 0n }, mode: 'extrapolate', diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 100_000n, requestedRenderTimeUS: 140_000n, extrapolatedUS: 40_000n, heldUS: 0n }] },
        holdBeyondBoundary: { requestedRenderTimeUS: 180_000n, renderTimeUS: 140_000n, position: { x: 14_000n, y: 0n }, mode: 'hold', diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 100_000n, requestedRenderTimeUS: 180_000n, extrapolatedUS: 40_000n, heldUS: 40_000n }] },
        backwardClockIsHeld: { requestedRenderTimeUS: 120_000n, renderTimeUS: 140_000n, position: { x: 14_000n, y: 0n }, mode: 'hold', diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 100_000n, requestedRenderTimeUS: 120_000n, extrapolatedUS: 20_000n, heldUS: 0n }] },
        authoritativeRecovery: { requestedRenderTimeUS: 200_000n, renderTimeUS: 200_000n, position: { x: 20_000n, y: 0n }, mode: 'interpolate', diagnostics: [{ kind: 'trajectory_correction', from: { x: 14_000n, y: 0n }, to: { x: 20_000n, y: 0n }, atUS: 200_000n, reason: 'authoritative_recovery' }] },
      },
      fixedBufferCandidate: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: 20_000n, maxExtrapolationUS: 40_000n, maxSnapshots: 2 },
      adaptiveBufferCandidate: { bufferPolicy: 'adaptive-delay-candidate', renderDelayUS: 0n, maxExtrapolationUS: 40_000n, maxSnapshots: 3 },
      minimumCapacityCandidate: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: 0n, maxExtrapolationUS: 0n, maxSnapshots: 1 },
      bufferTransitionSnapshots: [
        { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [{ fromUS: 0n, toUS: 120_000n, from: { x: 0n, y: 0n }, to: { x: 12_000n, y: 0n } }] },
        { sequence: 2n, atUS: 120_000n, position: { x: 12_000n, y: 0n }, path: [] },
        { sequence: 3n, atUS: 200_000n, position: { x: 20_000n, y: 0n }, path: [{ fromUS: 120_000n, toUS: 200_000n, from: { x: 12_000n, y: 0n }, to: { x: 20_000n, y: 0n } }] },
      ],
      expectedBufferTransition: {
        before: { requestedRenderTimeUS: 100_000n, renderTimeUS: 100_000n, position: { x: 10_000n, y: 0n }, mode: 'interpolate', diagnostics: [] },
        after: { requestedRenderTimeUS: 120_000n, renderTimeUS: 120_000n, position: { x: 12_000n, y: 0n }, mode: 'interpolate', diagnostics: [{ kind: 'trajectory_correction', from: { x: 10_000n, y: 0n }, to: { x: 12_000n, y: 0n }, atUS: 120_000n, reason: 'buffer_reconfiguration' }] },
        capacityAtTwo: [
          { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [{ fromUS: 0n, toUS: 120_000n, from: { x: 0n, y: 0n }, to: { x: 12_000n, y: 0n } }] },
          { sequence: 2n, atUS: 120_000n, position: { x: 12_000n, y: 0n }, path: [] },
        ],
        capacityAtThree: [
          { sequence: 1n, atUS: 0n, position: { x: 0n, y: 0n }, path: [{ fromUS: 0n, toUS: 120_000n, from: { x: 0n, y: 0n }, to: { x: 12_000n, y: 0n } }] },
          { sequence: 2n, atUS: 120_000n, position: { x: 12_000n, y: 0n }, path: [] },
          { sequence: 3n, atUS: 200_000n, position: { x: 20_000n, y: 0n }, path: [{ fromUS: 120_000n, toUS: 200_000n, from: { x: 12_000n, y: 0n }, to: { x: 20_000n, y: 0n } }] },
        ],
        capacityOneAfterThird: [{ sequence: 3n, atUS: 200_000n, position: { x: 20_000n, y: 0n }, path: [{ fromUS: 120_000n, toUS: 200_000n, from: { x: 12_000n, y: 0n }, to: { x: 20_000n, y: 0n } }] }],
      },
    })
  })

  it('preserves all independently fixed invalid configuration, path, and render boundary inputs', () => {
    expect(invalidInputs).toEqual([
      { id: 'W06-K03 rejects a negative render delay', call: 'create', value: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: -1n, maxExtrapolationUS: 40_000n, maxSnapshots: 4 }, code: 'invalid_config', field: 'config.renderDelayUS' },
      { id: 'W06-K03 rejects a negative extrapolation bound', call: 'create', value: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: 20_000n, maxExtrapolationUS: -1n, maxSnapshots: 4 }, code: 'invalid_config', field: 'config.maxExtrapolationUS' },
      { id: 'W06-K03 rejects zero snapshot capacity', call: 'create', value: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: 20_000n, maxExtrapolationUS: 40_000n, maxSnapshots: 0 }, code: 'invalid_config', field: 'config.maxSnapshots' },
      { id: 'W06-K03 rejects fractional snapshot capacity', call: 'create', value: { bufferPolicy: 'fixed-delay-candidate', renderDelayUS: 20_000n, maxExtrapolationUS: 40_000n, maxSnapshots: 1.5 }, code: 'invalid_config', field: 'config.maxSnapshots' },
      { id: 'W06-K03 rejects a diagonal trajectory segment', call: 'ingest', value: { sequence: 1n, atUS: 0n, position: { x: 100n, y: 100n }, path: [{ fromUS: 0n, toUS: 1n, from: { x: 0n, y: 0n }, to: { x: 100n, y: 100n } }] }, code: 'invalid_snapshot', field: 'snapshot.path[0]' },
      { id: 'W06-K03 rejects a render time before the logical epoch', call: 'render', value: -1n, code: 'invalid_render', field: 'nowUS' },
    ])
  })

  it('W06-K01 renders supplied straight and corner segments and holds the stopped bomb position strictly after its final snapshot', () => {
    for (const [snapshots, samples] of [
      [straightSnapshots, expectedGeometrySamples.straight],
      [cornerSnapshots, expectedGeometrySamples.corner],
      [bombStopSnapshots, expectedGeometrySamples.bombStop],
    ] as const) {
      const input = freeze(copy(snapshots))
      let state = createSnapshotBuffer(freeze(copy(geometryCandidate)))
      for (const item of input) state = ingestSnapshot(state, item).state
      for (const sample of samples) {
        const result = renderOpponent(state, sample.nowUS)
        expect(resultShape(result)).toEqual(withoutNow(sample))
        state = result.state
      }
      expect(input).toEqual(snapshots)
    }
  })

  it('W06-K02 preserves nondecreasing rendered time and raw W09 underflows through bunching, loss, stale order, hold, and recovery', () => {
    let state = createSnapshotBuffer(freeze(copy(recoveryCandidate)))
    state = ingestSnapshot(state, freeze(copy(recoverySnapshots[0]))).state
    state = ingestSnapshot(state, freeze(copy(recoverySnapshots[1]))).state
    const duplicate = ingestSnapshot(state, freeze(copy(duplicateSnapshot)))
    expect(duplicate).toMatchObject({ accepted: false, reason: 'duplicate', state: { snapshots: recoverySnapshots.slice(0, 2) } })
    const conflict = ingestSnapshot(duplicate.state, freeze(copy(conflictingEqualSequenceSnapshot)))
    expect(conflict).toMatchObject({ accepted: false, reason: 'conflict', state: { snapshots: recoverySnapshots.slice(0, 2) } })

    const edge = renderOpponent(conflict.state, 140_000n)
    expect(resultShape(edge)).toEqual(expectedRecoveryResults.extrapolationBoundary)
    const held = renderOpponent(edge.state, 180_000n)
    expect(resultShape(held)).toEqual(expectedRecoveryResults.holdBeyondBoundary)
    const backwardClock = renderOpponent(held.state, 120_000n)
    expect(resultShape(backwardClock)).toEqual(expectedRecoveryResults.backwardClockIsHeld)

    const bunched = ingestSnapshot(backwardClock.state, freeze(copy(recoverySnapshots[2])))
    expect(bunched).toMatchObject({ accepted: true, state: { snapshots: recoverySnapshots } })
    const stale = ingestSnapshot(bunched.state, freeze(copy(staleRecoverySnapshot)))
    expect(stale).toMatchObject({ accepted: false, reason: 'stale', state: { snapshots: recoverySnapshots } })
    const recovered = renderOpponent(stale.state, 200_000n)
    expect(resultShape(recovered)).toEqual(expectedRecoveryResults.authoritativeRecovery)
  })

  it('W06-K02 changes explicit L01 candidate policy and capacity in one render sequence without regressing time, while exposing the visible correction', () => {
    let state = createSnapshotBuffer(freeze(copy(fixedBufferCandidate)))
    state = ingestSnapshot(state, freeze(copy(bufferTransitionSnapshots[0]))).state
    state = ingestSnapshot(state, freeze(copy(bufferTransitionSnapshots[1]))).state
    expect(state.snapshots).toEqual(expectedBufferTransition.capacityAtTwo)
    const before = renderOpponent(state, 120_000n)
    expect(resultShape(before)).toEqual(expectedBufferTransition.before)
    const transitioned = reconfigureSnapshotBuffer(before.state, freeze(copy(adaptiveBufferCandidate)), 120_000n)
    expect(resultShape(transitioned)).toEqual(expectedBufferTransition.after)
    expect(transitioned.renderTimeUS).toBeGreaterThanOrEqual(before.renderTimeUS)
    const plusOne = ingestSnapshot(transitioned.state, freeze(copy(bufferTransitionSnapshots[2])))
    expect(plusOne.state.snapshots).toEqual(expectedBufferTransition.capacityAtThree)

    let capacityOne = createSnapshotBuffer(freeze(copy(minimumCapacityCandidate)))
    for (const item of bufferTransitionSnapshots) capacityOne = ingestSnapshot(capacityOne, freeze(copy(item))).state
    expect(capacityOne.snapshots).toEqual(expectedBufferTransition.capacityOneAfterThird)
  })

  it.each(invalidInputs)('$id', ({ call, value, code, field }) => {
    const state = emptyState(recoveryCandidate)
    const invoke = call === 'create'
      ? () => createSnapshotBuffer(value as InterpolationConfig)
      : call === 'ingest'
        ? () => ingestSnapshot(state, value as OpponentSnapshot)
        : () => renderOpponent(state, value as bigint)

    try {
      invoke()
      throw new Error('accepted invalid interpolation input')
    } catch (error) {
      expect(error).toBeInstanceOf(InterpolationError)
      expect((error as InterpolationError).code).toBe(code)
      expect((error as InterpolationError).field).toBe(field)
    }
  })

  it('W06-K03 returns deeply independent queue, path, segments, endpoints, positions, cursor, and diagnostics in both directions', () => {
    const initialConfig = copy(fixedBufferCandidate)
    const transitionConfig = copy(adaptiveBufferCandidate)
    const sourceA = copy(bufferTransitionSnapshots[0])
    const sourceB = copy(bufferTransitionSnapshots[1])
    const initial = createSnapshotBuffer(initialConfig)
    const first = ingestSnapshot(initial, sourceA)
    const second = ingestSnapshot(first.state, sourceB)
    const rendered = renderOpponent(second.state, 120_000n)
    const transitioned = reconfigureSnapshotBuffer(rendered.state, transitionConfig, 120_000n)

    expect(second.state).not.toBe(first.state)
    expect(second.state.config).not.toBe(initial.config)
    expect(second.state.snapshots).not.toBe(first.state.snapshots)
    expect(second.state.snapshots[0]).not.toBe(sourceA)
    expect(second.state.snapshots[0]?.position).not.toBe(sourceA.position)
    expect(second.state.snapshots[0]?.path).not.toBe(sourceA.path)
    expect(second.state.snapshots[0]?.path[0]).not.toBe(sourceA.path[0])
    expect(second.state.snapshots[0]?.path[0]?.from).not.toBe(sourceA.path[0]?.from)
    expect(second.state.snapshots[0]?.path[0]?.to).not.toBe(sourceA.path[0]?.to)
    expect(rendered.state).not.toBe(second.state)
    expect(rendered.state.cursor).not.toBe(second.state.cursor)
    expect(rendered.position).not.toBe(rendered.state.cursor.lastPosition)
    expect(transitioned.diagnostics).not.toBe(rendered.diagnostics)
    expect(transitioned.diagnostics[0]?.kind).toBe('trajectory_correction')
    const correction = transitioned.diagnostics[0] as Extract<InterpolationDiagnostic, { kind: 'trajectory_correction' }>
    expect(correction.from).not.toBe(rendered.position)
    expect(correction.to).not.toBe(transitioned.position)

    const sourceBefore = copy([sourceA, sourceB])
    const configsBefore = copy([initialConfig, transitionConfig])
    const secondBefore = copy(second.state)
    const renderedBefore = copy(rendered)
    const transitionedBefore = copy(transitioned)
    mutateState(transitioned.state)
    mutatePoint(transitioned.position)
    mutateCorrection(correction)
    expect([sourceA, sourceB]).toEqual(sourceBefore)
    expect([initialConfig, transitionConfig]).toEqual(configsBefore)
    expect(rendered).toEqual(renderedBefore)

    const transitionedAfterOwnMutation = copy(transitioned)
    mutateState(rendered.state)
    mutatePoint(rendered.position)
    expect(transitioned).not.toEqual(transitionedBefore)
    expect(transitioned).toEqual(transitionedAfterOwnMutation)
    expect(second.state).toEqual(secondBefore)
    expect([sourceA, sourceB]).toEqual(sourceBefore)
    expect([initialConfig, transitionConfig]).toEqual(configsBefore)
  })
})

function withoutNow<T extends { nowUS: bigint }>(value: T): Omit<T, 'nowUS'> {
  const { nowUS: _nowUS, ...result } = value
  return result
}

function mutateState(state: SnapshotBufferState): void {
  const mutable = state as unknown as {
    config: { renderDelayUS: bigint }
    snapshots: Array<{ position: { x: bigint }; path: Array<{ from: { x: bigint }; to: { y: bigint } }> }>
    cursor: { lastPosition: { x: bigint } | null }
  }
  mutable.config.renderDelayUS = 999_999n
  mutable.snapshots[0]!.position.x = 777_777n
  mutable.snapshots[0]!.path[0]!.from.x = 666_666n
  mutable.snapshots[0]!.path[0]!.to.y = 555_555n
  mutable.snapshots.push(mutable.snapshots[0]!)
  if (mutable.cursor.lastPosition !== null) mutable.cursor.lastPosition.x = 444_444n
}

function mutatePoint(point: { x: bigint }): void {
  point.x = 333_333n
}

function mutateCorrection(correction: Extract<InterpolationDiagnostic, { kind: 'trajectory_correction' }>): void {
  correction.from.x = 222_222n
  correction.to.y = 111_111n
}

function copy<T>(value: T): T {
  if (Array.isArray(value)) return value.map((item) => copy(item)) as T
  if (value !== null && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, copy(item)])) as T
  }
  return value
}

function freeze<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    Object.freeze(value)
    for (const child of Object.values(value)) freeze(child)
  }
  return value
}
