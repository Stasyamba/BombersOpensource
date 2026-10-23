import type { NetworkObservation } from '../../../src/telemetry/movement/movementMetrics'
import type { BrowserDeliveryObservation } from './protocol'

type SnapshotClock = { connectionEpoch: string; deliveredAtMS: number }

/** Only messages handed to the client can advance the snapshot/ack clock. */
export function createNetworkDeliveryObserver(actorID: string) {
  const deliveredAcknowledgements = new Set<string>()
  let previousSnapshot: SnapshotClock | undefined

  return {
    acknowledge(deliveryID: string): void {
      deliveredAcknowledgements.add(deliveryID)
    },
    snapshot(
      connectionEpoch: string,
      revision: string,
      deliveredAtMS: number,
      deliveries: readonly BrowserDeliveryObservation[],
      wsBufferedBytes: number,
    ): NetworkObservation {
      const pending = deliveries.find(({ delivery_id: deliveryID, sent_at_ms: sentAtMS, kind, dropped }) =>
        sentAtMS !== undefined && sentAtMS <= deliveredAtMS && !dropped
        && kind !== 'disconnect' && kind !== 'reconnect' && !deliveredAcknowledgements.has(deliveryID))
      const previous = previousSnapshot?.connectionEpoch === connectionEpoch ? previousSnapshot : undefined
      previousSnapshot = { connectionEpoch, deliveredAtMS }
      return {
        kind: 'network', actorId: actorID, updateId: `network-snapshot-${connectionEpoch}-${revision}`,
        observedAtMS: deliveredAtMS, connectionEpoch,
        pendingInputSinceMS: pending?.sent_at_ms,
        previousSnapshotReceivedMS: previous?.deliveredAtMS,
        previousSnapshotEpoch: previous?.connectionEpoch,
        snapshotReceivedMS: deliveredAtMS, snapshotEpoch: connectionEpoch,
        wsBufferedBytes,
      }
    },
  }
}
