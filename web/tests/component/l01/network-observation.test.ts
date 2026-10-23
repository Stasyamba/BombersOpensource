import { describe, expect, it } from 'vitest'

import { createMovementMetrics } from '../../../src/telemetry/movement/movementMetrics'
import { createNetworkDeliveryObserver } from './network-observation'
import type { BrowserDeliveryObservation } from './protocol'

function delivery(deliveryID: string, sentAtMS: number): BrowserDeliveryObservation {
  return {
    scenario_id: 'constant-rtt', delivery_id: deliveryID, kind: 'constant-rtt', input_epoch: 'e1',
    scheduled_after_ms: 0, queued_at_ms: sentAtMS, requested_at_ms: sentAtMS,
    sent_at_ms: sentAtMS, dropped: false,
  }
}

describe('L01 network observation delivery clock', () => {
  it('captures the delivered snapshot before render or later sends and ignores an undelivered ack', () => {
    const observer = createNetworkDeliveryObserver('hero-a')
    const deliveries = [delivery('first', 40)]

    // The first ack has reached the WebSocket but its inbound delay has not elapsed.
    const first = observer.snapshot('server-e1', '1', 100, deliveries, 0)
    expect(first.pendingInputSinceMS).toBe(40)
    expect(first.previousSnapshotReceivedMS).toBeUndefined()

    // A render task can now stall while a second input is sent and another snapshot arrives.
    deliveries.push(delivery('later', 121))
    const second = observer.snapshot('server-e1', '2', 110, deliveries, 0)
    expect(first).toMatchObject({ observedAtMS: 100, pendingInputSinceMS: 40 })
    expect(second).toMatchObject({ observedAtMS: 110, pendingInputSinceMS: 40, previousSnapshotReceivedMS: 100 })

    observer.acknowledge('first') // Actual client delivery, after the second snapshot.
    const third = observer.snapshot('server-e1', '3', 120, deliveries, 0)
    expect(third.pendingInputSinceMS).toBeUndefined()
    const fourth = observer.snapshot('server-e1', '4', 130, deliveries, 0)
    expect(fourth.pendingInputSinceMS).toBe(121)
    expect(observer.snapshot('server-e2', '1', 140, deliveries, 0).previousSnapshotReceivedMS).toBeUndefined()

    const metrics = createMovementMetrics({
      coordinateUnitsPerCell: 40_000n, visibleJumpThresholdCells: 0.05, frameBudgetMS: 16.7,
      detailPolicy: { maxDetailsPerWindow: 4, sampleEvery: 1 }, maxRetainedSummaries: 4,
    })
    expect(() => metrics.observe(first)).not.toThrow()
    expect(() => metrics.observe({ ...first, updateId: 'future-input', pendingInputSinceMS: 101 })).toThrowError(/pendingInputSinceMS/)
  })
})
