package telemetry

import (
	"testing"
	"time"
)

func TestServerTimingReporterStoresCumulativeSnapshotAndFinalTail(t *testing.T) {
	archive, err := Open(archiveConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	metrics := &ActorMetrics{}
	metrics.ObserveStep(100, 200, 0, 25_000)
	now := int64(10_000)
	reporter, err := NewServerTimingReporter(ServerTimingConfig{Archive: archive, Metrics: metrics, EpochID: "epoch-a", ServerVersion: "server", NowMS: func() int64 { return now }, Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	now = 20_000
	reporter.Close()
	if reporter.Snapshot().Attempts != 1 || reporter.Snapshot().Queued != 1 || reporter.Snapshot().Lost != 0 {
		t.Fatalf("reporter=%+v", reporter.Snapshot())
	}
	key := Key{Kind: KindAggregate, ClientRunID: "server-epoch-a", BatchSeq: 1}
	if receipt := waitReceipt(t, archive, key); receipt.State != Stored {
		t.Fatalf("receipt=%+v", receipt)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
