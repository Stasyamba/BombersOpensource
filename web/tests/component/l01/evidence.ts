import type { L01Expected } from '../../../../tests/fixtures/L01/movement-lab.trace'
import type {
  Acknowledgement,
  AuthoritativeSample,
  BrowserDeliveryObservation,
  BrowserEvidence,
  BrowserInputObservation,
  BrowserRenderObservation,
  ExperimentInput,
  RunEvidence,
  ScenarioBudget,
  TurnComparisonObservation,
  WireInterval,
  WirePoint,
} from './protocol'
import { projectInputReaction } from './input-reaction'

export type RunProvenance = { runID: string; variantID: string }
type RenderTimingEvidence = Pick<BrowserRenderObservation,
  'raf_frame_timestamp_ms' | 'animation_timeline_ms' | 'raf_callback_started_ms' | 'rendered_at_ms'>
type RafTimingEvidence = Pick<BrowserInputObservation,
  'input_at_ms' | 'handler_started_ms' | 'raf_frame_timestamp_ms' | 'animation_timeline_ms' |
  'raf_callback_started_ms' | 'first_raf_handoff_ms'>
export const RAF_FRAME_REPRESENTATION_UNCERTAINTY_MS = 0.1

// Compare native animation-clock values at microsecond precision, preserving their raw values.
export function frameClockExceedsUncertainty(laterMS: number, earlierMS: number): boolean {
  return Math.round((laterMS - earlierMS) * 1000) > RAF_FRAME_REPRESENTATION_UNCERTAINTY_MS * 1000
}
export type ReceiveCoverageAcknowledgement = Pick<Acknowledgement, 'policy' | 'scenario_id' | 'connection_epoch' | 'effect' | 'received_at_us'>
export type ReceiveCoverageConnection = RunEvidence['server']['server_connections'][number]
export type ABComparison = {
  receiveTimeCorrectionCells: readonly number[]
  intervalCursorCorrectionCells: readonly number[]
  receiveTimeFaultedEndpoints: readonly WirePoint[]
  intervalCursorFaultedEndpoints: readonly WirePoint[]
  constantRTTRuns: readonly {
    run_id: string
    variant_id: string
    turns: readonly TurnComparisonObservation[]
  }[]
  constantRTTByTurn: readonly {
    reference_id: string
    receive_time: readonly TurnComparisonObservation[]
    interval_cursor: readonly TurnComparisonObservation[]
  }[]
}

export function validateRafTiming(value: RafTimingEvidence): string[] {
  const { input_at_ms: inputAtMS, handler_started_ms: handlerStartedMS, raf_callback_started_ms: callbackStartedMS } = value
  if (![inputAtMS, handlerStartedMS].every((clock) => Number.isFinite(clock) && clock >= 0)) return ['raf-timing-nonfinite']
  const errors = validateRenderTiming({ ...value, rendered_at_ms: value.first_raf_handoff_ms })
  if (handlerStartedMS < inputAtMS) errors.push('raf-handler-before-input')
  if (callbackStartedMS < handlerStartedMS) errors.push('raf-callback-before-handler')
  return errors
}

export function validateRenderTiming(value: RenderTimingEvidence): string[] {
  const {
    raf_frame_timestamp_ms: frameTimestampMS, animation_timeline_ms: timelineMS,
    raf_callback_started_ms: callbackStartedMS, rendered_at_ms: renderedAtMS,
  } = value
  if (![frameTimestampMS, timelineMS, callbackStartedMS, renderedAtMS].every((clock) => Number.isFinite(clock) && clock >= 0)) {
    return ['render-clock-nonfinite']
  }
  const errors = []
  if (frameClockExceedsUncertainty(Math.max(frameTimestampMS, timelineMS), Math.min(frameTimestampMS, timelineMS))) {
    errors.push('raf-timeline-mismatch')
  }
  if (renderedAtMS < callbackStartedMS) errors.push('raf-render-before-callback')
  return errors
}

export function validateRunEvidence(
  evidence: RunEvidence,
  input: ExperimentInput,
  expected: L01Expected,
  provenance: RunProvenance,
): string[] {
  const errors: string[] = []
  const { server } = evidence
  const controller = evidence.clients.find(({ actor_id: actorID }) => actorID === input.baseline.actor_id)
  const variant = input.variants.find(({ id }) => id === provenance.variantID)

  validateProvenance(evidence, provenance, input, errors)
  if (!variant || !same(server.variant, variant)) errors.push('variant')
  if (server.connections !== '3') errors.push('connection-count')
  if (!positiveDecimal(server.snapshots)) errors.push('snapshot-count')
  if (!same(server.authoritative_samples.baseline.samples, expected.baseline.samples)
      || !same(server.authoritative_samples.baseline.endpoint, expected.baseline.endpoint)
      || !same(server.authoritative_samples.baseline.contacts, expected.baseline.contacts)) {
    errors.push('baseline-track')
  }
  if (!controller) return unique([...errors, 'controller-client'])

  validateBudgets(server.applied_input_us, server.server_elapsed_us, server.scenario_budgets, input, errors)
  validateConstantTrack(evidence, input, errors)
  validateFaultedTrack(evidence, input, errors)
  validateLiveSnapshots(evidence, input, errors)
  validateDeliveries(controller.browser.deliveries, input, expected, errors)
  validateConnectionEpochs(controller.browser, expected, errors)
  validateServerCausality(server, errors)
  validateBrowserDisconnectAcknowledgements(server, controller.browser, errors)
  validateAckCorrelation(evidence, controller.browser, provenance, input, errors)
  validateAcknowledgements(server, input, expected, errors)
  validateBrowserChannels(evidence, input, expected, errors)
  validateMetrics(evidence, controller.browser.inputs.length, dataDeliveries(controller.browser.deliveries).length, errors)

  return unique(errors)
}

export function validateABComparison(runs: readonly RunEvidence[], input: ExperimentInput): { errors: string[]; comparison: ABComparison } {
  const errors: string[] = []
  const byVariant = new Map<string, RunEvidence[]>()
  const runIDs = runs.map(({ server }) => server.run_id)
  if (runs.length !== input.variants.length * 2) errors.push('ab-run-count')
  if (runIDs.some((runID) => runID === '') || new Set(runIDs).size !== runIDs.length) errors.push('ab-run-identity')

  for (const run of runs) {
    if (!same(run.server.trace, input.identity)) errors.push('ab-trace-identity')
    const configuredVariant = input.variants.find(({ id }) => id === run.server.variant_id)
    if (!configuredVariant || !same(run.server.variant, configuredVariant)) errors.push(`ab-variant:${run.server.variant_id}`)
    const group = byVariant.get(run.server.variant_id) ?? []
    group.push(run)
    byVariant.set(run.server.variant_id, group)
  }
  for (const variant of input.variants) {
    const repeats = byVariant.get(variant.id) ?? []
    if (repeats.length !== 2) {
      errors.push(`ab-repeat-count:${variant.id}`)
      continue
    }
    const first = repeats[0]!
    const second = repeats[1]!
    const stableBOutcomeChanged = variant.input_policy === 'interval-cursor-experiment'
      && !same(intervalCursorRepeatOutcome(first), intervalCursorRepeatOutcome(second))
    if (!same(trackSemantics(first.server.authoritative_samples.constant_rtt), trackSemantics(second.server.authoritative_samples.constant_rtt))
        || !same(trackSemantics(first.server.authoritative_samples.faulted), trackSemantics(second.server.authoritative_samples.faulted))
        || !same(ackSemantics(first.server.acknowledgements), ackSemantics(second.server.acknowledgements))
        || stableBOutcomeChanged) {
      errors.push(`ab-logical-replay:${variant.id}`)
    }
  }

  const receive = byVariant.get('a-receive-time-40-20') ?? []
  const interval = byVariant.get('b-interval-cursor-40-20') ?? []
  const constantRTTByTurn = input.constant_rtt.delivery.map((delivery) => ({
    reference_id: delivery.id.replace(/^c-/, 'constant-'),
    receive_time: receive.flatMap((run) => run.clients.find(({ actor_id: actorID }) => actorID === input.constant_rtt.actor_id)?.browser.turn_comparisons ?? [])
      .filter(({ delivery_id: deliveryID }) => deliveryID === delivery.id),
    interval_cursor: interval.flatMap((run) => run.clients.find(({ actor_id: actorID }) => actorID === input.constant_rtt.actor_id)?.browser.turn_comparisons ?? [])
      .filter(({ delivery_id: deliveryID }) => deliveryID === delivery.id),
  }))
  const comparison: ABComparison = {
    receiveTimeCorrectionCells: receive.map(correctionSum),
    intervalCursorCorrectionCells: interval.map(correctionSum),
    receiveTimeFaultedEndpoints: receive.map(({ server }) => server.authoritative_samples.faulted.endpoint),
    intervalCursorFaultedEndpoints: interval.map(({ server }) => server.authoritative_samples.faulted.endpoint),
    constantRTTRuns: runs.map((run) => ({
      run_id: run.server.run_id,
      variant_id: run.server.variant_id,
      turns: run.clients.find(({ actor_id: actorID }) => actorID === input.constant_rtt.actor_id)?.browser.turn_comparisons ?? [],
    })),
    constantRTTByTurn,
  }
  if (comparison.receiveTimeCorrectionCells.some((value) => !Number.isFinite(value))
      || comparison.intervalCursorCorrectionCells.some((value) => !Number.isFinite(value))) errors.push('ab-correction-series')
  if (comparison.constantRTTRuns.some(({ run_id: runID, turns }) => {
    const run = runs.find(({ server }) => server.run_id === runID)
    const expectedTurns = run?.server.authoritative_samples.constant_rtt.samples
      .filter(({ delivery_id: deliveryID, reference_id: referenceID }) => deliveryID && referenceID !== 'constant-final').length
    return expectedTurns === undefined || turns.length !== expectedTurns
  })) errors.push('ab-constant-rtt-series')
  if (comparison.constantRTTByTurn.some(({ receive_time: receiveTurns, interval_cursor: intervalTurns }) =>
    receiveTurns.length !== 2 || (intervalTurns.length !== 0 && intervalTurns.length !== 2))) errors.push('ab-constant-rtt-comparison')
  return { errors: unique(errors), comparison }
}

function validateProvenance(evidence: RunEvidence, provenance: RunProvenance, input: ExperimentInput, errors: string[]): void {
  if (!provenance.runID || !provenance.variantID
      || evidence.server.run_id !== provenance.runID
      || evidence.server.variant_id !== provenance.variantID
      || !same(evidence.server.trace, input.identity)) errors.push('run-provenance')
  const actorIDs = evidence.clients.map(({ actor_id: actorID }) => actorID)
  if (actorIDs.length !== 2 || new Set(actorIDs).size !== 2
      || !actorIDs.includes(input.baseline.actor_id) || !actorIDs.includes('hero-b')) errors.push('client-provenance')
  for (const client of evidence.clients) {
    for (const message of client.browser.messages.filter(({ type }) => type === 'lab.init' || type === 'lab.snapshot' || type === 'lab.ack' || type === 'lab.delivery.observed')) {
      if (message.run_id !== provenance.runID || message.variant_id !== provenance.variantID
          || message.actor_id !== client.actor_id || !same(message.trace, input.identity)) errors.push('message-provenance')
    }
  }
}

function validateBudgets(
  totalApplied: string,
  totalElapsed: string,
  budgets: readonly ScenarioBudget[],
  input: ExperimentInput,
  errors: string[],
): void {
  if (!canonicalDecimal(totalApplied) || !canonicalDecimal(totalElapsed)
      || budgets.length !== 2 || new Set(budgets.map(({ scenario_id: scenario }) => scenario)).size !== 2) {
    errors.push('server-budget-shape')
    return
  }
  let appliedSum = 0n
  let elapsedSum = 0n
  for (const budget of budgets) {
    if (!canonicalDecimal(budget.started_at_us) || !canonicalDecimal(budget.ended_at_us)
        || !canonicalDecimal(budget.applied_input_us) || !canonicalDecimal(budget.server_elapsed_us)) {
      errors.push('server-budget-shape')
      continue
    }
    const started = BigInt(budget.started_at_us)
    const ended = BigInt(budget.ended_at_us)
    const applied = BigInt(budget.applied_input_us)
    const elapsed = BigInt(budget.server_elapsed_us)
    if (started < 0n || ended < started || ended - started !== elapsed) errors.push(`server-elapsed-clock:${budget.scenario_id}`)
    if (applied < 0n || applied > elapsed) errors.push(`server-time-cap:${budget.scenario_id}`)
    if (budget.scenario_id === 'faulted' && elapsed > BigInt(input.temporal_policy.horizon_us)) errors.push('faulted-horizon')
    appliedSum += applied
    elapsedSum += elapsed
  }
  if (appliedSum !== BigInt(totalApplied) || elapsedSum !== BigInt(totalElapsed)
      || appliedSum > elapsedSum || elapsedSum > BigInt(input.movement.server_time_limit_us)) errors.push('server-budget-conservation')
}

function validateConstantTrack(evidence: RunEvidence, input: ExperimentInput, errors: string[]): void {
  const track = evidence.server.authoritative_samples.constant_rtt
  const budget = evidence.server.scenario_budgets.find(({ scenario_id: scenario }) => scenario === 'constant-rtt')
  const receiveTime = evidence.server.variant.input_policy === 'receive-time-experiment'
  const linkedSamples = track.samples.filter(({ delivery_id: deliveryID, reference_id: referenceID }) => deliveryID && referenceID !== 'constant-final')
  const appliedDeliveryIDs = evidence.server.acknowledgements
    .filter(({ scenario_id: scenario, effect, applied_duration_us: duration }) => scenario === 'constant-rtt'
      && (receiveTime ? effect === 'applied' : canonicalDecimal(duration) && BigInt(duration) > 0n))
    .map(({ delivery_id: deliveryID }) => deliveryID)
  if (track.scenario_id !== 'constant-rtt' || track.samples.length !== linkedSamples.length + 2
      || (receiveTime && linkedSamples.length !== input.constant_rtt.delivery.length)
      || !same(sortedUnique(linkedSamples.map(({ delivery_id: deliveryID }) => deliveryID!)), sortedUnique(appliedDeliveryIDs))
      || !budget || !canonicalDecimal(budget.started_at_us) || !canonicalDecimal(budget.server_elapsed_us)) {
    errors.push('constant-rtt-track')
    return
  }
  const controller = evidence.clients.find(({ actor_id: actorID }) => actorID === input.constant_rtt.actor_id)
  const snapshotEpochs = new Set(controller?.browser.messages.filter(({ type, scenario_id: scenario }) => type === 'lab.snapshot' && scenario === 'constant-rtt').map(({ connection_epoch: epoch }) => epoch) ?? [])
  const start = track.samples[0]
  if (!start || start.reference_id !== 'constant-start' || start.at_us !== '0'
      || start.cursor !== '0' || start.delivery_id !== undefined
      || !same(start.position, { x: '0', y: '0' }) || start.held.length !== 0) errors.push('constant-rtt-track')
  let priorAtUS = -1n
  for (const sample of track.samples) {
    if (!canonicalDecimal(sample.at_us)) {
      errors.push('constant-rtt-track')
      continue
    }
    if (BigInt(sample.at_us) < priorAtUS || !canonicalPoint(sample.position)) errors.push('constant-rtt-track')
    priorAtUS = BigInt(sample.at_us)
    if (!sample.delivery_id || sample.reference_id === 'constant-final') continue
    const instruction = input.constant_rtt.delivery.find(({ id }) => id === sample.delivery_id)
    const interval = input.baseline.intervals.find(({ id }) => id === instruction?.interval_id)
    const ack = evidence.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === sample.delivery_id)
    const snapshot = controller?.browser.messages.find(({ type, logical_reference: reference }) => type === 'lab.snapshot' && reference?.reference_id === sample.reference_id)
    const referenceAtUS = receiveTime ? ack?.received_at_us : ack?.decided_at_us
    const expectedAtUS = referenceAtUS && canonicalDecimal(referenceAtUS)
      ? BigInt(referenceAtUS) - BigInt(budget.started_at_us) : -1n
    const acknowledgementValid = receiveTime
      ? ack?.policy === 'receive-time-experiment' && ack.effect === 'applied'
        && ack.applied_duration_us === '0' && ack.applied_from_us === sample.at_us && ack.applied_to_us === sample.at_us
      : Boolean(ack && canonicalDecimal(ack.applied_duration_us) && BigInt(ack.applied_duration_us) > 0n
        && evidence.server.processed_delivery_ids.includes(sample.delivery_id))
    if (!instruction || !interval || !ack || ack.scenario_id !== 'constant-rtt'
        || !acknowledgementValid
        || sample.at_us !== expectedAtUS.toString() || sample.cursor !== interval.cursor
        || sample.input_epoch !== instruction.input_epoch || !same(sample.held, interval.held)
        || ack.input_epoch !== sample.input_epoch
        || ack.connection_epoch !== sample.connection_epoch || !snapshotEpochs.has(sample.connection_epoch)
        || snapshot?.connection_epoch !== sample.connection_epoch || snapshot.logical_reference?.delivery_id !== sample.delivery_id
        || snapshot.logical_reference?.interval_id !== ack.interval_id || snapshot.logical_reference?.input_epoch !== sample.input_epoch
        || snapshot.logical_reference?.cursor !== sample.cursor || snapshot.logical_reference?.at_us !== sample.at_us) errors.push('constant-rtt-sample-link')
  }
  const final = track.samples.at(-1)
  if (!final || final.reference_id !== 'constant-final' || final.at_us !== budget.server_elapsed_us
      || !same(final.position, track.endpoint) || !same(final.contacts, track.contacts)) errors.push('constant-rtt-track')
}

function validateFaultedTrack(evidence: RunEvidence, input: ExperimentInput, errors: string[]): void {
  const track = evidence.server.authoritative_samples.faulted
  if (track.scenario_id !== 'faulted' || track.samples.length === 0
      || !same(track.samples.at(-1)?.position, track.endpoint)) errors.push('faulted-track')

  let priorAtUS = -1n
  const referenceIDs = new Set<string>()
  const linkedDeliveries = new Set<string>()
  const controller = evidence.clients.find(({ actor_id: actorID }) => actorID === input.faulted.actor_id)
  const snapshotEpochs = new Set(controller?.browser.messages.filter(({ type, scenario_id: scenario }) => type === 'lab.snapshot' && scenario === 'faulted').map(({ connection_epoch: epoch }) => epoch) ?? [])
  const faultBudget = evidence.server.scenario_budgets.find(({ scenario_id: scenario }) => scenario === 'faulted')
  const receiveTime = evidence.server.variant.input_policy === 'receive-time-experiment'
  for (const sample of track.samples) {
    const interval = intervalForDelivery(input, sample.delivery_id)
    const ack = evidence.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === sample.delivery_id)
    const snapshot = controller?.browser.messages.find(({ type, logical_reference: reference }) => type === 'lab.snapshot' && reference?.reference_id === sample.reference_id)
    const expectedAtUS = ack && faultBudget && canonicalDecimal(ack.received_at_us) && canonicalDecimal(faultBudget.started_at_us)
      ? BigInt(ack.received_at_us) - BigInt(faultBudget.started_at_us) : -1n
    const acknowledgementValid = receiveTime
      ? ack?.policy === 'receive-time-experiment' && ack.effect === 'applied'
        && ack.applied_duration_us === '0' && ack.applied_from_us === sample.at_us && ack.applied_to_us === sample.at_us
      : Boolean(ack && canonicalDecimal(ack.applied_duration_us) && BigInt(ack.applied_duration_us) > 0n
        && evidence.server.processed_delivery_ids.includes(sample.delivery_id ?? ''))
    if (sample.scenario_id !== 'faulted' || !sample.reference_id || referenceIDs.has(sample.reference_id)
        || !canonicalDecimal(sample.at_us) || BigInt(sample.at_us) < priorAtUS
        || !canonicalPoint(sample.position) || !canonicalDecimal(sample.cursor)
        || !sample.delivery_id || !sample.connection_epoch || !interval || !ack
        || !acknowledgementValid || (receiveTime && sample.at_us !== expectedAtUS.toString())
        || sample.input_epoch !== ack?.input_epoch || sample.cursor !== interval?.cursor
        || !same(sample.held, interval?.held) || sample.connection_epoch !== ack?.connection_epoch
        || !snapshotEpochs.has(sample.connection_epoch)
        || snapshot?.connection_epoch !== sample.connection_epoch || snapshot.logical_reference?.delivery_id !== sample.delivery_id
        || snapshot.logical_reference?.interval_id !== interval?.id || snapshot.logical_reference?.input_epoch !== sample.input_epoch
        || snapshot.logical_reference?.cursor !== sample.cursor || snapshot.logical_reference?.at_us !== sample.at_us
        || !faultBudget || !canonicalDecimal(faultBudget.server_elapsed_us)
        || BigInt(sample.at_us) > BigInt(faultBudget.server_elapsed_us)) errors.push('faulted-sample-link')
    referenceIDs.add(sample.reference_id)
    if (sample.delivery_id) linkedDeliveries.add(sample.delivery_id)
    if (canonicalDecimal(sample.at_us)) priorAtUS = BigInt(sample.at_us)
  }
  if (!receiveTime) {
    const processedFaulted = evidence.server.processed_delivery_ids.filter((deliveryID) => deliveryInstruction(input, deliveryID)?.scenarioID === 'faulted')
    if (processedFaulted.some((deliveryID) => !linkedDeliveries.has(deliveryID))) errors.push('faulted-sample-coverage')
  }
}

function validateLiveSnapshots(evidence: RunEvidence, input: ExperimentInput, errors: string[]): void {
  const controller = evidence.clients.find(({ actor_id: actorID }) => actorID === input.baseline.actor_id)
  if (!controller) return
  for (const track of [evidence.server.authoritative_samples.constant_rtt, evidence.server.authoritative_samples.faulted]) {
    for (const [index, sample] of track.samples.entries()) {
      if (!sample.delivery_id) continue
      const message = controller.browser.messages.find(({ type, logical_reference: reference }) =>
        type === 'lab.snapshot' && reference?.reference_id === sample.reference_id)
      const snapshot = message?.snapshot
      if (!snapshot || snapshot.own.actor_id !== input.baseline.actor_id
          || snapshot.own.at_us !== sample.at_us || !same(snapshot.own.state.position, sample.position)
          || !same(snapshot.own.state.held, sample.held)
          || snapshot.opponent.at_us !== sample.at_us || !same(snapshot.opponent.position, sample.position)) {
        errors.push(`live-snapshot-state:${sample.reference_id}`)
        continue
      }
      const path = snapshot.opponent.path
      const terminal = path.at(-1)
      const previous = index > 0 ? track.samples[index - 1] : undefined
      const moved = previous ? !same(previous.position, sample.position) : false
      if (!canonicalDecimal(sample.at_us)
          || (moved && !terminal)
          || (moved && previous && path[0] && !same(path[0].from, previous.position))
          || (terminal && (!canonicalDecimal(terminal.to_us) || BigInt(terminal.to_us) > BigInt(sample.at_us)
            || !same(terminal.to, sample.position)))
          || path.some((segment, index) => !canonicalDecimal(segment.from_us) || !canonicalDecimal(segment.to_us)
            || BigInt(segment.to_us) <= BigInt(segment.from_us)
            || BigInt(segment.to_us) > BigInt(sample.at_us)
            || (index > 0 && (BigInt(segment.from_us) < BigInt(path[index - 1]!.to_us)
              || !same(segment.from, path[index - 1]!.to))))) {
        errors.push(`live-snapshot-path:${sample.reference_id}`)
      }
    }
  }
}

function validateDeliveries(actual: readonly BrowserDeliveryObservation[], input: ExperimentInput, expected: L01Expected, errors: string[]): void {
  const configured = [...input.constant_rtt.delivery, ...input.faulted.delivery]
  if (!same(actual.map(({ delivery_id: deliveryID }) => deliveryID), configured.map(({ id }) => id))) errors.push('delivery-ids')
  if (!actual.some(({ sent_at_ms: sent, requested_at_ms: requested }) => sent !== undefined && sent > requested && sent > 0)) errors.push('delivery-nonzero-clock')

  for (const instruction of configured) {
    const observed = actual.find(({ delivery_id: deliveryID }) => deliveryID === instruction.id)
    if (!observed) continue
    if (instruction.kind === 'drop') {
      if (!observed.dropped || observed.sent_at_ms !== undefined) errors.push('delivery-drop')
      continue
    }
    if (observed.dropped || observed.sent_at_ms === undefined) {
      errors.push(`delivery-not-sent:${instruction.id}`)
      continue
    }
    const measuredSchedule = observed.sent_at_ms - observed.queued_at_ms
    const scheduled = Number(instruction.release_after_ms)
    if (measuredSchedule < scheduled - expected.transportTolerance.earlyMS
        || measuredSchedule > scheduled + expected.transportTolerance.lateMS) errors.push(`delivery-delay:${instruction.id}`)
    if (instruction.kind === 'constant-rtt') {
      const outbound = observed.sent_at_ms - observed.requested_at_ms
      const oneWay = Number(input.constant_rtt.one_way_delay_ms)
      if (Math.abs(outbound - oneWay) > Number(input.constant_rtt.rtt_tolerance_ms)) errors.push(`constant-rtt-outbound:${instruction.id}`)
    }
  }

  const [leftID, downID] = expected.faulted.common.batchDeliveryIDs
  const left = actual.find(({ delivery_id: deliveryID }) => deliveryID === leftID)?.sent_at_ms
  const down = actual.find(({ delivery_id: deliveryID }) => deliveryID === downID)?.sent_at_ms
  if (left === undefined || down === undefined || Math.abs(left - down) > expected.transportTolerance.batchCoarrivalMS) errors.push('delivery-batch-coarrival')
}

function validateConnectionEpochs(browser: BrowserEvidence, expected: L01Expected, errors: string[]): void {
  const events = browser.connections
  if (events.map(({ kind }) => kind).join(',') !== 'open,close,open') errors.push('connection-sequence')
  if (events.some(({ at_ms: atMS }) => !Number.isFinite(atMS) || atMS <= 0)) errors.push('connection-clock')
  const opens = events.filter(({ kind }) => kind === 'open')
  const epochs = opens.map(({ server_epoch: epoch }) => epoch).filter((epoch): epoch is string => Boolean(epoch))
  if (epochs.length !== 2 || new Set(epochs).size !== 2) errors.push('connection-epochs')
  if (events.length === 3 && events[2]!.at_ms - events[1]!.at_ms < expected.transportTolerance.reconnectMinGapMS) errors.push('connection-reconnect-gap')
  const faultSnapshots = new Set(browser.messages.filter(({ type, scenario_id: scenario }) => type === 'lab.snapshot' && scenario === 'faulted').map(({ connection_epoch: epoch }) => epoch))
  if (epochs.length === 2 && (!faultSnapshots.has(epochs[0]) || !faultSnapshots.has(epochs[1]))) errors.push('snapshot-continuity')
}

function validateServerCausality(server: RunEvidence['server'], errors: string[]): void {
  const latestScenarioEnd = server.scenario_budgets
    .filter(({ ended_at_us: ended }) => canonicalDecimal(ended))
    .reduce((latest, { ended_at_us: ended }) => BigInt(ended) > latest ? BigInt(ended) : latest, -1n)
  if (!canonicalDecimal(server.finalized_at_us) || BigInt(server.finalized_at_us) !== latestScenarioEnd) {
    errors.push('server-finalization-clock')
  }
  if (!Array.isArray(server.server_connections) || server.server_connections.length < 4) {
    errors.push('server-connection-history')
    return
  }
  const actorTimes = new Map<string, bigint>()
  for (const event of server.server_connections) {
    if (!event.actor_id || !event.connection_epoch || !canonicalDecimal(event.at_us)
        || (event.kind !== 'open' && event.kind !== 'close')) {
      errors.push('server-connection-history')
      continue
    }
    const atUS = BigInt(event.at_us)
    const prior = actorTimes.get(event.actor_id)
    if (atUS < 0n || (prior !== undefined && atUS < prior)) errors.push('server-connection-history')
    actorTimes.set(event.actor_id, atUS)
  }
  for (const acknowledgement of server.acknowledgements) {
    if (!canonicalDecimal(acknowledgement.received_at_us) || !canonicalDecimal(acknowledgement.decided_at_us)
        || BigInt(acknowledgement.received_at_us) < 0n
        || BigInt(acknowledgement.decided_at_us) < BigInt(acknowledgement.received_at_us)) {
      errors.push(`server-ack-clock:${acknowledgement.delivery_id}`)
      continue
    }
    if (acknowledgement.effect !== 'cancelled_on_disconnect') continue
    const close = server.server_connections.find(({ actor_id: actorID, connection_epoch: epoch, kind }) =>
      actorID === 'hero-a' && epoch === acknowledgement.connection_epoch && kind === 'close')
    if (!close || BigInt(close.at_us) < BigInt(acknowledgement.received_at_us)
        || BigInt(close.at_us) > BigInt(acknowledgement.decided_at_us)) {
      errors.push(`server-causal-disconnect:${acknowledgement.delivery_id}`)
    }
  }
  for (const budget of server.scenario_budgets) {
    if (!canonicalDecimal(budget.started_at_us) || !canonicalDecimal(budget.ended_at_us)) continue
    const startedAtUS = BigInt(budget.started_at_us)
    const endedAtUS = BigInt(budget.ended_at_us)
    let appliedUS = 0n
    const acknowledgements = server.acknowledgements
      .filter(({ scenario_id: scenario }) => scenario === budget.scenario_id)
      .filter(({ decided_at_us: decided }) => canonicalDecimal(decided))
      .sort((left, right) => BigInt(left.decided_at_us) < BigInt(right.decided_at_us) ? -1 : 1)
    for (const acknowledgement of acknowledgements) {
      const receivedAtUS = canonicalDecimal(acknowledgement.received_at_us) ? BigInt(acknowledgement.received_at_us) : -1n
      const decidedAtUS = BigInt(acknowledgement.decided_at_us)
      if (receivedAtUS < startedAtUS || receivedAtUS > endedAtUS || decidedAtUS > endedAtUS) {
        errors.push(`server-scenario-clock:${acknowledgement.delivery_id}`)
      }
      if (canonicalDecimal(acknowledgement.applied_duration_us)) appliedUS += BigInt(acknowledgement.applied_duration_us)
      if (appliedUS > decidedAtUS - startedAtUS) errors.push(`server-future-input:${acknowledgement.delivery_id}`)
    }
  }
}

function validateBrowserDisconnectAcknowledgements(server: RunEvidence['server'], browser: BrowserEvidence, errors: string[]): void {
  for (const acknowledgement of server.acknowledgements) {
    if (acknowledgement.effect !== 'cancelled_on_disconnect') continue
    const close = browser.connections.find(({ kind, server_epoch: epoch }) => kind === 'close' && epoch === acknowledgement.connection_epoch)
    const arrived = browser.messages.find(({ type, delivery_id: deliveryID }) => type === 'lab.ack' && deliveryID === acknowledgement.delivery_id)
    if (!close || !arrived || arrived.received_at_ms <= close.at_ms) {
      errors.push(`browser-causal-disconnect:${acknowledgement.delivery_id}`)
    }
  }
}

function validateAckCorrelation(
  evidence: RunEvidence,
  browser: BrowserEvidence,
  provenance: RunProvenance,
  input: ExperimentInput,
  errors: string[],
): void {
  const sent = dataDeliveries(browser.deliveries)
  const received = browser.messages.filter(({ type }) => type === 'lab.ack')
  const receipt = evidence.server.acknowledgements
  const sentIDs = sent.map(({ delivery_id: deliveryID }) => deliveryID)
  if (!same(sortedUnique(sentIDs), sortedUnique(evidence.server.received_delivery_ids))) errors.push('received-delivery-set')
  if (sent.length !== received.length || sent.length !== receipt.length
      || new Set(received.map(({ delivery_id: deliveryID }) => deliveryID)).size !== received.length
      || new Set(receipt.map(({ delivery_id: deliveryID }) => deliveryID)).size !== receipt.length) errors.push('ack-cardinality')

  for (const delivery of sent) {
    const browserAcks = received.filter(({ delivery_id: deliveryID }) => deliveryID === delivery.delivery_id)
    const receiptAcks = receipt.filter(({ delivery_id: deliveryID }) => deliveryID === delivery.delivery_id)
    const observed = browser.messages.filter(({ type, delivery_id: deliveryID }) => type === 'lab.delivery.observed' && deliveryID === delivery.delivery_id)
    if (browserAcks.length !== 1 || receiptAcks.length !== 1 || observed.length !== 1) {
      errors.push(`ack-correlation:${delivery.delivery_id}`)
      continue
    }
    const browserAck = browserAcks[0]!
    const receiptAck = receiptAcks[0]!
    const serverObserved = observed[0]!
    if (browserAck.run_id !== provenance.runID || browserAck.variant_id !== provenance.variantID || !same(browserAck.trace, input.identity)
        || browserAck.actor_id !== input.baseline.actor_id || browserAck.scenario_id !== delivery.scenario_id
        || browserAck.interval_id !== delivery.interval_id || browserAck.input_epoch !== delivery.input_epoch
        || browserAck.connection_epoch !== delivery.socket_epoch || receiptAck.connection_epoch !== delivery.socket_epoch
        || receiptAck.scenario_id !== delivery.scenario_id || receiptAck.interval_id !== delivery.interval_id
        || receiptAck.input_epoch !== delivery.input_epoch || browserAck.received_at_ms < delivery.sent_at_ms!
        || browserAck.handled_at_ms < browserAck.received_at_ms
        || browserAck.acknowledgement?.connection_epoch !== receiptAck.connection_epoch
        || browserAck.acknowledgement?.delivery_id !== receiptAck.delivery_id
        || browserAck.acknowledgement?.interval_id !== receiptAck.interval_id
        || browserAck.acknowledgement?.input_epoch !== receiptAck.input_epoch
        || browserAck.acknowledgement?.scenario_id !== receiptAck.scenario_id
        || browserAck.acknowledgement?.effect !== receiptAck.effect
        || browserAck.acknowledgement?.final !== true || receiptAck.final !== true
        || browserAck.acknowledgement?.received_at_us !== receiptAck.received_at_us
        || browserAck.acknowledgement?.decided_at_us !== receiptAck.decided_at_us
        || serverObserved.run_id !== provenance.runID || serverObserved.variant_id !== provenance.variantID
        || !same(serverObserved.trace, input.identity) || serverObserved.actor_id !== input.baseline.actor_id
        || serverObserved.connection_epoch !== receiptAck.connection_epoch
        || serverObserved.input_epoch !== receiptAck.input_epoch
        || serverObserved.cursor !== intervalForDelivery(input, delivery.delivery_id)?.cursor
        || serverObserved.server_received_at_us !== receiptAck.received_at_us
        || serverObserved.received_at_ms > browserAck.received_at_ms) errors.push(`ack-correlation:${delivery.delivery_id}`)
  }
}

function validateAcknowledgements(
  server: RunEvidence['server'],
  input: ExperimentInput,
  expected: L01Expected,
  errors: string[],
): void {
  const { acknowledgements, processed_delivery_ids: processedDeliveryIDs, scenario_budgets: budgets, variant } = server
  if (!acknowledgements.length || acknowledgements.some(({ policy, final }) => policy !== variant.input_policy || final !== true)) errors.push('ack-policy')
  const accountedIDs = acknowledgements.filter(({ applied_duration_us: duration }) => canonicalDecimal(duration) && BigInt(duration) > 0n).map(({ delivery_id: deliveryID }) => deliveryID)
  if (!same(sortedUnique(accountedIDs), sortedUnique(processedDeliveryIDs))) errors.push('processed-delivery-set')

  if (variant.input_policy === 'receive-time-experiment') {
    validateReceiveTimeAcknowledgements(acknowledgements, input, errors)
    validateReceiveTimeCoverage(acknowledgements, budgets, server.server_connections, errors)
  } else {
    for (const scenarioID of ['constant-rtt', 'faulted'] as const) {
      const ackSum = acknowledgements.filter(({ scenario_id: scenario }) => scenario === scenarioID)
        .reduce((sum, acknowledgement) => sum + (canonicalDecimal(acknowledgement.applied_duration_us) ? BigInt(acknowledgement.applied_duration_us) : 0n), 0n)
      const budget = budgets.find(({ scenario_id: scenario }) => scenario === scenarioID)
      if (!budget || !canonicalDecimal(budget.applied_input_us) || ackSum !== BigInt(budget.applied_input_us)) errors.push(`ack-budget:${scenarioID}`)
    }
    for (const expectedEffect of expected.faulted.intervalCursor.faultedDeliveryEffects) {
      const acknowledgement = acknowledgements.find(({ scenario_id: scenario, delivery_id: deliveryID }) =>
        scenario === 'faulted' && deliveryID === expectedEffect.deliveryID)
      if (!acknowledgement || acknowledgement.effect !== expectedEffect.effect) {
        errors.push(`interval-effect:${expectedEffect.deliveryID}`)
      }
    }
    validateIntervalAcknowledgements(acknowledgements, input, errors)
  }
}

function validateReceiveTimeAcknowledgements(acknowledgements: readonly Acknowledgement[], input: ExperimentInput, errors: string[]): void {
  for (const acknowledgement of acknowledgements) {
    if (acknowledgement.policy !== 'receive-time-experiment') continue
    const interval = intervalForDelivery(input, acknowledgement.delivery_id)
    if (!interval || !canonicalDecimal(acknowledgement.server_step)
        || !canonicalDecimal(acknowledgement.applied_from_us) || !canonicalDecimal(acknowledgement.applied_to_us)
        || !canonicalDecimal(acknowledgement.applied_duration_us)
        || acknowledgement.decided_at_us !== acknowledgement.received_at_us
        || acknowledgement.applied_duration_us !== '0'
        || acknowledgement.applied_from_us !== acknowledgement.applied_to_us
        || (acknowledgement.effect !== 'applied' && acknowledgement.applied_duration_us !== '0')) {
      errors.push('receive-time-ack-arithmetic')
    }
  }
}

function validateReceiveTimeCoverage(
  acknowledgements: readonly Acknowledgement[],
  budgets: readonly ScenarioBudget[],
  connections: RunEvidence['server']['server_connections'],
  errors: string[],
): void {
  for (const scenarioID of ['constant-rtt', 'faulted'] as const) {
    const budget = budgets.find(({ scenario_id: scenario }) => scenario === scenarioID)
    if (!budget || !canonicalDecimal(budget.started_at_us) || !canonicalDecimal(budget.ended_at_us)
        || !canonicalDecimal(budget.applied_input_us)) {
      errors.push(`receive-time-coverage:${scenarioID}`)
      continue
    }
    const coverageUS = deriveReceiveTimeCoverageUS(
      scenarioID, BigInt(budget.started_at_us), BigInt(budget.ended_at_us), acknowledgements, connections,
    )
    if (coverageUS !== BigInt(budget.applied_input_us)) errors.push(`receive-time-coverage:${scenarioID}`)
  }
}

export function deriveReceiveTimeCoverageUS(
  scenarioID: 'constant-rtt' | 'faulted',
  startedAtUS: bigint,
  endedAtUS: bigint,
  acknowledgements: readonly ReceiveCoverageAcknowledgement[],
  connections: readonly ReceiveCoverageConnection[],
): bigint {
  let coverageUS = 0n
  const controllerConnections = connections.filter(({ actor_id: actorID }) => actorID === 'hero-a')
  const seenEpochs = new Set<string>()
  for (const open of controllerConnections.filter(({ kind }) => kind === 'open')) {
    if (seenEpochs.has(open.connection_epoch) || !canonicalDecimal(open.at_us)) continue
    seenEpochs.add(open.connection_epoch)
    const openedAtUS = BigInt(open.at_us)
    const close = controllerConnections.find(({ kind, connection_epoch: epoch }) => kind === 'close' && epoch === open.connection_epoch)
    const closedAtUS = close && canonicalDecimal(close.at_us) ? BigInt(close.at_us) : endedAtUS
    const activeStartUS = openedAtUS > startedAtUS ? openedAtUS : startedAtUS
    const activeEndUS = closedAtUS < endedAtUS ? closedAtUS : endedAtUS
    if (activeEndUS <= activeStartUS) continue
    const firstReceiveUS = acknowledgements
      .filter((acknowledgement) => acknowledgement.policy === 'receive-time-experiment'
        && acknowledgement.scenario_id === scenarioID && acknowledgement.connection_epoch === open.connection_epoch
        && acknowledgement.effect === 'applied' && canonicalDecimal(acknowledgement.received_at_us))
      .map(({ received_at_us: received }) => BigInt(received))
      .filter((receivedAtUS) => receivedAtUS >= activeStartUS && receivedAtUS <= activeEndUS)
      .sort((left, right) => left < right ? -1 : left > right ? 1 : 0)[0]
    if (firstReceiveUS !== undefined && firstReceiveUS < activeEndUS) coverageUS += activeEndUS - firstReceiveUS
  }
  return coverageUS
}

function validateIntervalAcknowledgements(acknowledgements: readonly Acknowledgement[], input: ExperimentInput, errors: string[]): void {
  const intervalTotals = new Map<string, bigint>()
  const segmentIDs = new Set<string>()
  let observedPartial = false
  for (const acknowledgement of acknowledgements) {
    if (acknowledgement.policy !== 'interval-cursor-experiment') continue
    const interval = intervalForDelivery(input, acknowledgement.delivery_id)
    if (!interval || !canonicalDecimal(acknowledgement.applied_duration_us)
        || !Array.isArray(acknowledgement.processed_segments)) {
      errors.push('interval-ack-shape')
      continue
    }
    const duration = BigInt(acknowledgement.applied_duration_us)
    const partialTerminal = acknowledgement.effect === 'cancelled_on_disconnect' || acknowledgement.effect === 'window_expired'
    if (acknowledgement.effect !== 'applied' && !partialTerminal) {
      if (duration !== 0n || acknowledgement.processed_segments.length !== 0) errors.push('interval-ignored-duration')
      continue
    }
    if ((acknowledgement.effect === 'applied' && duration <= 0n)
        || duration < 0n || duration > BigInt(interval.duration_us)
        || (duration > 0n) !== (acknowledgement.processed_segments.length > 0)) errors.push('interval-applied-duration')
    const prior = intervalTotals.get(interval.id) ?? 0n
    let segmentSum = 0n
    let completed = prior === BigInt(interval.duration_us)
    for (const [index, segment] of acknowledgement.processed_segments.entries()) {
      const segmentDuration = canonicalDecimal(segment.applied_duration_us) ? BigInt(segment.applied_duration_us) : -1n
      if (completed) errors.push('interval-segment-after-completion')
      if (segment.input_epoch !== acknowledgement.input_epoch || segment.cursor !== interval.cursor
          || segment.interval_id !== interval.id || segment.segment_id !== `${interval.id}:${index}`
          || segmentIDs.has(segment.segment_id) || segmentDuration <= 0n
          || segmentDuration > BigInt(input.temporal_policy.interval_cursor.segment_quantum_us)) errors.push('interval-segment-identity')
      segmentIDs.add(segment.segment_id)
      segmentSum += segmentDuration > 0n ? segmentDuration : 0n
      const cumulative = prior + segmentSum
      const expectedComplete = cumulative === BigInt(interval.duration_us)
      if (segment.complete !== expectedComplete || cumulative > BigInt(interval.duration_us)) errors.push('interval-complete-flag')
      completed = segment.complete
      if (!segment.complete) observedPartial = true
    }
    if (segmentSum !== duration) errors.push('interval-segment-conservation')
    const total = prior + duration
    intervalTotals.set(interval.id, total)
    if (total > BigInt(interval.duration_us)) errors.push('interval-double-integration')
    if (acknowledgement.effect === 'applied' && total !== BigInt(interval.duration_us)) errors.push('interval-final-incomplete')
    if (partialTerminal && total >= BigInt(interval.duration_us)) errors.push('interval-partial-terminal')
  }
  if (!observedPartial) errors.push('interval-partial-cursor')
}

function validateBrowserChannels(evidence: RunEvidence, input: ExperimentInput, expected: L01Expected, errors: string[]): void {
  const controller = evidence.clients.find(({ actor_id: actorID }) => actorID === input.baseline.actor_id)
  if (!controller) return
  const idealCalibrationSamples = expected.baseline.samples.slice(1)
  const eventIDs = new Set<string>()
  if (controller.browser.inputs.length !== idealCalibrationSamples.length
      || controller.browser.inputs.some((item, index) => {
        const configuredDelivery = input.constant_rtt.delivery[index]
        const actualDelivery = controller.browser.deliveries.find(({ delivery_id: deliveryID }) => deliveryID === item.delivery_id)
        const scheduledInputMS = (actualDelivery?.queued_at_ms ?? 0) + Number(configuredDelivery?.logical_at_ms)
        const invalid = item.run_id !== evidence.server.run_id
          || !configuredDelivery || item.scenario_id !== 'constant-rtt' || item.profile_id !== input.constant_rtt.profile_id
          || item.reference_id !== configuredDelivery.id.replace(/^c-/, 'constant-')
          || item.delivery_id !== configuredDelivery.id || item.interval_id !== configuredDelivery.interval_id
          || item.input_epoch !== configuredDelivery.input_epoch || item.cursor !== input.baseline.intervals[index]?.cursor
          || item.logical_at_ms !== configuredDelivery.logical_at_ms || !item.input_event_id || eventIDs.has(item.input_event_id)
          || actualDelivery?.input_event_id !== item.input_event_id || actualDelivery.requested_at_ms !== item.input_at_ms
          || Math.abs(item.input_at_ms - scheduledInputMS) > Number(input.constant_rtt.input_event_tolerance_ms)
          || validateRafTiming(item).length > 0
        eventIDs.add(item.input_event_id)
        return invalid
      })) errors.push('input-raf-channel')
  validateInputReactions(controller.browser, input, expected, errors)
  for (const [index, nativeInput] of controller.browser.inputs.entries()) {
    const configured = input.constant_rtt.delivery[index]
    const delivery = controller.browser.deliveries.find(({ delivery_id: deliveryID }) => deliveryID === nativeInput.delivery_id)
    const scheduled = (delivery?.queued_at_ms ?? 0) + Number(configured?.logical_at_ms)
    if (!configured || !delivery || delivery.input_event_id !== nativeInput.input_event_id
        || delivery.requested_at_ms !== nativeInput.input_at_ms
        || Math.abs(nativeInput.input_at_ms - scheduled) > Number(input.constant_rtt.input_event_tolerance_ms)) {
      errors.push(`constant-rtt-native-causality:${nativeInput.delivery_id}`)
    }
  }

  const modes = new Set(evidence.clients.flatMap(({ browser }) => browser.renders.map(({ mode }) => mode)))
  for (const mode of ['prediction', 'interpolate', 'extrapolate', 'hold'] as const) {
    if (!modes.has(mode)) errors.push(`render-mode:${mode}`)
  }
  if (evidence.server.variant.input_policy === 'receive-time-experiment') {
    for (const mode of ['correction', 'recovery'] as const) if (!modes.has(mode)) errors.push(`render-mode:${mode}`)
  }
  if (evidence.clients.some(({ browser }) => browser.renders.some((render) => validateRenderTiming(render).length > 0))) {
    errors.push('render-frame-clock')
  }
  if (evidence.clients.some(({ browser }) => browser.renders.some((render, index, renders) => index > 0
    && frameClockExceedsUncertainty(renders[index - 1]!.raf_frame_timestamp_ms, render.raf_frame_timestamp_ms)))) {
    errors.push('render-frame-cadence')
  }
  if (evidence.clients.some(({ browser }) => browser.renders.some((render, index, renders) => index > 0
    && renders[index - 1]!.rendered_at_ms > render.raf_callback_started_ms))) {
    errors.push('render-callback-order')
  }
  validateTurnSeries(controller.browser, evidence.server.authoritative_samples.constant_rtt, evidence.server.variant.input_policy, input, expected, errors)
  const predictionCount = controller.metrics.histograms.find(({ name }) => name === 'prediction_error_cells')?.count ?? 0
  const rebaseCount = controller.metrics.histograms.find(({ name }) => name === 'prediction_rebase_cells')?.count ?? 0
  const expectedTurnCount = evidence.server.authoritative_samples.constant_rtt.samples
    .filter(({ delivery_id: deliveryID, reference_id: referenceID }) => deliveryID && referenceID !== 'constant-final').length
  if (predictionCount < expectedTurnCount || rebaseCount < expectedTurnCount) errors.push('constant-rtt-w09-series')
}

function validateInputReactions(browser: BrowserEvidence, input: ExperimentInput, expected: L01Expected, errors: string[]): void {
  const ownRenders = browser.renders.filter(({ kind }) => kind === 'own')
  const updateIDs = ownRenders.map(({ update_id: updateID }) => updateID)
  if (new Set(updateIDs).size !== updateIDs.length) errors.push('input-reaction-provenance')
  const expectedActions = localInputActions(input)

  for (const [index, observation] of browser.inputs.entries()) {
    const reaction = observation.reaction
    const currentIndex = ownRenders.findIndex(({ update_id: updateID }) => updateID === reaction.render_update_id)
    const current = currentIndex >= 0 ? ownRenders[currentIndex] : undefined
    const previous = currentIndex > 0 ? ownRenders[currentIndex - 1] : undefined
    const expectedBefore = expected.baseline.samples[index]
    const expectedAfter = expected.baseline.samples[index + 1]
    if (!current || current.mode !== 'prediction'
        || reaction.render_update_id !== `local-input-${observation.interval_id}`
        || current.raf_frame_timestamp_ms !== observation.raf_frame_timestamp_ms
        || current.animation_timeline_ms !== observation.animation_timeline_ms
        || current.raf_callback_started_ms !== observation.raf_callback_started_ms
        || current.rendered_at_ms !== observation.first_raf_handoff_ms
        || (index === 0 ? reaction.source.kind !== 'initial' || previous !== undefined
          : reaction.source.kind !== 'render' || reaction.source.update_id !== previous?.update_id)
        || (reaction.source.kind === 'render' && (!previous || !same(previous.to, reaction.before.position)))
        || !expectedBefore || !expectedAfter
        || reaction.from_at_us !== expectedBefore.at_us || reaction.target_at_us !== expectedAfter.at_us
        || !same(reaction.before.held, expectedBefore.held)
        || !same(reaction.actions, expectedActions[index])
        || !same(current.from, reaction.before.position) || !same(current.to, reaction.after.position)
        || !same(observation.rendered_position, reaction.after.position)) errors.push(`input-reaction-provenance:${observation.reference_id}`)

    if (index === 0 && (!same(reaction.before.position, expectedBefore?.position)
        || reaction.before.carry !== '0' || reaction.before.escape_cells.length !== 0)) {
      errors.push(`input-reaction-initial:${observation.reference_id}`)
    }
    const projected = projectInputReaction(reaction, input)
    if (projected.error || !projected.state || !same(projected.state, reaction.after)) {
      errors.push(`input-reaction-model:${observation.reference_id}`)
    }
  }
}

function localInputActions(input: ExperimentInput) {
  let cursor = 0n
  return input.baseline.intervals.map((interval, index) => {
    const atUS = index === 0 ? '0' : input.baseline.intervals.slice(0, index)
      .reduce((total, item) => total + BigInt(item.duration_us), 0n).toString()
    const prior = index === 0 ? undefined : input.baseline.intervals[index - 1]?.held.at(-1)
    const next = interval.held.at(-1)
    const actions = []
    if (prior && prior !== next) actions.push({ cursor: (++cursor).toString(), at_us: atUS, direction: prior, pressed: false })
    if (next && prior !== next) actions.push({ cursor: (++cursor).toString(), at_us: atUS, direction: next, pressed: true })
    return actions
  })
}

function validateTurnSeries(
  browser: BrowserEvidence,
  constantTrack: RunEvidence['server']['authoritative_samples']['constant_rtt'],
  inputPolicy: RunEvidence['server']['variant']['input_policy'],
  input: ExperimentInput,
  expected: L01Expected,
  errors: string[],
): void {
  const turns = browser.turn_comparisons
  const localCursorByWire: Record<string, string> = { '1': '1', '2': '3', '3': '5', '4': '7', '5': '8' }
  const expectedReferenceIDs = inputPolicy === 'receive-time-experiment'
    ? expected.constantRTT.turnReferenceIDs
    : constantTrack.samples.filter(({ delivery_id: deliveryID, reference_id: referenceID }) => deliveryID && referenceID !== 'constant-final')
      .map(({ reference_id: referenceID }) => referenceID)
  if (turns.length !== expectedReferenceIDs.length
      || !same(turns.map(({ reference_id: referenceID }) => referenceID), expectedReferenceIDs)) {
    errors.push('constant-rtt-turn-series')
    return
  }
  for (const turn of turns) {
    const expectedSample = expected.constantRTT.samples.find(({ reference_id: referenceID }) => referenceID === turn.reference_id)
    const actualSample = constantTrack.samples.find(({ reference_id: candidate }) => candidate === turn.reference_id)
    const delivery = browser.deliveries.find(({ delivery_id: deliveryID }) => deliveryID === turn.delivery_id)
    const ack = browser.messages.find(({ type, delivery_id: deliveryID }) => type === 'lab.ack' && deliveryID === turn.delivery_id)
    const nativeInput = browser.inputs.find(({ delivery_id: deliveryID }) => deliveryID === turn.delivery_id)
    const targetRTT = expected.constantRTT.targetRTTMS
    const expectedPredictionAtUS = inputPolicy === 'receive-time-experiment'
      ? actualSample?.at_us : appliedInputBoundaryUS(input, turn.cursor)?.toString()
    if (!expectedSample || !actualSample || !delivery || !ack || !nativeInput || turn.run_id !== nativeInput.run_id
        || turn.scenario_id !== 'constant-rtt' || turn.profile_id !== input.constant_rtt.profile_id
        || turn.delivery_id !== expectedSample.delivery_id
        || turn.input_event_id !== nativeInput.input_event_id || delivery.input_event_id !== nativeInput.input_event_id
        || turn.interval_id !== delivery.interval_id || turn.input_epoch !== input.constant_rtt.input_epoch
        || turn.cursor !== expectedSample.cursor || turn.local_prediction_cursor !== localCursorByWire[turn.cursor]
        || turn.input_logical_at_us !== expectedSample.at_us
        || turn.predicted_reference.at_us !== expectedPredictionAtUS
        || turn.authoritative_reference.at_us !== expectedPredictionAtUS
        || !same(turn.predicted_reference, turn.authoritative_reference) || !canonicalPoint(turn.raw_error)
        || !Number.isFinite(turn.correction_cells) || turn.correction_cells < 0
        || turn.requested_at_ms !== delivery.requested_at_ms || turn.sent_at_ms !== delivery.sent_at_ms
        || turn.requested_at_ms !== nativeInput.input_at_ms
        || validateRafTiming(nativeInput).length > 0
        || nativeInput.input_at_ms > turn.sent_at_ms
        || turn.ack_received_at_ms !== ack.received_at_ms || turn.ack_handled_at_ms !== ack.handled_at_ms
        || turn.rtt_ms !== ack.handled_at_ms - delivery.requested_at_ms
        || (inputPolicy === 'receive-time-experiment' && Math.abs(turn.rtt_ms - targetRTT) > expected.constantRTT.toleranceMS)) errors.push(`constant-rtt-turn:${turn.reference_id}`)
    validateTurnRebase(turn, actualSample, browser, inputPolicy, input, errors)
  }
}

function validateTurnRebase(
  turn: TurnComparisonObservation,
  actualSample: AuthoritativeSample | undefined,
  browser: BrowserEvidence,
  inputPolicy: RunEvidence['server']['variant']['input_policy'],
  input: ExperimentInput,
  errors: string[],
): void {
  const rebase = turn.rebase
  const intervalIndex = input.constant_rtt.delivery.findIndex(({ id }) => id === turn.delivery_id)
  const expectedTarget = intervalIndex < 0 ? undefined : inputPolicy === 'receive-time-experiment'
    ? input.baseline.intervals.slice(0, intervalIndex + 1)
      .reduce((total, interval) => total + BigInt(interval.duration_us), 0n).toString()
    : rebase.target_at_us
  const expectedReplayFromUS = inputPolicy === 'receive-time-experiment'
    ? actualSample?.at_us : appliedInputBoundaryUS(input, turn.cursor)?.toString()
  const render = browser.renders.find(({ kind, update_id: updateID }) => kind === 'own' && updateID === rebase.render_update_id)
  const replayReaction = {
    source: { kind: 'initial' as const },
    from_at_us: rebase.replay.from_us,
    target_at_us: rebase.replay.to_us,
    before: rebase.authoritative,
    actions: rebase.replay.inputs,
    after: rebase.after,
    render_update_id: rebase.render_update_id,
  }
  const projected = projectInputReaction(replayReaction, input)
  const beforeShape = projectInputReaction({
    source: { kind: 'initial' },
    from_at_us: rebase.target_at_us,
    target_at_us: rebase.target_at_us,
    before: rebase.before,
    actions: [],
    after: rebase.before,
    render_update_id: rebase.render_update_id,
  }, input)
  const cursorList = rebase.replay.inputs.map(({ cursor }) => cursor)
  if (!actualSample || !same(rebase.authoritative.position, actualSample.position)
      || !same(rebase.authoritative.held, actualSample.held)) {
    errors.push(`input-rebase-authority:${turn.reference_id}`)
  }
  if (!actualSample || expectedTarget === undefined || expectedReplayFromUS === undefined
      || rebase.target_at_us !== expectedTarget || rebase.replay.from_us !== expectedReplayFromUS
      || (inputPolicy === 'interval-cursor-experiment' && BigInt(rebase.target_at_us) < BigInt(actualSample.at_us))
      || rebase.replay.to_us !== rebase.target_at_us || !same(cursorList, rebase.replay.input_cursors)
      || !same(rebase.authoritative.position, actualSample.position)
      || !same(rebase.authoritative.held, actualSample.held)
      || rebase.authoritative.carry !== '0' || rebase.authoritative.escape_cells.length !== 0
      || !canonicalDecimal(rebase.authoritative_world_revision) || BigInt(rebase.authoritative_world_revision) <= 0n
      || beforeShape.error
      || projected.error || !projected.state || !same(projected.state, rebase.after)) {
    errors.push(`input-rebase-replay:${turn.reference_id}`)
  }
  const renderPointsValid = render ? canonicalPoint(render.from) && canonicalPoint(render.to) : false
  const moved = renderPointsValid && render ? !same(render.from, render.to) : false
  const correctionCells = render && renderPointsValid
    ? Math.hypot(Number(BigInt(render.to.x) - BigInt(render.from.x)), Number(BigInt(render.to.y) - BigInt(render.from.y)))
      / Number(input.map.coordinate_units_per_cell)
    : Number.NaN
  if (!render || !renderPointsValid || !same(render.to, rebase.after.position)
      || render.mode !== (moved ? 'correction' : 'reconcile')
      || Math.abs(turn.correction_cells - correctionCells) > Number.EPSILON) {
    errors.push(`input-rebase-render:${turn.reference_id}`)
  }
}

function appliedInputBoundaryUS(input: ExperimentInput, cursor: string): bigint | undefined {
  const index = input.baseline.intervals.findIndex(({ cursor: candidate }) => candidate === cursor)
  if (index < 0) return undefined
  return input.baseline.intervals.slice(0, index + 1)
    .reduce((total, interval) => total + BigInt(interval.duration_us), 0n)
}

function validateMetrics(evidence: RunEvidence, inputCount: number, ackCount: number, errors: string[]): void {
  const requiredPositive = [
    'prediction_error_cells', 'prediction_rebase_cells', 'frame_interval_ms',
    'input_to_render_ms', 'input_ack_ms', 'input_pending_ms', 'rtt_ms', 'snapshot_interval_ms',
    'interp_underrun_ms', 'extrapolation_ms', 'render_hold_ms',
  ]
  if (evidence.server.variant.input_policy === 'receive-time-experiment') {
    requiredPositive.push('render_correction_cells', 'extrapolation_recovery_cells')
  }
  for (const name of requiredPositive) {
    const items = evidence.clients.flatMap(({ metrics }) => metrics.histograms.filter((histogram) => histogram.name === name))
    if (items.reduce((total, item) => total + item.count, 0) <= 0 || items.some((item) => !Number.isFinite(item.sum) || !Number.isFinite(item.max))) errors.push(`metric:${name}`)
  }
  const controller = evidence.clients.find(({ actor_id: actorID }) => actorID === 'hero-a')
  const inputToRenderCount = controller?.metrics.histograms.find(({ name }) => name === 'input_to_render_ms')?.count
  const ackMetricCount = controller?.metrics.histograms.find(({ name }) => name === 'input_ack_ms')?.count
  const rttMetricCount = controller?.metrics.histograms.find(({ name }) => name === 'rtt_ms')?.count
  if (inputToRenderCount !== inputCount) errors.push('metric:input_to_render_count')
  if (ackMetricCount !== ackCount || rttMetricCount !== ackCount) errors.push('metric:ack-rtt-count')
  const underflows = evidence.clients.reduce((total, { metrics }) => total + counter(metrics, 'interpolation_underflow_total'), 0)
  const recoveries = evidence.clients.reduce((total, { metrics }) => total + counter(metrics, 'interpolation_recovery_total'), 0)
  if (underflows <= 0) errors.push('metric:underflow-counter')
  if (evidence.server.variant.input_policy === 'receive-time-experiment' && recoveries <= 0) errors.push('metric:recovery-counter')
}

function dataDeliveries(deliveries: readonly BrowserDeliveryObservation[]): BrowserDeliveryObservation[] {
  return deliveries.filter(({ dropped, kind }) => !dropped && kind !== 'disconnect' && kind !== 'reconnect')
}

function intervalForDelivery(input: ExperimentInput, deliveryID: string | undefined): WireInterval | undefined {
  const instruction = deliveryInstruction(input, deliveryID)
  if (!instruction?.instruction.interval_id) return undefined
  const source = instruction.scenarioID === 'constant-rtt' ? input.baseline.intervals : input.faulted.intervals
  return source.find(({ id }) => id === instruction.instruction.interval_id)
}

function deliveryInstruction(input: ExperimentInput, deliveryID: string | undefined): { scenarioID: 'constant-rtt' | 'faulted'; instruction: ExperimentInput['faulted']['delivery'][number] } | undefined {
  if (!deliveryID) return undefined
  const constant = input.constant_rtt.delivery.find(({ id }) => id === deliveryID)
  if (constant) return { scenarioID: 'constant-rtt', instruction: constant }
  const faulted = input.faulted.delivery.find(({ id }) => id === deliveryID)
  return faulted && { scenarioID: 'faulted', instruction: faulted }
}

function trackSemantics(track: RunEvidence['server']['authoritative_samples']['constant_rtt']) {
  return {
    scenario_id: track.scenario_id,
    samples: track.samples.map(({ scenario_id, reference_id, input_epoch, cursor, held, contacts, delivery_id }) => ({
      scenario_id, reference_id, input_epoch, cursor, held, contacts, delivery_id,
    })),
    contacts: track.contacts,
  }
}

function intervalCursorRepeatOutcome(run: RunEvidence) {
  const positions = (track: RunEvidence['server']['authoritative_samples']['constant_rtt']) => ({
    endpoint: track.endpoint,
    samples: track.samples.map(({ reference_id, position }) => ({ reference_id, position })),
  })
  return {
    applied_input_us: run.server.applied_input_us,
    scenario_applied_input_us: run.server.scenario_budgets.map(({ scenario_id, applied_input_us }) => ({ scenario_id, applied_input_us })),
    constant_rtt: positions(run.server.authoritative_samples.constant_rtt),
    faulted: positions(run.server.authoritative_samples.faulted),
  }
}

function logicalSampleShape(sample: AuthoritativeSample) {
  const { at_us: _atUS, connection_epoch: _connectionEpoch, ...logical } = sample
  return logical
}

function ackSemantics(acknowledgements: readonly Acknowledgement[]) {
  return acknowledgements.map((acknowledgement) => ({
    policy: acknowledgement.policy,
    scenario_id: acknowledgement.scenario_id,
    delivery_id: acknowledgement.delivery_id,
    interval_id: acknowledgement.interval_id,
    input_epoch: acknowledgement.input_epoch,
    effect: acknowledgement.effect,
    applied_duration_us: acknowledgement.applied_duration_us,
    processed_segments: acknowledgement.policy === 'interval-cursor-experiment' ? acknowledgement.processed_segments : undefined,
  })).sort((left, right) => left.delivery_id.localeCompare(right.delivery_id))
}

function correctionSum(run: RunEvidence): number {
  const values = run.clients.flatMap(({ metrics }) => metrics.histograms)
    .filter(({ name }) => name === 'render_correction_cells').map(({ sum }) => sum)
  return values.reduce((total, value) => total + value, 0)
}

function counter(metrics: RunEvidence['clients'][number]['metrics'], name: string): number {
  return metrics.counters.find((item) => item.name === name)?.value ?? 0
}

function inBounds(point: WirePoint, bounds: { minX: string; maxX: string; minY: string; maxY: string }): boolean {
  if (!canonicalPoint(point)) return false
  const x = BigInt(point.x)
  const y = BigInt(point.y)
  return x >= BigInt(bounds.minX) && x <= BigInt(bounds.maxX) && y >= BigInt(bounds.minY) && y <= BigInt(bounds.maxY)
}

function canonicalPoint(point: WirePoint): boolean { return canonicalDecimal(point.x) && canonicalDecimal(point.y) }
function positiveDecimal(value: string): boolean { return canonicalDecimal(value) && BigInt(value) > 0n }
function canonicalDecimal(value: string): boolean { return /^(0|-?[1-9][0-9]*)$/.test(value) }
function same(left: unknown, right: unknown): boolean { return JSON.stringify(left) === JSON.stringify(right) }
function unique(values: readonly string[]): string[] { return [...new Set(values)] }
function sortedUnique(values: readonly string[]): string[] { return [...new Set(values)].sort() }
function minBigInt(values: readonly bigint[]): bigint { return values.reduce((result, value) => value < result ? value : result) }
function maxBigInt(values: readonly bigint[]): bigint { return values.reduce((result, value) => value > result ? value : result) }
