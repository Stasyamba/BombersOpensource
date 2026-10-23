package movement

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

func TestConfiguredDeliveryLabelsAreMetamorphic(t *testing.T) {
	inputPath := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "L01", "movement-lab.input.json")
	original, err := readInput(inputPath)
	if err != nil {
		t.Fatalf("read input: %v", err)
	}
	renamed := cloneExperimentInput(t, original)
	for index := range renamed.Faulted.Delivery {
		renamed.Faulted.Delivery[index].ID = "renamed-" + renamed.Faulted.Delivery[index].ID
	}
	if original.Faulted.Delivery[0].ID == renamed.Faulted.Delivery[0].ID {
		t.Fatal("metamorphic calibration did not rename delivery labels")
	}

	for _, variant := range original.Variants {
		originalOutcomes := applyFaultTrace(t, original, variant.ID)
		renamedOutcomes := applyFaultTrace(t, renamed, variant.ID)
		if !reflect.DeepEqual(originalOutcomes, renamedOutcomes) {
			t.Errorf("delivery labels selected %s outcomes:\noriginal=%+v\nrenamed=%+v", variant.InputPolicy, originalOutcomes, renamedOutcomes)
		}
	}
}

func TestTemporalExperimentPolicyIsRequiredAndValidated(t *testing.T) {
	inputPath := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "L01", "movement-lab.input.json")
	valid, err := readInput(inputPath)
	if err != nil {
		t.Fatalf("read input: %v", err)
	}
	if _, err := newPreparedInput(valid); err != nil {
		t.Fatalf("valid B0 policy rejected: %v", err)
	}

	cases := map[string]func(*ExperimentInput){
		"missing-id":        func(input *ExperimentInput) { input.TemporalPolicy.ID = "" },
		"zero-step":         func(input *ExperimentInput) { input.TemporalPolicy.ServerStepUS = "0" },
		"wrong-horizon":     func(input *ExperimentInput) { input.TemporalPolicy.HorizonUS = "0" },
		"negative-holdback": func(input *ExperimentInput) { input.TemporalPolicy.HoldbackUS = "-1" },
		"wrong-quantum":     func(input *ExperimentInput) { input.TemporalPolicy.IntervalCursor.SegmentQuantumUS = "0" },
		"missing-window":    func(input *ExperimentInput) { input.TemporalPolicy.IntervalCursor.MaxPendingRemainingUS = "0" },
		"banked-empty-head": func(input *ExperimentInput) {
			input.TemporalPolicy.IntervalCursor.EmptyHeadPolicy = "bank-unused-budget"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := cloneExperimentInput(t, valid)
			mutate(&input)
			if _, err := newPreparedInput(input); err == nil {
				t.Fatal("invalid temporal experiment policy accepted")
			}
		})
	}
}

type semanticOutcome struct {
	Kind               string
	Effect             AcknowledgementEffect
	AppliedDurationUS  Decimal
	ProcessedDurations []Decimal
	CompleteFlags      []bool
}

func applyFaultTrace(t *testing.T, input ExperimentInput, variantID string) []semanticOutcome {
	t.Helper()
	prepared, err := newPreparedInput(input)
	if err != nil {
		t.Fatalf("prepare input: %v", err)
	}
	run := newExperimentRun(prepared, "metamorphic-run", variantID)
	item := &client{actorID: "hero-a", epoch: "server-e1"}
	result := make([]semanticOutcome, 0, len(input.Faulted.Delivery))
	for _, delivery := range input.Faulted.Delivery {
		if delivery.IntervalID == "" || delivery.Kind == "drop" {
			continue
		}
		interval, found := findInterval(input.Faulted.Intervals, delivery.IntervalID)
		if !found {
			t.Fatalf("delivery %q references unknown interval %q", delivery.ID, delivery.IntervalID)
		}
		ack, _ := run.applyFaultedLocked(item, intervalMessage{
			ScenarioID: "faulted", DeliveryID: delivery.ID, InputEpoch: delivery.InputEpoch, Interval: interval,
		})
		outcome := semanticOutcome{Kind: delivery.Kind, Effect: ack.Effect, AppliedDurationUS: ack.AppliedDurationUS}
		for _, segment := range ack.ProcessedSegments {
			outcome.ProcessedDurations = append(outcome.ProcessedDurations, segment.AppliedDurationUS)
			outcome.CompleteFlags = append(outcome.CompleteFlags, segment.Complete)
		}
		result = append(result, outcome)
	}
	return result
}

func cloneExperimentInput(t *testing.T, input ExperimentInput) ExperimentInput {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode input clone: %v", err)
	}
	var result ExperimentInput
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode input clone: %v", err)
	}
	return result
}
