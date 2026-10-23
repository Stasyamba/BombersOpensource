package telemetry

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"
)

const ServerTimingSchemaID = "bombers.server-timing.v1"

type ServerTimingConfig struct {
	Archive       *Archive
	Metrics       *ActorMetrics
	EpochID       string
	ServerVersion string
	NowMS         func() int64
	Interval      time.Duration
}

type ServerTimingReporter struct {
	config    ServerTimingConfig
	done      chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
	sequence  atomic.Uint64
	queued    atomic.Uint64
	lost      atomic.Uint64
	lastMS    atomic.Int64
}

type ServerTimingSnapshot struct {
	Attempts uint64
	Queued   uint64
	Lost     uint64
	LastMS   int64
}

type serverTimingEnvelope struct {
	SchemaID           string        `json:"schema_id"`
	Source             string        `json:"source"`
	ServerEpochID      string        `json:"server_epoch_id"`
	ServerVersion      string        `json:"server_version"`
	ObservedStartMS    int64         `json:"observed_start_ms"`
	ObservedEndMS      int64         `json:"observed_end_ms"`
	CountersCumulative ActorSnapshot `json:"counters_cumulative"`
	DurationBoundsUS   []uint64      `json:"duration_bounds_us"`
}

func NewServerTimingReporter(config ServerTimingConfig) (*ServerTimingReporter, error) {
	if config.Archive == nil || config.Metrics == nil || !validPart(config.EpochID) || config.ServerVersion == "" || config.NowMS == nil || config.Interval <= 0 {
		return nil, ErrInvalidConfig
	}
	r := &ServerTimingReporter{config: config, done: make(chan struct{})}
	r.lastMS.Store(config.NowMS())
	r.wg.Add(1)
	go r.loop()
	return r, nil
}

func (r *ServerTimingReporter) loop() {
	defer r.wg.Done()
	ticker := time.NewTicker(r.config.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.emit()
		case <-r.done:
			return
		}
	}
}

func (r *ServerTimingReporter) Close() {
	r.closeOnce.Do(func() {
		close(r.done)
		r.wg.Wait()
		// No ticker remains after join, so this final bounded emit has one
		// unambiguous sequence and interval position.
		r.emit()
	})
}

func (r *ServerTimingReporter) Snapshot() ServerTimingSnapshot {
	return ServerTimingSnapshot{Attempts: r.sequence.Load(), Queued: r.queued.Load(), Lost: r.lost.Load(), LastMS: r.lastMS.Load()}
}

func (r *ServerTimingReporter) emit() {
	end := r.config.NowMS()
	start := r.lastMS.Swap(end)
	if end < start {
		start = end
	}
	payload, err := json.Marshal(serverTimingEnvelope{SchemaID: ServerTimingSchemaID, Source: "server", ServerEpochID: r.config.EpochID, ServerVersion: r.config.ServerVersion, ObservedStartMS: start, ObservedEndMS: end, CountersCumulative: r.config.Metrics.Snapshot(), DurationBoundsUS: ActorDurationBoundsUS()})
	if err != nil {
		r.lost.Add(1)
		return
	}
	sequence := r.sequence.Add(1)
	_, err = r.config.Archive.Submit(Record{Key: Key{Kind: KindAggregate, ClientRunID: "server-" + r.config.EpochID, BatchSeq: sequence}, Captured: time.Now(), Encoding: "identity", Payload: payload, Metadata: json.RawMessage(`{"source":"server"}`)})
	if err != nil {
		r.lost.Add(1)
		return
	}
	r.queued.Add(1)
}
