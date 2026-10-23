/** Pure, exact interpolation of one opponent's authoritative path history. */
export type WorldPoint = { x: bigint; y: bigint }

export type PathSegment = {
  fromUS: bigint
  toUS: bigint
  from: WorldPoint
  to: WorldPoint
}

export type OpponentSnapshot = {
  sequence: bigint
  atUS: bigint
  position: WorldPoint
  path: readonly PathSegment[]
}

/** These are L01 experiment labels. They do not select a production policy. */
export type InterpolationConfig = {
  bufferPolicy: 'fixed-delay-candidate' | 'adaptive-delay-candidate'
  renderDelayUS: bigint
  maxExtrapolationUS: bigint
  maxSnapshots: number
}

export type RenderCursor = {
  lastRenderTimeUS: bigint | null
  lastPosition: WorldPoint | null
  /** Internal continuity marker carried in the immutable public value. */
  pendingRecovery?: boolean
}

export type SnapshotBufferState = {
  config: InterpolationConfig
  snapshots: readonly OpponentSnapshot[]
  cursor: RenderCursor
}

export type IngestResult = {
  state: SnapshotBufferState
  accepted: boolean
  reason?: 'stale' | 'duplicate' | 'conflict'
}

export type InterpolationDiagnostic =
  | {
      kind: 'interpolation_underflow'
      snapshotTimeUS: bigint
      requestedRenderTimeUS: bigint
      extrapolatedUS: bigint
      heldUS: bigint
    }
  | {
      kind: 'trajectory_correction'
      from: WorldPoint
      to: WorldPoint
      atUS: bigint
      reason: 'authoritative_recovery' | 'buffer_reconfiguration'
    }

export type RenderResult = {
  state: SnapshotBufferState
  requestedRenderTimeUS: bigint
  renderTimeUS: bigint
  position: WorldPoint
  mode: 'interpolate' | 'extrapolate' | 'hold'
  diagnostics: readonly InterpolationDiagnostic[]
}

export type InterpolationErrorCode = 'invalid_config' | 'invalid_snapshot' | 'invalid_render'

export class InterpolationError extends Error {
  constructor(readonly code: InterpolationErrorCode, readonly field: string) {
    super(`opponent interpolation ${code} at ${field}`)
    this.name = 'InterpolationError'
  }
}

export function createSnapshotBuffer(config: InterpolationConfig): SnapshotBufferState {
  validateConfig(config)
  return { config: cloneConfig(config), snapshots: [], cursor: { lastRenderTimeUS: null, lastPosition: null } }
}

export function ingestSnapshot(state: SnapshotBufferState, snapshot: OpponentSnapshot): IngestResult {
  validateState(state)
  validateSnapshot(snapshot)
  const next = cloneState(state)
  const newest = next.snapshots.at(-1)
  const sameSequence = next.snapshots.find((item) => item.sequence === snapshot.sequence)
  if (sameSequence) {
    return sameSnapshot(snapshot, sameSequence)
      ? { state: next, accepted: false, reason: 'duplicate' }
      : { state: next, accepted: false, reason: 'conflict' }
  }
  if (newest) {
    if (snapshot.sequence < newest.sequence || snapshot.atUS < newest.atUS) return { state: next, accepted: false, reason: 'stale' }
  }

  const wasBeyondNewest = newest !== undefined && next.cursor.lastRenderTimeUS !== null && next.cursor.lastRenderTimeUS > newest.atUS
  const snapshots = [...next.snapshots.map(cloneSnapshot), cloneSnapshot(snapshot)]
  const retained = snapshots.slice(-next.config.maxSnapshots)
  return {
    state: {
      config: cloneConfig(next.config),
      snapshots: retained,
      cursor: cloneCursor(next.cursor, wasBeyondNewest || next.cursor.pendingRecovery === true),
    },
    accepted: true,
  }
}

/** Replaces an explicit L01 candidate during one local render sequence. */
export function reconfigureSnapshotBuffer(state: SnapshotBufferState, config: InterpolationConfig, nowUS: bigint): RenderResult {
  validateState(state)
  validateConfig(config)
  validateRenderTime(nowUS)
  const prepared: SnapshotBufferState = {
    config: cloneConfig(config),
    snapshots: state.snapshots.slice(-config.maxSnapshots).map(cloneSnapshot),
    cursor: cloneCursor(state.cursor),
  }
  const result = render(prepared, nowUS)
  const before = state.cursor.lastPosition
  const diagnostics: InterpolationDiagnostic[] = result.diagnostics.map(cloneDiagnostic)
  if (before !== null) {
    diagnostics.unshift({
      kind: 'trajectory_correction',
      from: clonePoint(before),
      to: clonePoint(result.position),
      atUS: result.renderTimeUS,
      reason: 'buffer_reconfiguration',
    })
  }
  return { ...result, state: cloneState(result.state), position: clonePoint(result.position), diagnostics }
}

export function renderOpponent(state: SnapshotBufferState, nowUS: bigint): RenderResult {
  validateState(state)
  validateRenderTime(nowUS)
  return render(cloneState(state), nowUS)
}

function render(state: SnapshotBufferState, nowUS: bigint): RenderResult {
  const snapshots = state.snapshots
  const requestedRenderTimeUS = nowUS < state.config.renderDelayUS ? 0n : nowUS - state.config.renderDelayUS
  if (!snapshots.length) throw renderError('state.snapshots')

  const newest = snapshots[snapshots.length - 1]!
  const cursor = state.cursor
  const regressed = cursor.lastRenderTimeUS !== null && requestedRenderTimeUS < cursor.lastRenderTimeUS
  const desired = regressed ? cursor.lastRenderTimeUS! : requestedRenderTimeUS
  const diagnostics: InterpolationDiagnostic[] = []
  const underflow = requestedRenderTimeUS > newest.atUS
    ? underflowDiagnostic(snapshots, requestedRenderTimeUS, state.config.maxExtrapolationUS)
    : undefined
  if (underflow) diagnostics.push(underflow)

  let renderTimeUS: bigint
  let position: WorldPoint
  let mode: RenderResult['mode']
  if (regressed) {
    renderTimeUS = cursor.lastRenderTimeUS!
    position = clonePoint(cursor.lastPosition!)
    mode = 'hold'
  } else if (desired <= newest.atUS) {
    renderTimeUS = desired
    position = positionAt(snapshots, desired)
    mode = 'interpolate'
  } else {
    const terminal = terminalSegment(snapshots, newest.atUS)
    const allowed = terminal === undefined ? 0n : min(desired - newest.atUS, state.config.maxExtrapolationUS)
    if (terminal !== undefined && allowed === desired - newest.atUS) {
      renderTimeUS = desired
      position = extrapolate(terminal, desired)
      mode = 'extrapolate'
    } else {
      renderTimeUS = newest.atUS + allowed
      position = terminal === undefined ? clonePoint(newest.position) : extrapolate(terminal, renderTimeUS)
      mode = 'hold'
    }
  }

  if (cursor.lastRenderTimeUS !== null && renderTimeUS < cursor.lastRenderTimeUS) {
    renderTimeUS = cursor.lastRenderTimeUS
    position = clonePoint(cursor.lastPosition!)
    mode = 'hold'
  }

  if (cursor.pendingRecovery === true && cursor.lastPosition !== null) {
    diagnostics.push({
      kind: 'trajectory_correction',
      from: clonePoint(cursor.lastPosition),
      to: clonePoint(position),
      atUS: renderTimeUS,
      reason: 'authoritative_recovery',
    })
  }
  const next: SnapshotBufferState = {
    config: cloneConfig(state.config),
    snapshots: snapshots.map(cloneSnapshot),
    cursor: { lastRenderTimeUS: renderTimeUS, lastPosition: clonePoint(position) },
  }
  return { state: next, requestedRenderTimeUS, renderTimeUS, position: clonePoint(position), mode, diagnostics: diagnostics.map(cloneDiagnostic) }
}

function positionAt(snapshots: readonly OpponentSnapshot[], atUS: bigint): WorldPoint {
  const exact = snapshots.find((snapshot) => snapshot.atUS === atUS)
  if (exact) return clonePoint(exact.position)
  let closest: { atUS: bigint; position: WorldPoint } | undefined
  for (const snapshot of snapshots) {
    if (snapshot.atUS <= atUS && (!closest || snapshot.atUS > closest.atUS)) closest = { atUS: snapshot.atUS, position: snapshot.position }
    for (const segment of snapshot.path) {
      if (atUS >= segment.fromUS && atUS <= segment.toUS) return interpolate(segment, atUS)
      if (segment.toUS <= atUS && (!closest || segment.toUS > closest.atUS)) closest = { atUS: segment.toUS, position: segment.to }
      if (segment.fromUS <= atUS && (!closest || segment.fromUS > closest.atUS)) closest = { atUS: segment.fromUS, position: segment.from }
    }
  }
  if (closest) return clonePoint(closest.position)
  return clonePoint(snapshots[0]!.position)
}

function underflowDiagnostic(snapshots: readonly OpponentSnapshot[], requested: bigint, limit: bigint): Extract<InterpolationDiagnostic, { kind: 'interpolation_underflow' }> {
  const newest = snapshots[snapshots.length - 1]!
  const terminal = terminalSegment(snapshots, newest.atUS)
  const after = requested - newest.atUS
  const extrapolatedUS = terminal === undefined ? 0n : min(after, limit)
  return {
    kind: 'interpolation_underflow',
    snapshotTimeUS: newest.atUS,
    requestedRenderTimeUS: requested,
    extrapolatedUS,
    heldUS: after - extrapolatedUS,
  }
}

function terminalSegment(snapshots: readonly OpponentSnapshot[], atUS: bigint): PathSegment | undefined {
  for (let index = snapshots.length - 1; index >= 0; index--) {
    const path = snapshots[index]!.path
    for (let segmentIndex = path.length - 1; segmentIndex >= 0; segmentIndex--) {
      const segment = path[segmentIndex]!
      if (segment.toUS === atUS && segment.toUS > segment.fromUS && !samePoint(segment.from, segment.to)) return segment
    }
  }
  return undefined
}

function interpolate(segment: PathSegment, atUS: bigint): WorldPoint {
  if (atUS <= segment.fromUS) return clonePoint(segment.from)
  if (atUS >= segment.toUS) return clonePoint(segment.to)
  const elapsed = atUS - segment.fromUS
  const duration = segment.toUS - segment.fromUS
  return {
    x: segment.from.x + ((segment.to.x - segment.from.x) * elapsed) / duration,
    y: segment.from.y + ((segment.to.y - segment.from.y) * elapsed) / duration,
  }
}

function extrapolate(segment: PathSegment, atUS: bigint): WorldPoint {
  const duration = segment.toUS - segment.fromUS
  const elapsed = atUS - segment.fromUS
  return {
    x: segment.from.x + ((segment.to.x - segment.from.x) * elapsed) / duration,
    y: segment.from.y + ((segment.to.y - segment.from.y) * elapsed) / duration,
  }
}

function validateConfig(config: InterpolationConfig): void {
  if (config.bufferPolicy !== 'fixed-delay-candidate' && config.bufferPolicy !== 'adaptive-delay-candidate') throw configError('config.bufferPolicy')
  if (typeof config.renderDelayUS !== 'bigint' || config.renderDelayUS < 0n) throw configError('config.renderDelayUS')
  if (typeof config.maxExtrapolationUS !== 'bigint' || config.maxExtrapolationUS < 0n) throw configError('config.maxExtrapolationUS')
  if (!Number.isInteger(config.maxSnapshots) || config.maxSnapshots < 1) throw configError('config.maxSnapshots')
}

function validateState(state: SnapshotBufferState): void {
  validateConfig(state.config)
  if (!Array.isArray(state.snapshots)) throw renderError('state.snapshots')
  if (state.cursor.lastRenderTimeUS !== null && (typeof state.cursor.lastRenderTimeUS !== 'bigint' || state.cursor.lastRenderTimeUS < 0n)) throw renderError('state.cursor.lastRenderTimeUS')
  if ((state.cursor.lastRenderTimeUS === null) !== (state.cursor.lastPosition === null)) throw renderError('state.cursor')
  for (const snapshot of state.snapshots) validateSnapshot(snapshot)
}

function validateSnapshot(snapshot: OpponentSnapshot): void {
  if (typeof snapshot.sequence !== 'bigint' || snapshot.sequence < 0n) throw snapshotError('snapshot.sequence')
  if (typeof snapshot.atUS !== 'bigint' || snapshot.atUS < 0n) throw snapshotError('snapshot.atUS')
  validatePoint(snapshot.position, 'snapshot.position')
  let previous = -1n
  for (let index = 0; index < snapshot.path.length; index++) {
    const segment = snapshot.path[index]!
    const field = `snapshot.path[${index}]`
    if (typeof segment.fromUS !== 'bigint' || typeof segment.toUS !== 'bigint' || segment.fromUS < 0n || segment.toUS <= segment.fromUS || segment.fromUS < previous) throw snapshotError(field)
    validatePoint(segment.from, field)
    validatePoint(segment.to, field)
    if (segment.from.x !== segment.to.x && segment.from.y !== segment.to.y) throw snapshotError(field)
    previous = segment.toUS
  }
}

function validateRenderTime(nowUS: bigint): void {
  if (typeof nowUS !== 'bigint' || nowUS < 0n) throw renderError('nowUS')
}

function validatePoint(point: WorldPoint, field: string): void {
  if (typeof point?.x !== 'bigint' || typeof point?.y !== 'bigint') throw snapshotError(field)
}

function cloneState(state: SnapshotBufferState): SnapshotBufferState {
  return { config: cloneConfig(state.config), snapshots: state.snapshots.map(cloneSnapshot), cursor: cloneCursor(state.cursor) }
}
function cloneConfig(config: InterpolationConfig): InterpolationConfig { return { ...config } }
function cloneSnapshot(snapshot: OpponentSnapshot): OpponentSnapshot { return { sequence: snapshot.sequence, atUS: snapshot.atUS, position: clonePoint(snapshot.position), path: snapshot.path.map(cloneSegment) } }
function cloneSegment(segment: PathSegment): PathSegment { return { fromUS: segment.fromUS, toUS: segment.toUS, from: clonePoint(segment.from), to: clonePoint(segment.to) } }
function clonePoint(point: WorldPoint): WorldPoint { return { x: point.x, y: point.y } }
function cloneCursor(cursor: RenderCursor, pendingRecovery = cursor.pendingRecovery === true): RenderCursor {
  return { lastRenderTimeUS: cursor.lastRenderTimeUS, lastPosition: cursor.lastPosition === null ? null : clonePoint(cursor.lastPosition), ...(pendingRecovery ? { pendingRecovery: true } : {}) }
}
function cloneDiagnostic(diagnostic: InterpolationDiagnostic): InterpolationDiagnostic {
  return diagnostic.kind === 'interpolation_underflow'
    ? { ...diagnostic }
    : { ...diagnostic, from: clonePoint(diagnostic.from), to: clonePoint(diagnostic.to) }
}
function sameSnapshot(a: OpponentSnapshot, b: OpponentSnapshot): boolean {
  return a.sequence === b.sequence && a.atUS === b.atUS && samePoint(a.position, b.position) && a.path.length === b.path.length && a.path.every((segment, index) => {
    const other = b.path[index]!
    return segment.fromUS === other.fromUS && segment.toUS === other.toUS && samePoint(segment.from, other.from) && samePoint(segment.to, other.to)
  })
}
function samePoint(a: WorldPoint, b: WorldPoint): boolean { return a.x === b.x && a.y === b.y }
function min(a: bigint, b: bigint): bigint { return a < b ? a : b }
function configError(field: string): InterpolationError { return new InterpolationError('invalid_config', field) }
function snapshotError(field: string): InterpolationError { return new InterpolationError('invalid_snapshot', field) }
function renderError(field: string): InterpolationError { return new InterpolationError('invalid_render', field) }
