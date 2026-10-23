package telemetry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"
)

func TestDecodeAggregateValidatesClosedQualityBinsAndWhitelists(t *testing.T) {
	window := AggregateWindow{
		SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: "run-a", BatchSeq: 1, MatchID: "match", ServerEpochID: "epoch-a",
		ObservedStartMS: 0, ObservedEndMS: 10_000,
		Labels:    Labels{ClientVersion: "client", ServerVersion: "untrusted", DeviceClass: "desktop", InputKind: "keyboard", NetworkClass: "local", FrameMode: "60", Role: "player"},
		Aggregate: Aggregate{QualityStartMS: 0, QualityEndMS: 10_000, Quality: validQuality(), Counters: map[string]uint64{"delivery_queued": 1}, Histograms: []Histogram{{Name: "input_apply_ms", Ownership: "own", Unit: "milliseconds", Bounds: []float64{10}, BucketCounts: []uint64{1, 1}, Count: 2, Sum: 15, Max: 10}}},
	}
	body, err := json.Marshal(window)
	if err != nil {
		t.Fatal(err)
	}
	config := ValidationConfig{CounterNames: map[string]struct{}{"delivery_queued": {}}, HistogramNames: map[string]struct{}{"own.input_apply_ms": {}}}
	if _, err := DecodeAggregate(body, config); err != nil {
		t.Fatalf("valid aggregate: %v", err)
	}
	window.Aggregate.Quality.EligibleMS++
	body, _ = json.Marshal(window)
	if _, err := DecodeAggregate(body, config); err == nil {
		t.Fatal("inconsistent quality totals accepted")
	}
}

func TestDecodeTraceBoundsDecompressionAndExactSchema(t *testing.T) {
	trace := IncidentTrace{SchemaID: SchemaID, PolicyID: PolicyID, ClientRunID: "run-a", BatchSeq: 2, MatchID: "match", ServerEpochID: "epoch-a", ClientVersion: "client", ServerVersion: "untrusted", Incident: Incident{AtMS: 5, Reasons: []string{"frame_gap"}}, StartMS: 0, EndMS: 10, Events: []TraceEvent{{AtMS: 5, Kind: "incident", Data: json.RawMessage(`{"size":1}`)}}}
	raw, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if got, decoded, err := DecodeTrace(compressed.Bytes(), "gzip", len(raw)); err != nil || got.BatchSeq != trace.BatchSeq || !bytes.Equal(decoded, raw) {
		t.Fatalf("trace=%+v decoded=%d err=%v", got, len(decoded), err)
	}
	if _, _, err := DecodeTrace(compressed.Bytes(), "gzip", len(raw)-1); err == nil {
		t.Fatal("decompression limit accepted")
	}
}

func validQuality() QualityTotals {
	return QualityTotals{GoodMS: 8_000, BadMS: 1_000, UnknownMS: 1_000, EligibleMS: 10_000, ReasonCounts: map[string]uint64{"frame_gap": 0, "visible_jump": 0, "render_hold": 0, "input_late": 1, "stale_world": 0, "path_violation": 0}}
}

func TestValidateTraceAppliesCheckpointSpecificDataBound(t *testing.T) {
	trace := validTrace()
	trace.Events = []TraceEvent{{AtMS: 5, Kind: "checkpoint", Data: json.RawMessage(`"` + string(bytes.Repeat([]byte("x"), (128<<10)-2)) + `"`)}}
	if err := ValidateTrace(trace); err != nil {
		t.Fatalf("checkpoint boundary: %v", err)
	}
	trace.Events[0].Data = json.RawMessage(`"` + string(bytes.Repeat([]byte("x"), (128<<10)-1)) + `"`)
	if err := ValidateTrace(trace); err == nil {
		t.Fatal("oversized checkpoint accepted")
	}
	trace.Events = []TraceEvent{{AtMS: 5, Kind: "render", Data: json.RawMessage(`"` + string(bytes.Repeat([]byte("x"), (16<<10)-1)) + `"`)}}
	if err := ValidateTrace(trace); err == nil {
		t.Fatal("oversized ordinary event accepted")
	}
}
