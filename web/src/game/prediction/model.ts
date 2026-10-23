import { applyInput as applyMovementInput, type AdvanceResult, type InputAction, type MovementState, type Point } from '../movement/model'

/** A local input transition whose cursor belongs only to the current own-hero session. */
export type OwnHeroInput = {
  cursor: bigint
  atUS: bigint
  action: InputAction
}

/** Server state at one logical point.  It is deliberately transport-neutral. */
export type AuthoritativeOwnHeroState = {
  actorID: string
  cursor: bigint
  atUS: bigint
  worldRevision: bigint
  state: MovementState
}

export type PredictionProjectionRequest = {
  state: MovementState
  fromUS: bigint
  toUS: bigint
  worldRevision: bigint
}

export type CorrectionRequest = {
  from: Point
  to: Point
  worldRevision: bigint
}

export type DisplayCorrection = {
  kind: 'smooth' | 'immediate'
  path: readonly Point[]
}

/**
 * The caller supplies time/world policy.  W05 selects no tick, snapshot, send,
 * acknowledgement, buffer, or smoothing-threshold value.
 */
export type OwnHeroPredictionAdapter = {
  advance(request: PredictionProjectionRequest): AdvanceResult
  planCorrection(request: CorrectionRequest): DisplayCorrection | undefined
}

export type PredictionRejectionCode = 'invalid_input' | 'invalid_confirmation' | 'actor_mismatch'

export type PredictionRejection = {
  code: PredictionRejectionCode
  field: string
  cursor?: bigint
}

export type PredictionFrame = {
  atUS: bigint
  state: MovementState
}

export type OwnHeroPrediction = {
  actorID: string
  confirmed: AuthoritativeOwnHeroState
  current: PredictionFrame
  display: {
    position: Point
    correction?: DisplayCorrection
  }
  pendingInputs: readonly OwnHeroInput[]
  rejected: readonly PredictionRejection[]
}

export type LocalInputResult = {
  prediction: OwnHeroPrediction
  accepted: boolean
  rejection?: PredictionRejection
}

export type ReconciliationResult = {
  prediction: OwnHeroPrediction
  ignored: boolean
  comparison?: {
    cursor: bigint
    atUS: bigint
    predicted: MovementState
    authoritative: MovementState
    rawError: Point
  }
  replay: {
    fromUS: bigint
    toUS: bigint
    inputCursors: readonly bigint[]
  }
}

export type PredictionFrameResult = {
  prediction: OwnHeroPrediction
}

export class PredictionError extends Error {
  constructor(readonly code: 'prediction_unavailable') {
    super(code)
    this.name = 'PredictionError'
  }
}

/** Starts one local input sequence from an authoritative own-hero state. */
export function createOwnHeroPrediction(initial: AuthoritativeOwnHeroState): OwnHeroPrediction {
  const confirmed = cloneAuthoritative(initial)
  return predictionFrom(confirmed.actorID, confirmed, {
    atUS: confirmed.atUS,
    state: confirmed.state,
  }, [], [])
}

export function applyOwnHeroInput(
  prediction: OwnHeroPrediction,
  input: OwnHeroInput,
  targetUS: bigint,
  adapter: OwnHeroPredictionAdapter,
): LocalInputResult {
  const rejection = validateInput(prediction, input, targetUS)
  if (rejection) return {
    accepted: false,
    rejection: prediction.pendingInputs.length ? cloneRejection(rejection) : publicRejection(rejection),
    prediction: withRejection(prediction, rejection),
  }

  const pending = [...prediction.pendingInputs.map(cloneInput), cloneInput(input)]
  const current = project(prediction.confirmed, pending, targetUS, prediction.confirmed.worldRevision, adapter)
  return {
    accepted: true,
    prediction: predictionFrom(prediction.actorID, prediction.confirmed, current, pending, prediction.rejected),
  }
}

/** Advances a pending own-hero prediction to a caller-supplied render time. */
export function advanceOwnHeroPrediction(
  prediction: OwnHeroPrediction,
  targetUS: bigint,
  adapter: OwnHeroPredictionAdapter,
): PredictionFrameResult {
  if (targetUS < prediction.current.atUS) return { prediction: clonePrediction(prediction) }
  const current = project(prediction.confirmed, prediction.pendingInputs, targetUS, prediction.confirmed.worldRevision, adapter)
  return { prediction: predictionFrom(prediction.actorID, prediction.confirmed, current, prediction.pendingInputs, prediction.rejected) }
}

export function reconcileOwnHero(
  prediction: OwnHeroPrediction,
  confirmation: AuthoritativeOwnHeroState,
  targetUS: bigint,
  adapter: OwnHeroPredictionAdapter,
): ReconciliationResult {
  const emptyReplay = (): ReconciliationResult['replay'] => ({ fromUS: prediction.current.atUS, toUS: prediction.current.atUS, inputCursors: [] })
  if (confirmation.actorID !== prediction.actorID) {
    const rejection: PredictionRejection = { code: 'actor_mismatch', field: 'confirmation.actorID', cursor: confirmation.cursor }
    return { ignored: true, comparison: undefined, prediction: withRejection(prediction, rejection), replay: emptyReplay() }
  }
  if (confirmation.cursor < prediction.confirmed.cursor || (confirmation.cursor === prediction.confirmed.cursor && confirmation.worldRevision <= prediction.confirmed.worldRevision)) {
    return { ignored: true, comparison: undefined, prediction: clonePrediction(prediction), replay: emptyReplay() }
  }

  const matching = prediction.pendingInputs.find((input) => input.cursor === confirmation.cursor)
  if (confirmation.cursor !== prediction.confirmed.cursor && !matching) {
    const rejection: PredictionRejection = { code: 'invalid_confirmation', field: 'confirmation.cursor', cursor: confirmation.cursor }
    return { ignored: true, comparison: undefined, prediction: withRejection(prediction, rejection), replay: emptyReplay() }
  }
  if (confirmation.atUS < prediction.confirmed.atUS || confirmation.atUS > prediction.current.atUS || targetUS < confirmation.atUS || (matching !== undefined && confirmation.atUS < matching.atUS)) {
    const rejection: PredictionRejection = { code: 'invalid_confirmation', field: 'confirmation.atUS', cursor: confirmation.cursor }
    return { ignored: true, comparison: undefined, prediction: withRejection(prediction, rejection), replay: emptyReplay() }
  }

  // Compare under the revision that produced the stored pending-input history.
  const historicalInputs = prediction.pendingInputs.filter((input) => input.cursor <= confirmation.cursor)
  const historical = project(prediction.confirmed, historicalInputs, confirmation.atUS, prediction.confirmed.worldRevision, adapter)
  const authoritative = cloneAuthoritative(confirmation)
  const rawError = subtract(authoritative.state.position, historical.state.position)
  const pending = prediction.pendingInputs.filter((input) => input.cursor > confirmation.cursor).map(cloneInput)
  const replayToUS = targetUS
  const current = project(authoritative, pending, replayToUS, authoritative.worldRevision, adapter)
  // Raw error belongs to the historical confirmation point.  Rendering remains
  // at the caller's current time, so correct from the previous display to the
  // rebased-and-replayed current state rather than rewinding to that history.
  const displayError = subtract(current.state.position, prediction.display.position)
  const correction = hasError(displayError)
    ? cloneCorrection(adapter.planCorrection({ from: clonePoint(prediction.display.position), to: clonePoint(current.state.position), worldRevision: authoritative.worldRevision }))
    : undefined
  const rebased = predictionFrom(prediction.actorID, authoritative, current, pending, prediction.rejected, correction ? {
    position: prediction.display.position,
    correction,
  } : undefined)

  return {
    ignored: false,
    comparison: {
      cursor: confirmation.cursor,
      atUS: confirmation.atUS,
      predicted: cloneState(historical.state),
      authoritative: cloneState(authoritative.state),
      rawError,
    },
    prediction: rebased,
    replay: { fromUS: authoritative.atUS, toUS: replayToUS, inputCursors: pending.map((input) => input.cursor) },
  }
}

function validateInput(prediction: OwnHeroPrediction, input: OwnHeroInput, targetUS: bigint): PredictionRejection | undefined {
  const last = prediction.pendingInputs[prediction.pendingInputs.length - 1]
  const priorCursor = last?.cursor ?? prediction.confirmed.cursor
  const priorTime = last?.atUS ?? prediction.confirmed.atUS
  if (input.cursor <= priorCursor) return rejection('invalid_input', 'input.cursor', input.cursor)
  if (input.atUS < priorTime || input.atUS < prediction.confirmed.atUS || input.atUS > targetUS || targetUS < prediction.current.atUS) return rejection('invalid_input', 'input.atUS', input.cursor)
  if (!direction(input.action.direction) || typeof input.action.pressed !== 'boolean') return rejection('invalid_input', 'input.action', input.cursor)
  return undefined
}

function project(base: AuthoritativeOwnHeroState, pending: readonly OwnHeroInput[], targetUS: bigint, revision: bigint, adapter: OwnHeroPredictionAdapter): PredictionFrame {
  let now = base.atUS
  let state = cloneState(base.state)
  for (const input of pending) {
    if (input.atUS > targetUS) break
    if (input.atUS > now) state = advanceAdapter(adapter, state, now, input.atUS, revision)
    state = cloneState(applyMovementInput(state, cloneAction(input.action)))
    // Unacknowledged input may predate a newer authoritative snapshot.
    // Replay it from that snapshot without moving the simulation clock back.
    if (input.atUS > now) now = input.atUS
  }
  if (targetUS > now) state = advanceAdapter(adapter, state, now, targetUS, revision)
  return { atUS: targetUS, state: cloneState(state) }
}

function advanceAdapter(adapter: OwnHeroPredictionAdapter, state: MovementState, fromUS: bigint, toUS: bigint, worldRevision: bigint): MovementState {
  const result = adapter.advance({ state: cloneState(state), fromUS, toUS, worldRevision })
  return cloneState(result.state)
}

function predictionFrom(actorID: string, confirmed: AuthoritativeOwnHeroState, current: PredictionFrame, pendingInputs: readonly OwnHeroInput[], rejected: readonly PredictionRejection[], display?: OwnHeroPrediction['display']): OwnHeroPrediction {
  return {
    actorID,
    confirmed: cloneAuthoritative(confirmed),
    current: { atUS: current.atUS, state: cloneState(current.state) },
    display: display ? cloneDisplay(display) : { position: clonePoint(current.state.position) },
    pendingInputs: pendingInputs.map(cloneInput),
    rejected: rejected.map(cloneRejection),
  }
}

function withRejection(prediction: OwnHeroPrediction, item: PredictionRejection): OwnHeroPrediction {
  return predictionFrom(prediction.actorID, prediction.confirmed, prediction.current, prediction.pendingInputs, [...prediction.rejected, item], prediction.display)
}

function clonePrediction(value: OwnHeroPrediction): OwnHeroPrediction {
  return predictionFrom(value.actorID, value.confirmed, value.current, value.pendingInputs, value.rejected, value.display)
}

function cloneAuthoritative(value: AuthoritativeOwnHeroState): AuthoritativeOwnHeroState {
  return { actorID: value.actorID, cursor: value.cursor, atUS: value.atUS, worldRevision: value.worldRevision, state: cloneState(value.state) }
}

function cloneInput(value: OwnHeroInput): OwnHeroInput {
  return { cursor: value.cursor, atUS: value.atUS, action: cloneAction(value.action) }
}

function cloneAction(value: InputAction): InputAction {
  return { direction: value.direction, pressed: value.pressed }
}

function cloneState(value: MovementState): MovementState {
  return { position: clonePoint(value.position), carry: value.carry, held: [...value.held], escapeCells: value.escapeCells.map(cloneCell) }
}

function clonePoint(value: Point): Point {
  return { x: value.x, y: value.y }
}

function cloneCell(value: MovementState['escapeCells'][number]): MovementState['escapeCells'][number] {
  return { col: value.col, row: value.row }
}

function cloneDisplay(value: OwnHeroPrediction['display']): OwnHeroPrediction['display'] {
  const correction = cloneCorrection(value.correction)
  return correction ? { position: clonePoint(value.position), correction } : { position: clonePoint(value.position) }
}

function cloneCorrection(value: DisplayCorrection | undefined): DisplayCorrection | undefined {
  return value && { kind: value.kind, path: value.path.map(clonePoint) }
}

function cloneRejection(value: PredictionRejection): PredictionRejection {
  return value.cursor === undefined ? { code: value.code, field: value.field } : { code: value.code, field: value.field, cursor: value.cursor }
}

function rejection(code: PredictionRejectionCode, field: string, cursor: bigint): PredictionRejection {
  return { code, field, cursor }
}

function publicRejection(value: PredictionRejection): PredictionRejection {
  return { code: value.code, field: value.field }
}

function direction(value: unknown): value is InputAction['direction'] {
  return value === 'up' || value === 'down' || value === 'left' || value === 'right'
}

function subtract(to: Point, from: Point): Point {
  return { x: to.x - from.x, y: to.y - from.y }
}

function hasError(value: Point): boolean {
  return value.x !== 0n || value.y !== 0n
}
