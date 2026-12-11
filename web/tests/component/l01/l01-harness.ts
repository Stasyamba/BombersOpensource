import { InputControls, type Direction as ControlDirection } from '../../../src/input/InputControls'
import {
  advance,
  type AdvanceRequest,
  type LocalGrid,
  type MovementState,
  type Point,
  type Segment,
} from '../../../src/game/movement/model'
import {
  advanceOwnHeroPrediction,
  applyOwnHeroInput,
  createOwnHeroPrediction,
  reconcileOwnHero,
  type AuthoritativeOwnHeroState,
  type OwnHeroInput,
  type OwnHeroPrediction,
  type OwnHeroPredictionAdapter,
} from '../../../src/game/prediction/model'
import {
  createSnapshotBuffer,
  ingestSnapshot,
  renderOpponent,
  type InterpolationDiagnostic,
  type OpponentSnapshot,
  type RenderResult,
  type SnapshotBufferState,
} from '../../../src/game/interpolation/opponentInterpolation'
import {
  createMovementMetrics,
  type MovementObservation,
  type RenderContext,
  type WorldPathSegment,
  type WorldTopology,
} from '../../../src/telemetry/movement/movementMetrics'
import type { LabSceneRenderedFrame, MovementLabScene, MovementLabSceneModule } from '../../../src/lab/movement/scene-contract'
import { l01Input } from '../../../../tests/fixtures/L01/movement-lab.trace'
import { createScheduledTransport } from './transport'
import { createNetworkDeliveryObserver } from './network-observation'
import { renderCorrectionEvidence, type CandidateCorrection } from './render-observation'
import type {
  BrowserInputObservation,
  BrowserEvidence,
  BrowserRenderObservation,
  ClientResult,
  ExperimentReceipt,
  LabAckMessage,
  LabInitMessage,
  LabSnapshotMessage,
  MovementMetricsSnapshot,
  ServerMessage,
  TurnComparisonObservation,
  WireIdentity,
  WireLocalInput,
  WireMovementState,
  WireOpponentSnapshot,
  WireOwnState,
  WirePoint,
} from './protocol'

declare global {
  interface Window {
    __l01Harness?: {
      inputCount(): number
      startExperimentSchedule(): Promise<number>
      finishExperimentSchedule(): void
      result(): ClientResult | undefined
      error(): string | undefined
      scene(): BrowserEvidence['scene']
      sceneError(): string | undefined
    }
  }
}

const root = required<HTMLElement>('#l01-harness')
const sceneMount = required<HTMLElement>('[data-testid="movement-scene-host"]')
const ownOut = required<HTMLOutputElement>('[data-testid="own-predicted"]')
const opponentOut = required<HTMLOutputElement>('[data-testid="opponent-interpolated"]')
const controls = required<HTMLElement>('[data-testid="controls"]')
const params = new URLSearchParams(location.search)
const endpoint = params.get('endpoint') ?? 'ws://127.0.0.1:18101/l01/ws'
const actorID = params.get('actor') ?? 'hero-a'
const variantID = params.get('variant') ?? l01Input.variants[0]!.id
const runID = params.get('run') ?? 'l01-unset-run'
const variant = l01Input.variants.find(({ id }) => id === variantID)
if (!variant) throw new Error(`unknown L01 variant ${variantID}`)

const identity: WireIdentity = { run_id: runID, variant_id: variantID, trace: l01Input.identity }
const metrics = createMovementMetrics({
  coordinateUnitsPerCell: BigInt(l01Input.map.coordinate_units_per_cell),
  visibleJumpThresholdCells: 0.05,
  frameBudgetMS: 16.7,
  detailPolicy: { maxDetailsPerWindow: 64, sampleEvery: 1 },
  maxRetainedSummaries: 256,
})
type FrameClocks = Pick<BrowserRenderObservation, 'raf_frame_timestamp_ms' | 'animation_timeline_ms' | 'raf_callback_started_ms'>

const browserInputs: BrowserInputObservation[] = []
const browserRenders: BrowserRenderObservation[] = []
const turnComparisons: TurnComparisonObservation[] = []
const networkDelivery = createNetworkDeliveryObserver(actorID)

let grid: LocalGrid | undefined
let prediction: OwnHeroPrediction | undefined
let predictionAdapter: OwnHeroPredictionAdapter | undefined
let predictionSegments: Segment[] = []
let ownRendererPosition: Point = { x: 0n, y: 0n }
let opponentState: SnapshotBufferState = newOpponentState()
let opponentRendererPosition: Point = { x: 0n, y: 0n }
let serverReceipt: ExperimentReceipt | undefined
let completedResult: ClientResult | undefined
let harnessError: string | undefined
let inputScheduleStarted = false
let inputRenderPending = false
let baselineIndex = 0
let baselineStartUS = 0n
let localCursor = 0n
let localDirection: ControlDirection | null = null
let lastNativeInputAtMS = 0
let lastRafCallbackStartedMS = performance.now()
let lastOwnRenderUpdateID: string | undefined
let snapshotChain = Promise.resolve()
let interpolationProbeComplete = false
let movementScene: MovementLabScene | undefined
let movementSceneError: string | undefined
const sceneFrames: LabSceneRenderedFrame[] = []
const sceneReady = mountMovementScene()

const transport = createScheduledTransport({
  endpoint,
  actorID,
  identity,
  input: l01Input,
  onMessage: handleServerMessage,
})

window.addEventListener('keydown', rememberNativeInput, { capture: true })
window.addEventListener('keyup', rememberNativeInput, { capture: true })
new InputControls({
  targets: { controls, keyboard: window, lifecycle: window, visibility: document },
  onAction: () => {},
  onDirectionChange: handleDirectionChange,
})

window.__l01Harness = {
  inputCount: () => browserInputs.length,
  async startExperimentSchedule() {
    if (actorID !== 'hero-a') throw new Error('only hero-a owns the fault schedule')
    try {
      const startedAtMS = await transport.startExperimentSchedule()
      inputScheduleStarted = true
      return startedAtMS
    } catch (error) {
      fail(error)
      throw error
    }
  },
  finishExperimentSchedule() {
    if (actorID !== 'hero-a') throw new Error('only hero-a owns the experiment schedule')
    void transport.finishExperimentSchedule().catch(fail)
  },
  result: () => completedResult,
  error: () => harnessError,
  scene: sceneEvidence,
  sceneError: () => movementSceneError,
}

void transport.connect()
  .catch(fail)

function rememberNativeInput(event: KeyboardEvent): void {
  lastNativeInputAtMS = event.timeStamp
}

function handleDirectionChange(direction: ControlDirection | null): void {
  const interval = l01Input.baseline.intervals[baselineIndex]
  if (!inputScheduleStarted || !interval || !prediction || !predictionAdapter || !grid) return
  if (inputRenderPending) {
    fail(new Error('L01 next native input arrived before the previous animation frame'))
    return
  }
  const expectedDirection = interval.held.at(-1) ?? null
  if (direction !== expectedDirection) {
    fail(new Error(`W02 emitted ${direction ?? 'stop'} for ${interval.id}, expected ${expectedDirection ?? 'stop'}`))
    return
  }

  const inputAtMS = lastNativeInputAtMS || performance.now()
  const handlerStartedMS = performance.now()
  const delivery = l01Input.constant_rtt.delivery[baselineIndex]
  if (!delivery || delivery.interval_id !== interval.id || !delivery.logical_at_ms) {
    fail(new Error(`constant RTT encoder mismatch for ${interval.id}`))
    return
  }
  const inputEventID = `${runID}:native:${delivery.id}`
  transport.requestConstantInterval(interval.id, inputAtMS, inputEventID)
  const from = clonePoint(ownRendererPosition)
  const reactionBeforeAtUS = prediction.current.atUS
  const reactionBefore = cloneMovementState(prediction.current.state)
  const reactionSource: BrowserInputObservation['reaction']['source'] = lastOwnRenderUpdateID
    ? { kind: 'render', update_id: lastOwnRenderUpdateID }
    : { kind: 'initial' }
  const reactionActions: WireLocalInput[] = []
  predictionSegments = []

  if (localDirection !== null && localDirection !== direction) reactionActions.push(applyPredictionAction(localDirection, false, baselineStartUS))
  if (direction !== null && localDirection !== direction) reactionActions.push(applyPredictionAction(direction, true, baselineStartUS))
  localDirection = direction

  const targetUS = baselineStartUS + BigInt(interval.duration_us)
  inputRenderPending = true
  void onAnimationFrame((clocks) => {
    prediction = advanceOwnHeroPrediction(prediction!, targetUS, predictionAdapter!).prediction
    ownRendererPosition = clonePoint(prediction.current.state.position)
    const reactionAfter = cloneMovementState(prediction.current.state)
    ownOut.value = JSON.stringify(toWirePoint(ownRendererPosition))
    const updateID = `local-input-${interval.id}`
    const handoffMS = recordRender(clocks, {
      update_id: updateID, kind: 'own', mode: 'prediction', from: toWirePoint(from), to: toWirePoint(ownRendererPosition),
    })
    const allowedPath = metricPath(predictionSegments, from, ownRendererPosition)
    const observations: MovementObservation[] = [
      { kind: 'input-render', actorId: actorID, updateId: updateID, inputAtMS, handlerStartedMS, firstRafHandOffMS: handoffMS },
      { kind: 'frame', actorId: actorID, updateId: updateID, previousRafMS: lastRafCallbackStartedMS, rafMS: clocks.raf_callback_started_ms },
      renderObservation(updateID, targetUS, from, ownRendererPosition, allowedPath),
    ]
    metrics.observeBatch({ actorId: actorID, updateId: updateID, observations })
    browserInputs.push({
      run_id: runID,
      input_event_id: inputEventID,
      scenario_id: 'constant-rtt',
      profile_id: l01Input.constant_rtt.profile_id,
      reference_id: delivery.id.replace(/^c-/, 'constant-'),
      delivery_id: delivery.id,
      interval_id: interval.id,
      input_epoch: delivery.input_epoch,
      cursor: interval.cursor,
      logical_at_ms: delivery.logical_at_ms!,
      input_at_ms: inputAtMS,
      handler_started_ms: handlerStartedMS,
      ...clocks,
      first_raf_handoff_ms: handoffMS,
      rendered_position: toWirePoint(ownRendererPosition),
      reaction: {
        source: reactionSource,
        from_at_us: reactionBeforeAtUS.toString(),
        target_at_us: targetUS.toString(),
        before: toWireMovementState(reactionBefore),
        actions: reactionActions.map((action) => ({ ...action })),
        after: toWireMovementState(reactionAfter),
        render_update_id: updateID,
      },
    })
    lastOwnRenderUpdateID = updateID
    lastRafCallbackStartedMS = clocks.raf_callback_started_ms
    baselineStartUS = targetUS
    baselineIndex += 1
    inputRenderPending = false
  }).catch(fail)
}

function applyPredictionAction(direction: ControlDirection, pressed: boolean, atUS: bigint): WireLocalInput {
  const input: OwnHeroInput = { cursor: ++localCursor, atUS, action: { direction, pressed } }
  const result = applyOwnHeroInput(prediction!, input, atUS, predictionAdapter!)
  if (!result.accepted) throw new Error(`W05 rejected local cursor ${localCursor}: ${result.rejection?.field}`)
  prediction = result.prediction
  return { cursor: input.cursor.toString(), at_us: input.atUS.toString(), direction, pressed }
}

function handleServerMessage(message: ServerMessage, receivedAtMS: number): void {
  try {
    switch (message.type) {
      case 'lab.init':
        if (message.run_id !== runID || message.variant_id !== variantID || !sameTrace(message.trace, l01Input.identity)) throw new Error('lab.init provenance mismatch')
        initializeClient(message)
        return
      case 'lab.ack':
        observeAcknowledgement(message, receivedAtMS)
        networkDelivery.acknowledge(message.acknowledgement.delivery_id)
        return
      case 'lab.snapshot':
        observeSnapshotNetwork(message, receivedAtMS)
        snapshotChain = snapshotChain.then(() => processSnapshot(message)).catch(fail)
        return
      case 'lab.receipt':
        serverReceipt = message.receipt
        void finishAfterSnapshots()
    }
  } catch (error) {
    fail(error)
  }
}

function initializeClient(message: LabInitMessage): void {
  grid = {
    origin: { col: BigInt(message.grid.origin.col), row: BigInt(message.grid.origin.row) },
    widthCells: BigInt(message.grid.width_cells),
    heightCells: BigInt(message.grid.height_cells),
    passable: [...message.grid.passable],
  }
  predictionAdapter = createPredictionAdapter()
  prediction = createOwnHeroPrediction(toOwnState(message.own, true))
  ownRendererPosition = clonePoint(prediction.current.state.position)
  ownOut.value = JSON.stringify(toWirePoint(ownRendererPosition))
  opponentState = newOpponentState()
  root.dataset.l01Status = 'connected'
}

function createPredictionAdapter(): OwnHeroPredictionAdapter {
  return {
    advance(request) {
      if (!grid) throw new Error('L01 grid was not supplied by Go')
      const movement: AdvanceRequest = {
        state: request.state,
        grid,
        speedUnitsPerSecond: BigInt(l01Input.movement.speed_units_per_second),
        elapsedUS: request.toUS - request.fromUS,
        blockers: [],
        hazards: [],
      }
      const result = advance(movement)
      predictionSegments.push(...result.segments)
      return result
    },
    planCorrection: ({ from, to }) => samePoint(from, to) ? undefined : { kind: 'immediate', path: [clonePoint(from), clonePoint(to)] },
  }
}

async function processSnapshot(message: LabSnapshotMessage): Promise<void> {
  if (!prediction || !predictionAdapter) throw new Error('snapshot arrived before lab.init')
  const confirmation = predictionConfirmation(message)
  if (confirmation.atUS > prediction.current.atUS) {
    predictionSegments = []
    prediction = advanceOwnHeroPrediction(prediction, confirmation.atUS, predictionAdapter).prediction
  }
  const beforeCurrent = cloneMovementState(prediction.current.state)
  const beforeRenderer = clonePoint(ownRendererPosition)
  predictionSegments = []
  const reconciled = reconcileOwnHero(prediction, confirmation, prediction.current.atUS, predictionAdapter)
  prediction = reconciled.prediction
  await renderOwnReconciliation(message, reconciled, beforeCurrent, beforeRenderer)
  const ingested = ingestSnapshot(opponentState, toOpponentSnapshot(message.opponent))
  opponentState = ingested.state
  if (!ingested.accepted) return

  const renderDelayUS = BigInt(variant!.opponent_buffer_us)
  if (!interpolationProbeComplete && hasMovingTerminal(message.opponent)) {
    await renderOpponentFrame(message, message.opponent.at_us, BigInt(message.opponent.at_us) + renderDelayUS, 'interpolate')
    await renderOpponentFrame(message, message.opponent.at_us, BigInt(message.opponent.at_us) + renderDelayUS + 20_000n, 'extrapolate')
    await renderOpponentFrame(message, message.opponent.at_us, BigInt(message.opponent.at_us) + renderDelayUS + 80_000n, 'hold')
    interpolationProbeComplete = true
    return
  }
  await renderOpponentFrame(message, message.opponent.at_us, BigInt(message.opponent.at_us) + renderDelayUS, 'interpolate')
}

function predictionConfirmation(message: LabSnapshotMessage): AuthoritativeOwnHeroState {
  const confirmation = toOwnState(message.own, false)
  if (variant!.input_policy !== 'interval-cursor-experiment' || message.scenario_id !== 'constant-rtt'
      || !message.logical_reference?.cursor) return confirmation
  return { ...confirmation, atUS: constantInputBoundaryUS(message.logical_reference.cursor) }
}

function constantInputBoundaryUS(cursor: string): bigint {
  const index = l01Input.baseline.intervals.findIndex(({ cursor: candidate }) => candidate === cursor)
  if (index < 0) throw new Error(`unknown constant input cursor ${cursor}`)
  return l01Input.baseline.intervals.slice(0, index + 1)
    .reduce((total, interval) => total + BigInt(interval.duration_us), 0n)
}

async function renderOwnReconciliation(
  message: LabSnapshotMessage,
  reconciled: ReturnType<typeof reconcileOwnHero>,
  beforeCurrent: MovementState,
  beforeRenderer: Point,
): Promise<void> {
  const comparison = reconciled.comparison
  if (!comparison) return
  const afterState = cloneMovementState(reconciled.prediction.current.state)
  const after = clonePoint(afterState.position)
  const updateID = `own-snapshot-${message.connection_epoch}-${message.revision}-${message.logical_reference?.reference_id ?? message.opponent.at_us}`
  await onAnimationFrame((clocks) => {
    ownRendererPosition = clonePoint(after)
    ownOut.value = JSON.stringify(toWirePoint(after))
    const correction = samePoint(beforeRenderer, after) ? undefined : { mode: 'snap' as const, from: beforeRenderer, to: after }
    recordRender(clocks, {
      update_id: updateID, kind: 'own', mode: correction ? 'correction' : 'reconcile',
      from: toWirePoint(beforeRenderer), to: toWirePoint(after),
    })
    const observations: MovementObservation[] = [
      {
        kind: 'prediction-comparison', actorId: actorID, updateId: updateID,
        predictedReference: { atUS: comparison.atUS, inputCursor: comparison.cursor },
        authoritativeReference: { atUS: comparison.atUS, inputCursor: comparison.cursor },
        predicted: comparison.predicted.position, authoritative: comparison.authoritative.position,
        correction,
      },
      {
        kind: 'prediction-rebase', actorId: actorID, updateId: updateID,
        targetReference: { atUS: comparison.atUS, inputCursor: comparison.cursor },
        beforeCurrent: beforeCurrent.position, afterCurrent: after,
      },
      { kind: 'frame', actorId: actorID, updateId: updateID, previousRafMS: lastRafCallbackStartedMS, rafMS: clocks.raf_callback_started_ms },
      renderObservation(updateID, reconciled.prediction.current.atUS, beforeRenderer, after, directPath(beforeRenderer, after), correction),
    ]
    metrics.observeBatch({ actorId: actorID, updateId: updateID, observations })
    lastOwnRenderUpdateID = updateID
    recordTurnComparison(message, reconciled, beforeCurrent, afterState, beforeRenderer, after, updateID)
    lastRafCallbackStartedMS = clocks.raf_callback_started_ms
  })
}

async function renderOpponentFrame(
  message: LabSnapshotMessage,
  snapshotAtUS: string,
  nowUS: bigint,
  requestedMode: 'interpolate' | 'extrapolate' | 'hold',
): Promise<void> {
  await onAnimationFrame((clocks) => {
    const before = clonePoint(opponentRendererPosition)
    const rendered = renderOpponent(opponentState, nowUS)
    opponentState = rendered.state
    opponentRendererPosition = clonePoint(rendered.position)
    opponentOut.value = JSON.stringify({ ...toWirePoint(rendered.position), mode: rendered.mode })
    const recovery = recoveryDiagnostic(rendered.diagnostics)
    const mode = recovery ? 'recovery' : rendered.mode
    const updateID = `opponent-${message.connection_epoch}-${message.revision}-${requestedMode}`
    const underflow = underflowDiagnostic(rendered.diagnostics)
    recordRender(clocks, {
      update_id: updateID, kind: 'opponent', mode, from: toWirePoint(before), to: toWirePoint(rendered.position),
    })
    const observations: MovementObservation[] = [
      interpolationObservation(updateID, rendered, underflow, recovery),
      { kind: 'frame', actorId: `${actorID}:opponent`, updateId: updateID, previousRafMS: lastRafCallbackStartedMS, rafMS: clocks.raf_callback_started_ms },
      renderObservation(updateID, rendered.renderTimeUS, before, rendered.position, directPath(before, rendered.position),
        recovery ? { mode: 'snap', from: recovery.from, to: recovery.to } : undefined, `${actorID}:opponent`),
    ]
    metrics.observeBatch({ actorId: `${actorID}:opponent`, updateId: updateID, observations })
    lastRafCallbackStartedMS = clocks.raf_callback_started_ms
    if (requestedMode !== rendered.mode && !(requestedMode === 'interpolate' && mode === 'recovery')) {
      throw new Error(`W06 ${requestedMode} probe at snapshot ${snapshotAtUS} produced ${rendered.mode}`)
    }
  })
}

function observeAcknowledgement(message: LabAckMessage, receivedAtMS: number): void {
  const sent = transport.evidence().deliveries.find(({ delivery_id: deliveryID }) => deliveryID === message.acknowledgement.delivery_id)
  if (!sent?.sent_at_ms) throw new Error(`acknowledgement ${message.acknowledgement.delivery_id} has no browser send observation`)
  const updateID = `ack-${message.acknowledgement.delivery_id}`
  const inputAtMS = message.acknowledgement.scenario_id === 'constant-rtt' ? sent.requested_at_ms : sent.sent_at_ms
  metrics.observe({
    kind: 'network', actorId: actorID, updateId: updateID,
    observedAtMS: receivedAtMS, connectionEpoch: message.connection_epoch,
    inputSentMS: inputAtMS, acknowledgementReceivedMS: receivedAtMS,
    pendingInputSinceMS: inputAtMS,
    rttMS: receivedAtMS - inputAtMS,
    wsBufferedBytes: transport.bufferedAmount(),
  })
}

function recordTurnComparison(
  message: LabSnapshotMessage,
  reconciled: ReturnType<typeof reconcileOwnHero>,
  beforeCurrent: MovementState,
  afterCurrent: MovementState,
  beforeRenderer: Point,
  afterRenderer: Point,
  renderUpdateID: string,
): void {
  const comparison = reconciled.comparison
  if (!comparison) return
  const reference = message.logical_reference
  if (message.scenario_id !== 'constant-rtt' || !reference
      || turnComparisons.some(({ reference_id: referenceID, delivery_id: deliveryID }) => referenceID === reference.reference_id || deliveryID === reference.delivery_id)) return
  const evidence = transport.evidence()
  const delivery = evidence.deliveries.find(({ delivery_id: deliveryID }) => deliveryID === reference.delivery_id)
  const acknowledgement = evidence.messages.find(({ type, delivery_id: deliveryID }) => type === 'lab.ack' && deliveryID === reference.delivery_id)
  const instruction = l01Input.constant_rtt.delivery.find(({ id }) => id === reference.delivery_id)
  const nativeInput = browserInputs.find(({ delivery_id: deliveryID }) => deliveryID === reference.delivery_id)
  if (!delivery?.sent_at_ms || !acknowledgement || !instruction?.logical_at_ms || !nativeInput) throw new Error(`constant RTT reference ${reference.reference_id} lacks browser input/delivery/ack evidence`)
  const comparisonAtUS = variant!.input_policy === 'interval-cursor-experiment'
    ? constantInputBoundaryUS(reference.cursor) : BigInt(reference.at_us)
  if (comparison.atUS !== comparisonAtUS || comparison.cursor !== translateWireCursor(reference.input_epoch, reference.cursor)) {
    throw new Error(`constant RTT reference ${reference.reference_id} is not matching-time W05 evidence`)
  }
  const cellUnits = Number(l01Input.map.coordinate_units_per_cell)
  turnComparisons.push({
    run_id: runID,
    scenario_id: 'constant-rtt',
    profile_id: reference.profile_id,
    reference_id: reference.reference_id,
    input_event_id: nativeInput.input_event_id,
    delivery_id: reference.delivery_id,
    interval_id: reference.interval_id,
    input_epoch: reference.input_epoch,
    cursor: reference.cursor,
    local_prediction_cursor: comparison.cursor.toString(),
    input_logical_at_us: (BigInt(instruction.logical_at_ms) * 1000n).toString(),
    predicted_reference: { at_us: comparison.atUS.toString(), cursor: reference.cursor },
    authoritative_reference: { at_us: comparison.atUS.toString(), cursor: reference.cursor },
    raw_error: toWirePoint(comparison.rawError),
    correction_cells: Math.hypot(Number(afterRenderer.x - beforeRenderer.x), Number(afterRenderer.y - beforeRenderer.y)) / cellUnits,
    requested_at_ms: delivery.requested_at_ms,
    sent_at_ms: delivery.sent_at_ms,
    ack_received_at_ms: acknowledgement.received_at_ms,
    ack_handled_at_ms: acknowledgement.handled_at_ms,
    rtt_ms: acknowledgement.handled_at_ms - delivery.requested_at_ms,
    rebase: {
      target_at_us: reconciled.prediction.current.atUS.toString(),
      before: toWireMovementState(beforeCurrent),
      authoritative: toWireMovementState(comparison.authoritative),
      authoritative_world_revision: message.own.world_revision,
      after: toWireMovementState(afterCurrent),
      replay: {
        from_us: reconciled.replay.fromUS.toString(),
        to_us: reconciled.replay.toUS.toString(),
        input_cursors: reconciled.replay.inputCursors.map((cursor) => cursor.toString()),
        inputs: reconciled.prediction.pendingInputs
          .filter(({ cursor }) => reconciled.replay.inputCursors.includes(cursor))
          .map(({ cursor, atUS, action }) => ({ cursor: cursor.toString(), at_us: atUS.toString(), direction: action.direction, pressed: action.pressed })),
      },
      render_update_id: renderUpdateID,
    },
  })
}

function observeSnapshotNetwork(message: LabSnapshotMessage, receivedAtMS: number): void {
  metrics.observe(networkDelivery.snapshot(
    message.connection_epoch, message.revision, receivedAtMS,
    transport.evidence().deliveries, transport.bufferedAmount(),
  ))
}

async function finishAfterSnapshots(): Promise<void> {
  await snapshotChain
  await sceneReady
  await onAnimationFrame(() => {})
  if (!serverReceipt) return
  const transportEvidence = transport.evidence()
  completedResult = {
    server: serverReceipt,
    client: {
      actor_id: actorID,
      browser: {
        connections: transportEvidence.connections,
        deliveries: transportEvidence.deliveries,
        messages: transportEvidence.messages,
        inputs: browserInputs.map((item) => ({ ...item, rendered_position: { ...item.rendered_position } })),
        renders: browserRenders.map((item) => ({ ...item, from: { ...item.from }, to: { ...item.to } })),
        turn_comparisons: turnComparisons.map((item) => ({
          ...item,
          predicted_reference: { ...item.predicted_reference },
          authoritative_reference: { ...item.authoritative_reference },
          raw_error: { ...item.raw_error },
        })),
        scene: sceneEvidence(),
      },
      metrics: metrics.snapshot() as MovementMetricsSnapshot,
    },
  }
  root.dataset.l01Status = 'complete'
}

async function mountMovementScene(): Promise<void> {
  try {
    const modulePath = '/src/lab/movement/scene.ts'
    const sceneModule = await import(/* @vite-ignore */ modulePath) as MovementLabSceneModule
    movementScene = sceneModule.createMovementLabScene({
      mount: sceneMount,
      actor_role: actorID === 'hero-a' ? 'controller' : 'observer',
      coordinate_units_per_cell: l01Input.map.coordinate_units_per_cell,
    })
    if (!(movementScene.canvas instanceof HTMLCanvasElement) || movementScene.canvas.parentElement !== sceneMount) {
      throw new Error('createMovementLabScene must return its mounted canvas')
    }
    renderMovementScene('scene-mounted')
  } catch (error) {
    movementSceneError = error instanceof Error ? error.message : String(error)
  }
}

function recordRender(clocks: FrameClocks, render: Omit<BrowserRenderObservation, keyof FrameClocks | 'rendered_at_ms'>): number {
  const renderedAtMS = renderMovementScene(render.update_id)
  browserRenders.push({ ...render, ...clocks, rendered_at_ms: renderedAtMS })
  return renderedAtMS
}

function renderMovementScene(updateID: string): number {
  if (!movementScene || movementSceneError) throw new Error('L01 canvas scene is unavailable')
  const frame = {
    update_id: updateID,
    actor_role: actorID === 'hero-a' ? 'controller' as const : 'observer' as const,
    own_predicted: toWirePoint(ownRendererPosition),
    opponent_interpolated: toWirePoint(opponentRendererPosition),
  }
  const rendered = movementScene.render(frame)
  const renderedAtMS = performance.now()
  if (rendered.update_id !== frame.update_id || rendered.actor_role !== frame.actor_role
      || !sameWirePoint(rendered.own_predicted, frame.own_predicted)
      || !sameWirePoint(rendered.opponent_interpolated, frame.opponent_interpolated)
      || !sameWirePoint(rendered.rendered_own, frame.own_predicted)
      || !sameWirePoint(rendered.rendered_opponent, frame.opponent_interpolated)) {
    throw new Error(`scene render evidence mismatch for ${updateID}`)
  }
  sceneFrames.push(structuredClone(rendered))
  return renderedAtMS
}

function sceneEvidence(): BrowserEvidence['scene'] {
  if (!movementScene || movementSceneError || movementScene.canvas.parentElement !== sceneMount) return undefined
  return {
    source_module: '/src/lab/movement/scene.ts',
    create_called: true,
    mounted: true,
    actor_role: actorID === 'hero-a' ? 'controller' : 'observer',
    frames: sceneFrames.map((frame) => structuredClone(frame)),
  }
}

function newOpponentState(): SnapshotBufferState {
  return createSnapshotBuffer({
    bufferPolicy: 'fixed-delay-candidate',
    renderDelayUS: BigInt(variant!.opponent_buffer_us),
    maxExtrapolationUS: BigInt(variant!.max_extrapolation_us),
    maxSnapshots: 16,
  })
}

function toOwnState(raw: WireOwnState, initializing: boolean): AuthoritativeOwnHeroState {
  const cursor = initializing ? 0n : translateWireCursor(raw.input_epoch, raw.cursor)
  return {
    actorID: raw.actor_id,
    cursor,
    atUS: BigInt(raw.at_us),
    worldRevision: BigInt(raw.world_revision),
    state: toMovementState(raw.state),
  }
}

function translateWireCursor(inputEpoch: string, cursor: string): bigint {
  if (inputEpoch === 'fault-e2') return 0n
  const mapping: Record<string, bigint> = { '0': 0n, '1': 1n, '2': 3n, '3': 5n, '4': 7n, '5': 8n, '6': 8n }
  return mapping[cursor] ?? BigInt(cursor)
}

function toMovementState(raw: WireOwnState['state']): MovementState {
  return {
    position: toPoint(raw.position),
    carry: BigInt(raw.carry),
    held: [...raw.held],
    escapeCells: raw.escape_cells.map(({ col, row }) => ({ col: BigInt(col), row: BigInt(row) })),
  }
}

function toOpponentSnapshot(raw: WireOpponentSnapshot): OpponentSnapshot {
  return {
    sequence: BigInt(raw.sequence),
    atUS: BigInt(raw.at_us),
    position: toPoint(raw.position),
    path: raw.path.map((part) => ({ fromUS: BigInt(part.from_us), toUS: BigInt(part.to_us), from: toPoint(part.from), to: toPoint(part.to) })),
  }
}

function hasMovingTerminal(snapshot: WireOpponentSnapshot): boolean {
  return snapshot.path.some(({ from_us: fromUS, to_us: toUS, from, to }) =>
    toUS === snapshot.at_us && BigInt(toUS) > BigInt(fromUS) && (from.x !== to.x || from.y !== to.y))
}

function interpolationObservation(
  updateID: string,
  rendered: RenderResult,
  underflow: Extract<InterpolationDiagnostic, { kind: 'interpolation_underflow' }> | undefined,
  recovery: Extract<InterpolationDiagnostic, { kind: 'trajectory_correction' }> | undefined,
): MovementObservation {
  return {
    kind: 'interpolation-state', actorId: `${actorID}:opponent`, updateId: updateID,
    renderTimeUS: rendered.renderTimeUS,
    underflowMS: underflow ? Number(underflow.requestedRenderTimeUS - underflow.snapshotTimeUS) / 1000 : 0,
    extrapolationMS: underflow ? Number(underflow.extrapolatedUS) / 1000 : 0,
    holdMS: underflow ? Number(underflow.heldUS) / 1000 : 0,
    recoveryFrom: recovery?.from ?? rendered.position,
    recoveryTo: recovery?.to ?? rendered.position,
  }
}

function renderObservation(
  updateID: string,
  renderTimeUS: bigint,
  before: Point,
  after: Point,
  allowedPath: readonly WorldPathSegment[],
  correction?: CandidateCorrection,
  observedActorID = actorID,
): MovementObservation {
  const correctionEvidence = renderCorrectionEvidence(correction, observedActorID === actorID ? 'own' : 'opponent')
  return {
    kind: 'render-update', actorId: observedActorID, updateId: updateID, renderTimeUS,
    expectedPathPosition: after, rendererBefore: before, rendererAfter: after,
    allowedPath, topology: topology(), contextBefore: renderContext(), contextAfter: renderContext(),
    ...correctionEvidence,
  }
}

function topology(): WorldTopology {
  const originCol = Number(l01Input.map.origin_col)
  const originRow = Number(l01Input.map.origin_row)
  const width = Number(l01Input.map.width_cells)
  return {
    cellUnits: BigInt(l01Input.map.coordinate_units_per_cell),
    cells: l01Input.map.passable.map((passable, index) => ({ col: originCol + index % width, row: originRow + Math.floor(index / width), passable })),
  }
}

function renderContext(): RenderContext {
  return {
    cameraWorldAnchor: { x: 0n, y: 0n },
    scale: 1,
    viewportPixels: { width: window.innerWidth, height: window.innerHeight },
    visibility: document.visibilityState === 'hidden' ? 'hidden' : 'visible',
  }
}

function metricPath(segments: readonly Segment[], from: Point, to: Point): WorldPathSegment[] {
  const path = segments.map((segment) => ({ from: clonePoint(segment.from), to: clonePoint(segment.to) }))
  return path.length ? path : directPath(from, to)
}

function directPath(from: Point, to: Point): WorldPathSegment[] {
  return [{ from: clonePoint(from), to: clonePoint(to) }]
}

function underflowDiagnostic(diagnostics: readonly InterpolationDiagnostic[]) {
  return diagnostics.find((item): item is Extract<InterpolationDiagnostic, { kind: 'interpolation_underflow' }> => item.kind === 'interpolation_underflow')
}

function recoveryDiagnostic(diagnostics: readonly InterpolationDiagnostic[]) {
  return diagnostics.find((item): item is Extract<InterpolationDiagnostic, { kind: 'trajectory_correction' }> => item.kind === 'trajectory_correction')
}

function onAnimationFrame(action: (clocks: FrameClocks) => void): Promise<void> {
  return new Promise((resolve, reject) => requestAnimationFrame((frameTimestampMS) => {
    const callbackStartedMS = performance.now()
    try {
      const timelineMS = document.timeline.currentTime
      if (typeof timelineMS !== 'number') throw new Error('L01 animation timeline is unavailable in the native callback')
      action({ raf_frame_timestamp_ms: frameTimestampMS, animation_timeline_ms: timelineMS, raf_callback_started_ms: callbackStartedMS })
      resolve()
    } catch (error) {
      reject(error)
    }
  }))
}

function toPoint(point: WirePoint): Point { return { x: BigInt(point.x), y: BigInt(point.y) } }
function toWirePoint(point: Point): WirePoint { return { x: point.x.toString(), y: point.y.toString() } }
function sameWirePoint(left: WirePoint, right: WirePoint): boolean { return left.x === right.x && left.y === right.y }
function clonePoint(point: Point): Point { return { x: point.x, y: point.y } }
function cloneMovementState(state: MovementState): MovementState {
  return { position: clonePoint(state.position), carry: state.carry, held: [...state.held], escapeCells: state.escapeCells.map((cell) => ({ ...cell })) }
}
function toWireMovementState(state: MovementState): WireMovementState {
  return {
    position: toWirePoint(state.position),
    carry: state.carry.toString(),
    held: [...state.held],
    escape_cells: state.escapeCells.map(({ col, row }) => ({ col: col.toString(), row: row.toString() })),
  }
}
function samePoint(left: Point, right: Point): boolean { return left.x === right.x && left.y === right.y }
function sameTrace(left: WireIdentity['trace'], right: WireIdentity['trace']): boolean { return JSON.stringify(left) === JSON.stringify(right) }

function required<T extends Element>(selector: string): T {
  const element = document.querySelector<T>(selector)
  if (!element) throw new Error(`missing L01 element ${selector}`)
  return element
}

function fail(error: unknown): void {
  harnessError = error instanceof Error ? error.message : String(error)
  root.dataset.l01Status = 'error'
}
