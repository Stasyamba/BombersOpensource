package telemetry

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ServerConfig struct {
	Enabled              bool   `json:"enabled"`
	SchemaID             string `json:"schema_id"`
	PolicyID             string `json:"policy_id"`
	ServerVersion        string `json:"server_version"`
	ServerEpochID        string `json:"server_epoch_id"`
	ServerNowMS          int64  `json:"server_now_ms"`
	AggregateIntervalMS  int64  `json:"aggregate_interval_ms"`
	MaxAggregateBytes    int    `json:"max_aggregate_bytes"`
	MaxTraceBytes        int    `json:"max_trace_bytes"`
	MaxTraceDecodedBytes int    `json:"max_trace_decoded_bytes"`
	TraceIntervalMS      int64  `json:"trace_interval_ms"`
}

type Authorizer interface {
	AuthorizeTelemetry(*http.Request, string) error
	AuthorizeDiagnostics(*http.Request) error
}

type HTTPConfig struct {
	Archive              *Archive
	AggregateLimiter     *Limiter
	TraceLimiter         *Limiter
	Authorize            Authorizer
	ServerConfig         func() ServerConfig
	Validation           ValidationConfig
	Now                  func() time.Time
	CapabilityTTL        time.Duration
	MaxCapabilities      int
	MaxCapabilityRequest int64
	ActorMetrics         func() []ActorSnapshot
	QuickBotShortfalls   func() uint64
	ServerTimingStats    func() ServerTimingSnapshot
}

type Receiver struct {
	config       HTTPConfig
	mu           sync.Mutex
	capabilities map[string]capability
}

type capability struct {
	key       Key
	matchID   string
	digest    string
	encoding  string
	bytes     int
	expiresAt time.Time
}

type capabilityRequest struct {
	SchemaID      string   `json:"schema_id"`
	PolicyID      string   `json:"policy_id"`
	ClientRunID   string   `json:"client_run_id"`
	BatchSeq      uint64   `json:"batch_seq"`
	MatchID       string   `json:"match_id"`
	ServerEpochID string   `json:"server_epoch_id"`
	Incident      Incident `json:"incident"`
	Encoding      string   `json:"content_encoding"`
	WireBytes     int      `json:"wire_bytes"`
	WireSHA256    string   `json:"wire_sha256"`
}

func NewHTTP(config HTTPConfig) (*Receiver, error) {
	if config.Archive == nil || config.AggregateLimiter == nil || config.TraceLimiter == nil || config.Authorize == nil || config.ServerConfig == nil || config.CapabilityTTL <= 0 || config.MaxCapabilities < 1 || config.MaxCapabilityRequest < 1 {
		return nil, ErrInvalidConfig
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Receiver{config: config, capabilities: map[string]capability{}}, nil
}

func (r *Receiver) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/telemetry/v1/config", r.configHandler)
	mux.HandleFunc("POST /api/telemetry/v1/aggregate", r.aggregateHandler)
	mux.HandleFunc("POST /api/telemetry/v1/trace-capability", r.capabilityHandler)
	mux.HandleFunc("PUT /api/telemetry/v1/trace/{capability}", r.traceHandler)
	mux.HandleFunc("GET /api/telemetry/v1/receipt/{client_run_id}/{batch_seq}", r.receiptHandler)
	mux.HandleFunc("GET /internal/telemetry/metrics", r.metricsHandler)
	mux.HandleFunc("GET /internal/telemetry/export", r.exportHandler)
	return mux
}

func (r *Receiver) configHandler(w http.ResponseWriter, request *http.Request) {
	if err := r.config.Authorize.AuthorizeTelemetry(request, ""); err != nil {
		authError(w, err)
		return
	}
	jsonResponse(w, http.StatusOK, r.config.ServerConfig())
}

func (r *Receiver) aggregateHandler(w http.ResponseWriter, request *http.Request) {
	config := r.config.ServerConfig()
	body, err := readLimit(request.Body, int64(config.MaxAggregateBytes))
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "invalid aggregate size")
		return
	}
	window, err := DecodeAggregate(body, r.config.Validation)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid aggregate")
		return
	}
	if err := r.authorizeWindow(request, window.MatchID, window.SchemaID, window.PolicyID, window.ServerEpochID, config); err != nil {
		authError(w, err)
		return
	}
	if strings.HasPrefix(window.ClientRunID, "server-") {
		jsonError(w, http.StatusBadRequest, "reserved client run id")
		return
	}
	if window.Labels.ServerVersion != config.ServerVersion {
		jsonError(w, http.StatusConflict, "telemetry server version no longer matches")
		return
	}
	if allowed, retry := r.config.AggregateLimiter.Allow(window.ClientRunID, len(body)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retry.Seconds()))))
		jsonResponse(w, http.StatusTooManyRequests, receiptResponse{State: "suppressed", RetryAfterMS: retry.Milliseconds()})
		return
	}
	key := Key{Kind: KindAggregate, ClientRunID: window.ClientRunID, BatchSeq: window.BatchSeq}
	before, existed := r.config.Archive.Receipt(key)
	receipt, err := r.config.Archive.Submit(Record{Key: key, Captured: r.config.Now(), Encoding: "identity", Payload: body, Metadata: r.serverMetadata(config)})
	if errors.Is(err, ErrConflict) {
		jsonError(w, http.StatusConflict, "idempotency key has different digest")
		return
	}
	if errors.Is(err, ErrQueueFull) {
		jsonResponse(w, http.StatusServiceUnavailable, receiptResponse{State: "suppressed", RetryAfterMS: 1000})
		return
	}
	if err != nil {
		jsonError(w, http.StatusServiceUnavailable, "telemetry archive unavailable")
		return
	}
	state := string(receipt.State)
	if existed && before.Digest == receipt.Digest {
		state = "duplicate"
	}
	jsonResponse(w, http.StatusAccepted, receiptResponse{State: state, ReceiptID: receiptID(receipt.Key)})
}

func (r *Receiver) capabilityHandler(w http.ResponseWriter, request *http.Request) {
	if request.ContentLength > r.config.MaxCapabilityRequest {
		jsonError(w, http.StatusRequestEntityTooLarge, "capability request too large")
		return
	}
	body, err := readLimit(request.Body, r.config.MaxCapabilityRequest)
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "capability request too large")
		return
	}
	var input capabilityRequest
	if err := decodeJSON(body, &input); err != nil || input.SchemaID != SchemaID || input.PolicyID != PolicyID || !validPart(input.ClientRunID) || input.WireBytes < 1 || len(input.WireSHA256) != 64 || !validDigest(input.WireSHA256) || (input.Encoding != "gzip" && input.Encoding != "identity") || !validIncident(input.Incident) {
		jsonError(w, http.StatusBadRequest, "invalid trace capability")
		return
	}
	config := r.config.ServerConfig()
	if input.WireBytes > config.MaxTraceBytes || input.ServerEpochID != config.ServerEpochID {
		jsonError(w, http.StatusBadRequest, "trace exceeds current limits")
		return
	}
	if err := r.config.Authorize.AuthorizeTelemetry(request, input.MatchID); err != nil {
		authError(w, err)
		return
	}
	if strings.HasPrefix(input.ClientRunID, "server-") {
		jsonError(w, http.StatusBadRequest, "reserved client run id")
		return
	}
	if allowed, retry := r.config.TraceLimiter.Allow(input.ClientRunID, input.WireBytes); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retry.Seconds()))))
		jsonResponse(w, http.StatusTooManyRequests, receiptResponse{State: "suppressed", RetryAfterMS: retry.Milliseconds()})
		return
	}
	capabilityID, err := newCapabilityID()
	if err != nil {
		jsonError(w, http.StatusServiceUnavailable, "capability unavailable")
		return
	}
	now := r.config.Now()
	r.mu.Lock()
	r.pruneCapabilitiesLocked(now)
	if len(r.capabilities) >= r.config.MaxCapabilities {
		r.mu.Unlock()
		jsonResponse(w, http.StatusServiceUnavailable, receiptResponse{State: "suppressed", RetryAfterMS: 1000})
		return
	}
	r.capabilities[capabilityID] = capability{key: Key{Kind: KindTrace, ClientRunID: input.ClientRunID, BatchSeq: input.BatchSeq}, matchID: input.MatchID, digest: strings.ToLower(input.WireSHA256), encoding: input.Encoding, bytes: input.WireBytes, expiresAt: now.Add(r.config.CapabilityTTL)}
	r.mu.Unlock()
	jsonResponse(w, http.StatusOK, map[string]any{"capability": capabilityID, "expires_in_ms": r.config.CapabilityTTL.Milliseconds(), "max_bytes": config.MaxTraceBytes})
}

func (r *Receiver) traceHandler(w http.ResponseWriter, request *http.Request) {
	capabilityID := request.PathValue("capability")
	r.mu.Lock()
	capability, found := r.capabilities[capabilityID]
	if found && r.config.Now().After(capability.expiresAt) {
		delete(r.capabilities, capabilityID)
		found = false
	}
	r.mu.Unlock()
	if !found {
		jsonError(w, http.StatusNotFound, "trace capability is absent or expired")
		return
	}
	if err := r.config.Authorize.AuthorizeTelemetry(request, capability.matchID); err != nil {
		authError(w, err)
		return
	}
	if request.Header.Get("Content-Encoding") != capability.encoding || request.Header.Get("X-Bombers-Telemetry-SHA256") != capability.digest {
		jsonError(w, http.StatusBadRequest, "trace headers do not match capability")
		return
	}
	body, err := readLimit(request.Body, int64(capability.bytes))
	if err != nil || len(body) != capability.bytes || digest(body) != capability.digest {
		jsonError(w, http.StatusBadRequest, "trace bytes do not match capability")
		return
	}
	config := r.config.ServerConfig()
	trace, _, err := DecodeTrace(body, capability.encoding, config.MaxTraceDecodedBytes)
	if err != nil || trace.ClientRunID != capability.key.ClientRunID || trace.BatchSeq != capability.key.BatchSeq || trace.MatchID != capability.matchID || trace.ServerEpochID != config.ServerEpochID || trace.ServerVersion != config.ServerVersion {
		jsonError(w, http.StatusBadRequest, "invalid trace payload")
		return
	}
	before, existed := r.config.Archive.Receipt(capability.key)
	receipt, err := r.config.Archive.Submit(Record{Key: capability.key, Captured: r.config.Now(), Encoding: capability.encoding, Payload: body, Metadata: r.serverMetadata(config)})
	if errors.Is(err, ErrConflict) {
		jsonError(w, http.StatusConflict, "idempotency key has different digest")
		return
	}
	if errors.Is(err, ErrQueueFull) {
		jsonResponse(w, http.StatusServiceUnavailable, receiptResponse{State: "suppressed", RetryAfterMS: 1000})
		return
	}
	if err != nil {
		jsonError(w, http.StatusServiceUnavailable, "telemetry archive unavailable")
		return
	}
	state := string(receipt.State)
	if existed && before.Digest == receipt.Digest {
		state = "duplicate"
	}
	jsonResponse(w, http.StatusAccepted, receiptResponse{State: state, ReceiptID: receiptID(receipt.Key)})
}

func (r *Receiver) receiptHandler(w http.ResponseWriter, request *http.Request) {
	if err := r.config.Authorize.AuthorizeTelemetry(request, ""); err != nil {
		authError(w, err)
		return
	}
	kind := KindAggregate
	if raw := request.URL.Query().Get("kind"); raw != "" {
		kind = Kind(raw)
	}
	sequence, err := strconv.ParseUint(request.PathValue("batch_seq"), 10, 64)
	if err != nil || (kind != KindAggregate && kind != KindTrace) || !validPart(request.PathValue("client_run_id")) {
		jsonError(w, http.StatusBadRequest, "invalid receipt key")
		return
	}
	receipt, found := r.config.Archive.Receipt(Key{Kind: kind, ClientRunID: request.PathValue("client_run_id"), BatchSeq: sequence})
	if !found || receipt.State == Failed {
		jsonResponse(w, http.StatusOK, receiptResponse{State: "unknown"})
		return
	}
	jsonResponse(w, http.StatusOK, receiptResponse{State: string(receipt.State), ReceiptID: receiptID(receipt.Key)})
}

func (r *Receiver) metricsHandler(w http.ResponseWriter, request *http.Request) {
	if err := r.config.Authorize.AuthorizeDiagnostics(request); err != nil {
		authError(w, err)
		return
	}
	stats := r.config.Archive.Stats()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = fmt.Fprintf(w, "bombers_telemetry_archive_queued_total %d\n", stats.Queued)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_archive_stored_total %d\n", stats.Stored)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_archive_failed_total %d\n", stats.Failed)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_archive_dropped_total %d\n", stats.Dropped)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_archive_conflicts_total %d\n", stats.Conflicts)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_archive_evicted_total %d\n", stats.Evicted)
	var actors ActorSnapshot
	bucketCount := len(ActorDurationBoundsUS()) + 1
	actors.StepBuckets = make([]uint64, bucketCount)
	actors.CleanBuckets = make([]uint64, bucketCount)
	actors.WriterBuckets = make([]uint64, bucketCount)
	actors.SnapshotCallbackBuckets = make([]uint64, bucketCount)
	if r.config.ActorMetrics != nil {
		for _, snapshot := range r.config.ActorMetrics() {
			actors.Steps += snapshot.Steps
			actors.StepSkipped += snapshot.StepSkipped
			actors.StepCleanUS += snapshot.StepCleanUS
			actors.StepTotalUS += snapshot.StepTotalUS
			actors.StepLateUS += snapshot.StepLateUS
			actors.WorldAdvancedUS += snapshot.WorldAdvancedUS
			actors.InputsRead += snapshot.InputsRead
			actors.InputsApplied += snapshot.InputsApplied
			actors.SnapshotCreated += snapshot.SnapshotCreated
			actors.SnapshotEnqueued += snapshot.SnapshotEnqueued
			actors.SnapshotDropped += snapshot.SnapshotDropped
			actors.WriterDropped += snapshot.WriterDropped
			actors.WriterCount += snapshot.WriterCount
			actors.WriterTotalUS += snapshot.WriterTotalUS
			actors.SnapshotCallbackCount += snapshot.SnapshotCallbackCount
			actors.SnapshotCallbackTotalUS += snapshot.SnapshotCallbackTotalUS
			for index := range actors.StepBuckets {
				actors.StepBuckets[index] += snapshot.StepBuckets[index]
				actors.CleanBuckets[index] += snapshot.CleanBuckets[index]
				actors.WriterBuckets[index] += snapshot.WriterBuckets[index]
				actors.SnapshotCallbackBuckets[index] += snapshot.SnapshotCallbackBuckets[index]
			}
		}
	}
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_steps_total %d\n", actors.Steps)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_step_skipped_total %d\n", actors.StepSkipped)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_step_total_microseconds %d\n", actors.StepTotalUS)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_world_advanced_microseconds %d\n", actors.WorldAdvancedUS)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_inputs_read_total %d\n", actors.InputsRead)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_inputs_applied_total %d\n", actors.InputsApplied)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_snapshots_dropped_total %d\n", actors.SnapshotDropped)
	_, _ = fmt.Fprintf(w, "bombers_telemetry_actor_writer_dropped_total %d\n", actors.WriterDropped)
	writeHistogram(w, "bombers_telemetry_actor_step_seconds", actors.StepBuckets, actors.Steps, actors.StepTotalUS)
	writeHistogram(w, "bombers_telemetry_actor_world_step_seconds", actors.CleanBuckets, actors.Steps, actors.StepCleanUS)
	writeHistogram(w, "bombers_telemetry_actor_writer_seconds", actors.WriterBuckets, actors.WriterCount, actors.WriterTotalUS)
	writeHistogram(w, "bombers_telemetry_actor_snapshot_callback_seconds", actors.SnapshotCallbackBuckets, actors.SnapshotCallbackCount, actors.SnapshotCallbackTotalUS)
	if r.config.QuickBotShortfalls != nil {
		_, _ = fmt.Fprintf(w, "bombers_quick_bot_shortfall_rooms_total %d\n", r.config.QuickBotShortfalls())
	}
	if r.config.ServerTimingStats != nil {
		server := r.config.ServerTimingStats()
		_, _ = fmt.Fprintf(w, "bombers_telemetry_server_timing_attempts_total %d\n", server.Attempts)
		_, _ = fmt.Fprintf(w, "bombers_telemetry_server_timing_queued_total %d\n", server.Queued)
		_, _ = fmt.Fprintf(w, "bombers_telemetry_server_timing_lost_total %d\n", server.Lost)
	}
}

func writeHistogram(w io.Writer, name string, buckets []uint64, _ uint64, sumUS uint64) {
	bounds := ActorDurationBoundsUS()
	var cumulative uint64
	for index, bound := range bounds {
		cumulative += buckets[index]
		_, _ = fmt.Fprintf(w, "%s_bucket{le=\"%.6f\"} %d\n", name, float64(bound)/1_000_000, cumulative)
	}
	if len(buckets) > len(bounds) {
		cumulative += buckets[len(bounds)]
	}
	_, _ = fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n", name, cumulative)
	_, _ = fmt.Fprintf(w, "%s_sum %.6f\n", name, float64(sumUS)/1_000_000)
	// A Snapshot can observe separately incremented atomics mid-step. Derive
	// count from this same bucket snapshot so +Inf and _count always agree.
	_, _ = fmt.Fprintf(w, "%s_count %d\n", name, cumulative)
}

func (r *Receiver) exportHandler(w http.ResponseWriter, request *http.Request) {
	if err := r.config.Authorize.AuthorizeDiagnostics(request); err != nil {
		authError(w, err)
		return
	}
	limit, _ := strconv.Atoi(request.URL.Query().Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 100
	}
	kind := Kind(request.URL.Query().Get("kind"))
	if kind == "" {
		kind = KindAggregate
	}
	if kind != KindAggregate && kind != KindTrace {
		jsonError(w, http.StatusBadRequest, "invalid export kind")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"kind": kind, "records": r.config.Archive.List(kind, limit)})
}

type receiptResponse struct {
	State        string `json:"state"`
	ReceiptID    string `json:"receipt_id,omitempty"`
	RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
}

func (r *Receiver) authorizeWindow(request *http.Request, matchID, schemaID, policyID, epochID string, config ServerConfig) error {
	if schemaID != config.SchemaID || policyID != config.PolicyID || epochID != config.ServerEpochID {
		return ErrInvalidWire
	}
	return r.config.Authorize.AuthorizeTelemetry(request, matchID)
}

func (r *Receiver) serverMetadata(config ServerConfig) json.RawMessage {
	value, _ := json.Marshal(map[string]string{"server_version": config.ServerVersion, "server_epoch_id": config.ServerEpochID, "schema_id": config.SchemaID, "policy_id": config.PolicyID})
	return value
}

func (r *Receiver) pruneCapabilitiesLocked(now time.Time) {
	for id, capability := range r.capabilities {
		if now.After(capability.expiresAt) {
			delete(r.capabilities, id)
		}
	}
}

func newCapabilityID() (string, error) {
	value := make([]byte, 24)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func receiptID(key Key) string {
	value := sha256.Sum256([]byte(keyID(key)))
	return hex.EncodeToString(value[:12])
}
func validDigest(value string) bool { _, err := hex.DecodeString(value); return err == nil }

func readLimit(body io.ReadCloser, maximum int64) ([]byte, error) {
	defer func() { _ = body.Close() }()
	if maximum < 1 {
		return nil, ErrInvalidWire
	}
	value, err := io.ReadAll(io.LimitReader(body, maximum+1))
	if err != nil || int64(len(value)) > maximum {
		return nil, ErrInvalidWire
	}
	return value, nil
}

func decodeJSON(body []byte, target any) error { return decodeExact(body, target) }
func validIncident(incident Incident) bool {
	if !finiteNonnegative(incident.AtMS) || len(incident.Reasons) == 0 || len(incident.Reasons) > len(incidentReasons) {
		return false
	}
	for _, reason := range incident.Reasons {
		if _, allowed := incidentReasons[reason]; !allowed {
			return false
		}
	}
	return true
}
func authError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrInvalidWire) {
		jsonError(w, http.StatusConflict, "telemetry config no longer matches")
		return
	}
	jsonError(w, http.StatusUnauthorized, "telemetry authentication failed")
}
func jsonError(w http.ResponseWriter, status int, message string) {
	jsonResponse(w, status, map[string]string{"error": message})
}
func jsonResponse(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
