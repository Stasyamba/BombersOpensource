package telemetry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type testAuthorizer struct{ telemetry, diagnostics int }

func (a *testAuthorizer) AuthorizeTelemetry(_ *http.Request, _ string) error {
	a.telemetry++
	return nil
}
func (a *testAuthorizer) AuthorizeDiagnostics(_ *http.Request) error { a.diagnostics++; return nil }

func TestHTTPAggregateReceiptAndClosedMetrics(t *testing.T) {
	archive, receiver := newTestReceiver(t)
	defer func() { _ = archive.Close() }()
	var actor ActorMetrics
	actor.ObserveStep(100, 600, 0, 25_000)
	actor.ObserveWriter(26_000, true)
	receiver.config.ActorMetrics = func() []ActorSnapshot { return []ActorSnapshot{actor.Snapshot()} }
	receiver.config.QuickBotShortfalls = func() uint64 { return 2 }
	window := validWindow()
	body, _ := json.Marshal(window)
	record := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(record, httptest.NewRequest(http.MethodPost, "/api/telemetry/v1/aggregate", bytes.NewReader(body)))
	if record.Code != http.StatusAccepted {
		t.Fatalf("aggregate=%d %s", record.Code, record.Body.String())
	}
	waitReceipt(t, archive, Key{Kind: KindAggregate, ClientRunID: window.ClientRunID, BatchSeq: window.BatchSeq})
	receipt := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(receipt, httptest.NewRequest(http.MethodGet, "/api/telemetry/v1/receipt/run-a/1", nil))
	if receipt.Code != http.StatusOK || !bytes.Contains(receipt.Body.Bytes(), []byte(`"stored"`)) {
		t.Fatalf("receipt=%d %s", receipt.Code, receipt.Body.String())
	}
	metrics := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/internal/telemetry/metrics", nil))
	if metrics.Code != http.StatusOK {
		t.Fatalf("metrics=%d %s", metrics.Code, metrics.Body.String())
	}
	for _, want := range []string{
		"bombers_telemetry_archive_stored_total 1",
		"bombers_telemetry_actor_step_seconds_bucket{le=\"0.001000\"} 1",
		"bombers_telemetry_actor_writer_seconds_bucket{le=\"+Inf\"} 1",
		"bombers_quick_bot_shortfall_rooms_total 2",
	} {
		if !bytes.Contains(metrics.Body.Bytes(), []byte(want)) {
			t.Fatalf("missing metric %q in %s", want, metrics.Body.String())
		}
	}
}

func TestHTTPTraceCapabilityBindsExactUploadDigest(t *testing.T) {
	archive, receiver := newTestReceiver(t)
	defer func() { _ = archive.Close() }()
	trace := validTrace()
	decoded, _ := json.Marshal(trace)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	_, _ = gz.Write(decoded)
	_ = gz.Close()
	wire := compressed.Bytes()
	requestBody, _ := json.Marshal(capabilityRequest{SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: trace.ClientRunID, BatchSeq: trace.BatchSeq, MatchID: trace.MatchID, ServerEpochID: trace.ServerEpochID, Incident: trace.Incident, Encoding: "gzip", WireBytes: len(wire), WireSHA256: digest(wire)})
	capability := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(capability, httptest.NewRequest(http.MethodPost, "/api/telemetry/v1/trace-capability", bytes.NewReader(requestBody)))
	if capability.Code != http.StatusOK {
		t.Fatalf("capability=%d %s", capability.Code, capability.Body.String())
	}
	var response struct {
		Capability string `json:"capability"`
	}
	_ = json.Unmarshal(capability.Body.Bytes(), &response)
	upload := httptest.NewRequest(http.MethodPut, "/api/telemetry/v1/trace/"+response.Capability, bytes.NewReader(wire))
	upload.Header.Set("Content-Encoding", "gzip")
	upload.Header.Set("X-Bombers-Telemetry-SHA256", digest(wire))
	stored := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(stored, upload)
	if stored.Code != http.StatusAccepted {
		t.Fatalf("upload=%d %s", stored.Code, stored.Body.String())
	}
	waitReceipt(t, archive, Key{Kind: KindTrace, ClientRunID: trace.ClientRunID, BatchSeq: trace.BatchSeq})
}

func newTestReceiver(t *testing.T) (*Archive, *Receiver) {
	t.Helper()
	archive, err := Open(archiveConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	auth := &testAuthorizer{}
	config := ServerConfig{Enabled: true, SchemaID: SchemaID, PolicyID: PolicyID, ServerVersion: "server", ServerEpochID: "epoch-a", ServerNowMS: 1, AggregateIntervalMS: 10_000, MaxAggregateBytes: 8 << 10, MaxTraceBytes: 64 << 10, MaxTraceDecodedBytes: 256 << 10, TraceIntervalMS: 60_000}
	limiter := NewLimiter(LimitConfig{ClientBytesSecond: 1 << 20, GlobalBytesSecond: 1 << 20, BurstBytes: 1 << 20, MaxClients: 4})
	receiver, err := NewHTTP(HTTPConfig{Archive: archive, AggregateLimiter: limiter, TraceLimiter: NewLimiter(LimitConfig{ClientBytesSecond: 1 << 20, GlobalBytesSecond: 1 << 20, BurstBytes: 1 << 20, MaxClients: 4}), Authorize: auth, ServerConfig: func() ServerConfig { return config }, Validation: ValidationConfig{CounterNames: map[string]struct{}{"delivery_queued": {}}, HistogramNames: map[string]struct{}{}}, CapabilityTTL: time.Minute, MaxCapabilities: 4, MaxCapabilityRequest: 2048})
	if err != nil {
		_ = archive.Close()
		t.Fatal(err)
	}
	return archive, receiver
}

func validWindow() AggregateWindow {
	return AggregateWindow{SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: "run-a", BatchSeq: 1, MatchID: "match", ServerEpochID: "epoch-a", ObservedStartMS: 0, ObservedEndMS: 10_000, Labels: Labels{ClientVersion: "client", ServerVersion: "server", DeviceClass: "desktop", InputKind: "keyboard", NetworkClass: "local", FrameMode: "60", Role: "player"}, Aggregate: Aggregate{QualityStartMS: 0, QualityEndMS: 10_000, Quality: validQuality(), Counters: map[string]uint64{"delivery_queued": 1}}}
}

func validTrace() IncidentTrace {
	return IncidentTrace{SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: "run-a", BatchSeq: 2, MatchID: "match", ServerEpochID: "epoch-a", ClientVersion: "client", ServerVersion: "server", Incident: Incident{AtMS: 5, Reasons: []string{"frame_gap"}}, StartMS: 0, EndMS: 10, Events: []TraceEvent{{AtMS: 5, Kind: "incident", Data: json.RawMessage(`{"size":1}`)}}}
}

func TestHTTPTraceCapabilityAcceptsFixedAdditionalIncidentReasons(t *testing.T) {
	for _, reason := range []string{"prediction_error", "manual"} {
		t.Run(reason, func(t *testing.T) {
			archive, receiver := newTestReceiver(t)
			defer func() { _ = archive.Close() }()
			trace := validTrace()
			trace.Incident = Incident{AtMS: 5.5, Reasons: []string{reason}}
			wire, _ := json.Marshal(trace)
			requestBody, _ := json.Marshal(capabilityRequest{SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: trace.ClientRunID, BatchSeq: trace.BatchSeq, MatchID: trace.MatchID, ServerEpochID: trace.ServerEpochID, Incident: trace.Incident, Encoding: "identity", WireBytes: len(wire), WireSHA256: digest(wire)})
			response := httptest.NewRecorder()
			receiver.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/telemetry/v1/trace-capability", bytes.NewReader(requestBody)))
			if response.Code != http.StatusOK {
				t.Fatalf("capability=%d %s", response.Code, response.Body.String())
			}
		})
	}
}
