package round_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

var acceptedRewards = catalog.MatchRewards{
	Winner:                  20,
	Second:                  10,
	Third:                   5,
	Fourth:                  0,
	TechnicalDefeat:         0,
	SimultaneousFinalDefeat: 0,
}

type scenario struct {
	ID           string        `json:"id"`
	Participants []participant `json:"participants"`
	Batches      []step        `json:"batches"`
}

type participant struct {
	ID            string       `json:"id"`
	ConfirmedLoot []round.Loot `json:"confirmed_loot"`
}

type step struct {
	ID           string        `json:"id"`
	Eliminations []elimination `json:"eliminations"`
	Expect       expected      `json:"expect"`
}

type elimination struct {
	ParticipantID string                 `json:"participant_id"`
	Cause         round.EliminationCause `json:"cause"`
}

type expected struct {
	Result       round.Result          `json:"result"`
	Participants []expectedParticipant `json:"participants"`
}

type expectedParticipant struct {
	ID                 string                  `json:"id"`
	Status             round.ParticipantStatus `json:"status"`
	Place              round.PlaceRange        `json:"place"`
	AwardedXP          int64                   `json:"awarded_xp"`
	EnergyRefund       int64                   `json:"energy_refund"`
	EliminationBatchID string                  `json:"elimination_batch_id"`
	EliminationCause   round.EliminationCause  `json:"elimination_cause"`
}

func TestResolve_G12K01OneWinnerAndSimultaneousFinalDefeat(t *testing.T) {
	for _, scenario := range loadScenarios(t, "END-01", "END-02", "END-05") {
		t.Run(scenario.ID, func(t *testing.T) {
			exerciseScenario(t, scenario)
		})
	}
}

func TestResolve_G12K02RepeatedOrdinaryAndTechnicalElimination(t *testing.T) {
	for _, scenario := range loadScenarios(t, "END-06") {
		t.Run(scenario.ID, func(t *testing.T) {
			exerciseScenario(t, scenario)
		})
	}
}

func TestResolve_G12K02VoluntaryLeaveHasNoXPAndKeepsConfirmedLoot(t *testing.T) {
	for _, scenario := range loadScenarios(t, "G12-VOLUNTARY-LEAVE-2-3") {
		t.Run(scenario.ID, func(t *testing.T) {
			exerciseScenario(t, scenario)
		})
	}
}

func TestResolve_G12K03SharedPlacesAndFrozenResult(t *testing.T) {
	for _, scenario := range loadScenarios(t, "END-03", "END-04", "G12-SHARED-2-3", "END-07") {
		t.Run(scenario.ID, func(t *testing.T) {
			exerciseScenario(t, scenario)
		})
	}
}

func TestContent04SimultaneousCauseExclusions(t *testing.T) {
	rewards := catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, Fourth: 2, SimultaneousFinalDefeat: 2}
	for _, cause := range []round.EliminationCause{round.TechnicalTimeout, round.VoluntaryLeave} {
		t.Run(string(cause), func(t *testing.T) {
			state := initialState([]participant{{ID: "ordinary"}, {ID: "excluded"}})
			got, err := round.Resolve(state, round.Batch{ID: "final", Eliminations: []round.Elimination{
				{ParticipantID: "ordinary", Cause: round.NormalDeath},
				{ParticipantID: "excluded", Cause: cause},
			}}, rewards)
			if err != nil || got.Result.Status != round.Finished || got.Result.WinnerID != "" ||
				got.Participants[0].AwardedXP != 2 || got.Participants[1].AwardedXP != 0 {
				t.Fatalf("mixed final=%+v/%v", got, err)
			}
		})
	}
}

func TestResolve_G12K03END08FreshStateDoesNotReuseFinishedRound(t *testing.T) {
	finishedScenario := loadScenarios(t, "END-07")[0]
	finished := exerciseScenario(t, finishedScenario)
	finishedSnapshot := cloneState(finished)

	freshScenario := loadScenarios(t, "END-08")[0]
	fresh := initialState(freshScenario.Participants)
	if fresh.Result != (round.Result{Status: round.InProgress}) {
		t.Fatalf("fresh END-08 state = %#v, want an independent in-progress state", fresh)
	}
	got := exerciseScenario(t, freshScenario)
	if !reflect.DeepEqual(finished, finishedSnapshot) {
		t.Fatalf("resolving END-08 changed prior finished round: got %#v, want %#v", finished, finishedSnapshot)
	}
	if reflect.DeepEqual(got, finished) {
		t.Fatalf("END-08 reused the prior result instead of returning its distinct fresh-state result: %#v", got)
	}
}

func TestResolve_RejectsDuplicateParticipantInBatchWithoutMutation(t *testing.T) {
	state := initialState([]participant{
		{ID: "anna", ConfirmedLoot: []round.Loot{{Kind: "gold", Amount: 5}}},
		{ID: "boris"},
	})
	before := cloneState(state)
	batch := round.Batch{
		ID: "g12/invalid-duplicate-participant",
		Eliminations: []round.Elimination{
			{ParticipantID: "anna", Cause: round.NormalDeath},
			{ParticipantID: "anna", Cause: round.TechnicalTimeout},
		},
	}

	got, err := round.Resolve(state, batch, acceptedRewards)
	if !errors.Is(err, round.ErrDuplicateParticipantInBatch) {
		t.Fatalf("Resolve duplicate participant error = %v, want ErrDuplicateParticipantInBatch", err)
	}
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("duplicate batch mutated input state: got %#v, want %#v", state, before)
	}
	if !reflect.DeepEqual(got, before) {
		t.Fatalf("duplicate batch returned %#v, want unchanged state %#v", got, before)
	}
}

func TestCancelUnrecoverableGameFailure_D21KeepsConfirmedLootAndTerminalResultFrozen(t *testing.T) {
	t.Run("running_round", func(t *testing.T) {
		testCancelRunningRound(t)
	})
	t.Run("finished_round", func(t *testing.T) {
		testCancelFinishedRound(t)
	})
}

func testCancelRunningRound(t *testing.T) {
	state := initialState([]participant{
		{ID: "anna", ConfirmedLoot: []round.Loot{{Kind: "gold", Amount: 5}}},
		{ID: "boris", ConfirmedLoot: []round.Loot{{Kind: "crystal", Amount: 2}}},
	})
	before := cloneState(state)

	got, err := round.CancelUnrecoverableGameFailure(state)
	if err != nil {
		t.Fatalf("CancelUnrecoverableGameFailure: %v", err)
	}
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("CancelUnrecoverableGameFailure mutated input state: got %#v, want %#v", state, before)
	}
	if got.Result != (round.Result{Status: round.Canceled}) {
		t.Fatalf("result = %#v, want canceled result without winner", got.Result)
	}
	for _, participant := range got.Participants {
		if participant.Status != round.CanceledParticipant || participant.AwardedXP != 0 || participant.EnergyRefund != 3 {
			t.Errorf("%s outcome = %#v, want canceled, 0 XP, and one 3-energy refund", participant.ID, participant)
		}
	}
	if !sameLoot(got, before) {
		t.Fatalf("confirmed loot changed across D-21 cancellation: got %#v, want %#v", got.Participants, before.Participants)
	}

	again, err := round.CancelUnrecoverableGameFailure(got)
	if err != nil {
		t.Fatalf("second CancelUnrecoverableGameFailure: %v", err)
	}
	if !reflect.DeepEqual(again, got) {
		t.Fatalf("second D-21 cancellation changed the frozen cancellation result: got %#v, want %#v", again, got)
	}
}

func testCancelFinishedRound(t *testing.T) {
	state := round.State{
		Result: round.Result{Status: round.Finished, WinnerID: "boris"},
		Participants: []round.Participant{
			{ID: "anna", Status: round.Defeat, Place: round.PlaceRange{From: 2, To: 2}, AwardedXP: 10, EliminationBatchID: "finished-round/final", EliminationCause: round.NormalDeath, ConfirmedLoot: []round.Loot{{Kind: "gold", Amount: 5}}},
			{ID: "boris", Status: round.Winner, Place: round.PlaceRange{From: 1, To: 1}, AwardedXP: 20, ConfirmedLoot: []round.Loot{{Kind: "crystal", Amount: 2}}},
		},
	}
	before := cloneState(state)

	got, err := round.CancelUnrecoverableGameFailure(state)
	if err != nil {
		t.Fatalf("CancelUnrecoverableGameFailure finished result: %v", err)
	}
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("cancellation mutated finished input: got %#v, want %#v", state, before)
	}
	if !reflect.DeepEqual(got, before) {
		t.Fatalf("cancellation changed finished result: got %#v, want %#v", got, before)
	}
}

func exerciseScenario(t *testing.T, scenario scenario) round.State {
	t.Helper()
	state := initialState(scenario.Participants)
	for index, step := range scenario.Batches {
		before := cloneState(state)
		batch := round.Batch{ID: step.ID, Eliminations: make([]round.Elimination, 0, len(step.Eliminations))}
		for _, elimination := range step.Eliminations {
			batch.Eliminations = append(batch.Eliminations, round.Elimination{
				ParticipantID: elimination.ParticipantID,
				Cause:         elimination.Cause,
			})
		}

		got, err := round.Resolve(state, batch, acceptedRewards)
		if err != nil {
			t.Fatalf("batch %d (%s) Resolve: %v", index+1, batch.ID, err)
		}
		if !reflect.DeepEqual(state, before) {
			t.Fatalf("batch %s mutated input state: got %#v, want %#v", batch.ID, state, before)
		}
		assertExpectedState(t, got, step.Expect)
		if !sameLoot(got, before) {
			t.Fatalf("batch %s changed confirmed loot: got %#v, want %#v", batch.ID, got.Participants, before.Participants)
		}
		state = got
	}
	return state
}

func initialState(participants []participant) round.State {
	state := round.State{
		Participants: make([]round.Participant, 0, len(participants)),
		Result:       round.Result{Status: round.InProgress},
	}
	for _, participant := range participants {
		state.Participants = append(state.Participants, round.Participant{
			ID:            participant.ID,
			Status:        round.Alive,
			ConfirmedLoot: append([]round.Loot(nil), participant.ConfirmedLoot...),
		})
	}
	return state
}

func assertExpectedState(t *testing.T, got round.State, want expected) {
	t.Helper()
	if got.Result != want.Result {
		t.Errorf("result = %#v, want %#v", got.Result, want.Result)
	}
	if len(got.Participants) != len(want.Participants) {
		t.Fatalf("participant count = %d, want %d", len(got.Participants), len(want.Participants))
	}
	actual := append([]round.Participant(nil), got.Participants...)
	sort.Slice(actual, func(left, right int) bool { return actual[left].ID < actual[right].ID })
	expected := append([]expectedParticipant(nil), want.Participants...)
	sort.Slice(expected, func(left, right int) bool { return expected[left].ID < expected[right].ID })
	for index, wantParticipant := range expected {
		gotParticipant := actual[index]
		if gotParticipant.ID != wantParticipant.ID {
			t.Fatalf("participant %d ID = %q, want %q", index, gotParticipant.ID, wantParticipant.ID)
		}
		if gotParticipant.Status != wantParticipant.Status || gotParticipant.Place != wantParticipant.Place ||
			gotParticipant.AwardedXP != wantParticipant.AwardedXP || gotParticipant.EnergyRefund != wantParticipant.EnergyRefund ||
			gotParticipant.EliminationBatchID != wantParticipant.EliminationBatchID || gotParticipant.EliminationCause != wantParticipant.EliminationCause {
			t.Errorf("participant %s = %#v, want status=%q place=%#v xp=%d refund=%d batch=%q cause=%q",
				gotParticipant.ID, gotParticipant, wantParticipant.Status, wantParticipant.Place,
				wantParticipant.AwardedXP, wantParticipant.EnergyRefund, wantParticipant.EliminationBatchID, wantParticipant.EliminationCause)
		}
	}
}

func loadScenarios(t *testing.T, identifiers ...string) []scenario {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join("testdata", "round_result_scenarios.json"))
	if err != nil {
		t.Fatalf("read G12 fixture: %v", err)
	}
	var fixtures []scenario
	if err := json.Unmarshal(contents, &fixtures); err != nil {
		t.Fatalf("decode G12 fixture: %v", err)
	}
	byID := make(map[string]scenario, len(fixtures))
	for _, fixture := range fixtures {
		byID[fixture.ID] = fixture
	}
	selected := make([]scenario, 0, len(identifiers))
	for _, identifier := range identifiers {
		fixture, ok := byID[identifier]
		if !ok {
			t.Fatalf("G12 fixture %s is missing", identifier)
		}
		selected = append(selected, fixture)
	}
	return selected
}

func cloneState(state round.State) round.State {
	clone := state
	clone.Participants = make([]round.Participant, len(state.Participants))
	for index, participant := range state.Participants {
		clone.Participants[index] = participant
		clone.Participants[index].ConfirmedLoot = append([]round.Loot(nil), participant.ConfirmedLoot...)
	}
	return clone
}

func sameLoot(left, right round.State) bool {
	if len(left.Participants) != len(right.Participants) {
		return false
	}
	rightByID := make(map[string][]round.Loot, len(right.Participants))
	for _, participant := range right.Participants {
		rightByID[participant.ID] = participant.ConfirmedLoot
	}
	for _, participant := range left.Participants {
		loot, ok := rightByID[participant.ID]
		if !ok || !reflect.DeepEqual(participant.ConfirmedLoot, loot) {
			return false
		}
	}
	return true
}
