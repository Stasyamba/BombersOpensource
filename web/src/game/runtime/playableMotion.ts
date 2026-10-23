import { advance, type Direction, type InputAction, type LocalGrid, type MovementState, type Point } from '../movement/model'
import { applyOwnHeroInput, createOwnHeroPrediction, reconcileOwnHero, advanceOwnHeroPrediction, type AuthoritativeOwnHeroState, type OwnHeroPrediction } from '../prediction/model'
import { createSnapshotBuffer, ingestSnapshot, renderOpponent, type SnapshotBufferState, type PathSegment } from '../interpolation/opponentInterpolation'

export type PublicTile = { x: number; y: number; kind: string }
export type PublicBomb = { x: number; y: number }
export type WirePath = { from_us: number; to_us: number; from_x: number; from_y: number; to_x: number; to_y: number }
export type MotionPlayer = { name: string; x: number; y: number; speed: number; cursor: number; held: string[]; alive: boolean; carry: number; path?: WirePath[]; path_complete?: boolean; applied_cursor?: number; applied_at_us?: number }
export type MotionFrame = { matchID: string; sequence: number; atUS: number; tiles: PublicTile[]; bombs: PublicBomb[]; players: MotionPlayer[]; server_epoch_id?: string; produced_at_ms?: number }
export type DisplayPoint = { x: number; y: number }
export type ActorRenderDiagnostic = {
  position: Point; atUS: bigint; mode: 'predict' | 'interpolate' | 'extrapolate' | 'hold';
  holdMS: number; underflowMS: number; extrapolationMS: number; expectedMoving: boolean;
  path: readonly PathSegment[]; pathKnown: boolean; alive: boolean;
  expectedPosition?: Point;
}
export type MotionRender = {
  own?: DisplayPoint; opponents: Map<string, DisplayPoint>; rawError?: DisplayPoint;
  id: number; atMS: number; atUS: bigint; generation: number; inputCursor: number;
  ownDiagnostic?: ActorRenderDiagnostic; opponentDiagnostics: Map<string, ActorRenderDiagnostic>;
  reference: { prediction?: OwnHeroPrediction; opponents: Map<string, SnapshotBufferState>; frame: MotionFrame; topologyVersion: number };
}
export type MotionObservation =
  | { kind: 'comparison'; atMS: number; atUS: bigint; cursor: bigint; worldRevision: bigint; sourceRevision: bigint;
      known: boolean; reason?: string; predicted?: Point; authoritative: Point; beforeCurrent: Point; afterCurrent: Point; targetUS: bigint }
  | { kind: 'discontinuity'; actor: string; ownership: 'own' | 'opponent'; atMS: number; atUS: bigint; before: Point; after: Point; recovery: boolean }
  | { kind: 'clock-reanchor' | 'prediction-rejected' | 'stale-snapshot' | 'path-rejected'; atMS: number; reason: string }

const CELL = 40_000n
const config = { bufferPolicy: 'fixed-delay-candidate' as const, renderDelayUS: 100_000n, maxExtrapolationUS: 40_000n, maxSnapshots: 32 }
const MAX_PREDICTION_US = 250_000n

export class PlayableMotionRuntime {
  private prediction?: OwnHeroPrediction
  private opponents = new Map<string, SnapshotBufferState>()
  private matchID = ''
  private latestAtUS = 0n
  private latestWallMS = 0
  private nextCursor = 0n
  private renderedAtUS = 0n
  private opponentLast = new Map<string, { atUS: bigint; position: Point }>()
  private rawError?: DisplayPoint
  private lastFrame?: MotionFrame
  private confirmedFrame?: MotionFrame
  private generation = 0
  private renderID = 0
  private topologyVersion = 0
  private confirmedTopologyVersion = 0
  private committedReference?: MotionRender['reference']
  private committedGeneration = -1
  constructor(private readonly ownName: string, private observe?: (value: MotionObservation) => void) {}
  setObserver(observe?: (value: MotionObservation) => void): void { this.observe = observe }

  reset(): void {
    this.prediction = undefined; this.opponents.clear(); this.opponentLast.clear(); this.matchID = ''
    this.latestAtUS = 0n; this.latestWallMS = 0; this.nextCursor = 0n; this.renderedAtUS = 0n
    this.rawError = undefined; this.lastFrame = undefined; this.confirmedFrame = undefined
    this.topologyVersion = 0; this.confirmedTopologyVersion = 0; this.generation++
    this.committedReference = undefined; this.committedGeneration = -1
  }

  ingest(frame: MotionFrame, nowMS: number): MotionRender {
    if (this.matchID !== frame.matchID) { this.reset(); this.matchID = frame.matchID }
    const previous = this.lastFrame
    if (previous && (frame.sequence <= previous.sequence || frame.atUS < previous.atUS)) {
      this.emit({ kind: 'stale-snapshot', atMS: nowMS, reason: 'sequence_or_world_time' })
      return this.render(previous, nowMS)
    }
    const oldAt = this.renderedAtUS
    const arrivalGapMS = nowMS - this.latestWallMS
    if (previous && geometrySignature(previous, this.ownName) !== geometrySignature(frame, this.ownName)) this.topologyVersion++
    this.latestAtUS = BigInt(frame.atUS); this.latestWallMS = nowMS
    const own = frame.players.find(player => player.name === this.ownName)
    const stalledWorldMS = previous ? arrivalGapMS - (frame.atUS - previous.atUS) / 1000 : 0
    const reanchor = previous !== undefined && stalledWorldMS > Number(MAX_PREDICTION_US) / 1000 && this.latestAtUS < oldAt
    if (reanchor) {
      // A delayed world can resume behind the capped local projection. Start a
      // new clock generation; waiting for the old projected time would freeze new input.
      this.renderedAtUS = this.latestAtUS; this.generation++
      this.emit({ kind: 'clock-reanchor', atMS: nowMS, reason: 'authoritative_world_behind_after_gap' })
    }
    const target = this.renderTime(nowMS)
    if (own?.alive) {
      const authoritative = toAuthoritative(own, frame)
      if (!this.prediction) {
        this.prediction = createOwnHeroPrediction(authoritative); this.nextCursor = authoritative.cursor
        this.confirmedFrame = frame; this.confirmedTopologyVersion = this.topologyVersion
      } else if (reanchor) {
        const before = this.prediction.display.position
        const pending = this.prediction.pendingInputs.filter(input => input.cursor > authoritative.cursor)
        this.prediction = createOwnHeroPrediction(authoritative)
        for (const input of pending) this.prediction = applyOwnHeroInput(this.prediction,
          { ...input, atUS: authoritative.atUS }, authoritative.atUS, adapter(frame, own.speed)).prediction
        this.nextCursor = max(this.nextCursor, authoritative.cursor)
        this.rawError = undefined; this.confirmedFrame = frame; this.confirmedTopologyVersion = this.topologyVersion
        this.emit({ kind: 'comparison', atMS: nowMS, atUS: authoritative.atUS, cursor: authoritative.cursor,
          worldRevision: authoritative.worldRevision, sourceRevision: BigInt(previous!.sequence), known: false, reason: 'clock_generation_changed',
          authoritative: authoritative.state.position, beforeCurrent: before, afterCurrent: this.prediction.current.state.position, targetUS: target })
        this.emit({ kind: 'discontinuity', actor: this.ownName, ownership: 'own', atMS: nowMS, atUS: target,
          before, after: this.prediction.display.position, recovery: true })
      } else if (this.prediction.pendingInputs.length === 0 || authoritative.cursor > this.prediction.confirmed.cursor) {
        const oldFrame = this.confirmedFrame ?? previous ?? frame
        const oldSpeed = oldFrame.players.find(player => player.name === this.ownName)?.speed ?? own.speed
        const projectedTarget = max(target, authoritative.atUS)
        this.prediction = advanceOwnHeroPrediction(this.prediction, projectedTarget, adapter(oldFrame, oldSpeed)).prediction
        const before = this.prediction.current.state.position
        const sourceRevision = this.prediction.confirmed.worldRevision
        const matching = this.prediction.pendingInputs.find(input => input.cursor === authoritative.cursor)
        const inputTimeAhead = matching !== undefined && matching.atUS > authoritative.atUS
        // Wire cursor confirms server application, not the client's estimated
        // application timestamp. Rebase without inventing a comparable history.
        if (inputTimeAhead) {
          const pending = this.prediction.pendingInputs.filter(input => input.cursor > authoritative.cursor)
          this.prediction = createOwnHeroPrediction(authoritative)
          for (const input of pending) this.prediction = applyOwnHeroInput(this.prediction,
            { ...input, atUS: max(authoritative.atUS, input.atUS) }, max(projectedTarget, input.atUS), adapter(frame, own.speed)).prediction
          this.prediction = advanceOwnHeroPrediction(this.prediction, projectedTarget, adapter(frame, own.speed)).prediction
          this.rawError = undefined
          this.emit({ kind: 'comparison', atMS: nowMS, atUS: authoritative.atUS, cursor: authoritative.cursor,
            worldRevision: authoritative.worldRevision, sourceRevision, known: false, reason: 'input_application_time_unknown',
            authoritative: authoritative.state.position, beforeCurrent: before, afterCurrent: this.prediction.current.state.position, targetUS: projectedTarget })
          this.confirmedFrame = frame; this.confirmedTopologyVersion = this.topologyVersion
        } else {
          const historicalAdapter = adapter(oldFrame, oldSpeed)
          const currentAdapter = adapter(frame, own.speed)
          const result = reconcileOwnHero(this.prediction, authoritative, projectedTarget, {
            advance: request => (request.worldRevision === authoritative.worldRevision ? currentAdapter : historicalAdapter).advance(request),
            planCorrection: () => undefined,
          })
          const known = !result.ignored && !!result.comparison && this.confirmedTopologyVersion === this.topologyVersion
          this.prediction = { ...result.prediction, rejected: result.prediction.rejected.slice(-16) }
          this.rawError = known && result.comparison ? display(result.comparison.rawError) : undefined
          this.emit({ kind: 'comparison', atMS: nowMS, atUS: authoritative.atUS, cursor: authoritative.cursor,
            worldRevision: authoritative.worldRevision, sourceRevision, known,
            reason: result.ignored ? 'confirmation_rejected' : known ? undefined : 'world_history_changed',
            predicted: result.comparison?.predicted.position, authoritative: authoritative.state.position,
            beforeCurrent: before, afterCurrent: this.prediction.current.state.position, targetUS: projectedTarget })
          if (result.ignored) this.emit({ kind: 'prediction-rejected', atMS: nowMS, reason: this.prediction.rejected.at(-1)?.field ?? 'stale_confirmation' })
          else { this.confirmedFrame = frame; this.confirmedTopologyVersion = this.topologyVersion }
        }
        this.emit({ kind: 'discontinuity', actor: this.ownName, ownership: 'own', atMS: nowMS, atUS: projectedTarget,
          before, after: this.prediction.display.position, recovery: false })
      }
    } else if (own) {
      const corpse = toAuthoritative({ ...own, held: [] }, frame)
      this.prediction = createOwnHeroPrediction(corpse); this.nextCursor = max(this.nextCursor, corpse.cursor)
      this.confirmedFrame = frame; this.confirmedTopologyVersion = this.topologyVersion
    }
    for (const player of frame.players) {
      if (player.name === this.ownName) continue
      const position = point(player)
      const prior = this.opponents.get(player.name)
      const previousPosition = this.observe && prior && renderOpponent(prior, reanchor ? oldAt : target).position
      const old = this.opponentLast.get(player.name)
      const suppliedPath = wirePath(player, frame.atUS)
      if (player.path != null && suppliedPath === undefined) this.emit({ kind: 'path-rejected', atMS: nowMS, reason: 'invalid_wire_path' })
      const path = suppliedPath ?? (old && pathSafe(frame, old.position, position, BigInt(frame.atUS) - old.atUS)
        ? [{ fromUS: old.atUS, toUS: BigInt(frame.atUS), from: old.position, to: position }] : [])
      const buffer = reanchor || !prior ? createSnapshotBuffer(config) : prior
      const next = ingestSnapshot(buffer, { sequence: BigInt(frame.sequence), atUS: BigInt(frame.atUS), position, path }).state
      this.opponents.set(player.name, next)
      this.opponentLast.set(player.name, { atUS: BigInt(frame.atUS), position })
      if (previousPosition) this.emit({ kind: 'discontinuity', actor: player.name, ownership: 'opponent', atMS: nowMS, atUS: target,
        before: previousPosition, after: renderOpponent(next, target).position, recovery: reanchor || prior!.cursor.pendingRecovery === true })
    }
    this.lastFrame = frame
    return this.render(frame, nowMS)
  }

  input(action: InputAction, frame: MotionFrame, nowMS: number): { cursor: number; action: InputAction } | undefined {
    const own = frame.players.find(player => player.name === this.ownName)
    if (!this.prediction || !own?.alive || this.prediction.pendingInputs.length >= 64) return undefined
    const atUS = this.renderTime(nowMS)
    const cursor = this.nextCursor + 1n
    const result = applyOwnHeroInput(this.prediction, { cursor, atUS, action }, atUS, adapter(frame, own.speed))
    if (!result.accepted) { this.emit({ kind: 'prediction-rejected', atMS: nowMS, reason: result.rejection?.field ?? 'input' }); return undefined }
    this.prediction = result.prediction; this.nextCursor = cursor
    const reference = this.committedReference
    if (reference?.prediction && this.committedGeneration === this.generation) {
      const oldSpeed = reference.frame.players.find(player => player.name === this.ownName)?.speed ?? own.speed
      reference.prediction = applyOwnHeroInput(reference.prediction, { cursor, atUS, action }, atUS, adapter(reference.frame, oldSpeed)).prediction
    }
    return { cursor: Number(cursor), action }
  }

  render(frame: MotionFrame, nowMS: number): MotionRender {
    const atUS = this.renderTime(nowMS)
    const result: MotionRender = { opponents: new Map(), opponentDiagnostics: new Map(), id: ++this.renderID,
      atMS: nowMS, atUS, generation: this.generation, inputCursor: Number(this.nextCursor),
      reference: { opponents: new Map(), frame, topologyVersion: this.topologyVersion } }
    const reference = this.committedGeneration === this.generation ? this.committedReference : undefined
    const own = frame.players.find(player => player.name === this.ownName)
    if (this.prediction && own?.alive) {
      this.prediction = advanceOwnHeroPrediction(this.prediction, atUS, adapter(frame, own.speed)).prediction
      const position = this.prediction.display.position
      result.own = display(position); result.rawError = this.rawError
      if (this.observe) {
        const moving = canMove(this.prediction.current.state, frame, own.speed)
        const heldMS = moving ? Math.max(0, nowMS - this.latestWallMS - Number(MAX_PREDICTION_US) / 1000) : 0
        const previousPrediction = reference?.prediction
        const oldSpeed = reference?.frame.players.find(player => player.name === this.ownName)?.speed ?? own.speed
        // A world update is precisely what this before/after render comparison
        // measures. Raw physics comparison handles topology uncertainty separately.
        const referenceKnown = !!previousPrediction
        const expectedPosition = referenceKnown
          ? advanceOwnHeroPrediction(previousPrediction!, atUS, adapter(reference!.frame, oldSpeed)).prediction.display.position : undefined
        result.ownDiagnostic = { position, atUS, mode: heldMS > 0 ? 'hold' : 'predict', holdMS: heldMS, underflowMS: 0,
          extrapolationMS: Math.max(0, Number(atUS - this.latestAtUS) / 1000), expectedMoving: moving,
          path: [], pathKnown: referenceKnown, alive: true, expectedPosition }
      }
    } else if (own) {
      result.own = { x: own.x, y: own.y }
      result.ownDiagnostic = { position: point(own), atUS, mode: 'hold', holdMS: 0, underflowMS: 0, extrapolationMS: 0,
        expectedMoving: false, path: [], pathKnown: true, alive: false }
    }
    for (const [name, buffer] of this.opponents) {
      const rendered = renderOpponent(buffer, atUS)
      this.opponents.set(name, rendered.state); result.opponents.set(name, display(rendered.position))
      if (!this.observe) continue
      const player = frame.players.find(value => value.name === name)
      const underflow = rendered.diagnostics.find(value => value.kind === 'interpolation_underflow')
      const expectedMoving = !!player?.alive && !!player.held.length && canMove(toAuthoritative(player, frame).state, frame, player.speed)
      const path = buffer.snapshots.flatMap(snapshot => snapshot.path)
      const previousBuffer = reference?.opponents.get(name)
      const expectedPosition = previousBuffer ? renderOpponent(previousBuffer, atUS).position : undefined
      result.opponentDiagnostics.set(name, { position: rendered.position, atUS: rendered.renderTimeUS, mode: rendered.mode,
        holdMS: expectedMoving && underflow ? Number(underflow.heldUS) / 1000 : 0,
        underflowMS: underflow ? Number(underflow.requestedRenderTimeUS - underflow.snapshotTimeUS) / 1000 : 0,
        extrapolationMS: underflow ? Number(underflow.extrapolatedUS) / 1000 : 0, expectedMoving,
        path, pathKnown: !!expectedPosition && ((!expectedMoving) || (player?.path_complete === true && wirePath(player, frame.atUS) !== undefined)), alive: player?.alive ?? false, expectedPosition })
    }
    result.reference.prediction = this.prediction
    result.reference.opponents = new Map(this.opponents)
    return result
  }

  /** A reference is advanced only after this exact model result reached the renderer. */
  commit(rendered: MotionRender): void {
    if (!this.observe) return
    this.committedReference = { ...rendered.reference, opponents: new Map(rendered.reference.opponents) }
    this.committedGeneration = rendered.generation
    // An input may arrive while React is scheduling an older render commit.
    const prediction = this.committedReference.prediction
    if (prediction && this.prediction && rendered.generation === this.generation) {
      const own = rendered.reference.frame.players.find(player => player.name === this.ownName)
      if (own) for (const input of this.prediction.pendingInputs.filter(value => value.cursor > BigInt(rendered.inputCursor))) {
        this.committedReference.prediction = applyOwnHeroInput(this.committedReference.prediction!, input,
          max(input.atUS, this.committedReference.prediction!.current.atUS), adapter(rendered.reference.frame, own.speed)).prediction
      }
    }
  }

  /** A bounded, pseudonymized state checkpoint for worker serialization/offline replay. */
  checkpoint(): unknown {
    const aliases = new Map<string, string>([[this.ownName, 'p0']])
    for (const name of this.opponents.keys()) aliases.set(name, `p${aliases.size}`)
    const frame = (value?: MotionFrame) => value && ({ matchID: value.matchID, sequence: value.sequence, atUS: value.atUS,
      tiles: value.tiles.map(tile => ({ x: tile.x, y: tile.y, kind: tile.kind })), bombs: value.bombs.map(bomb => ({ x: bomb.x, y: bomb.y })),
      players: value.players.map(player => ({ name: aliases.get(player.name) ?? 'unknown', x: player.x, y: player.y, speed: player.speed,
        cursor: player.cursor, held: [...player.held], alive: player.alive, carry: player.carry, path: player.path, path_complete: player.path_complete,
        applied_cursor: player.applied_cursor, applied_at_us: player.applied_at_us })), server_epoch_id: value.server_epoch_id, produced_at_ms: value.produced_at_ms })
    const prediction = (value?: OwnHeroPrediction) => value && { ...value, actorID: 'p0', confirmed: { ...value.confirmed, actorID: 'p0' } }
    const buffers = (value: Map<string, SnapshotBufferState>) => [...value].map(([name, state]) => {
      // Earlier samples cannot be queried again by a monotonic render cursor.
      // Keep its immediate predecessor and every sample at/after the cursor.
      const at = state.cursor.lastRenderTimeUS
      let first = at === null ? 0 : state.snapshots.findIndex(snapshot => snapshot.atUS >= at)
      if (first < 0) first = state.snapshots.length - 1
      first = Math.max(0, first - 1)
      return [aliases.get(name), { ...state, snapshots: state.snapshots.slice(first) }]
    })
    return { version: 1, ownName: 'p0', matchID: this.matchID, latestAtUS: this.latestAtUS,
      latestWallMS: this.latestWallMS, nextCursor: this.nextCursor, renderedAtUS: this.renderedAtUS,
      generation: this.generation, renderID: this.renderID, topologyVersion: this.topologyVersion, confirmedTopologyVersion: this.confirmedTopologyVersion,
      prediction: prediction(this.prediction), rawError: this.rawError,
      opponents: buffers(this.opponents),
      opponentLast: [...this.opponentLast].map(([name, value]) => [aliases.get(name), value]),
      lastFrame: frame(this.lastFrame), confirmedFrame: frame(this.confirmedFrame), committedGeneration: this.committedGeneration,
      committedReference: this.committedReference && { prediction: prediction(this.committedReference.prediction),
        opponents: buffers(this.committedReference.opponents), frame: frame(this.committedReference.frame), topologyVersion: this.committedReference.topologyVersion } }
  }

  private renderTime(nowMS: number): bigint {
    const elapsedUS = BigInt(Math.min(Number(MAX_PREDICTION_US), Math.max(0, Math.round((nowMS - this.latestWallMS) * 1000))))
    const candidate = this.latestAtUS + elapsedUS
    if (candidate > this.renderedAtUS) this.renderedAtUS = candidate
    return this.renderedAtUS
  }
  private emit(value: MotionObservation): void { this.observe?.(value) }
}

export function motionTopology(frame: MotionFrame): LocalGrid { return gridOf(frame) }
function toAuthoritative(player: MotionPlayer, frame: MotionFrame): AuthoritativeOwnHeroState {
  return { actorID: player.name, cursor: BigInt(player.cursor), atUS: BigInt(frame.atUS), worldRevision: BigInt(frame.sequence),
    state: { position: point(player), carry: BigInt(player.carry), held: player.held.filter(direction), escapeCells: [] } }
}
function adapter(frame: MotionFrame, speed: number) {
  const grid = gridOf(frame)
  return { advance: ({ state, fromUS, toUS }: { state: MovementState; fromUS: bigint; toUS: bigint }) =>
    advance({ state, grid, speedUnitsPerSecond: BigInt(speed) * CELL / 1000n, elapsedUS: toUS - fromUS, blockers: [], hazards: [] }), planCorrection: () => undefined }
}
function gridOf(frame: MotionFrame): LocalGrid {
  const passable = Array<boolean>(17 * 11).fill(false)
  for (const tile of frame.tiles) passable[tile.y * 17 + tile.x] = tile.kind === 'floor' || tile.kind === 'visible_bonus'
  for (const bomb of frame.bombs) passable[bomb.y * 17 + bomb.x] = false
  return { origin: { col: 0n, row: 0n }, widthCells: 17n, heightCells: 11n, passable }
}
function canMove(state: MovementState, frame: MotionFrame, speed: number): boolean {
  if (!state.held.length) return false
  const next = adapter(frame, speed).advance({ state, fromUS: 0n, toUS: 1000n }).state.position
  return next.x !== state.position.x || next.y !== state.position.y
}
function point(player: MotionPlayer): Point { return { x: BigInt(Math.round(player.x * 40000)), y: BigInt(Math.round(player.y * 40000)) } }
function display(value: Point): DisplayPoint { return { x: Number(value.x) / 40000, y: Number(value.y) / 40000 } }
function direction(value: string): value is Direction { return value === 'up' || value === 'down' || value === 'left' || value === 'right' }
function max(a: bigint, b: bigint): bigint { return a > b ? a : b }
function wirePath(player: MotionPlayer, atUS: number): PathSegment[] | undefined {
  if (!Array.isArray(player.path) || player.path.length > 64) return undefined
  let priorEnd = -1
  const result: PathSegment[] = []
  for (const segment of player.path) {
    if (!segment || ![segment.from_us, segment.to_us, segment.from_x, segment.from_y, segment.to_x, segment.to_y].every(Number.isSafeInteger)
      || segment.from_us < 0 || segment.from_us < priorEnd || segment.to_us <= segment.from_us || segment.to_us > atUS
      || (segment.from_x !== segment.to_x && segment.from_y !== segment.to_y)) return undefined
    priorEnd = segment.to_us
    result.push({ fromUS: BigInt(segment.from_us), toUS: BigInt(segment.to_us),
      from: { x: BigInt(segment.from_x), y: BigInt(segment.from_y) }, to: { x: BigInt(segment.to_x), y: BigInt(segment.to_y) } })
  }
  return result
}
function geometrySignature(frame: MotionFrame, ownName: string): string {
  return `${frame.players.find(player => player.name === ownName)?.speed};${frame.tiles.map(tile => tile.kind === 'floor' || tile.kind === 'visible_bonus' ? '1' : '0').join('')};${frame.bombs.map(bomb => `${bomb.x},${bomb.y}`).sort().join(';')}`
}
function pathSafe(frame: MotionFrame, a: Point, b: Point, elapsed: bigint): boolean {
  if ((a.x !== b.x && a.y !== b.y) || elapsed <= 0n || elapsed > 200_000n) return false
  const grid = gridOf(frame)
  const ax = Number((a.x + CELL / 2n) / CELL), ay = Number((a.y + CELL / 2n) / CELL)
  const bx = Number((b.x + CELL / 2n) / CELL), by = Number((b.y + CELL / 2n) / CELL)
  const dx = Math.sign(bx - ax), dy = Math.sign(by - ay)
  for (let x = ax, y = ay; ; x += dx, y += dy) {
    if (!grid.passable[y * 17 + x]) return false
    if (x === bx && y === by) return true
  }
}
