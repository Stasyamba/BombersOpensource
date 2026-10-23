package telemetry

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPRejectsMismatchedServerVersionInAggregateAndTrace(t *testing.T) {
	archive, receiver := newTestReceiver(t)
	defer func() { _ = archive.Close() }()
	window := validWindow()
	window.Labels.ServerVersion = "stale"
	body, _ := json.Marshal(window)
	aggregate := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(aggregate, httptest.NewRequest(http.MethodPost, "/api/telemetry/v1/aggregate", bytes.NewReader(body)))
	if aggregate.Code != http.StatusConflict {
		t.Fatalf("aggregate=%d %s", aggregate.Code, aggregate.Body.String())
	}
	trace := validTrace()
	trace.ServerVersion = "stale"
	wire, _ := json.Marshal(trace)
	requestBody, _ := json.Marshal(capabilityRequest{SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: trace.ClientRunID, BatchSeq: trace.BatchSeq, MatchID: trace.MatchID, ServerEpochID: trace.ServerEpochID, Incident: trace.Incident, Encoding: "identity", WireBytes: len(wire), WireSHA256: digest(wire)})
	capability := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(capability, httptest.NewRequest(http.MethodPost, "/api/telemetry/v1/trace-capability", bytes.NewReader(requestBody)))
	var response struct {
		Capability string `json:"capability"`
	}
	_ = json.Unmarshal(capability.Body.Bytes(), &response)
	upload := httptest.NewRequest(http.MethodPut, "/api/telemetry/v1/trace/"+response.Capability, bytes.NewReader(wire))
	upload.Header.Set("Content-Encoding", "identity")
	upload.Header.Set("X-Bombers-Telemetry-SHA256", digest(wire))
	stored := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(stored, upload)
	if stored.Code != http.StatusBadRequest {
		t.Fatalf("trace=%d %s", stored.Code, stored.Body.String())
	}
}
