package telemetry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestArchiveRecoveryRemovesOrphanPayloadAndTemporaryKeepsVerifiedRecord(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 21}, Captured: time.Now(), Encoding: "identity", Payload: []byte("valid")}
	if _, err := archive.Submit(record); err != nil {
		t.Fatal(err)
	}
	waitReceipt(t, archive, record.Key)
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(config.Root, string(KindAggregate))
	orphan := filepath.Join(directory, "crashed.payload")
	temporary := filepath.Join(directory, ".telemetry-crashed")
	if err := os.WriteFile(orphan, []byte("orphan"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(temporary, []byte("temp"), 0o640); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan stat=%v", err)
	}
	if _, err := os.Stat(temporary); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary stat=%v", err)
	}
	if receipt, found := reopened.Receipt(record.Key); !found || receipt.State != Stored {
		t.Fatalf("receipt=%+v found=%t", receipt, found)
	}
}

func TestArchiveSameProcessManifestFailureCleansPayload(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 22}, Captured: time.Now(), Encoding: "identity", Payload: []byte("body"), Metadata: json.RawMessage(`{`)}
	if _, err := archive.Submit(record); err != nil {
		t.Fatal(err)
	}
	if receipt := waitReceipt(t, archive, record.Key); receipt.State != Failed {
		t.Fatalf("receipt=%+v", receipt)
	}
	payload := filepath.Join(config.Root, string(KindAggregate), safeFileName(keyID(record.Key))+".payload")
	if _, err := os.Stat(payload); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("payload stat=%v", err)
	}
}

func TestArchiveRecoveryRejectsManifestFilenameForDifferentKey(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 23}, Captured: time.Now(), Encoding: "identity", Payload: []byte("body")}
	if _, err := archive.Submit(record); err != nil {
		t.Fatal(err)
	}
	waitReceipt(t, archive, record.Key)
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(config.Root, string(KindAggregate))
	base := safeFileName(keyID(record.Key))
	if err := os.Rename(filepath.Join(directory, base+".json"), filepath.Join(directory, "wrong.json")); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if _, found := reopened.Receipt(record.Key); found {
		t.Fatal("mismatched manifest filename entered index")
	}
}

func TestArchiveFinalManifestSyncFailureCleansBothFiles(t *testing.T) {
	config := archiveConfig(t.TempDir())
	archive, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	archive.syncDir = func(string) error { return errors.New("directory sync fault") }
	record := Record{Key: Key{Kind: KindAggregate, ClientRunID: "run-a", BatchSeq: 24}, Captured: time.Now(), Encoding: "identity", Payload: []byte("body")}
	if _, err := archive.Submit(record); err != nil {
		t.Fatal(err)
	}
	if receipt := waitReceipt(t, archive, record.Key); receipt.State != Failed {
		t.Fatalf("receipt=%+v", receipt)
	}
	directory := filepath.Join(config.Root, string(KindAggregate))
	base := safeFileName(keyID(record.Key))
	for _, suffix := range []string{".payload", ".json"} {
		if _, err := os.Stat(filepath.Join(directory, base+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s stat=%v", suffix, err)
		}
	}
}
