import { describe, expect, it } from 'vitest'

import { l01Expected, l01Input } from '../../../../tests/fixtures/L01/movement-lab.trace'
import timingEvidence from '../../../../tests/fixtures/L01/raf-timing-evidence.json'
import renderClockEvidence from '../../../../tests/fixtures/L01/render-clock-evidence.json'
import { createMovementMetrics, type RenderObservation } from '../../../src/telemetry/movement/movementMetrics'
import {
  RAF_FRAME_REPRESENTATION_UNCERTAINTY_MS,
  deriveReceiveTimeCoverageUS,
  validateABComparison,
  validateRafTiming,
  validateRenderTiming,
  validateRunEvidence,
} from './evidence'
import { renderCorrectionEvidence } from './render-observation'
import type {
  Acknowledgement,
  AuthoritativeSample,
  BrowserDeliveryObservation,
  BrowserMessageObservation,
  ClientEvidence,
  ExperimentVariant,
  IntervalCursorAcknowledgement,
  MovementMetricsSnapshot,
  RunEvidence,
  TurnComparisonObservation,
  WireMovementState,
} from './protocol'

function renderClocks(frameTimestampMS: number, callbackStartedMS: number, renderedAtMS: number) {
  return {
    raf_frame_timestamp_ms: frameTimestampMS, animation_timeline_ms: frameTimestampMS,
    raf_callback_started_ms: callbackStartedMS, rendered_at_ms: renderedAtMS,
  }
}

describe('L01 independent evidence validator controls', () => {
  it.each(['receive-time-experiment', 'interval-cursor-experiment'] as const)('accepts complete %s evidence', (policy) => {
    const value = nominal(policy, `${policy}-run-0`)
    expect(validateRunEvidence(value, l01Input, l01Expected, { runID: value.server.run_id, variantID: value.server.variant_id })).toEqual([])
  })

  it('T13 derives A coverage after the first valid receive in each connected epoch', () => {
    const value = mutableNominal('receive-time-experiment')
    expect(value.server.acknowledgements.every(({ applied_duration_us: duration }) => duration === '0')).toBe(true)
    expect(value.server.scenario_budgets).toEqual([
      { scenario_id: 'constant-rtt', started_at_us: '100000', ended_at_us: '1240000', server_elapsed_us: '1140000', applied_input_us: '1100000' },
      { scenario_id: 'faulted', started_at_us: '2000000', ended_at_us: '2500000', server_elapsed_us: '500000', applied_input_us: '390000' },
    ])
    expect(validate(value)).toEqual([])

    const retroactive = mutableNominal('receive-time-experiment')
    const constantBudget = retroactive.server.scenario_budgets.find(({ scenario_id: scenario }) => scenario === 'constant-rtt')!
    constantBudget.applied_input_us = constantBudget.server_elapsed_us
    retroactive.server.applied_input_us = '1530000'
    expect(validate(retroactive)).toContain('receive-time-coverage:constant-rtt')

    const inflated = mutableNominal('receive-time-experiment')
    inflated.server.scenario_budgets.find(({ scenario_id: scenario }) => scenario === 'faulted')!.applied_input_us = '390001'
    inflated.server.applied_input_us = '1490001'
    expect(validate(inflated)).toContain('receive-time-coverage:faulted')

    const reconnectOnly = mutableNominal('receive-time-experiment')
    reconnectOnly.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === 'd-stop-e2')!.effect = 'stale_epoch_ignored'
    expect(validate(reconnectOnly)).toContain('receive-time-coverage:faulted')
  })

  it('T13 reproduces native A coverage without initial, disconnected, or reconnect-only credit', () => {
    const connections = [
      { actor_id: 'hero-a', connection_epoch: 'server-e1', kind: 'open' as const, at_us: '900000' },
      { actor_id: 'hero-a', connection_epoch: 'server-e1', kind: 'close' as const, at_us: '2313307' },
      { actor_id: 'hero-a', connection_epoch: 'server-e2', kind: 'open' as const, at_us: '2366531' },
    ]
    const acknowledgement = (scenario_id: 'constant-rtt' | 'faulted', connection_epoch: string, received_at_us: string) => ({
      policy: 'receive-time-experiment' as const,
      scenario_id,
      connection_epoch,
      effect: 'applied' as const,
      received_at_us,
    })
    expect(deriveReceiveTimeCoverageUS('constant-rtt', 921895n, 2111250n, [
      acknowledgement('constant-rtt', 'server-e1', '955360'),
    ], connections)).toBe(1155890n)
    expect(deriveReceiveTimeCoverageUS('faulted', 2111250n, 2611250n, [
      acknowledgement('faulted', 'server-e1', '2142867'),
      acknowledgement('faulted', 'server-e2', '2394136'),
    ], connections)).toBe(387554n)
    expect(deriveReceiveTimeCoverageUS('faulted', 2111250n, 2611250n, [
      acknowledgement('faulted', 'server-e1', '2142867'),
    ], connections)).toBe(170440n)
  })

  it('rejects an all-zero fabricated delivery receipt', () => {
    const value = mutableNominal('receive-time-experiment')
    for (const delivery of value.clients[0]!.browser.deliveries) {
      delivery.queued_at_ms = 0
      delivery.requested_at_ms = 0
      if (delivery.sent_at_ms !== undefined) delivery.sent_at_ms = 0
    }
    for (const event of value.clients[0]!.browser.connections) event.at_ms = 0
    const errors = validate(value)
    expect(errors).toContain('delivery-nonzero-clock')
    expect(errors).toContain('connection-clock')
  })

  it('rejects close/reconnect evidence that reuses one server epoch', () => {
    const value = mutableNominal('receive-time-experiment')
    for (const event of value.clients[0]!.browser.connections) event.server_epoch = 'server-e1'
    expect(validate(value)).toContain('connection-epochs')
  })

  it('rejects canned authoritative samples', () => {
    const value = mutableNominal('receive-time-experiment')
    value.server.authoritative_samples.baseline.samples = value.server.authoritative_samples.baseline.samples.map((sample) => ({ ...sample, position: { x: '0', y: '0' } }))
    expect(validate(value)).toContain('baseline-track')
  })

  it('R1 rejects receipt acknowledgements absent from actual browser arrivals', () => {
    const value = mutableNominal('interval-cursor-experiment')
    value.clients[0]!.browser.messages = value.clients[0]!.browser.messages.filter(({ type }) => type !== 'lab.ack')
    expect(validate(value)).toContain('ack-cardinality')
  })

  it('R1 rejects duplicate and wrong-epoch browser acknowledgements', () => {
    const duplicate = mutableNominal('interval-cursor-experiment')
    duplicate.clients[0]!.browser.messages.push(clone(duplicate.clients[0]!.browser.messages.find(({ type }) => type === 'lab.ack')!))
    expect(validate(duplicate)).toContain('ack-cardinality')

    const wrongEpoch = mutableNominal('interval-cursor-experiment')
    wrongEpoch.clients[0]!.browser.messages.find(({ type }) => type === 'lab.ack')!.connection_epoch = 'wrong-epoch'
    expect(validate(wrongEpoch)).toContain('ack-correlation:c-start-right')
  })

  it('T11 rejects server decisions that predict a future disconnect or lack monotonic provenance', () => {
    const futureKnowledge = mutableNominal('interval-cursor-experiment')
    const cancelled = futureKnowledge.server.acknowledgements.find(({ effect }) => effect === 'cancelled_on_disconnect')!
    cancelled.decided_at_us = (BigInt(cancelled.received_at_us) + 1n).toString()
    expect(validate(futureKnowledge)).toContain(`server-causal-disconnect:${cancelled.delivery_id}`)

    const earlyEmission = mutableNominal('interval-cursor-experiment')
    const cancelledAck = earlyEmission.server.acknowledgements.find(({ effect }) => effect === 'cancelled_on_disconnect')!
    const close = earlyEmission.clients[0]!.browser.connections.find(({ kind }) => kind === 'close')!
    const browserAck = earlyEmission.clients[0]!.browser.messages.find(({ type, delivery_id: deliveryID }) =>
      type === 'lab.ack' && deliveryID === cancelledAck.delivery_id)!
    browserAck.received_at_ms = close.at_ms - 1
    browserAck.handled_at_ms = close.at_ms - 1
    expect(validate(earlyEmission)).toContain(`browser-causal-disconnect:${cancelledAck.delivery_id}`)

    const simultaneousEmission = mutableNominal('interval-cursor-experiment')
    const simultaneousAck = simultaneousEmission.server.acknowledgements.find(({ effect }) => effect === 'cancelled_on_disconnect')!
    const simultaneousClose = simultaneousEmission.clients[0]!.browser.connections.find(({ kind }) => kind === 'close')!
    const simultaneousBrowserAck = simultaneousEmission.clients[0]!.browser.messages.find(({ type, delivery_id: deliveryID }) =>
      type === 'lab.ack' && deliveryID === simultaneousAck.delivery_id)!
    simultaneousBrowserAck.received_at_ms = simultaneousClose.at_ms
    simultaneousBrowserAck.handled_at_ms = simultaneousClose.at_ms
    expect(validate(simultaneousEmission)).toContain(`browser-causal-disconnect:${simultaneousAck.delivery_id}`)

    const missingHistory = mutableNominal('receive-time-experiment')
    missingHistory.server.server_connections = []
    expect(validate(missingHistory)).toContain('server-connection-history')

    const missingClock = mutableNominal('receive-time-experiment')
    const receiptAck = missingClock.server.acknowledgements[0]!
    receiptAck.received_at_us = ''
    expect(validate(missingClock)).toContain(`server-ack-clock:${receiptAck.delivery_id}`)
    expect(validate(missingClock)).toContain(`ack-correlation:${receiptAck.delivery_id}`)

    const missingLivePath = mutableNominal('receive-time-experiment')
    const snapshot = missingLivePath.clients[0]!.browser.messages.find(({ logical_reference: reference }) =>
      reference?.reference_id === 'constant-reverse-left')!.snapshot!
    snapshot.opponent.path = []
    expect(validate(missingLivePath)).toContain('live-snapshot-path:constant-reverse-left')

    const arbitraryStart = mutableNominal('receive-time-experiment')
    const arbitrary = arbitraryStart.clients[0]!.browser.messages.find(({ logical_reference: reference }) =>
      reference?.reference_id === 'constant-reverse-left')!.snapshot!
    const arbitrarySegment = arbitrary.opponent.path[0]!
    arbitrary.opponent.path = [{
      from_us: arbitrarySegment.from_us,
      to_us: arbitrarySegment.to_us,
      from: clone(arbitrary.opponent.position),
      to: clone(arbitrary.opponent.position),
    }]
    expect(validate(arbitraryStart)).toContain('live-snapshot-path:constant-reverse-left')

    const arbitraryEnd = mutableNominal('receive-time-experiment')
    const arbitraryTerminal = arbitraryEnd.clients[0]!.browser.messages.find(({ logical_reference: reference }) =>
      reference?.reference_id === 'constant-reverse-left')!.snapshot!
    arbitraryTerminal.opponent.path.at(-1)!.to = { x: '19999', y: '0' }
    expect(validate(arbitraryEnd)).toContain('live-snapshot-path:constant-reverse-left')

    const teleport = mutableNominal('receive-time-experiment')
    const discontinuous = teleport.clients[0]!.browser.messages.find(({ logical_reference: reference }) =>
      reference?.reference_id === 'constant-reverse-left')!.snapshot!
    const segment = discontinuous.opponent.path[0]!
    const middle = ((BigInt(segment.from_us) + BigInt(segment.to_us)) / 2n).toString()
    discontinuous.opponent.path = [
      { from_us: segment.from_us, to_us: middle, from: clone(segment.from), to: { x: '10000', y: '0' } },
      { from_us: middle, to_us: segment.to_us, from: { x: '12000', y: '0' }, to: clone(segment.to) },
    ]
    expect(validate(teleport)).toContain('live-snapshot-path:constant-reverse-left')
  })

  it('R2 rejects unaccounted B totals, missing processed IDs, and oversized applied durations', () => {
    const value = mutableNominal('interval-cursor-experiment')
    value.server.applied_input_us = '0'
    value.server.processed_delivery_ids = []
    const applied = value.server.acknowledgements.find(({ scenario_id: scenario }) => scenario === 'constant-rtt') as Mutable<IntervalCursorAcknowledgement>
    applied.applied_duration_us = '9999999'
    expect(validate(value)).toEqual(expect.arrayContaining(['server-budget-conservation', 'processed-delivery-set', 'interval-applied-duration']))
  })

  it('R2 rejects segment identity, duration, and double-integration mutants', () => {
    const identity = mutableNominal('interval-cursor-experiment')
    const first = firstAppliedB(identity)
    first.processed_segments[0]!.segment_id = 'wrong:0'
    expect(validate(identity)).toContain('interval-segment-identity')

    const duration = mutableNominal('interval-cursor-experiment')
    firstAppliedB(duration).processed_segments[0]!.applied_duration_us = '9999999'
    expect(validate(duration)).toEqual(expect.arrayContaining(['interval-segment-identity', 'interval-segment-conservation']))

    const partial = mutableNominal('interval-cursor-experiment')
    for (const acknowledgement of partial.server.acknowledgements) {
      if (acknowledgement.policy !== 'interval-cursor-experiment') continue
      for (const segment of acknowledgement.processed_segments) segment.complete = true
    }
    expect(validate(partial)).toContain('interval-partial-cursor')

    const doubled = mutableNominal('interval-cursor-experiment')
    const left = doubled.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === 'd-left-batch') as Mutable<IntervalCursorAcknowledgement>
    const replay = doubled.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === 'd-left-replay') as Mutable<IntervalCursorAcknowledgement>
    for (const acknowledgement of [left, replay]) {
      acknowledgement.effect = 'applied'
      acknowledgement.applied_duration_us = '200000'
      acknowledgement.processed_segments = segments({ id: 'f-reverse-left', cursor: '2', duration_us: '200000' }, '200000', 'fault-e1')
    }
    expect(validate(doubled)).toContain('interval-double-integration')

    const missingSegments = mutableNominal('interval-cursor-experiment')
    const ignored = missingSegments.server.acknowledgements.find(({ effect }) => effect === 'stale_epoch_ignored') as Mutable<IntervalCursorAcknowledgement>
    delete (ignored as Partial<Mutable<IntervalCursorAcknowledgement>>).processed_segments
    expect(validate(missingSegments)).toContain('interval-ack-shape')
  })

  it('T5-R2 rejects early-complete and late-incomplete B segments', () => {
    const early = mutableNominal('interval-cursor-experiment')
    const earlyAck = early.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === 'd-stop-e2') as Mutable<IntervalCursorAcknowledgement>
    earlyAck.processed_segments[0]!.complete = true
    expect(validate(early)).toEqual(expect.arrayContaining(['interval-complete-flag', 'interval-segment-after-completion']))

    const late = mutableNominal('interval-cursor-experiment')
    const lateAck = late.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === 'd-stop-e2') as Mutable<IntervalCursorAcknowledgement>
    lateAck.processed_segments.at(-1)!.complete = false
    expect(validate(late)).toContain('interval-complete-flag')
  })

  it('R3 rejects empty run provenance and an empty faulted sample sequence', () => {
    const value = mutableNominal('receive-time-experiment')
    value.server.run_id = ''
    value.server.authoritative_samples.faulted.samples = []
    expect(validateRunEvidence(value, l01Input, l01Expected, { runID: 'required-run', variantID: value.server.variant_id })).toEqual(expect.arrayContaining(['run-provenance', 'faulted-track']))

    const wrongMessage = mutableNominal('receive-time-experiment')
    wrongMessage.clients[0]!.browser.messages.find(({ type }) => type === 'lab.snapshot')!.run_id = 'another-run'
    expect(validate(wrongMessage)).toContain('message-provenance')
  })

  it('R3 rejects one run ID reused by all four A/B executions', () => {
    const runs = [
      nominal('receive-time-experiment', 'reused'), nominal('receive-time-experiment', 'reused'),
      nominal('interval-cursor-experiment', 'reused'), nominal('interval-cursor-experiment', 'reused'),
    ]
    expect(validateABComparison(runs, l01Input).errors).toContain('ab-run-identity')
  })

  it('R4 rejects incomplete and non-comparable constant-RTT turn series', () => {
    const incomplete = mutableNominal('receive-time-experiment')
    incomplete.clients[0]!.browser.turn_comparisons.pop()
    expect(validate(incomplete)).toContain('constant-rtt-turn-series')

    const mismatch = mutableNominal('receive-time-experiment')
    mismatch.clients[0]!.browser.turn_comparisons[0]!.authoritative_reference.at_us = '1'
    expect(validate(mismatch)).toContain('constant-rtt-turn:constant-start-right')

    const wrongDelay = mutableNominal('receive-time-experiment')
    wrongDelay.clients[0]!.browser.deliveries.find(({ delivery_id: deliveryID }) => deliveryID === 'c-start-right')!.sent_at_ms! += 50
    expect(validate(wrongDelay)).toContain('constant-rtt-outbound:c-start-right')
  })

  it('T5-R1 rejects a native W02 history unrelated to the transport request', () => {
    const value = mutableNominal('receive-time-experiment')
    const inputEvent = value.clients[0]!.browser.inputs.find(({ delivery_id: deliveryID }) => deliveryID === 'c-reverse-left')!
    inputEvent.input_at_ms -= 600
    inputEvent.handler_started_ms -= 600
    inputEvent.raf_frame_timestamp_ms -= 600
    inputEvent.animation_timeline_ms -= 600
    inputEvent.raf_callback_started_ms -= 600
    inputEvent.first_raf_handoff_ms -= 600
    expect(validate(value)).toEqual(expect.arrayContaining(['input-raf-channel', 'constant-rtt-native-causality:c-reverse-left']))

    const wrongID = mutableNominal('receive-time-experiment')
    wrongID.clients[0]!.browser.inputs[0]!.input_event_id = 'unrelated-native-event'
    expect(validate(wrongID)).toContain('constant-rtt-native-causality:c-start-right')
  })

  it('T7 keeps the earlier frame timestamp separate from actual rAF handoff', () => {
    // CI measured a +415µs frame label relative to callback entry. Use that offset in a synthetic clock pair.
    const valid = {
      input_at_ms: 99,
      handler_started_ms: 99.5,
      raf_frame_timestamp_ms: 100.415,
      animation_timeline_ms: 100.415,
      raf_callback_started_ms: 100,
      first_raf_handoff_ms: 100.1,
    }
    expect(Math.round((valid.raf_frame_timestamp_ms - valid.raf_callback_started_ms) * 1000)).toBe(415)
    const before = structuredClone(valid)
    expect(validateRafTiming(valid)).toEqual([])
    expect(valid).toEqual(before)
    expect(validateRafTiming({ ...valid, input_at_ms: 99.501 })).toContain('raf-handler-before-input')
    expect(validateRafTiming({ ...valid, handler_started_ms: 100.001 })).toContain('raf-callback-before-handler')
    expect(validateRafTiming({ ...valid, first_raf_handoff_ms: 99.999 })).toContain('raf-render-before-callback')
  })

  it('T10 preserves archived clocks and rejects missing timeline and callback evidence', () => {
    const captured = timingEvidence.captured_ms
    const archivedInput = {
      input_at_ms: captured.input_event,
      handler_started_ms: captured.handler_started,
      raf_frame_timestamp_ms: captured.raf_frame_timestamp,
      first_raf_handoff_ms: captured.raf_callback_handoff,
    }
    expect(validateRafTiming(archivedInput as Parameters<typeof validateRafTiming>[0])).toContain('render-clock-nonfinite')
    const archivedRender = renderClockEvidence.captured
    const before = structuredClone(archivedRender)
    expect(RAF_FRAME_REPRESENTATION_UNCERTAINTY_MS).toBe(renderClockEvidence.representation_uncertainty_ms)
    expect(validateRenderTiming(archivedRender as Parameters<typeof validateRenderTiming>[0])).toEqual(['render-clock-nonfinite'])
    expect(archivedRender).toEqual(before)
  })

  it('T10 rejects meaningful cross-clock and raw-cadence false measurements', () => {
    const nominal = renderClocks(815.2, 815.3, 815.4)
    expect(validateRenderTiming({ ...nominal, animation_timeline_ms: Number.NaN })).toEqual(['render-clock-nonfinite'])
    expect(validateRenderTiming({ ...nominal, raf_frame_timestamp_ms: nominal.animation_timeline_ms + 1 })).toEqual(['raf-timeline-mismatch'])

    const futureFrame = mutableNominal('receive-time-experiment')
    const future = futureFrame.clients[0]!.browser.renders[1]!
    future.raf_frame_timestamp_ms = future.animation_timeline_ms + 1
    expect(validate(futureFrame)).toContain('render-frame-clock')

    const backwards = mutableNominal('receive-time-experiment')
    const renders = backwards.clients[0]!.browser.renders
    renders[1]!.raf_frame_timestamp_ms = renders[0]!.raf_frame_timestamp_ms - 1
    renders[1]!.animation_timeline_ms = renders[1]!.raf_frame_timestamp_ms
    expect(validate(backwards)).toContain(renderClockEvidence.backwards_cadence.expected_error)
    expect(validate(backwards)).not.toContain('render-frame-clock')

    const overlapping = mutableNominal('receive-time-experiment')
    const sequence = overlapping.clients[0]!.browser.renders
    sequence[1]!.raf_callback_started_ms = sequence[0]!.rendered_at_ms - 0.001
    expect(validate(overlapping)).toContain('render-callback-order')
  })

  it('retains the captured 100us clock boundary without accepting a 101us reversal', () => {
    const raw = { ...renderClocks(390, 390.1, 390.2), animation_timeline_ms: 389.8999996185303 }
    const before = structuredClone(raw)
    expect(validateRenderTiming(raw)).toEqual([])
    expect(raw).toEqual(before)
    expect(validateRenderTiming({ ...raw, animation_timeline_ms: 389.899 })).toEqual(['raf-timeline-mismatch'])
    expect(validateRenderTiming({ ...raw, animation_timeline_ms: 390.101 })).toEqual(['raf-timeline-mismatch'])
  })

  it('links each native input and its actual handoff to the matching captured frame', () => {
    const missing = mutableNominal('receive-time-experiment')
    const missingBrowser = missing.clients[0]!.browser
    missingBrowser.renders = missingBrowser.renders.filter(({ update_id }) => update_id !== missingBrowser.inputs[0]!.reaction.render_update_id)
    expect(validate(missing)).toContain('input-reaction-provenance:constant-start-right')

    const foreign = mutableNominal('receive-time-experiment')
    const foreignInputs = foreign.clients[0]!.browser.inputs
    foreignInputs[0]!.reaction.render_update_id = foreignInputs[1]!.reaction.render_update_id
    expect(validate(foreign)).toContain('input-reaction-provenance:constant-start-right')

    const detachedHandoff = mutableNominal('receive-time-experiment')
    const detachedInput = detachedHandoff.clients[0]!.browser.inputs[0]!
    detachedInput.first_raf_handoff_ms += 1
    expect(validateRafTiming(detachedInput)).toEqual([])
    expect(validate(detachedHandoff)).toContain('input-reaction-provenance:constant-start-right')
  })

  it('T8 emits valid W09 polarity for zero and actual visible corrections', () => {
    const same = { x: 8_000n, y: 0n }
    const zero = renderCorrectionEvidence({ mode: 'snap', from: same, to: { ...same } }, 'own')
    expect(zero).toEqual({ authoritativeCorrectionApplied: false, renderCorrection: undefined })
    const zeroCollector = movementCollector()
    expect(() => zeroCollector.observe(renderUpdate(same, same, zero))).not.toThrow()
    expect(zeroCollector.snapshot().histograms.find(({ name }) => name === 'render_correction_cells')).toBeUndefined()

    const from = { x: 0n, y: 0n }
    const to = { x: 8_000n, y: 0n }
    const actual = renderCorrectionEvidence({ mode: 'snap', from, to }, 'own')
    expect(actual).toEqual({
      authoritativeCorrectionApplied: true,
      renderCorrection: { mode: 'snap', ownership: 'own', from, to },
    })
    const actualCollector = movementCollector()
    expect(() => actualCollector.observe(renderUpdate(from, to, actual))).not.toThrow()
    expect(actualCollector.snapshot().histograms.find(({ name }) => name === 'render_correction_cells')).toMatchObject({ count: 1, sum: 0.2, max: 0.2 })
  })

  it('T9 accepts a fully witnessed W05 rebase followed by an independently replayed native input', () => {
    const value = mutableNominal('receive-time-experiment')
    const turn = value.clients[0]!.browser.turn_comparisons.find(({ reference_id: referenceID }) => referenceID === 'constant-reverse-left')!
    const nextInput = value.clients[0]!.browser.inputs.find(({ reference_id: referenceID }) => referenceID === 'constant-turn-down')!
    expect(turn.rebase).toMatchObject({
      target_at_us: '400000',
      authoritative: { position: { x: '20000', y: '0' }, carry: '0', held: ['left'], escape_cells: [] },
      after: { position: { x: '4000', y: '0' }, carry: '0', held: ['left'], escape_cells: [] },
      replay: { from_us: '240000', to_us: '400000', input_cursors: [], inputs: [] },
    })
    expect(nextInput.reaction).toMatchObject({
      source: { kind: 'render', update_id: turn.rebase.render_update_id },
      from_at_us: '400000',
      target_at_us: '650000',
      before: turn.rebase.after,
      actions: [
        { cursor: '4', at_us: '400000', direction: 'left', pressed: false },
        { cursor: '5', at_us: '400000', direction: 'down', pressed: true },
      ],
      after: { position: { x: '0', y: '21000' }, carry: '0', held: ['down'], escape_cells: [] },
    })
    expect(nextInput.rendered_position).not.toEqual(l01Expected.baseline.samples[3]!.position)
    expect(validate(value)).toEqual([])
  })

  it('T9 rejects an internally rewired next input that ignores the witnessed rebase', () => {
    const value = mutableNominal('receive-time-experiment')
    const controller = value.clients[0]!
    const turn = controller.browser.turn_comparisons.find(({ reference_id: referenceID }) => referenceID === 'constant-reverse-left')!
    const rebaseRender = controller.browser.renders.find(({ update_id: updateID }) => updateID === turn.rebase.render_update_id)!
    const nextInput = controller.browser.inputs.find(({ reference_id: referenceID }) => referenceID === 'constant-turn-down')!
    const nextRender = controller.browser.renders.find(({ update_id: updateID }) => updateID === nextInput.reaction.render_update_id)!
    turn.rebase.after = clone(turn.rebase.before)
    turn.correction_cells = 0
    rebaseRender.mode = 'reconcile'
    rebaseRender.to = clone(rebaseRender.from)
    nextInput.reaction.before = clone(turn.rebase.before)
    nextInput.reaction.after = wireState('40000', '21000', ['down'])
    nextInput.rendered_position = clone(nextInput.reaction.after.position)
    nextRender.from = clone(nextInput.reaction.before.position)
    nextRender.to = clone(nextInput.reaction.after.position)
    expect(validate(value)).toContain('input-rebase-replay:constant-reverse-left')
  })

  it('T9 rejects a wrong direction and a fabricated render even when their envelopes retain provenance', () => {
    const wrongDirection = mutableNominal('receive-time-experiment')
    const wrongInput = wrongDirection.clients[0]!.browser.inputs.find(({ reference_id: referenceID }) => referenceID === 'constant-turn-down')!
    wrongInput.reaction.actions[1]!.direction = 'up'
    expect(validate(wrongDirection)).toEqual(expect.arrayContaining([
      'input-reaction-provenance:constant-turn-down',
      'input-reaction-model:constant-turn-down',
    ]))

    const fabricated = mutableNominal('receive-time-experiment')
    const fakeInput = fabricated.clients[0]!.browser.inputs.find(({ reference_id: referenceID }) => referenceID === 'constant-turn-down')!
    const fakeRender = fabricated.clients[0]!.browser.renders.find(({ update_id: updateID }) => updateID === fakeInput.reaction.render_update_id)!
    fakeInput.reaction.after.position = { x: '40000', y: '9999' }
    fakeInput.rendered_position = clone(fakeInput.reaction.after.position)
    fakeRender.to = clone(fakeInput.reaction.after.position)
    expect(validate(fabricated)).toContain('input-reaction-model:constant-turn-down')
  })

  it('R4 retains complete per-turn series for four unique A/B runs without forcing a winner', () => {
    const runs = [
      nominal('receive-time-experiment', 'a-run-0'), nominal('receive-time-experiment', 'a-run-1'),
      nominal('interval-cursor-experiment', 'b-run-0'), nominal('interval-cursor-experiment', 'b-run-1'),
    ]
    const result = validateABComparison(runs, l01Input)
    expect(result.errors).toEqual([])
    expect(result.comparison.constantRTTRuns).toHaveLength(4)
    expect(result.comparison.constantRTTRuns.every(({ turns }) => turns.length === 5)).toBe(true)
    expect(result.comparison.constantRTTByTurn).toHaveLength(5)
    expect(result.comparison.constantRTTByTurn.every(({ receive_time: receive, interval_cursor: interval }) => receive.length === 2 && interval.length === 2)).toBe(true)
  })

  it('T14 accepts measured A jitter and rejects a changed logical delivery effect', () => {
    const jittered = [
      nominal('receive-time-experiment', 'a-jitter-0'), nominal('receive-time-experiment', 'a-jitter-1'),
      nominal('interval-cursor-experiment', 'b-stable-0'), nominal('interval-cursor-experiment', 'b-stable-1'),
    ]
    const secondA = jittered[1] as Mutable<RunEvidence>
    secondA.server.authoritative_samples.constant_rtt.endpoint.x = '4938'
    secondA.server.authoritative_samples.constant_rtt.samples.at(-1)!.position.x = '4938'
    secondA.server.authoritative_samples.faulted.endpoint.x = '1316'
    secondA.server.authoritative_samples.faulted.samples.at(-1)!.position.x = '1316'
    for (const sample of secondA.server.authoritative_samples.constant_rtt.samples) {
      if (sample.at_us !== '0') sample.at_us = (BigInt(sample.at_us) + 73n).toString()
    }
    secondA.server.scenario_budgets[0]!.started_at_us = '101000'
    secondA.server.scenario_budgets[0]!.ended_at_us = '1241000'
    secondA.server.scenario_budgets[0]!.applied_input_us = '1099595'
    secondA.server.scenario_budgets[1]!.applied_input_us = '389727'
    secondA.server.applied_input_us = '1489322'
    secondA.clients[0]!.metrics.histograms.find(({ name }) => name === 'render_correction_cells')!.sum = 1.9317
    expect(validateABComparison(jittered, l01Input).errors).toEqual([])

    const changed = jittered.map((run) => clone(run))
    changed[3]!.server.acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === 'd-left-replay')!.effect = 'duplicate_ignored'
    expect(validateABComparison(changed, l01Input).errors).toContain('ab-logical-replay:b-interval-cursor-40-20')
  })
})

function validate(value: RunEvidence): string[] {
  return validateRunEvidence(value, l01Input, l01Expected, { runID: value.server.run_id, variantID: value.server.variant_id })
}

function mutableNominal(policy: ExperimentVariant['input_policy']): Mutable<RunEvidence> {
  return clone(nominal(policy, `${policy}-mutant`))
}

function nominal(policy: ExperimentVariant['input_policy'], runID: string): RunEvidence {
  const variant = clone(l01Input.variants.find(({ input_policy: candidate }) => candidate === policy)!)
  const deliveries = deliveryObservations(runID)
  const acknowledgements = serverAcknowledgements(policy, deliveries)
  const receivedIDs = deliveries.filter(({ dropped, kind }) => !dropped && kind !== 'disconnect' && kind !== 'reconnect').map(({ delivery_id: deliveryID }) => deliveryID)
  const processedIDs = acknowledgements.filter(({ applied_duration_us: duration }) => BigInt(duration) > 0n).map(({ delivery_id: deliveryID }) => deliveryID)
  const constantTrack = {
    scenario_id: 'constant-rtt' as const,
    samples: l01Expected.constantRTT.samples.map((sample) => ({
      ...clone(sample),
      ...(sample.delivery_id ? { at_us: (BigInt(sample.at_us) + 40_000n).toString(), connection_epoch: 'server-e1' } : {}),
    })),
    contacts: clone(l01Expected.constantRTT.contacts),
    endpoint: clone(l01Expected.constantRTT.endpoint),
  }
  const faulted = faultedTrack(policy)
  const receiveTime = policy === 'receive-time-experiment'
  const messages = browserMessages(runID, variant.id, deliveries, acknowledgements, [...constantTrack.samples, ...faulted.samples])
  const controllerSequence = nominalControllerSequence(runID, deliveries, policy)
  const controller: ClientEvidence = {
    actor_id: 'hero-a',
    browser: {
      connections: [
        { kind: 'open', client_connection_id: 'hero-a-socket-1', server_epoch: 'server-e1', at_ms: 10 },
        { kind: 'close', client_connection_id: 'hero-a-socket-1', server_epoch: 'server-e1', at_ms: 2200 },
        { kind: 'open', client_connection_id: 'hero-a-socket-2', server_epoch: 'server-e2', at_ms: 2260 },
      ],
      deliveries,
      messages,
      inputs: controllerSequence.inputs,
      renders: controllerSequence.renders,
      turn_comparisons: turnComparisons(runID, deliveries, messages, controllerSequence.rebases, policy),
    },
    metrics: controllerMetrics(receivedIDs.length),
  }
  const observer: ClientEvidence = {
    actor_id: 'hero-b',
    browser: {
      connections: [{ kind: 'open', client_connection_id: 'hero-b-socket-1', server_epoch: 'observer-e1', at_ms: 12 }],
      deliveries: [],
      messages: [],
      inputs: [],
      renders: [
        { update_id: 'interpolate', kind: 'opponent', mode: 'interpolate', ...renderClocks(39, 39.5, 40), from: { x: '0', y: '0' }, to: { x: '1000', y: '0' } },
        { update_id: 'extrapolate', kind: 'opponent', mode: 'extrapolate', ...renderClocks(54, 54.5, 55), from: { x: '1000', y: '0' }, to: { x: '2000', y: '0' } },
        { update_id: 'hold', kind: 'opponent', mode: 'hold', ...renderClocks(69, 69.5, 70), from: { x: '2000', y: '0' }, to: { x: '2000', y: '0' } },
        { update_id: 'recovery', kind: 'opponent', mode: 'recovery', ...renderClocks(84, 84.5, 85), from: { x: '2000', y: '0' }, to: { x: '2500', y: '0' } },
      ],
      turn_comparisons: [],
    },
    metrics: observerMetrics(),
  }
  return {
    server: {
      run_id: runID,
      variant_id: variant.id,
      trace: clone(l01Input.identity),
      variant,
      connections: '3',
      snapshots: '12',
      server_elapsed_us: '1640000',
      applied_input_us: receiveTime ? '1490000' : '475000',
      finalized_at_us: '2500000',
      authoritative_samples: {
        baseline: { scenario_id: 'baseline', samples: clone(l01Expected.baseline.samples), contacts: clone(l01Expected.baseline.contacts), endpoint: clone(l01Expected.baseline.endpoint) },
        constant_rtt: constantTrack,
        faulted,
      },
      scenario_budgets: [
        { scenario_id: 'constant-rtt', started_at_us: '100000', ended_at_us: '1240000', server_elapsed_us: '1140000', applied_input_us: receiveTime ? '1100000' : '125000' },
        { scenario_id: 'faulted', started_at_us: '2000000', ended_at_us: '2500000', server_elapsed_us: '500000', applied_input_us: receiveTime ? '390000' : '350000' },
      ],
      acknowledgements,
      received_delivery_ids: receivedIDs,
      processed_delivery_ids: processedIDs,
      server_connections: [
        { actor_id: 'hero-a', connection_epoch: 'server-e1', kind: 'open', at_us: '10000' },
        { actor_id: 'hero-b', connection_epoch: 'observer-e1', kind: 'open', at_us: '12000' },
        { actor_id: 'hero-a', connection_epoch: 'server-e1', kind: 'close', at_us: '2200000' },
        { actor_id: 'hero-a', connection_epoch: 'server-e2', kind: 'open', at_us: '2260000' },
      ],
    },
    clients: [controller, observer],
  }
}

function nominalControllerSequence(
  runID: string,
  deliveries: readonly BrowserDeliveryObservation[],
  policy: ExperimentVariant['input_policy'],
) {
  const states = {
    initial: wireState('0', '0', []),
    local0: wireState('20000', '0', ['right']),
    rebase0: wireState('16000', '0', ['right']),
    // The hero stops at the free cell centre at the left map edge.
    local1: wireState('0', '0', ['left']),
    rebase1: wireState('4000', '0', ['left']),
    local2: wireState('0', '21000', ['down']),
    rebase2: wireState('0', '21000', ['down']),
    local3: wireState('1000', '40000', ['right']),
    rebase3: wireState('1000', '40000', ['right']),
    local4: wireState('1000', '40000', []),
    rebase4: wireState('5000', '40000', []),
  }
  const inputSteps = [
    { before: states.initial, after: states.local0, source: { kind: 'initial' as const }, actions: [wireAction('1', '0', 'right', true)] },
    { before: states.rebase0, after: states.local1, source: { kind: 'render' as const, update_id: 'rebase-0' }, actions: [wireAction('2', '200000', 'right', false), wireAction('3', '200000', 'left', true)] },
    { before: states.rebase1, after: states.local2, source: { kind: 'render' as const, update_id: 'rebase-1' }, actions: [wireAction('4', '400000', 'left', false), wireAction('5', '400000', 'down', true)] },
    { before: states.rebase2, after: states.local3, source: { kind: 'render' as const, update_id: 'rebase-2' }, actions: [wireAction('6', '650000', 'down', false), wireAction('7', '650000', 'right', true)] },
    { before: states.rebase3, after: states.local4, source: { kind: 'render' as const, update_id: 'rebase-3' }, actions: [wireAction('8', '850000', 'right', false)] },
  ]
  const rebaseSteps = [
    { before: states.local0, authoritative: wireState('0', '0', ['right']), after: states.rebase0 },
    { before: states.local1, authoritative: wireState('20000', '0', ['left']), after: states.rebase1 },
    { before: states.local2, authoritative: wireState('0', '0', ['down']), after: states.rebase2 },
    { before: states.local3, authoritative: wireState('0', '25000', ['right']), after: states.rebase3 },
    { before: states.local4, authoritative: wireState('5000', '40000', []), after: states.rebase4 },
  ]
  const inputs = inputSteps.map((step, index) => {
    const configured = l01Input.constant_rtt.delivery[index]!
    const interval = l01Input.baseline.intervals[index]!
    const delivery = deliveries.find(({ delivery_id: deliveryID }) => deliveryID === configured.id)!
    const fromAtUS = index === 0 ? '0' : l01Expected.baseline.samples[index]!.at_us
    const targetAtUS = l01Expected.baseline.samples[index + 1]!.at_us
    const updateID = `local-input-${interval.id}`
    const { rendered_at_ms: handoffMS, ...clocks } = renderClocks(delivery.requested_at_ms - 3, delivery.requested_at_ms + 9, delivery.requested_at_ms + 10)
    return {
      run_id: runID,
      input_event_id: delivery.input_event_id!,
      scenario_id: 'constant-rtt' as const,
      profile_id: l01Input.constant_rtt.profile_id,
      reference_id: configured.id.replace(/^c-/, 'constant-'),
      delivery_id: configured.id,
      interval_id: configured.interval_id!,
      input_epoch: configured.input_epoch,
      cursor: interval.cursor,
      logical_at_ms: configured.logical_at_ms!,
      input_at_ms: delivery.requested_at_ms,
      handler_started_ms: delivery.requested_at_ms + 1,
      ...clocks,
      first_raf_handoff_ms: handoffMS,
      rendered_position: clone(step.after.position),
      reaction: {
        source: step.source,
        from_at_us: fromAtUS,
        target_at_us: targetAtUS,
        before: clone(step.before),
        actions: clone(step.actions),
        after: clone(step.after),
        render_update_id: updateID,
      },
    }
  })
  const renders = inputSteps.flatMap((step, index) => {
    const interval = l01Input.baseline.intervals[index]!
    const delivery = deliveries.find(({ delivery_id: deliveryID }) => deliveryID === l01Input.constant_rtt.delivery[index]!.id)!
    const localTime = delivery.requested_at_ms + 10
    const rebaseTime = localTime + 20
    const rebase = rebaseSteps[index]!
    const rebaseMoved = !same(rebase.before.position, rebase.after.position)
    return [
      { update_id: `local-input-${interval.id}`, kind: 'own' as const, mode: 'prediction' as const, ...renderClocks(localTime - 13, localTime - 1, localTime), from: clone(step.before.position), to: clone(step.after.position) },
      { update_id: `rebase-${index}`, kind: 'own' as const, mode: rebaseMoved ? 'correction' as const : 'reconcile' as const, ...renderClocks(rebaseTime - 1, rebaseTime - 0.5, rebaseTime), from: clone(rebase.before.position), to: clone(rebase.after.position) },
    ]
  })
  const rebases: TurnComparisonObservation['rebase'][] = rebaseSteps.map((step, index) => {
    const sample = l01Expected.constantRTT.samples[index + 1]!
    const targetAtUS = l01Expected.baseline.samples[index + 1]!.at_us
    const intervalCursorTargetUS = ['360000', '560000', '860000', '1010000', '1100000'][index]!
    const replayTargetUS = policy === 'interval-cursor-experiment' ? intervalCursorTargetUS : targetAtUS
    return {
      target_at_us: replayTargetUS,
      before: clone(step.before),
      authoritative: clone(step.authoritative),
      authoritative_world_revision: String(index + 1),
      after: clone(step.after),
      replay: {
        from_us: policy === 'interval-cursor-experiment' ? targetAtUS : (BigInt(sample.at_us) + 40_000n).toString(),
        to_us: replayTargetUS,
        input_cursors: [],
        inputs: [],
      },
      render_update_id: `rebase-${index}`,
    }
  })
  return { inputs, renders, rebases }
}

function wireState(x: string, y: string, held: WireMovementState['held']): WireMovementState {
  return { position: { x, y }, carry: '0', held: [...held], escape_cells: [] }
}

function wireAction(cursor: string, atUS: string, direction: 'up' | 'down' | 'left' | 'right', pressed: boolean) {
  return { cursor, at_us: atUS, direction, pressed }
}

function deliveryObservations(runID = 'fixture-run'): BrowserDeliveryObservation[] {
  const constantStart = 100
  const constant = l01Input.constant_rtt.delivery.map((instruction) => ({
    scenario_id: 'constant-rtt' as const,
    delivery_id: instruction.id,
    kind: instruction.kind,
    interval_id: instruction.interval_id,
    input_epoch: instruction.input_epoch,
    scheduled_after_ms: Number(instruction.release_after_ms),
    queued_at_ms: constantStart,
    requested_at_ms: constantStart + Number(instruction.logical_at_ms),
    sent_at_ms: constantStart + Number(instruction.release_after_ms),
    input_event_id: `${runID}:native:${instruction.id}`,
    socket_epoch: 'server-e1',
    dropped: false,
  }))
  const faultStart = 2000
  const faulted = l01Input.faulted.delivery.map((instruction) => ({
    scenario_id: 'faulted' as const,
    delivery_id: instruction.id,
    kind: instruction.kind,
    interval_id: instruction.interval_id,
    input_epoch: instruction.input_epoch,
    scheduled_after_ms: Number(instruction.release_after_ms),
    queued_at_ms: faultStart,
    requested_at_ms: faultStart,
    sent_at_ms: instruction.kind === 'drop' ? undefined : faultStart + Number(instruction.release_after_ms),
    socket_epoch: Number(instruction.release_after_ms) < 250 ? 'server-e1' : 'server-e2',
    dropped: instruction.kind === 'drop',
  }))
  return [...constant, ...faulted]
}

function browserMessages(
  runID: string,
  variantID: string,
  deliveries: readonly BrowserDeliveryObservation[],
  acknowledgements: readonly Acknowledgement[],
  samples: readonly AuthoritativeSample[],
): BrowserMessageObservation[] {
  const observedMessages = deliveries.filter(({ dropped, kind }) => !dropped && kind !== 'disconnect' && kind !== 'reconnect').map((delivery) => {
    const serverAck = acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === delivery.delivery_id)!
    return {
      type: 'lab.delivery.observed' as const,
      run_id: runID,
      variant_id: variantID,
      trace: clone(l01Input.identity),
      actor_id: 'hero-a',
      scenario_id: delivery.scenario_id,
      connection_epoch: delivery.socket_epoch,
      delivery_id: delivery.delivery_id,
      input_epoch: delivery.input_epoch,
      cursor: intervalFor(delivery).cursor,
      server_received_at_us: serverAck.received_at_us,
      received_at_ms: delivery.sent_at_ms! + 0.5,
      handled_at_ms: delivery.sent_at_ms! + 0.5,
    }
  })
  const ackObservations = deliveries.filter(({ dropped, kind }) => !dropped && kind !== 'disconnect' && kind !== 'reconnect').map((delivery) => {
    const constant = delivery.scenario_id === 'constant-rtt'
    const serverAck = acknowledgements.find(({ delivery_id: deliveryID }) => deliveryID === delivery.delivery_id)!
    const receivedAtMS = serverAck.effect === 'cancelled_on_disconnect' ? 2201 : delivery.sent_at_ms! + 1
    return {
      type: 'lab.ack' as const,
      run_id: runID,
      variant_id: variantID,
      trace: clone(l01Input.identity),
      actor_id: 'hero-a',
      scenario_id: delivery.scenario_id,
      connection_epoch: delivery.socket_epoch,
      delivery_id: delivery.delivery_id,
      interval_id: delivery.interval_id,
      input_epoch: delivery.input_epoch,
      acknowledgement: {
        scenario_id: delivery.scenario_id,
        delivery_id: delivery.delivery_id,
        interval_id: delivery.interval_id!,
        input_epoch: delivery.input_epoch,
        connection_epoch: delivery.socket_epoch!,
        effect: serverAck.effect,
        final: true,
        received_at_us: serverAck.received_at_us,
        decided_at_us: serverAck.decided_at_us,
      },
      received_at_ms: receivedAtMS,
      handled_at_ms: constant ? delivery.requested_at_ms + 60 : receivedAtMS,
    }
  })
  const snapshots = samples.filter(({ delivery_id: deliveryID }) => deliveryID).map((sample) => {
    const delivery = deliveries.find(({ delivery_id: deliveryID }) => deliveryID === sample.delivery_id)!
    const receivedAtMS = delivery.sent_at_ms! + 50
    const scenarioSamples = samples.filter(({ scenario_id: scenario }) => scenario === sample.scenario_id)
    const sampleIndex = scenarioSamples.findIndex(({ reference_id: referenceID }) => referenceID === sample.reference_id)
    const previous = sampleIndex > 0 ? scenarioSamples[sampleIndex - 1] : undefined
    const moved = previous !== undefined && !same(previous.position, sample.position)
    return {
      type: 'lab.snapshot' as const,
      run_id: runID,
      variant_id: variantID,
      trace: clone(l01Input.identity),
      actor_id: 'hero-a',
      scenario_id: sample.scenario_id as 'constant-rtt' | 'faulted',
      connection_epoch: sample.connection_epoch,
      logical_reference: {
        profile_id: sample.scenario_id === 'constant-rtt' ? l01Input.constant_rtt.profile_id : l01Input.identity.network_trace_id,
        reference_id: sample.reference_id,
        delivery_id: sample.delivery_id!,
        interval_id: delivery.interval_id!,
        input_epoch: sample.input_epoch,
        cursor: sample.cursor,
        at_us: sample.at_us,
      },
      snapshot: {
        own: {
          actor_id: 'hero-a', input_epoch: sample.input_epoch, cursor: sample.cursor,
          at_us: sample.at_us, world_revision: sample.cursor,
          state: { position: clone(sample.position), carry: '0', held: [...sample.held], escape_cells: [] },
        },
        opponent: {
          sequence: sample.cursor,
          at_us: sample.at_us,
          position: clone(sample.position),
          path: moved ? [{
            from_us: previous!.at_us, to_us: sample.at_us, from: clone(previous!.position), to: clone(sample.position),
          }] : [],
        },
      },
      received_at_ms: receivedAtMS,
      handled_at_ms: sample.scenario_id === 'constant-rtt' ? receivedAtMS + 30 : receivedAtMS,
    }
  })
  return [...snapshots, ...observedMessages, ...ackObservations]
}

function turnComparisons(
  runID: string,
  deliveries: readonly BrowserDeliveryObservation[],
  messages: readonly BrowserMessageObservation[],
  rebases: readonly TurnComparisonObservation['rebase'][],
  policy: ExperimentVariant['input_policy'],
) {
  const localCursor: Record<string, string> = { '1': '1', '2': '3', '3': '5', '4': '7', '5': '8' }
  return l01Expected.constantRTT.turnReferenceIDs.map((referenceID, index) => {
    const sample = l01Expected.constantRTT.samples.find(({ reference_id: candidate }) => candidate === referenceID)!
    const delivery = deliveries.find(({ delivery_id: deliveryID }) => deliveryID === sample.delivery_id)!
    const ack = messages.find(({ type, delivery_id: deliveryID }) => type === 'lab.ack' && deliveryID === sample.delivery_id)!
    const rebase = rebases[index]!
    const correctionCells = Math.hypot(
      Number(BigInt(rebase.after.position.x) - BigInt(rebase.before.position.x)),
      Number(BigInt(rebase.after.position.y) - BigInt(rebase.before.position.y)),
    ) / Number(l01Input.map.coordinate_units_per_cell)
    return {
      run_id: runID,
      scenario_id: 'constant-rtt' as const,
      profile_id: l01Input.constant_rtt.profile_id,
      reference_id: referenceID,
      input_event_id: delivery.input_event_id!,
      delivery_id: sample.delivery_id!,
      interval_id: delivery.interval_id!,
      input_epoch: delivery.input_epoch,
      cursor: sample.cursor,
      local_prediction_cursor: localCursor[sample.cursor]!,
      input_logical_at_us: sample.at_us,
      predicted_reference: { at_us: policy === 'interval-cursor-experiment' ? l01Expected.baseline.samples[index + 1]!.at_us : (BigInt(sample.at_us) + 40_000n).toString(), cursor: sample.cursor },
      authoritative_reference: { at_us: policy === 'interval-cursor-experiment' ? l01Expected.baseline.samples[index + 1]!.at_us : (BigInt(sample.at_us) + 40_000n).toString(), cursor: sample.cursor },
      raw_error: { x: '0', y: '0' },
      correction_cells: correctionCells,
      requested_at_ms: delivery.requested_at_ms,
      sent_at_ms: delivery.sent_at_ms!,
      ack_received_at_ms: ack.received_at_ms,
      ack_handled_at_ms: ack.handled_at_ms,
      rtt_ms: ack.handled_at_ms - delivery.requested_at_ms,
      rebase: clone(rebase),
    }
  })
}

function serverAcknowledgements(policy: ExperimentVariant['input_policy'], deliveries: readonly BrowserDeliveryObservation[]): Acknowledgement[] {
  const scenarioClock: Record<'constant-rtt' | 'faulted', bigint> = { 'constant-rtt': 100_000n, faulted: 2_000_000n }
  return deliveries.filter(({ dropped, kind }) => !dropped && kind !== 'disconnect' && kind !== 'reconnect').map((delivery, index) => {
    const interval = intervalFor(delivery)
    let effect = policy === 'interval-cursor-experiment' ? intervalEffect(delivery.delivery_id) : receiveEffect(delivery.delivery_id)
    if (policy === 'receive-time-experiment') {
      const receivedAtUS = delivery.scenario_id === 'constant-rtt'
        ? 140_000n + BigInt(l01Input.constant_rtt.delivery.find(({ id }) => id === delivery.delivery_id)!.logical_at_ms!) * 1000n
        : BigInt(({ 'd-right-delay': 2_030_000, 'd-left-batch': 2_120_000, 'd-down-batch': 2_120_000,
            'd-down-jitter': 2_165_000, 'd-left-replay': 2_170_000, 'd-late-old-epoch': 2_270_000,
            'd-stop-e2': 2_280_000 } as Record<string, number>)[delivery.delivery_id]!)
      const scenarioStartUS = delivery.scenario_id === 'constant-rtt' ? 100_000n : 2_000_000n
      const relativeAtUS = receivedAtUS - scenarioStartUS
      return {
        policy,
        scenario_id: delivery.scenario_id,
        delivery_id: delivery.delivery_id,
        interval_id: interval.id,
        input_epoch: delivery.input_epoch,
        connection_epoch: delivery.socket_epoch!,
        effect,
        final: true,
        received_at_us: receivedAtUS.toString(),
        decided_at_us: receivedAtUS.toString(),
        server_step: String(index + 1),
        applied_from_us: relativeAtUS.toString(),
        applied_to_us: relativeAtUS.toString(),
        applied_duration_us: '0',
      }
    }
    let duration = effect === 'applied'
      ? delivery.scenario_id === 'constant-rtt' ? '25000' : faultAppliedDuration(delivery.delivery_id, policy)
      : '0'
    if (policy === 'interval-cursor-experiment' && delivery.scenario_id === 'constant-rtt') effect = 'window_expired'
    if (policy === 'interval-cursor-experiment' && delivery.delivery_id === 'd-right-delay') {
      effect = 'cancelled_on_disconnect'
      duration = '150000'
    }
    let receivedAtUS = delivery.scenario_id === 'constant-rtt'
      ? (140_000n + BigInt(l01Input.constant_rtt.delivery.find(({ id }) => id === delivery.delivery_id)!.logical_at_ms!) * 1000n).toString()
      : effect === 'applied'
        ? (scenarioClock[delivery.scenario_id] += BigInt(duration)).toString()
      : String(Math.round(delivery.sent_at_ms! * 1000))
    if (policy === 'interval-cursor-experiment' && delivery.delivery_id === 'd-stop-e2') receivedAtUS = '2350000'
    const decidedAtUS = effect === 'cancelled_on_disconnect' ? '2200000' : receivedAtUS
    return {
      policy,
      scenario_id: delivery.scenario_id,
      delivery_id: delivery.delivery_id,
      interval_id: interval.id,
      input_epoch: delivery.input_epoch,
      connection_epoch: delivery.socket_epoch!,
      effect,
      final: true,
      received_at_us: receivedAtUS,
      decided_at_us: decidedAtUS,
      applied_duration_us: duration,
      processed_segments: BigInt(duration) > 0n ? segments(interval, duration, delivery.input_epoch) : [],
    }
  })
}

function faultedTrack(policy: ExperimentVariant['input_policy']) {
  const samples = policy === 'interval-cursor-experiment'
    ? [faultSample('fault-right', '150000', '15000', '0', 'd-right-delay'), faultSample('fault-stop', '350000', '15000', '0', 'd-stop-e2')]
    : [
        faultSample('fault-right', '30000', '0', '0', 'd-right-delay'),
        faultSample('fault-left', '120000', '9000', '0', 'd-left-batch'),
        faultSample('fault-down', '120000', '9000', '0', 'd-down-batch'),
        faultSample('fault-jitter', '165000', '4500', '0', 'd-down-jitter'),
        faultSample('fault-stop', '280000', '4500', '0', 'd-stop-e2'),
      ]
  return { scenario_id: 'faulted' as const, samples, contacts: [], endpoint: clone(samples.at(-1)!.position) }
}

function faultSample(referenceID: string, atUS: string, x: string, y: string, deliveryID: string): AuthoritativeSample {
  const delivery = deliveryObservations().find(({ delivery_id: candidate }) => candidate === deliveryID)!
  const interval = intervalFor(delivery)
  return {
    scenario_id: 'faulted', reference_id: referenceID, at_us: atUS, position: { x, y }, input_epoch: delivery.input_epoch,
    cursor: interval.cursor, held: [...interval.held], contacts: [], delivery_id: deliveryID, connection_epoch: delivery.socket_epoch,
  }
}

function intervalFor(delivery: BrowserDeliveryObservation) {
  const source = delivery.scenario_id === 'constant-rtt' ? l01Input.baseline.intervals : l01Input.faulted.intervals
  return source.find(({ id }) => id === delivery.interval_id)!
}

function intervalEffect(deliveryID: string): Acknowledgement['effect'] {
  if (deliveryID === 'd-left-replay') return 'window_expired'
  if (deliveryID === 'd-late-old-epoch') return 'stale_epoch_ignored'
  if (['d-left-batch', 'd-down-batch'].includes(deliveryID)) return 'window_expired'
  if (deliveryID === 'd-down-jitter') return 'cancelled_on_disconnect'
  return 'applied'
}

function receiveEffect(deliveryID: string): Acknowledgement['effect'] {
  if (deliveryID === 'd-left-replay') return 'duplicate_ignored'
  if (deliveryID === 'd-late-old-epoch') return 'stale_epoch_ignored'
  return 'applied'
}

function faultAppliedDuration(deliveryID: string, policy: ExperimentVariant['input_policy']): string {
  if (deliveryID === 'd-right-delay' && policy === 'interval-cursor-experiment') return '150000'
  return ({ 'd-right-delay': '75000', 'd-left-batch': '0', 'd-down-batch': '50000', 'd-down-jitter': '25000', 'd-stop-e2': '200000' } as Record<string, string>)[deliveryID] ?? '0'
}

function segments(interval: { id: string; cursor: string; duration_us: string }, duration: string, inputEpoch: string) {
  const result = []
  let remaining = BigInt(duration)
  let index = 0
  while (remaining > 0n) {
    const applied = remaining > 25_000n ? 25_000n : remaining
    remaining -= applied
    result.push({
      input_epoch: inputEpoch, cursor: interval.cursor, interval_id: interval.id, segment_id: `${interval.id}:${index++}`,
      applied_duration_us: applied.toString(), complete: remaining === 0n && BigInt(duration) === BigInt(interval.duration_us),
    })
  }
  return result
}

function firstAppliedB(value: Mutable<RunEvidence>): Mutable<IntervalCursorAcknowledgement> {
  return value.server.acknowledgements.find((acknowledgement) => acknowledgement.policy === 'interval-cursor-experiment' && acknowledgement.effect === 'applied') as Mutable<IntervalCursorAcknowledgement>
}

function controllerMetrics(ackCount: number): MovementMetricsSnapshot {
  return snapshot([
    metric('prediction_error_cells', 5), metric('prediction_rebase_cells', 5), metric('render_correction_cells', 5),
    metric('frame_interval_ms', 12), metric('input_to_render_ms', 5), metric('input_ack_ms', ackCount),
    metric('input_pending_ms', ackCount), metric('rtt_ms', ackCount), metric('snapshot_interval_ms', 4),
  ], [counter('interpolation_underflow_total', 0), counter('interpolation_recovery_total', 0)])
}

function observerMetrics(): MovementMetricsSnapshot {
  return snapshot([
    metric('frame_interval_ms', 4), metric('interp_underrun_ms', 3), metric('extrapolation_ms', 3),
    metric('render_hold_ms', 3), metric('extrapolation_recovery_cells'),
  ], [counter('interpolation_underflow_total', 2), counter('interpolation_recovery_total', 1)])
}

function snapshot(histograms: MovementMetricsSnapshot['histograms'], counters: MovementMetricsSnapshot['counters']): MovementMetricsSnapshot {
  return { histograms, counters, classifications: [], incidents: [], renderCorrections: [] }
}

function metric(name: string, count = 1) { return { name, unit: name.endsWith('_cells') ? 'cells' : 'milliseconds', count, sum: count, max: 1 } }
function counter(name: string, value: number) { return { name, value } }

function movementCollector() {
  return createMovementMetrics({
    coordinateUnitsPerCell: 40_000n,
    visibleJumpThresholdCells: 0.05,
    frameBudgetMS: 16.7,
    detailPolicy: { maxDetailsPerWindow: 4, sampleEvery: 1 },
    maxRetainedSummaries: 4,
  })
}

function renderUpdate(
  from: { x: bigint; y: bigint },
  to: { x: bigint; y: bigint },
  correction: Pick<RenderObservation, 'authoritativeCorrectionApplied' | 'renderCorrection'>,
): RenderObservation {
  const context = { cameraWorldAnchor: { x: 0n, y: 0n }, scale: 1, viewportPixels: { width: 800, height: 600 }, visibility: 'visible' as const }
  return {
    kind: 'render-update',
    actorId: 'hero-a',
    updateId: 't8-correction-polarity',
    renderTimeUS: 25_000n,
    expectedPathPosition: to,
    rendererBefore: from,
    rendererAfter: to,
    allowedPath: [{ from, to }],
    topology: { cellUnits: 40_000n, cells: [{ col: 0, row: 0, passable: true }] },
    contextBefore: context,
    contextAfter: context,
    ...correction,
  }
}

type Mutable<T> = T extends readonly (infer Item)[] ? Mutable<Item>[] : T extends object ? { -readonly [Key in keyof T]: Mutable<T[Key]> } : T
function clone<T>(value: T): Mutable<T> { return structuredClone(value) }
function same(left: unknown, right: unknown): boolean { return JSON.stringify(left) === JSON.stringify(right) }
