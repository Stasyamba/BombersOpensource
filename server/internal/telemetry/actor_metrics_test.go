package telemetry

import "testing"

func TestActorMetricsUsesFixedBucketsAndAtomicSnapshot(t *testing.T) {
	var metrics ActorMetrics
	metrics.ObserveStep(100, 600, 20, 25_000)
	metrics.ObserveInput(3, 2)
	metrics.ObserveSnapshot(2, 1, 1)
	metrics.ObserveWriter(26_000, true)
	snapshot := metrics.Snapshot()
	if snapshot.Steps != 1 || snapshot.StepBuckets[2] != 1 || snapshot.WriterBuckets[len(snapshot.WriterBuckets)-1] != 1 || snapshot.InputsRead != 3 || snapshot.SnapshotDropped != 1 || snapshot.WriterDropped != 1 {
		t.Fatalf("snapshot=%+v", snapshot)
	}
}
