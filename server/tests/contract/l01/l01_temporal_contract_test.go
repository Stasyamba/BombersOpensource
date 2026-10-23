package l01_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	labmovement "github.com/Stasyamba/BombersOpensource/server/internal/lab/movement"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestReceiveTimeUsesControlledServerClockAndLiveHistory(t *testing.T) {
	clock := &controlledClock{}
	server := startControlledLab(t, clock)
	client := connectController(t, server.endpoint, server.input, "receive-clock-live-history", "a-receive-time-40-20")

	writeJSON(t, client, map[string]any{
		"type": "lab.run.start", "actor_id": "hero-a", "run_id": "receive-clock-live-history",
		"variant_id": "a-receive-time-40-20", "trace": server.input.Identity,
	})
	readType(t, client, "lab.init")

	clock.Set(100_000)
	first := server.input.Baseline.Intervals[0]
	writeInterval(t, client, server.input, "receive-clock-live-history", "a-receive-time-40-20", server.input.ConstantRTT.Delivery[0].ID, first)
	firstObservation := readAckAndSnapshot(t, client)
	assertServerObservation(t, firstObservation, 100_000, labmovement.Point{X: "0", Y: "0"})

	clock.Set(300_000)
	second := server.input.Baseline.Intervals[1]
	writeInterval(t, client, server.input, "receive-clock-live-history", "a-receive-time-40-20", server.input.ConstantRTT.Delivery[1].ID, second)
	secondObservation := readAckAndSnapshot(t, client)
	assertServerObservation(t, secondObservation, 300_000, labmovement.Point{X: "20000", Y: "0"})

	if len(secondObservation.Snapshot.Opponent.Path) == 0 {
		t.Fatal("second live snapshot has no authoritative path")
	}
	terminal := secondObservation.Snapshot.Opponent.Path[len(secondObservation.Snapshot.Opponent.Path)-1]
	if terminal.To != (labmovement.Point{X: "20000", Y: "0"}) || terminal.ToUS != "300000" {
		t.Fatalf("authoritative path is not live receive-time history: terminal=%+v", terminal)
	}
}

func TestChangedAllowedDelayChangesReceiveTimeOutcome(t *testing.T) {
	input := loadExperimentInput(t)
	changed := cloneInput(t, input)
	changed.ConstantRTT.Delivery[1].ReleaseAfterMS = "730"

	originalPosition := observeSecondPosition(t, input, 300_000, "original-delay")
	changedPosition := observeSecondPosition(t, changed, 400_000, "changed-delay")
	if originalPosition != (labmovement.Point{X: "20000", Y: "0"}) {
		t.Fatalf("original controlled delay position=%+v want=(20000,0)", originalPosition)
	}
	if changedPosition != (labmovement.Point{X: "30000", Y: "0"}) {
		t.Fatalf("changed controlled delay position=%+v want=(30000,0)", changedPosition)
	}
	if originalPosition == changedPosition {
		t.Fatal("changed receive schedule did not change live authoritative outcome")
	}
}

func TestB0UsesElapsedStepsObservedDisconnectAndChangedBatchTrace(t *testing.T) {
	original := loadExperimentInput(t)
	addConflictDelivery(&original, 175)
	changed := cloneInput(t, original)
	setRelease(t, &changed, "d-left-batch", 150)
	setRelease(t, &changed, "d-down-batch", 150)
	setRelease(t, &changed, "d-down-jitter", 190)
	setRelease(t, &changed, "d-left-replay", 195)
	setRelease(t, &changed, "d-left-conflict", 200)
	setRelease(t, &changed, "d-close-e1", 225)
	setRelease(t, &changed, "d-open-e2", 275)
	setRelease(t, &changed, "d-late-old-epoch", 295)
	setRelease(t, &changed, "d-stop-e2", 305)

	originalReceipt := runB0Trace(t, original, "b0-original")
	changedReceipt := runB0Trace(t, changed, "b0-changed")
	assertB0Receipt(t, originalReceipt, 150_000, 15_000, 350_000, 120_000, 200_000, 200_000)
	assertB0Receipt(t, changedReceipt, 175_000, 17_500, 350_000, 150_000, 225_000, 175_000)
}

func TestB0PendingWindowBoundary(t *testing.T) {
	for _, test := range []struct {
		name       string
		durationUS labmovement.Decimal
		expired    bool
	}{
		{name: "below", durationUS: "75000", expired: false},
		{name: "equal", durationUS: "100000", expired: false},
		{name: "above", durationUS: "125000", expired: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := loadExperimentInput(t)
			input.Faulted.Intervals = append(input.Faulted.Intervals, labmovement.InputInterval{
				ID: "f-window-candidate", InputEpoch: "fault-e1", Cursor: "2", DurationUS: test.durationUS, Held: []string{"down"},
			})
			input.Faulted.Delivery = append(input.Faulted.Delivery,
				labmovement.DeliveryInstruction{ID: "d-head-repeat", Kind: "repeat", IntervalID: "f-right-main", ReleaseAfterMS: "30", InputEpoch: "fault-e1"},
				labmovement.DeliveryInstruction{ID: "d-window-candidate", Kind: "normal", IntervalID: "f-window-candidate", ReleaseAfterMS: "150", InputEpoch: "fault-e1"},
			)
			clock := &controlledClock{}
			server := startControlledLabInput(t, clock, input)
			client := connectController(t, server.endpoint, input, "b0-window-"+test.name, "b-interval-cursor-40-20")
			writeJSON(t, client, map[string]any{
				"type": "lab.scenario.start", "actor_id": "hero-a", "scenario_id": "faulted",
				"run_id": "b0-window-" + test.name, "variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
			})
			readType(t, client, "lab.init")
			pump := startMessagePump(client)
			clock.Set(30_000)
			sendFaultDelivery(t, client, input, "b0-window-"+test.name, "d-right-delay")
			sendFaultDelivery(t, client, input, "b0-window-"+test.name, "d-head-repeat")
			waitServerBarrier(t, pump, client, input, "b0-window-"+test.name, "hero-a", "release-d-head-repeat", "", 30_000)
			pump.assertNoTerminal(t, []string{"d-right-delay"})
			duplicate, found := pump.terminalAcknowledgement("d-head-repeat")
			if !found || duplicate.Effect != labmovement.AcknowledgementDuplicateIgnored {
				t.Fatalf("exact duplicate changed pending-window accounting: found=%v ack=%+v", found, duplicate)
			}

			clock.Set(150_000)
			sendFaultDelivery(t, client, input, "b0-window-"+test.name, "d-window-candidate")
			waitServerBarrier(t, pump, client, input, "b0-window-"+test.name, "hero-a", "release-d-window-candidate", "", 150_000)
			ack, found := pump.terminalAcknowledgement("d-window-candidate")
			if test.expired {
				if !found || ack.Effect != labmovement.AcknowledgementWindowExpired ||
					ack.ReceivedAtUS != "150000" || ack.DecidedAtUS != "150000" {
					t.Errorf("above-window interval was not refused at actual receive time: found=%v ack=%+v", found, ack)
				}
				return
			}
			if found {
				t.Fatalf("%s-window interval became terminal before its cursor was processed: %+v", test.name, ack)
			}

			clock.Set(500_000)
			waitServerBarrier(t, pump, client, input, "b0-window-"+test.name, "hero-a", "window-horizon", "", 500_000)
			writeJSON(t, client, map[string]any{
				"type": "lab.run.finalize", "actor_id": "hero-a", "scenario_id": "faulted",
				"run_id": "b0-window-" + test.name, "variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
			})
			receipt := pump.readReceipt(t)
			duplicateReceipt := findAcknowledgement(t, receipt, "d-head-repeat")
			if duplicateReceipt.Effect != labmovement.AcknowledgementDuplicateIgnored || duplicateReceipt.AppliedDurationUS != "0" ||
				len(duplicateReceipt.ProcessedSegments) != 0 {
				t.Errorf("exact duplicate consumed pending-window capacity: %+v", duplicateReceipt)
			}
			accepted := findAcknowledgement(t, receipt, "d-window-candidate")
			if accepted.Effect != labmovement.AcknowledgementApplied || !accepted.Final ||
				accepted.AppliedDurationUS != test.durationUS || !anyComplete(accepted.ProcessedSegments) {
				t.Errorf("%s-window interval was not admitted and fully processed: %+v", test.name, accepted)
			}
		})
	}
}

func TestB0RejectsOriginalSixHundredMillisecondIntervalAtAdmission(t *testing.T) {
	input := loadExperimentInput(t)
	input.Faulted.Intervals = append(input.Faulted.Intervals, labmovement.InputInterval{
		ID: "f-right-over-window", InputEpoch: "fault-e1", Cursor: "1", DurationUS: "600000", Held: []string{"right"},
	})
	input.Faulted.Delivery = append(input.Faulted.Delivery, labmovement.DeliveryInstruction{
		ID: "d-right-over-window", Kind: "normal", IntervalID: "f-right-over-window", ReleaseAfterMS: "30", InputEpoch: "fault-e1",
	})
	clock := &controlledClock{}
	server := startControlledLabInput(t, clock, input)
	client := connectController(t, server.endpoint, input, "b0-six-hundred-over-window", "b-interval-cursor-40-20")
	writeJSON(t, client, map[string]any{
		"type": "lab.scenario.start", "actor_id": "hero-a", "scenario_id": "faulted",
		"run_id": "b0-six-hundred-over-window", "variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
	})
	readType(t, client, "lab.init")
	pump := startMessagePump(client)
	clock.Set(30_000)
	sendFaultDelivery(t, client, input, "b0-six-hundred-over-window", "d-right-over-window")
	waitServerBarrier(t, pump, client, input, "b0-six-hundred-over-window", "hero-a", "release-d-right-over-window", "", 30_000)
	ack, found := pump.terminalAcknowledgement("d-right-over-window")
	if !found || ack.Effect != labmovement.AcknowledgementWindowExpired || ack.ReceivedAtUS != "30000" ||
		ack.DecidedAtUS != "30000" {
		t.Fatalf("600000 us interval was not rejected immediately at admission: found=%v ack=%+v", found, ack)
	}
}

func runB0Trace(t *testing.T, input labmovement.ExperimentInput, runID string) labmovement.ExperimentReceipt {
	t.Helper()
	clock := &controlledClock{}
	server := startControlledLabInput(t, clock, input)
	client := connectController(t, server.endpoint, server.input, runID, "b-interval-cursor-40-20")
	observer := connectActor(t, server.endpoint, server.input, runID, "b-interval-cursor-40-20", "hero-b")
	writeJSON(t, client, map[string]any{
		"type": "lab.scenario.start", "actor_id": "hero-a", "scenario_id": "faulted",
		"run_id": runID, "variant_id": "b-interval-cursor-40-20", "trace": server.input.Identity,
	})
	readType(t, client, "lab.init")
	pump := startMessagePump(client)
	observerPump := startMessagePump(observer)

	for _, group := range [][]string{
		{"d-right-delay"}, {"d-left-batch", "d-down-batch"}, {"d-down-jitter"}, {"d-left-replay"}, {"d-left-conflict"},
	} {
		instruction := findDelivery(t, input, group[0])
		clock.Set(mustInt64(t, instruction.ReleaseAfterMS) * 1000)
		for _, deliveryID := range group {
			if deliveryID == "d-left-conflict" {
				sendFaultConflict(t, client, input, runID, deliveryID)
			} else {
				sendFaultDelivery(t, client, input, runID, deliveryID)
			}
		}
		waitServerBarrier(t, observerPump, observer, input, runID, "hero-b", "release-"+group[0], "", mustInt64(t, instruction.ReleaseAfterMS)*1000)
	}
	pump.assertNoTerminal(t, []string{"d-right-delay", "d-down-jitter"})

	closeInstruction := findDelivery(t, input, "d-close-e1")
	clock.Set(mustInt64(t, closeInstruction.ReleaseAfterMS) * 1000)
	if err := client.Close(websocket.StatusNormalClosure, "controlled disconnect"); err != nil {
		t.Fatalf("close controlled client: %v", err)
	}
	waitServerBarrier(t, observerPump, observer, input, runID, "hero-b", "observed-close", "server-e1", mustInt64(t, closeInstruction.ReleaseAfterMS)*1000)

	openInstruction := findDelivery(t, input, "d-open-e2")
	clock.Set(mustInt64(t, openInstruction.ReleaseAfterMS) * 1000)
	reconnected := connectController(t, server.endpoint, server.input, runID, "b-interval-cursor-40-20")
	reconnectedPump := startMessagePump(reconnected)
	sendAtConfiguredTime(t, clock, reconnected, input, runID, "d-late-old-epoch")
	waitServerBarrier(t, reconnectedPump, reconnected, input, runID, "hero-a", "release-d-late-old-epoch", "", mustInt64(t, findDelivery(t, input, "d-late-old-epoch").ReleaseAfterMS)*1000)
	sendAtConfiguredTime(t, clock, reconnected, input, runID, "d-stop-e2")
	waitServerBarrier(t, reconnectedPump, reconnected, input, runID, "hero-a", "release-d-stop-e2", "", mustInt64(t, findDelivery(t, input, "d-stop-e2").ReleaseAfterMS)*1000)

	clock.Set(mustInt64(t, input.TemporalPolicy.HorizonUS))
	writeJSON(t, reconnected, map[string]any{
		"type": "lab.run.finalize", "actor_id": "hero-a", "scenario_id": "faulted",
		"run_id": runID, "variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
	})
	return reconnectedPump.readReceipt(t)
}

func addConflictDelivery(input *labmovement.ExperimentInput, atMS int64) {
	input.Faulted.Delivery = append(input.Faulted.Delivery, labmovement.DeliveryInstruction{
		ID: "d-left-conflict", Kind: "conflict", IntervalID: "f-reverse-left",
		ReleaseAfterMS: labmovement.Decimal(fmt.Sprint(atMS)), InputEpoch: "fault-e1",
	})
}

type messagePump struct {
	messages chan json.RawMessage
	errors   chan error
	history  []json.RawMessage
}

func startMessagePump(conn *websocket.Conn) *messagePump {
	pump := &messagePump{messages: make(chan json.RawMessage, 64), errors: make(chan error, 1)}
	go func() {
		for {
			var raw json.RawMessage
			if err := wsjson.Read(context.Background(), conn, &raw); err != nil {
				pump.errors <- err
				return
			}
			pump.messages <- append(json.RawMessage(nil), raw...)
		}
	}()
	return pump
}

func waitServerBarrier(t *testing.T, pump *messagePump, conn *websocket.Conn, input labmovement.ExperimentInput, runID, actorID, barrierID, closeEpoch string, expectedAtUS int64) {
	t.Helper()
	writeJSON(t, conn, map[string]any{
		"type": "lab.barrier", "actor_id": actorID, "run_id": runID,
		"variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
		"barrier_id": barrierID, "wait_for_close_epoch": closeEpoch,
	})
	for {
		raw := pump.next(t)
		var message labmovement.BarrierObserved
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatalf("decode barrier observation: %v", err)
		}
		if message.Type != "lab.barrier.observed" || message.BarrierID != barrierID {
			continue
		}
		if message.ActorID != actorID || message.RunID != runID || message.VariantID != "b-interval-cursor-40-20" ||
			message.Trace != input.Identity || message.ConnectionEpoch == "" {
			t.Fatalf("barrier %q has wrong provenance: %+v", barrierID, message)
		}
		if message.ObservedAtUS != labmovement.Decimal(fmt.Sprint(expectedAtUS)) {
			t.Fatalf("barrier %q observed at %q, not current controlled clock", barrierID, message.ObservedAtUS)
		}
		if closeEpoch != "" && message.ObservedCloseEpoch != closeEpoch {
			t.Fatalf("barrier %q did not observe close epoch %q: %+v", barrierID, closeEpoch, message)
		}
		return
	}
}

func (pump *messagePump) next(t *testing.T) json.RawMessage {
	t.Helper()
	select {
	case raw := <-pump.messages:
		pump.history = append(pump.history, raw)
		return raw
	case err := <-pump.errors:
		t.Fatalf("message pump stopped before barrier: %v", err)
	case <-time.After(time.Second):
		t.Fatal("server did not acknowledge controlled barrier")
	}
	return nil
}

func (pump *messagePump) assertNoTerminal(t *testing.T, deliveryIDs []string) {
	t.Helper()
	tracked := make(map[string]bool, len(deliveryIDs))
	for _, deliveryID := range deliveryIDs {
		tracked[deliveryID] = true
	}
	for _, raw := range pump.history {
		var message struct {
			Type            string `json:"type"`
			Acknowledgement struct {
				DeliveryID string `json:"delivery_id"`
				Final      bool   `json:"final"`
			} `json:"acknowledgement"`
		}
		if json.Unmarshal(raw, &message) == nil && message.Type == "lab.ack" &&
			tracked[message.Acknowledgement.DeliveryID] && message.Acknowledgement.Final {
			t.Errorf("terminal acknowledgement %q arrived before observed disconnect", message.Acknowledgement.DeliveryID)
		}
	}
}

func (pump *messagePump) terminalAcknowledgement(deliveryID string) (labmovement.TransportAcknowledgement, bool) {
	for _, raw := range pump.history {
		var message struct {
			Type            string                               `json:"type"`
			Acknowledgement labmovement.TransportAcknowledgement `json:"acknowledgement"`
		}
		if json.Unmarshal(raw, &message) == nil && message.Type == "lab.ack" &&
			message.Acknowledgement.DeliveryID == deliveryID && message.Acknowledgement.Final {
			return message.Acknowledgement, true
		}
	}
	return labmovement.TransportAcknowledgement{}, false
}

func (pump *messagePump) readReceipt(t *testing.T) labmovement.ExperimentReceipt {
	t.Helper()
	for {
		raw := pump.next(t)
		var message struct {
			Type    string                        `json:"type"`
			Receipt labmovement.ExperimentReceipt `json:"receipt"`
		}
		if json.Unmarshal(raw, &message) == nil && message.Type == "lab.receipt" {
			return message.Receipt
		}
	}
}

func setRelease(t *testing.T, input *labmovement.ExperimentInput, deliveryID string, atMS int64) {
	t.Helper()
	for index := range input.Faulted.Delivery {
		if input.Faulted.Delivery[index].ID == deliveryID {
			input.Faulted.Delivery[index].ReleaseAfterMS = labmovement.Decimal(fmt.Sprint(atMS))
			return
		}
	}
	t.Fatalf("delivery %q not found", deliveryID)
}

func findDelivery(t *testing.T, input labmovement.ExperimentInput, deliveryID string) labmovement.DeliveryInstruction {
	t.Helper()
	for _, delivery := range input.Faulted.Delivery {
		if delivery.ID == deliveryID {
			return delivery
		}
	}
	t.Fatalf("delivery %q not found", deliveryID)
	return labmovement.DeliveryInstruction{}
}

func sendAtConfiguredTime(t *testing.T, clock *controlledClock, conn *websocket.Conn, input labmovement.ExperimentInput, runID, deliveryID string) {
	t.Helper()
	delivery := findDelivery(t, input, deliveryID)
	clock.Set(mustInt64(t, delivery.ReleaseAfterMS) * 1000)
	sendFaultDelivery(t, conn, input, runID, deliveryID)
}

func sendFaultDelivery(t *testing.T, conn *websocket.Conn, input labmovement.ExperimentInput, runID, deliveryID string) {
	t.Helper()
	delivery := findDelivery(t, input, deliveryID)
	var interval labmovement.InputInterval
	found := false
	for _, candidate := range input.Faulted.Intervals {
		if candidate.ID == delivery.IntervalID {
			interval, found = candidate, true
			break
		}
	}
	if !found {
		t.Fatalf("delivery %q references missing interval %q", deliveryID, delivery.IntervalID)
	}
	writeJSON(t, conn, map[string]any{
		"type": "lab.input.interval", "actor_id": "hero-a", "scenario_id": "faulted",
		"delivery_id": delivery.ID, "input_epoch": delivery.InputEpoch, "interval": interval,
		"client_timestamp_us": input.Movement.MaliciousClientTimestamp,
		"run_id":              runID, "variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
	})
}

func sendFaultConflict(t *testing.T, conn *websocket.Conn, input labmovement.ExperimentInput, runID, deliveryID string) {
	t.Helper()
	delivery := findDelivery(t, input, deliveryID)
	interval := labmovement.InputInterval{
		ID: "f-reverse-left", InputEpoch: "fault-e1", Cursor: "2", DurationUS: "200000", Held: []string{"right"},
	}
	writeJSON(t, conn, map[string]any{
		"type": "lab.input.interval", "actor_id": "hero-a", "scenario_id": "faulted",
		"delivery_id": delivery.ID, "input_epoch": delivery.InputEpoch, "interval": interval,
		"client_timestamp_us": input.Movement.MaliciousClientTimestamp,
		"run_id":              runID, "variant_id": "b-interval-cursor-40-20", "trace": input.Identity,
	})
}

func findBudget(t *testing.T, receipt labmovement.ExperimentReceipt, scenario string) labmovement.ScenarioBudget {
	t.Helper()
	for _, budget := range receipt.ScenarioBudgets {
		if budget.ScenarioID == scenario {
			return budget
		}
	}
	t.Fatalf("scenario budget %q not found", scenario)
	return labmovement.ScenarioBudget{}
}

func findAcknowledgement(t *testing.T, receipt labmovement.ExperimentReceipt, deliveryID string) labmovement.Acknowledgement {
	t.Helper()
	for _, acknowledgement := range receipt.Acknowledgements {
		if acknowledgement.DeliveryID == deliveryID {
			return acknowledgement
		}
	}
	t.Fatalf("acknowledgement %q not found", deliveryID)
	return labmovement.Acknowledgement{}
}

func sumSegments(segments []labmovement.ProcessedCursor) int64 {
	var total int64
	for _, segment := range segments {
		value, _ := strconv.ParseInt(string(segment.AppliedDurationUS), 10, 64)
		total += value
	}
	return total
}

func anyComplete(segments []labmovement.ProcessedCursor) bool {
	for _, segment := range segments {
		if segment.Complete {
			return true
		}
	}
	return false
}

func mustInt64(t *testing.T, value labmovement.Decimal) int64 {
	t.Helper()
	result, err := strconv.ParseInt(string(value), 10, 64)
	if err != nil {
		t.Fatalf("parse %q: %v", value, err)
	}
	return result
}

func assertB0Receipt(t *testing.T, receipt labmovement.ExperimentReceipt, headAppliedUS, endpointX, totalAppliedUS, batchAtUS, closeAtUS, stopAppliedUS int64) {
	t.Helper()
	if receipt.Variant.InputPolicy != labmovement.InputPolicyIntervalCursor {
		t.Fatalf("receipt policy=%q", receipt.Variant.InputPolicy)
	}
	budget := findBudget(t, receipt, "faulted")
	if budget.StartedAtUS != "0" || budget.EndedAtUS != "500000" || budget.ServerElapsedUS != "500000" ||
		budget.AppliedInputUS != labmovement.Decimal(fmt.Sprint(totalAppliedUS)) || receipt.FinalizedAtUS != "500000" {
		t.Errorf("B0 clocks not separated: budget=%+v", budget)
	}
	if receipt.AuthoritativeSamples.Faulted.Endpoint != (labmovement.Point{X: labmovement.Decimal(fmt.Sprint(endpointX)), Y: "0"}) {
		t.Errorf("B0 endpoint=%+v want x=%d", receipt.AuthoritativeSamples.Faulted.Endpoint, endpointX)
	}
	head := findAcknowledgement(t, receipt, "d-right-delay")
	if head.Effect != labmovement.AcknowledgementCancelledOnDisconnect || !head.Final ||
		head.AppliedDurationUS != labmovement.Decimal(fmt.Sprint(headAppliedUS)) ||
		sumSegments(head.ProcessedSegments) != headAppliedUS || anyComplete(head.ProcessedSegments) {
		t.Errorf("B0 partial head outcome=%+v", head)
	}
	for _, deliveryID := range []string{"d-left-batch", "d-down-batch"} {
		ack := findAcknowledgement(t, receipt, deliveryID)
		if ack.Effect != labmovement.AcknowledgementWindowExpired || !ack.Final ||
			ack.ReceivedAtUS != labmovement.Decimal(fmt.Sprint(batchAtUS)) || ack.DecidedAtUS != labmovement.Decimal(fmt.Sprint(batchAtUS)) ||
			ack.AppliedDurationUS != "0" || len(ack.ProcessedSegments) != 0 {
			t.Errorf("B0 immediate batch refusal %s=%+v", deliveryID, ack)
		}
	}
	jitter := findAcknowledgement(t, receipt, "d-down-jitter")
	if jitter.Effect != labmovement.AcknowledgementCancelledOnDisconnect || !jitter.Final ||
		jitter.AppliedDurationUS != "0" || len(jitter.ProcessedSegments) != 0 {
		t.Errorf("B0 admitted gap interval was not cancelled at observed close: %+v", jitter)
	}
	replay := findAcknowledgement(t, receipt, "d-left-replay")
	if replay.Effect != labmovement.AcknowledgementWindowExpired || !replay.Final || replay.AppliedDurationUS != "0" {
		t.Errorf("B0 terminal refusal was not idempotent on exact replay: %+v", replay)
	}
	conflict := findAcknowledgement(t, receipt, "d-left-conflict")
	if conflict.Effect != labmovement.AcknowledgementCursorConflict || !conflict.Final {
		t.Errorf("B0 same-cursor changed-content conflict=%+v", conflict)
	}
	stale := findAcknowledgement(t, receipt, "d-late-old-epoch")
	if stale.Effect != labmovement.AcknowledgementStaleEpochIgnored || !stale.Final {
		t.Errorf("B0 stale epoch=%+v", stale)
	}
	stop := findAcknowledgement(t, receipt, "d-stop-e2")
	wantStopEffect := labmovement.AcknowledgementWindowExpired
	if stopAppliedUS == 200_000 {
		wantStopEffect = labmovement.AcknowledgementApplied
	}
	stopSegments := int(stopAppliedUS / 25_000)
	stopComplete := stopSegments > 0 && len(stop.ProcessedSegments) >= stopSegments && stop.ProcessedSegments[stopSegments-1].Complete
	if stop.Effect != wantStopEffect || !stop.Final || stop.AppliedDurationUS != labmovement.Decimal(fmt.Sprint(stopAppliedUS)) ||
		len(stop.ProcessedSegments) != stopSegments || stopComplete != (stopAppliedUS == 200_000) {
		t.Errorf("B0 post-reconnect stop=%+v", stop)
	}
	closeFound := false
	for _, event := range receipt.ServerConnections {
		if event.ActorID == "hero-a" && event.Kind == "close" && event.AtUS == labmovement.Decimal(fmt.Sprint(closeAtUS)) {
			closeFound = true
		}
	}
	if !closeFound {
		t.Errorf("B0 receipt lacks observed close at %d: %+v", closeAtUS, receipt.ServerConnections)
	}
}

func observeSecondPosition(t *testing.T, input labmovement.ExperimentInput, secondAtUS int64, runID string) labmovement.Point {
	t.Helper()
	clock := &controlledClock{}
	server := startControlledLabInput(t, clock, input)
	client := connectController(t, server.endpoint, server.input, runID, "a-receive-time-40-20")
	writeJSON(t, client, map[string]any{
		"type": "lab.run.start", "actor_id": "hero-a", "run_id": runID,
		"variant_id": "a-receive-time-40-20", "trace": server.input.Identity,
	})
	readType(t, client, "lab.init")
	clock.Set(100_000)
	writeInterval(t, client, server.input, runID, "a-receive-time-40-20", server.input.ConstantRTT.Delivery[0].ID, server.input.Baseline.Intervals[0])
	readAckAndSnapshot(t, client)
	clock.Set(secondAtUS)
	writeInterval(t, client, server.input, runID, "a-receive-time-40-20", server.input.ConstantRTT.Delivery[1].ID, server.input.Baseline.Intervals[1])
	return readAckAndSnapshot(t, client).Snapshot.Own.State.Position
}

type controlledClock struct{ now atomic.Int64 }

func (clock *controlledClock) NowUS() int64    { return clock.now.Load() }
func (clock *controlledClock) Set(nowUS int64) { clock.now.Store(nowUS) }

type controlledLab struct {
	endpoint string
	input    labmovement.ExperimentInput
}

func startControlledLab(t *testing.T, clock labmovement.MonotonicClock) controlledLab {
	t.Helper()
	return startControlledLabInput(t, clock, loadExperimentInput(t))
}

func startControlledLabInput(t *testing.T, clock labmovement.MonotonicClock, input labmovement.ExperimentInput) controlledLab {
	t.Helper()
	inputPath := filepath.Join(t.TempDir(), "movement-lab.input.json")
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode input: %v", err)
	}
	if err := os.WriteFile(inputPath, raw, 0o600); err != nil {
		t.Fatalf("write input: %v", err)
	}
	address := reserveAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- labmovement.ServeExperiment(ctx, labmovement.ExperimentConfig{
			Address: address, Endpoint: "/l01/ws", InputPath: inputPath, Clock: clock,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("stop controlled lab: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("controlled lab did not stop")
		}
	})
	return controlledLab{endpoint: "ws://" + address + "/l01/ws", input: input}
}

func loadExperimentInput(t *testing.T) labmovement.ExperimentInput {
	t.Helper()
	root := filepath.Clean(filepath.Join("..", "..", "..", ".."))
	inputPath := filepath.Join(root, "tests", "fixtures", "L01", "movement-lab.input.json")
	raw, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatalf("read input: %v", err)
	}
	var input labmovement.ExperimentInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatalf("decode input: %v", err)
	}
	return input
}

func cloneInput(t *testing.T, input labmovement.ExperimentInput) labmovement.ExperimentInput {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode input clone: %v", err)
	}
	var result labmovement.ExperimentInput
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode input clone: %v", err)
	}
	return result
}

func reserveAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve address: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("release address: %v", err)
	}
	return address
}

func connectController(t *testing.T, endpoint string, input labmovement.ExperimentInput, runID, variantID string) *websocket.Conn {
	return connectActor(t, endpoint, input, runID, variantID, "hero-a")
}

func connectActor(t *testing.T, endpoint string, input labmovement.ExperimentInput, runID, variantID, actorID string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var conn *websocket.Conn
	var err error
	for ctx.Err() == nil {
		conn, _, err = websocket.Dial(ctx, endpoint, nil)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial controlled lab: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	writeJSON(t, conn, map[string]any{
		"type": "lab.join", "actor_id": actorID, "client_connection_id": runID + "-" + actorID + "-socket",
		"run_id": runID, "variant_id": variantID, "trace": input.Identity,
	})
	readType(t, conn, "lab.init")
	return conn
}

func writeInterval(t *testing.T, conn *websocket.Conn, input labmovement.ExperimentInput, runID, variantID, deliveryID string, interval labmovement.InputInterval) {
	t.Helper()
	writeJSON(t, conn, map[string]any{
		"type": "lab.input.interval", "actor_id": "hero-a", "scenario_id": "constant-rtt",
		"delivery_id": deliveryID, "input_epoch": input.ConstantRTT.InputEpoch, "interval": interval,
		"client_timestamp_us": input.Movement.MaliciousClientTimestamp,
		"run_id":              runID, "variant_id": variantID, "trace": input.Identity,
	})
}

type serverObservation struct {
	Ack struct {
		ReceivedAtUS labmovement.Decimal `json:"received_at_us"`
		DecidedAtUS  labmovement.Decimal `json:"decided_at_us"`
	} `json:"acknowledgement"`
	Snapshot struct {
		Own      labmovement.OwnState         `json:"own"`
		Opponent labmovement.OpponentSnapshot `json:"opponent"`
	}
}

func readAckAndSnapshot(t *testing.T, conn *websocket.Conn) serverObservation {
	t.Helper()
	var result serverObservation
	for seenAck, seenSnapshot := false, false; !seenAck || !seenSnapshot; {
		var raw json.RawMessage
		readJSON(t, conn, &raw)
		var header struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &header); err != nil {
			t.Fatalf("decode message header: %v", err)
		}
		switch header.Type {
		case "lab.ack":
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatalf("decode acknowledgement: %v", err)
			}
			seenAck = true
		case "lab.snapshot":
			if err := json.Unmarshal(raw, &result.Snapshot); err != nil {
				t.Fatalf("decode snapshot: %v", err)
			}
			seenSnapshot = true
		}
	}
	return result
}

func assertServerObservation(t *testing.T, value serverObservation, atUS int64, position labmovement.Point) {
	t.Helper()
	want := labmovement.Decimal(fmt.Sprint(atUS))
	if value.Ack.ReceivedAtUS != want || value.Ack.DecidedAtUS != want {
		t.Errorf("server clock provenance mismatch: received=%q decided=%q want=%q", value.Ack.ReceivedAtUS, value.Ack.DecidedAtUS, want)
	}
	if value.Snapshot.Own.AtUS != want || value.Snapshot.Own.State.Position != position {
		t.Errorf("live authoritative state mismatch: at=%q position=%+v want_at=%q want_position=%+v", value.Snapshot.Own.AtUS, value.Snapshot.Own.State.Position, want, position)
	}
}

func writeJSON(t *testing.T, conn *websocket.Conn, value any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, conn, value); err != nil {
		t.Fatalf("write websocket JSON: %v", err)
	}
}

func readJSON(t *testing.T, conn *websocket.Conn, value any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := wsjson.Read(ctx, conn, value); err != nil {
		t.Fatalf("read websocket JSON: %v", err)
	}
}

func readType(t *testing.T, conn *websocket.Conn, wanted string) {
	t.Helper()
	for {
		var raw json.RawMessage
		readJSON(t, conn, &raw)
		var header struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &header); err != nil {
			t.Fatalf("decode message header: %v", err)
		}
		if header.Type == wanted {
			return
		}
	}
}
