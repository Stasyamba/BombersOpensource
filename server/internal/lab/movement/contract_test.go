package movement_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	labmovement "github.com/Stasyamba/BombersOpensource/server/internal/lab/movement"
)

func TestExperimentInput_L01UsesExpectationFreeStringIntegerJSON(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "L01", "movement-lab.input.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read L01 input: %v", err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "expected") {
		t.Fatal("Go-visible L01 input contains an expected result")
	}

	var input labmovement.ExperimentInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatalf("decode L01 input: %v", err)
	}
	if input.Map.CoordinateUnitsPerCell != "40000" || input.Movement.SpeedUnitsPerSecond != "100000" {
		t.Fatalf("string-integer geometry mismatch: cell=%q speed=%q", input.Map.CoordinateUnitsPerCell, input.Movement.SpeedUnitsPerSecond)
	}
	if input.ConstantRTT.ProfileID != "l01-constant-rtt-60ms-v1" || input.ConstantRTT.OneWayDelayMS != "30" || input.ConstantRTT.InputEventToleranceMS != "25" {
		t.Fatalf("constant RTT profile mismatch: id=%q one-way=%q input-tolerance=%q", input.ConstantRTT.ProfileID, input.ConstantRTT.OneWayDelayMS, input.ConstantRTT.InputEventToleranceMS)
	}
	if input.TemporalPolicy.ID != "l01-b0-causal-step-v1" || input.TemporalPolicy.ServerStepUS != "25000" ||
		input.TemporalPolicy.HorizonUS != "500000" || input.TemporalPolicy.HoldbackUS != "0" ||
		input.TemporalPolicy.IntervalCursor.SegmentQuantumUS != "25000" ||
		input.TemporalPolicy.IntervalCursor.MaxPendingRemainingUS != "200000" {
		t.Fatalf("temporal experiment policy mismatch: %+v", input.TemporalPolicy)
	}
	if len(input.Baseline.Intervals) != 5 || len(input.ConstantRTT.Delivery) != 5 || len(input.Faulted.Intervals) != 7 || len(input.Faulted.Delivery) != 10 {
		t.Fatalf("trace shape mismatch: baseline=%d constant=%d faulted=%d delivery=%d", len(input.Baseline.Intervals), len(input.ConstantRTT.Delivery), len(input.Faulted.Intervals), len(input.Faulted.Delivery))
	}
	for _, interval := range append(append([]labmovement.InputInterval(nil), input.Baseline.Intervals...), input.Faulted.Intervals...) {
		if interval.ID == "" || interval.Cursor == "" || interval.DurationUS == "" {
			t.Fatalf("interval lacks typed identity/cursor/duration: %+v", interval)
		}
	}
}

func TestExperimentReceipt_L01EncodesTypedAuthoritativeSamplesAndCursor(t *testing.T) {
	receipt := labmovement.ExperimentReceipt{
		WireIdentity: labmovement.WireIdentity{
			RunID: "run-1", VariantID: "b-interval-cursor-40-20",
			Trace: labmovement.TraceIdentity{MapID: "map", InputTraceID: "input", NetworkTraceID: "network"},
		},
		Connections:   "3",
		FinalizedAtUS: "500000",
		AuthoritativeSamples: labmovement.AuthoritativeSamples{
			Baseline:    labmovement.AuthoritativeTrack{ScenarioID: "baseline", Samples: []labmovement.AuthoritativeSample{{ReferenceID: "baseline-start", AtUS: "0", Position: labmovement.Point{X: "0", Y: "0"}}}},
			ConstantRTT: labmovement.AuthoritativeTrack{ScenarioID: "constant-rtt", Endpoint: labmovement.Point{X: "5000", Y: "40000"}},
			Faulted:     labmovement.AuthoritativeTrack{ScenarioID: "faulted", Endpoint: labmovement.Point{X: "15000", Y: "0"}},
		},
		ScenarioBudgets: []labmovement.ScenarioBudget{{ScenarioID: "constant-rtt", StartedAtUS: "0", EndedAtUS: "500000", ServerElapsedUS: "500000", AppliedInputUS: "25000"}},
		Acknowledgements: []labmovement.Acknowledgement{{
			Policy: labmovement.InputPolicyIntervalCursor, ScenarioID: "faulted", DeliveryID: "d-right-delay", IntervalID: "f-right-main", InputEpoch: "fault-e1", ConnectionEpoch: "server-e1", Effect: "applied", Final: true,
			ReceivedAtUS: "30000", DecidedAtUS: "50000", AppliedDurationUS: "25000",
			ProcessedSegments: []labmovement.ProcessedCursor{{InputEpoch: "fault-e1", Cursor: "1", IntervalID: "f-right-main", SegmentID: "f-right-main:0", AppliedDurationUS: "25000"}},
		}},
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatalf("encode L01 receipt: %v", err)
	}
	encoded := string(raw)
	for _, required := range []string{`"connections":"3"`, `"authoritative_samples"`, `"final":true`, `"received_at_us":"30000"`, `"decided_at_us":"50000"`, `"segment_id":"f-right-main:0"`, `"applied_duration_us":"25000"`} {
		if !strings.Contains(encoded, required) {
			t.Errorf("receipt lacks %s: %s", required, encoded)
		}
	}
}
