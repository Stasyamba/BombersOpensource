/**
 * Independent, exact expected data for W06.  This is a local pure-component
 * contract, not a WebSocket/HTTP schema and not a selection of production
 * buffering parameters.  Each candidate supplies every timing value.
 */
import type {
  InterpolationConfig,
  OpponentSnapshot,
  PathSegment,
  RenderResult,
  SnapshotBufferState,
  WorldPoint,
} from '../../../web/src/game/interpolation/opponentInterpolation'

export const interpolationContract = {
  version: 'w06-opponent-interpolation/v1',
  units: { coordinateUnitsPerCell: 40_000n, time: 'microseconds' },
  sources: [
    'specs/tech/implementation.md 5.3, 5.4, 15.2, 16.3',
    'specs/11-smooth-movement-and-corners.md VIEWMOVE-01..04',
    'specs/10-acceptance-scenarios.md SMO-24',
  ],
  limits: {
    noProductionDefaults: true,
    noNetworkSnapshotSchema: true,
    noAcknowledgementPolicy: true,
  },
} as const

export const point = (x: bigint, y: bigint): WorldPoint => ({ x, y })
export const segment = (fromUS: bigint, toUS: bigint, from: WorldPoint, to: WorldPoint): PathSegment => ({ fromUS, toUS, from, to })
export const snapshot = (sequence: bigint, atUS: bigint, position: WorldPoint, path: readonly PathSegment[] = []): OpponentSnapshot => ({ sequence, atUS, position, path })

export const geometryCandidate: InterpolationConfig = {
  bufferPolicy: 'fixed-delay-candidate',
  renderDelayUS: 20_000n,
  maxExtrapolationUS: 40_000n,
  maxSnapshots: 4,
}

export const recoveryCandidate: InterpolationConfig = {
  bufferPolicy: 'fixed-delay-candidate',
  renderDelayUS: 0n,
  maxExtrapolationUS: 40_000n,
  maxSnapshots: 4,
}

/** Explicit L01 alternatives used only to test one in-progress stream. */
export const fixedBufferCandidate: InterpolationConfig = {
  bufferPolicy: 'fixed-delay-candidate',
  renderDelayUS: 20_000n,
  maxExtrapolationUS: 40_000n,
  maxSnapshots: 2,
}

export const adaptiveBufferCandidate: InterpolationConfig = {
  bufferPolicy: 'adaptive-delay-candidate',
  renderDelayUS: 0n,
  maxExtrapolationUS: 40_000n,
  maxSnapshots: 3,
}

export const minimumCapacityCandidate: InterpolationConfig = {
  bufferPolicy: 'fixed-delay-candidate',
  renderDelayUS: 0n,
  maxExtrapolationUS: 0n,
  maxSnapshots: 1,
}

export const straightSnapshots = [
  snapshot(1n, 0n, point(0n, 0n), [segment(0n, 100_000n, point(0n, 0n), point(10_000n, 0n))]),
  snapshot(2n, 100_000n, point(10_000n, 0n)),
] as const

export const cornerSnapshots = [
  snapshot(1n, 0n, point(0n, 0n), [
    segment(0n, 40_000n, point(0n, 0n), point(4_000n, 0n)),
    segment(40_000n, 80_000n, point(4_000n, 0n), point(4_000n, 4_000n)),
  ]),
  snapshot(2n, 80_000n, point(4_000n, 4_000n)),
] as const

export const bombStopSnapshots = [
  snapshot(1n, 0n, point(0n, 0n), [segment(0n, 199_990n, point(0n, 0n), point(19_999n, 0n))]),
  snapshot(2n, 200_000n, point(19_999n, 0n)),
] as const

export const expectedGeometrySamples = {
  straight: [
    { nowUS: 20_000n, requestedRenderTimeUS: 0n, renderTimeUS: 0n, position: point(0n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 70_000n, requestedRenderTimeUS: 50_000n, renderTimeUS: 50_000n, position: point(5_000n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 120_000n, requestedRenderTimeUS: 100_000n, renderTimeUS: 100_000n, position: point(10_000n, 0n), mode: 'interpolate', diagnostics: [] },
  ],
  corner: [
    { nowUS: 40_000n, requestedRenderTimeUS: 20_000n, renderTimeUS: 20_000n, position: point(2_000n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 60_000n, requestedRenderTimeUS: 40_000n, renderTimeUS: 40_000n, position: point(4_000n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 80_000n, requestedRenderTimeUS: 60_000n, renderTimeUS: 60_000n, position: point(4_000n, 2_000n), mode: 'interpolate', diagnostics: [] },
  ],
  bombStop: [
    { nowUS: 119_995n, requestedRenderTimeUS: 99_995n, renderTimeUS: 99_995n, position: point(9_999n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 120_000n, requestedRenderTimeUS: 100_000n, renderTimeUS: 100_000n, position: point(10_000n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 220_000n, requestedRenderTimeUS: 200_000n, renderTimeUS: 200_000n, position: point(19_999n, 0n), mode: 'interpolate', diagnostics: [] },
    { nowUS: 240_000n, requestedRenderTimeUS: 220_000n, renderTimeUS: 200_000n, position: point(19_999n, 0n), mode: 'hold', diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 200_000n, requestedRenderTimeUS: 220_000n, extrapolatedUS: 0n, heldUS: 20_000n }] },
  ],
} as const

export const recoverySnapshots = [
  snapshot(1n, 0n, point(0n, 0n), [segment(0n, 100_000n, point(0n, 0n), point(10_000n, 0n))]),
  snapshot(2n, 100_000n, point(10_000n, 0n)),
  snapshot(4n, 200_000n, point(20_000n, 0n), [segment(100_000n, 200_000n, point(10_000n, 0n), point(20_000n, 0n))]),
] as const

export const staleRecoverySnapshot = snapshot(3n, 150_000n, point(15_000n, 0n), [segment(100_000n, 150_000n, point(10_000n, 0n), point(15_000n, 0n))])

export const expectedRecoveryResults = {
  extrapolationBoundary: {
    requestedRenderTimeUS: 140_000n,
    renderTimeUS: 140_000n,
    position: point(14_000n, 0n),
    mode: 'extrapolate',
    diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 100_000n, requestedRenderTimeUS: 140_000n, extrapolatedUS: 40_000n, heldUS: 0n }],
  },
  holdBeyondBoundary: {
    requestedRenderTimeUS: 180_000n,
    renderTimeUS: 140_000n,
    position: point(14_000n, 0n),
    mode: 'hold',
    diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 100_000n, requestedRenderTimeUS: 180_000n, extrapolatedUS: 40_000n, heldUS: 40_000n }],
  },
  backwardClockIsHeld: {
    requestedRenderTimeUS: 120_000n,
    renderTimeUS: 140_000n,
    position: point(14_000n, 0n),
    mode: 'hold',
    diagnostics: [{ kind: 'interpolation_underflow', snapshotTimeUS: 100_000n, requestedRenderTimeUS: 120_000n, extrapolatedUS: 20_000n, heldUS: 0n }],
  },
  authoritativeRecovery: {
    requestedRenderTimeUS: 200_000n,
    renderTimeUS: 200_000n,
    position: point(20_000n, 0n),
    mode: 'interpolate',
    diagnostics: [{ kind: 'trajectory_correction', from: point(14_000n, 0n), to: point(20_000n, 0n), atUS: 200_000n, reason: 'authoritative_recovery' }],
  },
} as const

export const bufferTransitionSnapshots = [
  snapshot(1n, 0n, point(0n, 0n), [segment(0n, 120_000n, point(0n, 0n), point(12_000n, 0n))]),
  snapshot(2n, 120_000n, point(12_000n, 0n)),
  snapshot(3n, 200_000n, point(20_000n, 0n), [segment(120_000n, 200_000n, point(12_000n, 0n), point(20_000n, 0n))]),
] as const

export const expectedBufferTransition = {
  before: {
    requestedRenderTimeUS: 100_000n,
    renderTimeUS: 100_000n,
    position: point(10_000n, 0n),
    mode: 'interpolate',
    diagnostics: [],
  },
  after: {
    requestedRenderTimeUS: 120_000n,
    renderTimeUS: 120_000n,
    position: point(12_000n, 0n),
    mode: 'interpolate',
    diagnostics: [{ kind: 'trajectory_correction', from: point(10_000n, 0n), to: point(12_000n, 0n), atUS: 120_000n, reason: 'buffer_reconfiguration' }],
  },
  capacityAtTwo: [bufferTransitionSnapshots[0], bufferTransitionSnapshots[1]],
  capacityAtThree: bufferTransitionSnapshots,
  capacityOneAfterThird: [bufferTransitionSnapshots[2]],
} as const

export const duplicateSnapshot = snapshot(2n, 100_000n, point(10_000n, 0n))
export const conflictingEqualSequenceSnapshot = snapshot(2n, 100_000n, point(11_000n, 0n))

export const emptyState = (config: InterpolationConfig): SnapshotBufferState => ({
  config: { ...config },
  snapshots: [],
  cursor: { lastRenderTimeUS: null, lastPosition: null },
})

export const invalidInputs = [
  { id: 'W06-K03 rejects a negative render delay', call: 'create', value: { ...geometryCandidate, renderDelayUS: -1n }, code: 'invalid_config', field: 'config.renderDelayUS' },
  { id: 'W06-K03 rejects a negative extrapolation bound', call: 'create', value: { ...geometryCandidate, maxExtrapolationUS: -1n }, code: 'invalid_config', field: 'config.maxExtrapolationUS' },
  { id: 'W06-K03 rejects zero snapshot capacity', call: 'create', value: { ...geometryCandidate, maxSnapshots: 0 }, code: 'invalid_config', field: 'config.maxSnapshots' },
  { id: 'W06-K03 rejects fractional snapshot capacity', call: 'create', value: { ...geometryCandidate, maxSnapshots: 1.5 }, code: 'invalid_config', field: 'config.maxSnapshots' },
  { id: 'W06-K03 rejects a diagonal trajectory segment', call: 'ingest', value: snapshot(1n, 0n, point(100n, 100n), [segment(0n, 1n, point(0n, 0n), point(100n, 100n))]), code: 'invalid_snapshot', field: 'snapshot.path[0]' },
  { id: 'W06-K03 rejects a render time before the logical epoch', call: 'render', value: -1n, code: 'invalid_render', field: 'nowUS' },
] as const

/** Projection used only for fixture integrity; it is intentionally not a renderer. */
export function resultShape(result: RenderResult) {
  return {
    requestedRenderTimeUS: result.requestedRenderTimeUS,
    renderTimeUS: result.renderTimeUS,
    position: result.position,
    mode: result.mode,
    diagnostics: result.diagnostics,
  }
}
