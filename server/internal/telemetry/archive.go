// Package telemetry provides bounded asynchronous storage for smoothness
// telemetry. It has no dependency on profiles, sessions, actors, or HTTP.
package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Kind string

const (
	KindAggregate Kind = "aggregate"
	KindTrace     Kind = "trace"
)

var (
	ErrInvalidConfig = errors.New("telemetry archive configuration is invalid")
	ErrInvalidRecord = errors.New("telemetry archive record is invalid")
	ErrConflict      = errors.New("telemetry archive idempotency conflict")
	ErrQueueFull     = errors.New("telemetry archive queue is full")
	ErrClosed        = errors.New("telemetry archive is closed")
)

// Key deliberately excludes a checksum: a reused key with different bytes is
// a conflict, rather than a second logical telemetry window.
type Key struct {
	Kind        Kind   `json:"kind"`
	ClientRunID string `json:"client_run_id"`
	BatchSeq    uint64 `json:"batch_seq"`
}

type Record struct {
	Key      Key
	Captured time.Time
	Encoding string
	Payload  []byte
	Metadata json.RawMessage
}

type State string

const (
	Queued State = "queued"
	Stored State = "stored"
	Failed State = "failed"
)

type Receipt struct {
	Key      Key
	State    State
	Digest   string
	StoredAt time.Time
}

type Descriptor struct {
	Receipt  Receipt
	Captured time.Time       `json:"captured_at"`
	Encoding string          `json:"encoding"`
	Bytes    int             `json:"bytes"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

type Config struct {
	Root                   string
	QueueCapacity          int
	AggregateQueueCapacity int
	TraceQueueCapacity     int
	MaxAggregateBytes      int
	MaxTraceBytes          int
	AggregateQuotaBytes    int64
	TraceQuotaBytes        int64
	AggregateRetention     time.Duration
	TraceRetention         time.Duration
	Now                    func() time.Time
}

type manifest struct {
	Key      Key             `json:"key"`
	Captured time.Time       `json:"captured_at"`
	StoredAt time.Time       `json:"stored_at"`
	Encoding string          `json:"encoding"`
	Bytes    int             `json:"bytes"`
	SHA256   string          `json:"sha256"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

type entry struct {
	receipt Receipt
	bytes   int64
}

type Archive struct {
	config     Config
	mu         sync.Mutex
	entries    map[string]entry
	aggregates chan Record
	traces     chan Record
	done       chan struct{}
	closed     bool
	wg         sync.WaitGroup
	queued     atomicCounters
	syncDir    func(string) error
}

type atomicCounters struct {
	queued, stored, failed, dropped, conflicts, evicted, recovered uint64
}

type Stats struct {
	Queued    uint64
	Stored    uint64
	Failed    uint64
	Dropped   uint64
	Conflicts uint64
	Evicted   uint64
	Recovered uint64
}

func Open(config Config) (*Archive, error) {
	if config.AggregateQueueCapacity == 0 && config.TraceQueueCapacity == 0 && config.QueueCapacity > 0 {
		config.AggregateQueueCapacity = max(1, config.QueueCapacity*3/4)
		config.TraceQueueCapacity = max(1, config.QueueCapacity-config.AggregateQueueCapacity)
	}
	if config.Root == "" || config.AggregateQueueCapacity < 1 || config.TraceQueueCapacity < 1 || config.MaxAggregateBytes < 1 || config.MaxTraceBytes < 1 || config.AggregateQuotaBytes < 1 || config.TraceQuotaBytes < 1 || config.AggregateRetention <= 0 || config.TraceRetention <= 0 {
		return nil, ErrInvalidConfig
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	for _, kind := range []Kind{KindAggregate, KindTrace} {
		if err := os.MkdirAll(filepath.Join(config.Root, string(kind)), 0o750); err != nil {
			return nil, err
		}
	}
	a := &Archive{config: config, entries: map[string]entry{}, aggregates: make(chan Record, config.AggregateQueueCapacity), traces: make(chan Record, config.TraceQueueCapacity), done: make(chan struct{}), syncDir: syncDirectory}
	if err := a.recover(); err != nil {
		return nil, err
	}
	a.wg.Add(1)
	go a.writeLoop()
	return a, nil
}

func (a *Archive) Submit(record Record) (Receipt, error) {
	if err := a.validate(record); err != nil {
		return Receipt{}, err
	}
	digest := digest(record.Payload)
	id := keyID(record.Key)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return Receipt{}, ErrClosed
	}
	if existing, found := a.entries[id]; found {
		if existing.receipt.Digest != digest {
			a.queued.conflicts++
			return existing.receipt, ErrConflict
		}
		if existing.receipt.State == Failed {
			existing.receipt.State = Queued
			a.entries[id] = existing
			select {
			case a.queueFor(record) <- cloneRecord(record):
				a.queued.queued++
				return existing.receipt, nil
			default:
				existing.receipt.State = Failed
				a.entries[id] = existing
				a.queued.dropped++
				return Receipt{}, ErrQueueFull
			}
		}
		return existing.receipt, nil
	}
	receipt := Receipt{Key: record.Key, State: Queued, Digest: digest}
	a.entries[id] = entry{receipt: receipt, bytes: int64(len(record.Payload))}
	select {
	case a.queueFor(record) <- cloneRecord(record):
		a.queued.queued++
		return receipt, nil
	default:
		delete(a.entries, id)
		a.queued.dropped++
		return Receipt{}, ErrQueueFull
	}
}

func (a *Archive) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Stats{Queued: a.queued.queued, Stored: a.queued.stored, Failed: a.queued.failed, Dropped: a.queued.dropped, Conflicts: a.queued.conflicts, Evicted: a.queued.evicted, Recovered: a.queued.recovered}
}

// List is a bounded in-memory index projection for the closed diagnostics
// export. It never scans or opens archive files on an HTTP request path.
func (a *Archive) List(kind Kind, limit int) []Receipt {
	if limit < 1 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	items := make([]Receipt, 0, limit)
	for _, item := range a.entries {
		if item.receipt.Key.Kind == kind && item.receipt.State == Stored {
			items = append(items, item.receipt)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].StoredAt.After(items[j].StoredAt) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

// Read returns verified persisted bytes for a closed diagnostic export. It is
// never called from actor, websocket, or telemetry ingestion paths.
func (a *Archive) Read(key Key) (Descriptor, []byte, error) {
	a.mu.Lock()
	entry, found := a.entries[keyID(key)]
	a.mu.Unlock()
	if !found || entry.receipt.State != Stored {
		return Descriptor{}, nil, fs.ErrNotExist
	}
	directory := filepath.Join(a.config.Root, string(key.Kind))
	base := safeFileName(keyID(key))
	body, err := os.ReadFile(filepath.Join(directory, base+".json"))
	if err != nil {
		return Descriptor{}, nil, err
	}
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil || m.Key != key {
		return Descriptor{}, nil, ErrConflict
	}
	payload, err := os.ReadFile(filepath.Join(directory, base+".payload"))
	if err != nil || len(payload) != m.Bytes || digest(payload) != m.SHA256 {
		return Descriptor{}, nil, ErrConflict
	}
	return Descriptor{Receipt: entry.receipt, Captured: m.Captured, Encoding: m.Encoding, Bytes: m.Bytes, Metadata: append(json.RawMessage(nil), m.Metadata...)}, payload, nil
}

func (a *Archive) Receipt(key Key) (Receipt, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, found := a.entries[keyID(key)]
	return entry.receipt, found
}

func (a *Archive) Close() error {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.done)
	}
	a.mu.Unlock()
	a.wg.Wait()
	return nil
}

func (a *Archive) writeLoop() {
	defer a.wg.Done()
	for {
		// Aggregate windows are the primary quality evidence. Prefer them over
		// optional traces whenever both queues have work.
		select {
		case record := <-a.aggregates:
			a.store(record)
			continue
		default:
		}
		select {
		case record := <-a.aggregates:
			a.store(record)
		case record := <-a.traces:
			a.store(record)
		case <-a.done:
			a.drainQueues()
			return
		}
	}
}

// drainQueues runs only during archive shutdown. Queue capacities bound this
// final durable attempt; no caller or actor waits for it during gameplay.
func (a *Archive) drainQueues() {
	for {
		select {
		case record := <-a.aggregates:
			a.store(record)
			continue
		default:
		}
		select {
		case record := <-a.aggregates:
			a.store(record)
		case record := <-a.traces:
			a.store(record)
		default:
			return
		}
	}
}

func (a *Archive) queueFor(record Record) chan Record {
	if record.Key.Kind == KindAggregate {
		return a.aggregates
	}
	return a.traces
}

func (a *Archive) store(record Record) {
	id := keyID(record.Key)
	storedAt := a.config.Now().UTC()
	manifest := manifest{Key: record.Key, Captured: record.Captured.UTC(), StoredAt: storedAt, Encoding: record.Encoding, Bytes: len(record.Payload), SHA256: digest(record.Payload), Metadata: append(json.RawMessage(nil), record.Metadata...)}
	err := a.writeRecord(manifest, record.Payload)
	a.mu.Lock()
	entry, found := a.entries[id]
	if !found || entry.receipt.State != Queued {
		a.mu.Unlock()
		return
	}
	if err != nil {
		entry.receipt.State = Failed
		a.entries[id] = entry
		a.queued.failed++
		a.mu.Unlock()
		return
	}
	entry.receipt.State, entry.receipt.StoredAt = Stored, storedAt
	entry.bytes = storedRecordBytes(manifest, record.Payload)
	a.entries[id] = entry
	a.queued.stored++
	a.mu.Unlock()
	// Retention runs on the storage worker, never a caller or actor path. File
	// deletion deliberately happens outside the receipt mutex, so submitters do
	// not wait for archive I/O.
	_ = a.retain(record.Key.Kind)
}

func (a *Archive) writeRecord(m manifest, payload []byte) error {
	directory := filepath.Join(a.config.Root, string(m.Key.Kind))
	base := safeFileName(keyID(m.Key))
	payloadPath := filepath.Join(directory, base+".payload")
	manifestPath := filepath.Join(directory, base+".json")
	if _, err := os.Stat(manifestPath); err == nil {
		body, readErr := os.ReadFile(payloadPath)
		if readErr != nil || len(body) != m.Bytes || digest(body) != m.SHA256 {
			return ErrConflict
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := atomicFile(payloadPath, payload, 0o640); err != nil {
		return err
	}
	keepRecord := false
	defer func() {
		if !keepRecord {
			_ = os.Remove(payloadPath)
			_ = os.Remove(manifestPath)
			_ = a.syncDir(directory)
		}
	}()
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := atomicFile(manifestPath, append(body, '\n'), 0o640); err != nil {
		return err
	}
	if err := a.syncDir(directory); err != nil {
		return err
	}
	keepRecord = true
	return nil
}

func syncDirectory(directory string) error {
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}

func atomicFile(path string, body []byte, mode fs.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".telemetry-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer func() { _ = os.Remove(temporaryName) }()
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(body); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, path)
}

func (a *Archive) recover() error {
	for _, kind := range []Kind{KindAggregate, KindTrace} {
		directory := filepath.Join(a.config.Root, string(kind))
		items, err := os.ReadDir(directory)
		if err != nil {
			return err
		}
		validPayloads := map[string]struct{}{}
		invalidManifests := map[string]struct{}{}
		for _, item := range items {
			if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
				continue
			}
			manifestPath := filepath.Join(directory, item.Name())
			body, err := os.ReadFile(manifestPath)
			if err != nil {
				invalidManifests[item.Name()] = struct{}{}
				continue
			}
			var m manifest
			payloadName := strings.TrimSuffix(item.Name(), ".json") + ".payload"
			payloadPath := filepath.Join(directory, payloadName)
			payload, payloadErr := os.ReadFile(payloadPath)
			if json.Unmarshal(body, &m) != nil || m.Key.Kind != kind || safeFileName(keyID(m.Key))+".json" != item.Name() || payloadErr != nil || len(payload) != m.Bytes || digest(payload) != m.SHA256 {
				invalidManifests[item.Name()] = struct{}{}
				continue
			}
			validPayloads[payloadName] = struct{}{}
			info, err := item.Info()
			if err != nil {
				return err
			}
			payloadInfo, err := os.Stat(payloadPath)
			if err != nil {
				return err
			}
			a.entries[keyID(m.Key)] = entry{receipt: Receipt{Key: m.Key, State: Stored, Digest: m.SHA256, StoredAt: m.StoredAt}, bytes: info.Size() + payloadInfo.Size()}
			a.queued.recovered++
		}
		for _, item := range items {
			if item.IsDir() {
				continue
			}
			name := item.Name()
			remove := strings.HasPrefix(name, ".telemetry-")
			if strings.HasSuffix(name, ".payload") {
				_, remove = validPayloads[name]
				remove = !remove
			}
			if _, invalid := invalidManifests[name]; invalid {
				remove = true
			}
			if remove {
				if err := os.Remove(filepath.Join(directory, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
		if err := a.syncDir(directory); err != nil {
			return err
		}
		if err := a.retain(kind); err != nil {
			return err
		}
	}
	return nil
}

func storedRecordBytes(m manifest, payload []byte) int64 {
	body, err := json.Marshal(m)
	if err != nil {
		return int64(len(payload))
	}
	return int64(len(payload) + len(body) + 1)
}

func (a *Archive) retain(kind Kind) error {
	a.mu.Lock()
	entries := make([]entry, 0)
	for _, item := range a.entries {
		if item.receipt.Key.Kind == kind && item.receipt.State == Stored {
			entries = append(entries, item)
		}
	}
	a.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].receipt.StoredAt.Before(entries[j].receipt.StoredAt) })
	quota, retention := a.config.AggregateQuotaBytes, a.config.AggregateRetention
	if kind == KindTrace {
		quota, retention = a.config.TraceQuotaBytes, a.config.TraceRetention
	}
	var used int64
	for _, item := range entries {
		used += item.bytes
	}
	cutoff := a.config.Now().Add(-retention)
	for _, item := range entries {
		if used <= quota && !item.receipt.StoredAt.Before(cutoff) {
			continue
		}
		base := safeFileName(keyID(item.receipt.Key))
		directory := filepath.Join(a.config.Root, string(kind))
		if err := os.Remove(filepath.Join(directory, base+".payload")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Remove(filepath.Join(directory, base+".json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		a.mu.Lock()
		delete(a.entries, keyID(item.receipt.Key))
		a.queued.evicted++
		a.mu.Unlock()
		used -= item.bytes
	}
	return nil
}

func (a *Archive) validate(record Record) error {
	if record.Key.Kind != KindAggregate && record.Key.Kind != KindTrace || !validPart(record.Key.ClientRunID) || record.Captured.IsZero() || (record.Encoding != "identity" && record.Encoding != "gzip") {
		return ErrInvalidRecord
	}
	maximum := a.config.MaxAggregateBytes
	if record.Key.Kind == KindTrace {
		maximum = a.config.MaxTraceBytes
	}
	if len(record.Payload) == 0 || len(record.Payload) > maximum {
		return ErrInvalidRecord
	}
	return nil
}

func cloneRecord(record Record) Record {
	record.Payload = append([]byte(nil), record.Payload...)
	record.Metadata = append(json.RawMessage(nil), record.Metadata...)
	return record
}

func keyID(key Key) string {
	return string(key.Kind) + ":" + key.ClientRunID + ":" + fmt.Sprintf("%d", key.BatchSeq)
}
func digest(body []byte) string { value := sha256.Sum256(body); return hex.EncodeToString(value[:]) }
func safeFileName(value string) string {
	return strings.NewReplacer(":", "-", "/", "_", "\\", "_", "..", "_").Replace(value)
}
func validPart(value string) bool {
	if len(value) < 1 || len(value) > 96 {
		return false
	}
	for _, c := range value {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}
