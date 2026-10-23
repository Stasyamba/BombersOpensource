package telemetry

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func archiveConfig(root string) Config {
	return Config{
		Root: root, QueueCapacity: 4, MaxAggregateBytes: 8 << 10, MaxTraceBytes: 64 << 10,
		AggregateQuotaBytes: 64 << 10, TraceQuotaBytes: 64 << 10,
		AggregateRetention: 24 * time.Hour, TraceRetention: 24 * time.Hour,
	}
}

func TestArchiveCleansOrphanedManifestBeforeRetry(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 9}, Captured: time.Now(), Encoding: "identity", Payload: []byte("body")}
	if _, err := archive.Submit(record); err != nil {
		t.Fatal(err)
	}
	waitReceipt(t, archive, record.Key)
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(config.Root, string(KindAggregate), safeFileName(keyID(record.Key))+".payload")); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if _, err := reopened.Submit(record); err != nil {
		t.Fatal(err)
	}
	if receipt := waitReceipt(t, reopened, record.Key); receipt.State != Stored {
		t.Fatalf("orphaned manifest receipt=%+v, want repaired stored record", receipt)
	}
}

func TestArchiveStoresIdempotentlyAndRebuildsIndex(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 7}, Captured: time.Now(), Encoding: "identity", Payload: []byte(`{"g_ms":1000}`)}
	queued, err := archive.Submit(record)
	if err != nil || queued.State != Queued {
		t.Fatalf("submit=%+v err=%v", queued, err)
	}
	if duplicate, err := archive.Submit(record); err != nil || duplicate != queued {
		t.Fatalf("queued duplicate=%+v err=%v", duplicate, err)
	}
	stored := waitReceipt(t, archive, record.Key)
	if stored.State != Stored || stored.Digest == "" || stored.StoredAt.IsZero() {
		t.Fatalf("stored=%+v", stored)
	}
	if stats := archive.Stats(); stats.Queued != 1 || stats.Stored != 1 || len(archive.List(KindAggregate, 1)) != 1 {
		t.Fatalf("stats=%+v index=%+v", stats, archive.List(KindAggregate, 1))
	}
	descriptor, payload, err := archive.Read(record.Key)
	if err != nil || descriptor.Receipt != stored || !bytes.Equal(payload, record.Payload) {
		t.Fatalf("read descriptor=%+v payload=%q err=%v", descriptor, payload, err)
	}
	if _, err := archive.Submit(Record{Key: record.Key, Captured: record.Captured, Encoding: "identity", Payload: []byte(`{"g_ms":999}`)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("different bytes error=%v, want conflict", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if recovered, found := reopened.Receipt(record.Key); !found || recovered.State != Stored || recovered.Digest != stored.Digest {
		t.Fatalf("recovered=%+v found=%t", recovered, found)
	}
	if duplicate, err := reopened.Submit(record); err != nil || duplicate.State != Stored {
		t.Fatalf("stored duplicate=%+v err=%v", duplicate, err)
	}
}

func TestArchiveFullQueueDropsWithoutPublishingReceipt(t *testing.T) {
	archive := &Archive{config: archiveConfig(t.TempDir()), entries: map[string]entry{}, aggregates: make(chan Record, 1), traces: make(chan Record, 1), done: make(chan struct{})}
	archive.aggregates <- Record{}
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 1}, Captured: time.Now(), Encoding: "identity", Payload: []byte("x")}
	if _, err := archive.Submit(record); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("queue-full error=%v", err)
	}
	if _, found := archive.Receipt(record.Key); found {
		t.Fatal("queue-full record published a receipt")
	}
	if stats := archive.Stats(); stats.Dropped != 1 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestArchiveTracePressureDoesNotSuppressAggregate(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive := &Archive{config: config, entries: map[string]entry{}, aggregates: make(chan Record, 1), traces: make(chan Record, 1), done: make(chan struct{})}
	archive.traces <- Record{}
	trace := Record{Key: Key{Kind: KindTrace, ClientRunID: "run-a", BatchSeq: 1}, Captured: time.Now(), Encoding: "identity", Payload: []byte("trace")}
	if _, err := archive.Submit(trace); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("trace pressure error=%v", err)
	}
	aggregate := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 2}, Captured: time.Now(), Encoding: "identity", Payload: []byte("aggregate")}
	if receipt, err := archive.Submit(aggregate); err != nil || receipt.State != Queued {
		t.Fatalf("aggregate under trace pressure receipt=%+v err=%v", receipt, err)
	}
}

func TestArchiveCloseDrainsBoundedQueuedRecord(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 11}, Captured: time.Now(), Encoding: "identity", Payload: []byte("tail")}
	if _, err := archive.Submit(record); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if receipt, found := reopened.Receipt(record.Key); !found || receipt.State != Stored {
		t.Fatalf("receipt=%+v found=%t", receipt, found)
	}
}

func TestArchiveRejectsRecordOverKindLimit(t *testing.T) {
	config := archiveConfig(t.TempDir())
	config.MaxTraceBytes = 4
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	_, err = archive.Submit(Record{Key: Key{Kind: KindTrace, ClientRunID: "run-a", BatchSeq: 1}, Captured: time.Now(), Encoding: "gzip", Payload: []byte("12345")})
	if !errors.Is(err, ErrInvalidRecord) {
		t.Fatalf("oversized trace error=%v", err)
	}
}

func waitReceipt(t *testing.T, archive *Archive, key Key) Receipt {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if receipt, found := archive.Receipt(key); found && receipt.State != Queued {
			return receipt
		}
		select {
		case <-deadline.C:
			t.Fatal("archive did not finish storage")
		case <-tick.C:
		}
	}
}
