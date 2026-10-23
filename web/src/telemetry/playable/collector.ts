import type { InputAction, Point } from '../../game/movement/model'
import { motionTopology, type MotionFrame, type MotionObservation, type MotionRender, type ActorRenderDiagnostic } from '../../game/runtime/playableMotion'
import { MetricBook, type RuntimeCounter } from './metrics'
import { QualityTimeline } from './quality'
import { ServerClock } from './clock'
import { TelemetryDelivery } from './delivery'
import { TraceWorker } from './traceWorker'
import { policy } from './policy'
import { CLIENT_VERSION, POLICY_ID, SCHEMA_ID, type AggregateWindow, type QualityReason, type TelemetryConfig, type Ownership } from './types'

type PendingInput = { cursor: number; sentMS: number; eventMS?: number; handlerMS: number; rendered: boolean; acked: boolean }
export type InputTiming = { eventMS: number; handlerMS: number; kind: 'keyboard' | 'touch' | 'pointer' }
export type ConfigurationSample = { config: TelemetryConfig; sentMS: number; receivedMS: number }
type Options = { base: string; ownName: string; frame: MotionFrame; now?: () => number; details?: boolean; configuration?: ConfigurationSample }

/** A match-local collector. No caller waits for a request, compression, archive or receipt. */
export class PlayableTelemetry {
  private readonly book = new MetricBook()
  private readonly clock = new ServerClock()
  private readonly now: () => number
  private readonly delivery: TelemetryDelivery
  private readonly runID = globalThis.crypto.randomUUID?.() ?? Array.from(globalThis.crypto.getRandomValues(new Uint8Array(16)), value => value.toString(16).padStart(2, '0')).join('')
  private readonly aliases = new Map<string, number>()
  private readonly inputs = new Map<number, PendingInput>()
  private quality: QualityTimeline
  private qualityStart: number
  private observedStart: number
  private latestFrame: MotionFrame
  private latestSnapshotMS: number
  private previousSnapshotMS?: number
  private lastTickMS: number
  private lastRaf?: number
  private lastCommitMS?: number
  private lastRender?: MotionRender
  private visible = document.visibilityState === 'visible'
  private arenaVisible = true
  private renderKnown = false
  private latestReasons = new Set<QualityReason>()
  private inputKind: AggregateWindow['labels']['input_kind'] = 'none'
  private role: 'player' | 'spectator'
  private ownMovementMS = 0
  private opponentMovementMS = 0
  private config?: TelemetryConfig
  private configuring = false
  private nextConfigMS = 0
  private nextFlushMS: number
  private checkpointMS = -Infinity
  private trace?: TraceWorker
  private timer: ReturnType<typeof setInterval>
  private endedAt?: number
  private disposed = false
  private sequence = 0
  private windowSequence = 0
  private invalidUntil = 0
  private geometry = ''
  private frameWorkMS = 0

  constructor(private readonly options: Options) {
    this.now = options.now ?? (() => performance.now())
    const now = this.now()
    this.observedStart = now; this.qualityStart = now; this.quality = new QualityTimeline(now)
    this.latestFrame = options.frame; this.latestSnapshotMS = now; this.lastTickMS = now
    this.nextFlushMS = now + policy.aggregateIntervalMS + Math.random() * 500
    this.role = options.frame.players.find(player => player.name === options.ownName)?.alive ? 'player' : 'spectator'
    this.aliases.set(options.ownName, 0)
    for (const player of options.frame.players) if (!this.aliases.has(player.name)) this.aliases.set(player.name, this.aliases.size)
    this.delivery = new TelemetryDelivery({ base: options.base, now: this.now, count: (name, amount) => this.book.count('client', name, amount) })
    if (options.details !== false) this.trace = new TraceWorker((name, amount) => this.book.count('client', name, amount), trace => this.delivery.enqueueTrace(trace))
    this.timer = setInterval(() => this.guard(() => this.poll()), 250)
    if (options.configuration) {
      const sample = options.configuration
      this.config = sample.config
      this.clock.update({ epoch: sample.config.server_epoch_id, sentMS: sample.sentMS, receivedMS: sample.receivedMS, serverMS: sample.config.server_now_ms })
      this.nextConfigMS = now + 30_000
    } else void this.configure()
  }

  observeMotion = (value: MotionObservation): void => this.guard(() => {
    const updateId = `motion-${++this.sequence}`
    if (value.kind === 'comparison') {
      if (value.known && value.predicted) this.book.observe('own', { kind: 'prediction-comparison', actorId: 'p0', updateId,
        predictedReference: { atUS: value.atUS, inputCursor: value.cursor }, authoritativeReference: { atUS: value.atUS, inputCursor: value.cursor },
        predicted: value.predicted, authoritative: value.authoritative })
      else this.book.count('own', 'prediction_reference_unknown_total')
      if (value.reason !== 'clock_generation_changed') this.book.observe('own', { kind: 'prediction-rebase', actorId: 'p0', updateId,
        targetReference: { atUS: value.targetUS, inputCursor: value.cursor }, beforeCurrent: value.beforeCurrent, afterCurrent: value.afterCurrent })
      if (value.known && value.predicted && distance(value.predicted, value.authoritative) > .1) this.trigger(value.atMS, ['prediction_error'])
      this.trace?.record({ at_ms: value.atMS, kind: 'incident', data: ['comparison', Number(value.atUS), Number(value.cursor), Number(value.worldRevision), Number(value.sourceRevision),
        value.known, value.reason ?? '', value.predicted && xy(value.predicted), xy(value.authoritative), xy(value.beforeCurrent), xy(value.afterCurrent), Number(value.targetUS)] })
    } else if (value.kind === 'discontinuity') {
      const size = distance(value.before, value.after)
      this.book.record(value.ownership, 'render_correction_cells', size)
      if (size > 0) this.book.count(value.ownership, 'render_correction_total')
      if (value.recovery) this.book.record(value.ownership, 'extrapolation_recovery_cells', size)
    } else {
      this.book.count('client', value.kind === 'clock-reanchor' ? 'clock_reanchors_total' : value.kind === 'prediction-rejected' ? 'prediction_rejected_total' : value.kind === 'path-rejected' ? 'render_path_unknown_total' : 'snapshot_duplicate_total')
      this.trace?.record({ at_ms: value.atMS, kind: 'lifecycle', data: [value.kind, value.reason] })
    }
  })

  snapshot(frame: MotionFrame, nowMS: number): void { this.guard(() => {
    const old = this.latestFrame
    if (frame.sequence > old.sequence + 1) this.book.count('client', 'snapshot_sequence_gaps_total', frame.sequence - old.sequence - 1)
    if (frame.atUS < old.atUS) this.book.count('client', 'snapshot_world_regression_total')
    this.latestFrame = frame; this.latestSnapshotMS = nowMS
    const role = frame.players.find(player => player.name === this.options.ownName)?.alive ? 'player' : 'spectator'
    if (role !== this.role) {
      this.quality.advance(nowMS, { eligible: this.eligible, known: this.renderKnown })
      this.flush(nowMS, true); this.role = role; this.quality = new QualityTimeline(nowMS); this.qualityStart = nowMS
    }
    const actor = frame.players.find(player => player.name === this.options.ownName)
    if (actor) for (const input of this.inputs.values()) if (!input.acked && input.cursor <= actor.cursor) {
      input.acked = true
      this.book.observe('own', { kind: 'network', actorId: 'p0', updateId: `ack-${input.cursor}`, observedAtMS: nowMS,
        connectionEpoch: frame.server_epoch_id ?? 'unknown', inputSentMS: input.sentMS, acknowledgementReceivedMS: nowMS, inputCursor: BigInt(input.cursor) })
      if (input.rendered) this.inputs.delete(input.cursor)
    }
    if (this.previousSnapshotMS !== undefined) this.book.record('client', 'snapshot_interval_ms', nowMS - this.previousSnapshotMS)
    this.previousSnapshotMS = nowMS
    const geometry = frame.tiles.map(tile => tile.kind).join(',') + frame.bombs.map(bomb => `${bomb.x}:${bomb.y}`).join(',')
    const changed = geometry !== this.geometry
    this.geometry = geometry
    this.trace?.record({ at_ms: nowMS, kind: 'snapshot', data: { sequence: frame.sequence, at_us: frame.atUS, produced_at_ms: frame.produced_at_ms,
      server_epoch_id: frame.server_epoch_id, tiles: changed ? frame.tiles.map(tile => [tile.x, tile.y, tile.kind]) : undefined,
      bombs: changed ? frame.bombs.map(bomb => [bomb.x, bomb.y]) : undefined,
      players: frame.players.map(player => [this.aliases.get(player.name), player.x, player.y, player.speed, player.cursor, player.held, player.alive, player.carry,
        // Reanchoring after a stalled world resets the opponent buffer. Its
        // new snapshot needs the entire supplied history, including old segments.
        player.path?.map(segment => [segment.from_us, segment.to_us, segment.from_x, segment.from_y, segment.to_x, segment.to_y]), player.path_complete,
        player.applied_cursor, player.applied_at_us]) } })
    if (this.config && frame.server_epoch_id !== this.config.server_epoch_id) {
      this.book.count('client', 'clock_epoch_mismatch_total'); this.clock.reset(); this.nextConfigMS = 0
    }
  }) }

  input(cursor: number, action: InputAction, timing: InputTiming | undefined, nowMS: number): void { this.guard(() => {
    this.book.count('own', 'inputs_started_total')
    const valid = timing && Number.isFinite(timing.eventMS) && timing.eventMS >= 0 && timing.eventMS <= timing.handlerMS && timing.handlerMS <= nowMS
    if (!valid) this.book.count('own', 'input_time_unknown_total')
    if (timing) this.inputKind = this.inputKind === 'none' || this.inputKind === timing.kind ? timing.kind : 'mixed'
    if (this.inputs.size >= 64) { this.book.count('own', 'inputs_unresolved_total'); return }
    this.inputs.set(cursor, { cursor, sentMS: nowMS, eventMS: valid ? timing.eventMS : undefined, handlerMS: timing?.handlerMS ?? nowMS, rendered: false, acked: false })
    this.trace?.record({ at_ms: nowMS, kind: 'input', data: [cursor, action.direction, action.pressed, valid ? timing.eventMS : null, timing?.handlerMS ?? nowMS] })
  }) }

  rejectedInput(): void { this.book.count('own', 'inputs_rejected_total') }
  modelFrame(rendered: MotionRender): void {
    this.guard(() => this.trace?.record({ at_ms: rendered.atMS, kind: 'render', data: { stage: 'model', id: rendered.id, at_us: Number(rendered.atUS) } }))
  }
  recordCost(milliseconds: number): void { this.frameWorkMS += milliseconds }
  flushFrameCost(): void { this.book.record('client', 'collector_work_ms', this.frameWorkMS); this.frameWorkMS = 0 }
  get isClosed(): boolean { return this.disposed }
  get matchID(): string { return this.latestFrame.matchID }

  tick(nowMS: number, rafMS: number): void { this.guard(() => {
    if (this.endedAt !== undefined) return
    const elapsed = Math.max(0, nowMS - this.lastTickMS)
    if (this.eligible && this.lastRaf !== undefined) this.book.observe('client', { kind: 'frame', actorId: 'client', updateId: `raf-${++this.sequence}`, previousRafMS: this.lastRaf, rafMS })
    const { reasons, known } = this.state(nowMS, true)
    if (this.eligible && elapsed > policy.frameGapMS) reasons.add('frame_gap')
    this.quality.advance(nowMS, { eligible: this.eligible, known, reasons: [...reasons] })
    const newlyBad = [...reasons].filter(reason => !this.latestReasons.has(reason))
    if (newlyBad.length) this.trigger(nowMS, newlyBad)
    this.latestReasons = reasons
    if (reasons.has('frame_gap')) this.delivery.deferDetails(nowMS + 1000)
    if (this.eligible && this.lastRender?.ownDiagnostic?.expectedMoving) this.ownMovementMS += elapsed
    if (this.eligible && this.lastRender) this.opponentMovementMS += elapsed * [...this.lastRender.opponentDiagnostics.values()].filter(value => value.expectedMoving).length
    this.lastTickMS = nowMS; this.lastRaf = rafMS
  }) }

  commit(rendered: MotionRender, positions: ReadonlyMap<string, { x: number; y: number }>, nowMS: number, viewport: { width: number; height: number }): void { this.guard(() => {
    if (this.endedAt !== undefined || !this.eligible) return
    this.book.count('client', 'frames_committed_total')
    this.book.record('client', 'render_commit_delay_ms', Math.max(0, nowMS - rendered.atMS))
    this.lastCommitMS = nowMS; this.lastRender = rendered
    const grid = motionTopology(rendered.reference.frame)
    const topology = { cellUnits: 40_000n, cells: grid.passable.map((passable, index) => ({ col: index % 17, row: Math.floor(index / 17), passable })) }
    const context = { cameraWorldAnchor: { x: 0n, y: 0n }, scale: viewport.width / 17 / 40,
      viewportPixels: viewport, visibility: 'visible' as const }
    let known = true
    const tuples: unknown[] = []
    const actors = new Map(rendered.opponentDiagnostics)
    if (rendered.ownDiagnostic) actors.set(this.options.ownName, rendered.ownDiagnostic)
    for (const [name, diagnostic] of actors) {
      // Corpses do not dilute moving-actor histograms or make a spectator's
      // complete observation permanently unknown; death is retained in snapshots.
      if (!diagnostic.alive) continue
      const ownership: Ownership = name === this.options.ownName ? 'own' : 'opponent'
      const actual = positions.get(name)
      if (!actual || !Number.isFinite(actual.x) || !Number.isFinite(actual.y)) {
        this.book.count(ownership, 'render_reference_unknown_total'); known = false; continue
      }
      const actualPoint = { x: BigInt(Math.round(actual.x * 40000)), y: BigInt(Math.round(actual.y * 40000)) }
      const expected = diagnostic.expectedPosition
      const actorId = `p${this.aliases.get(name)}`
      const updateId = `commit-${rendered.id}-${actorId}`
      if (expected && diagnostic.pathKnown) {
        const before = offset(diagnostic.position)
        const after = offset(actualPoint)
        const cellX = Math.floor(actual.x + .5), cellY = Math.floor(actual.y + .5)
        const authoritative = rendered.reference.frame.players.find(player => player.name === name)
        const escaping = !!authoritative && Math.floor(authoritative.x + .5) === cellX && Math.floor(authoritative.y + .5) === cellY
          && rendered.reference.frame.bombs.some(bomb => bomb.x === cellX && bomb.y === cellY)
          && distance(diagnostic.position, actualPoint) <= 2 / 40000
        const actorTopology = escaping ? { ...topology, cells: topology.cells.map(cell => cell.col === cellX && cell.row === cellY ? { ...cell, passable: true } : cell) } : topology
        this.book.observe(ownership, { kind: 'render-update', actorId, updateId, renderTimeUS: diagnostic.atUS,
          expectedPathPosition: offset(expected), expectedTransformPosition: before,
          rendererBefore: before, rendererAfter: after, allowedPath: [{ from: before, to: after }], topology: actorTopology,
          contextBefore: context, contextAfter: context, authoritativeCorrectionApplied: false })
        const reasons: QualityReason[] = []
        if (distance(expected, actualPoint) > policy.visibleJumpCells) reasons.push('visible_jump')
        if (!grid.passable[cellY * 17 + cellX]) {
          if (!escaping) reasons.push('path_violation')
        }
        if (reasons.length) { this.quality.incident(reasons); this.trigger(nowMS, reasons) }
      } else {
        this.book.count(ownership, 'render_reference_unknown_total'); known = false
        // Transform application is still observable even when model history isn't comparable.
        this.book.record(ownership, 'render_residual_cells', distance(diagnostic.position, actualPoint))
        if (distance(diagnostic.position, actualPoint) > policy.visibleJumpCells) {
          this.book.count(ownership, 'visible_jump_total'); this.quality.incident(['visible_jump']); this.trigger(nowMS, ['visible_jump'])
        }
      }
      this.book.observe(ownership, { kind: 'interpolation-state', actorId, updateId, renderTimeUS: diagnostic.atUS,
        underflowMS: diagnostic.underflowMS, extrapolationMS: diagnostic.extrapolationMS, holdMS: diagnostic.holdMS,
        recoveryFrom: diagnostic.position, recoveryTo: diagnostic.position })
      tuples.push([this.aliases.get(name), Number(diagnostic.position.x), Number(diagnostic.position.y), Number(actualPoint.x), Number(actualPoint.y), Number(diagnostic.atUS), diagnostic.mode,
        diagnostic.expectedPosition && xy(diagnostic.expectedPosition), diagnostic.holdMS, diagnostic.underflowMS])
    }
    this.renderKnown = known
    if (!known) this.quality.unknown()
    const unrendered = [...this.inputs.values()].filter(input => !input.rendered && input.cursor <= rendered.inputCursor)
    for (let i = 0; i < unrendered.length; i++) {
      const input = unrendered[i]!
      input.rendered = true
      if (i < unrendered.length - 1) this.book.count('own', 'inputs_coalesced_total')
      else {
        this.book.count('own', 'inputs_rendered_total')
        if (input.eventMS !== undefined) {
          this.book.observe('own', { kind: 'input-render', actorId: 'p0', updateId: `input-${input.cursor}`, inputAtMS: input.eventMS,
            handlerStartedMS: input.handlerMS, firstRafHandOffMS: nowMS })
          if (nowMS - input.eventMS > policy.inputLateMS) { this.quality.incident(['input_late']); this.trigger(nowMS, ['input_late']) }
        }
      }
      if (input.acked) this.inputs.delete(input.cursor)
    }
    this.trace?.record({ at_ms: nowMS, kind: 'render', data: { stage: 'commit', model_at_ms: rendered.atMS, id: rendered.id, at_us: Number(rendered.atUS), generation: rendered.generation,
      input_cursor: rendered.inputCursor, actors: tuples } })
  }) }

  checkpoint(value: unknown, nowMS: number): void {
    if (nowMS - this.checkpointMS < 5000) return
    this.checkpointMS = nowMS
    this.trace?.record({ at_ms: nowMS, kind: 'checkpoint', data: { runtime: value, clock: this.clock.snapshot() } })
  }
  needsCheckpoint(nowMS: number): boolean { return !!this.trace && nowMS - this.checkpointMS >= 5000 }
  visibility(visible: boolean, nowMS: number): void { this.guard(() => {
    const state = this.state(nowMS)
    this.quality.advance(nowMS, { eligible: this.eligible, known: state.known, reasons: [...state.reasons] })
    this.visible = visible; this.lastTickMS = nowMS; this.lastRaf = undefined; this.renderKnown = false
    this.trace?.record({ at_ms: nowMS, kind: 'lifecycle', data: ['visibility', visible] })
  }) }
  arenaVisibility(visible: boolean, nowMS: number): void {
    if (visible === this.arenaVisible) return
    const state = this.state(nowMS)
    this.quality.advance(nowMS, { eligible: this.eligible, known: state.known, reasons: [...state.reasons] })
    this.arenaVisible = visible; this.lastTickMS = nowMS; this.lastRaf = undefined; this.renderKnown = false
    this.trace?.record({ at_ms: nowMS, kind: 'lifecycle', data: ['arena_visibility', visible] })
  }
  connection(connected: boolean, nowMS: number): void { this.guard(() => {
    this.previousSnapshotMS = undefined; this.renderKnown = false
    if (!connected) {
      for (const input of this.inputs.values()) if (!input.rendered) this.book.count('own', 'inputs_canceled_total')
      this.inputs.clear()
    }
    this.trace?.record({ at_ms: nowMS, kind: 'lifecycle', data: ['connection', connected] })
  }) }
  manual(): void { this.trigger(this.now(), ['manual']) }
  lifecycle(kind: 'blur' | 'resize' | 'orientationchange'): void { this.trace?.record({ at_ms: this.now(), kind: 'lifecycle', data: [kind] }) }

  finish(nowMS = this.now()): void { this.guard(() => {
    if (this.endedAt !== undefined) return
    const state = this.state(nowMS)
    this.quality.advance(nowMS, { eligible: this.eligible, known: state.known, reasons: [...state.reasons] })
    for (const input of this.inputs.values()) if (!input.rendered) this.book.count('own', 'inputs_unresolved_total')
    this.inputs.clear()
    this.flush(nowMS, true); this.trace?.finish(); this.endedAt = nowMS
  }) }
  close(): void {
    if (this.disposed) return
    this.disposed = true; clearInterval(this.timer); this.trace?.close(); this.delivery.close()
  }

  private state(nowMS: number, record = false): { reasons: Set<QualityReason>; known: boolean } {
    const reasons = new Set<QualityReason>()
    let known = this.renderKnown && nowMS >= this.invalidUntil
    const delayMS = this.lastRender ? Math.max(0, ...[...this.lastRender.opponentDiagnostics.values()].filter(value => value.alive).map(value => Number(BigInt(this.latestFrame.atUS) - value.atUS) / 1000)) : 0
    const age = this.latestFrame.server_epoch_id && this.latestFrame.produced_at_ms !== undefined
      ? this.clock.age(this.latestFrame.server_epoch_id, this.latestFrame.produced_at_ms, nowMS, delayMS) : undefined
    if (!age) { known = false; if (record) this.book.count('client', 'clock_unknown_total') }
    else {
      if (record) {
        this.book.record('client', 'snapshot_age_ms', age.estimateMS)
        this.book.record('client', 'snapshot_age_uncertainty_ms', age.uncertaintyMS)
      }
      if (age.lowerMS > policy.staleWorldMS) reasons.add('stale_world')
      else if (age.upperMS > policy.staleWorldMS) known = false
    }
    if (nowMS - this.latestSnapshotMS > policy.staleWorldMS) reasons.add('stale_world')
    if (this.lastCommitMS !== undefined && nowMS - this.lastCommitMS > policy.frameGapMS) reasons.add('frame_gap')
    const diagnostics: ActorRenderDiagnostic[] = [...(this.lastRender?.opponentDiagnostics.values() ?? [])]
    if (this.lastRender?.ownDiagnostic) diagnostics.push(this.lastRender.ownDiagnostic)
    if (diagnostics.some(value => value.expectedMoving && value.holdMS > policy.holdMS)) reasons.add('render_hold')
    for (const input of this.inputs.values()) {
      if (record && !input.acked) this.book.record('own', 'input_pending_ms', nowMS - input.sentMS)
      if (!input.rendered && input.eventMS !== undefined && nowMS - input.eventMS > policy.inputLateMS) reasons.add('input_late')
      if (!input.rendered && input.eventMS === undefined) known = false
    }
    return { reasons, known }
  }

  private async configure(): Promise<void> {
    if (this.configuring || this.endedAt !== undefined || this.disposed) return
    this.configuring = true
    try {
      const sample = await this.delivery.config()
      if (sample.config.enabled && sample.config.schema_id === SCHEMA_ID && sample.config.policy_id === POLICY_ID) {
        this.config = sample.config
        this.clock.update({ epoch: sample.config.server_epoch_id, sentMS: sample.sentMS, receivedMS: sample.receivedMS, serverMS: sample.config.server_now_ms })
        this.trace?.record({ at_ms: sample.receivedMS, kind: 'lifecycle', data: ['clock', this.clock.snapshot()] })
        this.book.record('client', 'rtt_ms', sample.receivedMS - sample.sentMS)
      }
    } catch { this.book.count('client', 'clock_unknown_total') }
    finally { this.nextConfigMS = this.now() + 30_000; this.configuring = false }
  }

  private poll(): void {
    const now = this.now()
    if (this.endedAt === undefined) {
      if (now >= this.nextConfigMS) void this.configure()
      if (now >= this.nextFlushMS) {
        const state = this.state(now)
        this.quality.advance(now, { eligible: this.eligible, known: state.known, reasons: [...state.reasons] })
        this.flush(now); this.nextFlushMS = now + policy.aggregateIntervalMS
      }
    }
    void this.delivery.pump()
    if (this.endedAt !== undefined && (now - this.endedAt > policy.deliveryExpiryMS || (now - this.endedAt > 1500 && !this.delivery.pending.busy && this.delivery.pending.windows + this.delivery.pending.traces === 0))) this.close()
  }

  private flush(nowMS: number, final = false): void {
    const config = this.config
    const quality = final ? this.quality.finish() : this.quality.take()
    const qualityEnd = this.quality.completedThroughMS
    const data = this.book.take()
    if (config) {
      const status = this.delivery.enqueue({ schema_id: SCHEMA_ID, policy_id: POLICY_ID, client_run_id: this.runID,
      batch_seq: ++this.windowSequence, match_id: this.latestFrame.matchID, server_epoch_id: config.server_epoch_id,
      observed_start_ms: this.observedStart, observed_end_ms: nowMS,
      labels: { client_version: CLIENT_VERSION, server_version: config.server_version,
        device_class: navigator.maxTouchPoints > 0 ? 'touch' : 'desktop', input_kind: this.inputKind,
        network_class: this.clock.rttMS === undefined ? 'unknown' : this.clock.rttMS < 20 ? 'local' : this.clock.rttMS < 150 ? 'normal' : 'slow',
        frame_mode: '60', role: this.role },
      aggregate: { quality_start_ms: this.qualityStart, quality_end_ms: qualityEnd, quality, ...data,
        own_movement_ms: this.ownMovementMS, opponent_movement_ms: this.opponentMovementMS } })
      // Local diagnostic evidence is available even if every upload is refused.
      window.dispatchEvent(new CustomEvent('bombers:telemetry-status', { detail: { ...status, configured: true,
        histograms: data.histograms.length, counters: Object.keys(data.counters).length,
        collector_errors: data.counters['client.collector_errors_total'] ?? 0 } }))
    } else {
      this.book.count('client', 'telemetry_windows_dropped_total')
      window.dispatchEvent(new CustomEvent('bombers:telemetry-status', { detail: { configured: false, accepted: false, reason: 'config_unavailable' } }))
    }
    this.observedStart = nowMS; this.qualityStart = qualityEnd; this.ownMovementMS = 0; this.opponentMovementMS = 0
  }

  private trigger(atMS: number, reasons: string[]): void {
    const config = this.config
    if (!config || !this.eligible) return
    this.trace?.trigger({ schema_id: SCHEMA_ID, policy_id: POLICY_ID, client_run_id: this.runID, match_id: this.latestFrame.matchID,
      server_epoch_id: config.server_epoch_id, client_version: CLIENT_VERSION, server_version: config.server_version }, atMS, reasons)
  }
  private guard(action: () => void): void {
    if (this.disposed) return
    const start = performance.now()
    try { action() } catch { this.book.count('client', 'collector_errors_total'); this.invalidUntil = this.now() + 1000 }
    finally { this.frameWorkMS += performance.now() - start }
  }
  private get eligible(): boolean { return this.visible && this.arenaVisible }
}
function distance(a: Point, b: Point): number { return Math.hypot(Number(a.x - b.x), Number(a.y - b.y)) / 40000 }
function xy(point: Point): number[] { return [Number(point.x), Number(point.y)] }
function offset(point: Point): Point { return { x: point.x + 20_000n, y: point.y + 20_000n } }
