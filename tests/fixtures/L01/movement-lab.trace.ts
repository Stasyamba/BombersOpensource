import rawInput from './movement-lab.input.json'

import type { ExperimentInput } from '../../../web/tests/component/l01/protocol'

/**
 * Input/configuration is the JSON file consumed by both Go and TypeScript.
 * This module owns only independently calculated expectations; its path is
 * never passed to the L01 process.
 */
export const l01Input = rawInput as ExperimentInput

export const l01Expected = {
  source: [
    'specs/tech/implementation.md 5.2 and 5.4',
    'specs/tech/implementation.md 16.3-16.4',
  ],
  calculation: {
    coordinateUnitsPerCell: '40000',
    speedUnitsPerSecond: '100000',
    intervalDurationSumUS: '1100000',
    note: [
      'right: 200000 us gives 20000 units and exactly fits the B0 pending window',
      'left: 200000 us returns to x=0',
      'down: x=0 is aligned, so 250000 us produces y=25000',
      'right turn: 15000 units reaches y=40000, leaving 5000 units for x',
      'stop: 250000 us with no held direction changes neither position nor carry',
    ],
  },
  baseline: {
    contacts: [],
    samples: [
      sample('baseline-start', '0', '0', '0', 'baseline-e1', '0', [], []),
      sample('baseline-right', '200000', '20000', '0', 'baseline-e1', '1', ['right'], []),
      sample('baseline-reverse', '400000', '0', '0', 'baseline-e1', '2', ['left'], []),
      sample('baseline-turn-down', '650000', '0', '25000', 'baseline-e1', '3', ['down'], []),
      sample('baseline-turn-right', '850000', '5000', '40000', 'baseline-e1', '4', ['right'], []),
      sample('baseline-stop', '1100000', '5000', '40000', 'baseline-e1', '5', [], []),
    ],
    endpoint: { x: '5000', y: '40000' },
  },
  constantRTT: {
    profileID: 'l01-constant-rtt-60ms-v1',
    targetRTTMS: 60,
    toleranceMS: 30,
    serverReferenceDelayBoundsUS: { min: '30000', max: '55000' },
    appliedInputUS: '1100000',
    contacts: [],
    samples: [
      constantSample('constant-start', '0', '0', '0', '0', [], [], undefined),
      constantSample('constant-start-right', '0', '0', '0', '1', ['right'], [], 'c-start-right'),
      constantSample('constant-reverse-left', '200000', '20000', '0', '2', ['left'], [], 'c-reverse-left'),
      constantSample('constant-turn-down', '400000', '0', '0', '3', ['down'], [], 'c-turn-down'),
      constantSample('constant-turn-right', '650000', '0', '25000', '4', ['right'], [], 'c-turn-right'),
      constantSample('constant-stop', '850000', '5000', '40000', '5', [], [], 'c-stop'),
      constantSample('constant-final', '1100000', '5000', '40000', '5', [], [], 'c-stop'),
    ],
    turnReferenceIDs: [
      'constant-start-right',
      'constant-reverse-left',
      'constant-turn-down',
      'constant-turn-right',
      'constant-stop',
    ],
    endpoint: { x: '5000', y: '40000' },
  },
  faulted: {
    common: {
      contacts: [],
      serverAppliedUpperBoundUS: '500000',
      missingDeliveryID: 'd-up-drop',
      replayDeliveryID: 'd-left-replay',
      staleEpochDeliveryID: 'd-late-old-epoch',
      batchDeliveryIDs: ['d-left-batch', 'd-down-batch'],
    },
    receiveTime: {
      endpointBounds: { minX: '-5000', maxX: '15000', minY: '-5000', maxY: '10000' },
      acknowledgementPolicy: 'receive-time-experiment',
      derivation: 'receive-time input runs only between observed delivery boundaries; the batch changes direction before the 200 ms close and the bound allows one 25 ms step of wall-clock tolerance',
    },
    intervalCursor: {
      endpointBounds: { minX: '10000', maxX: '25000', minY: '0', maxY: '0' },
      acknowledgementPolicy: 'interval-cursor-experiment',
      derivation: 'server time permits 100000..250000 us of the first right interval before disconnect; queued old-epoch turns are discarded and the new-epoch stop adds no distance',
      requiredPartial: {
        input_epoch: 'fault-e1',
        cursor: '1',
        interval_id: 'f-right-main',
        segment_id: 'f-right-main:0',
        applied_duration_us: '25000',
        complete: false,
      },
      segmentQuantumUS: '25000',
      faultedDeliveryEffects: [
        { deliveryID: 'd-right-delay', effect: 'cancelled_on_disconnect' },
        { deliveryID: 'd-left-batch', effect: 'window_expired' },
        { deliveryID: 'd-down-batch', effect: 'window_expired' },
        { deliveryID: 'd-down-jitter', effect: 'cancelled_on_disconnect' },
        { deliveryID: 'd-left-replay', effect: 'window_expired' },
        { deliveryID: 'd-late-old-epoch', effect: 'stale_epoch_ignored' },
        { deliveryID: 'd-stop-e2', effect: 'applied' },
      ],
    },
  },
  transportTolerance: {
    earlyMS: 10,
    lateMS: 120,
    batchCoarrivalMS: 20,
    reconnectMinGapMS: 20,
  },
} as const

function sample(
  referenceID: string,
  atUS: string,
  x: string,
  y: string,
  inputEpoch: string,
  cursor: string,
  held: readonly string[],
  contacts: readonly string[],
) {
  return {
    scenario_id: 'baseline',
    reference_id: referenceID,
    at_us: atUS,
    position: { x, y },
    input_epoch: inputEpoch,
    cursor,
    held,
    contacts,
  }
}

export type L01Input = typeof l01Input
export type L01Expected = typeof l01Expected

function constantSample(
  referenceID: string,
  atUS: string,
  x: string,
  y: string,
  cursor: string,
  held: readonly string[],
  contacts: readonly string[],
  deliveryID: string | undefined,
) {
  return {
    scenario_id: 'constant-rtt',
    reference_id: referenceID,
    at_us: atUS,
    position: { x, y },
    input_epoch: 'constant-e1',
    cursor,
    held,
    contacts,
    ...(deliveryID ? { delivery_id: deliveryID } : {}),
  }
}
