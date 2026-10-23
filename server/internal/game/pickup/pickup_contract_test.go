package pickup_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
)

const fixturePath = "../../../../tests/fixtures/G10/pickup-contract.json"

type fixture struct {
	Version string `json:"version"`
	Effects struct {
		CapacityDelta          int `json:"capacity_delta"`
		AvailableChargeDelta   int `json:"available_charge_delta"`
		PowerRangeDeltaCells   int `json:"power_range_delta_cells"`
		SpeedDeltaMilliCellsPS int `json:"speed_delta_milli_cells_per_second"`
		HealDelta              int `json:"heal_delta"`
	} `json:"effects"`
	Scenarios []struct {
		ID string `json:"id"`
	} `json:"scenarios"`
}

func TestFixture_G10RulesAreIndependentOfPickupImplementation(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.Version != "G10-pickup-contract-1" {
		t.Fatalf("fixture version = %q, want G10-pickup-contract-1", fixture.Version)
	}
	if got, want := fixture.Effects.CapacityDelta, 1; got != want {
		t.Errorf("capacity delta = %d, want %d", got, want)
	}
	if got, want := fixture.Effects.AvailableChargeDelta, 1; got != want {
		t.Errorf("available charge delta = %d, want %d", got, want)
	}
	if got, want := fixture.Effects.PowerRangeDeltaCells, 1; got != want {
		t.Errorf("power range delta = %d, want %d", got, want)
	}
	if got, want := fixture.Effects.SpeedDeltaMilliCellsPS, 125; got != want {
		t.Errorf("speed delta = %d, want %d", got, want)
	}
	if got, want := fixture.Effects.HealDelta, 5; got != want {
		t.Errorf("heal delta = %d, want %d", got, want)
	}
	for _, required := range []string{"MAP-08", "BON-01", "BON-02", "BON-03", "BON-04", "BON-05", "BON-06", "BON-07"} {
		if !hasScenario(fixture, required) {
			t.Errorf("fixture has no %s scenario", required)
		}
	}
}

func TestResolve_G10K01CapacityPowerSpeedAndHeal(t *testing.T) {
	constants := loadFixture(t).Effects
	state := baseState([]pickup.Bonus{
		{ID: "capacity", Kind: mapstate.BonusCapacity},
		{ID: "power-one", Kind: mapstate.BonusPower},
		{ID: "power-two", Kind: mapstate.BonusPower},
		{ID: "speed", Kind: mapstate.BonusSpeed},
		{ID: "heal-full", Kind: mapstate.BonusHeal},
		{ID: "heal-partial", Kind: mapstate.BonusHeal},
	})
	state.Players[0].Equipment.OrdinaryBombCapacity = 1
	state.Players[0].Equipment.AvailableOrdinaryBombs = 0
	state.Players[0].Equipment.BaseBombRangeCells = 1
	state.Players[0].Equipment.SpeedMilliCellsPerSecond = 2500
	state.Players[0].Equipment.Hero.Health = 15
	state.Players[0].Equipment.Hero.MaxHealth = 15

	state = resolveCollected(t, state, pickup.Event{ID: "capacity-event", BonusID: "capacity", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}}).State
	alice := playerByID(t, state, "alice")
	if got, want := playerByID(t, state, "bob"), playerByID(t, baseState(nil), "bob"); !reflect.DeepEqual(got, want) {
		t.Errorf("nonrecipient player changed after capacity pickup: got %#v, want %#v", got, want)
	}
	if !hasBonus(state, "power-one") || !hasBonus(state, "speed") || !hasBonus(state, "heal-full") {
		t.Error("capacity pickup changed bonus objects other than its addressed bonus")
	}
	if got, want := alice.Equipment.OrdinaryBombCapacity, 1+constants.CapacityDelta; got != want {
		t.Errorf("capacity = %d, want %d", got, want)
	}
	if got, want := alice.Equipment.AvailableOrdinaryBombs, constants.AvailableChargeDelta; got != want {
		t.Errorf("available ordinary charges = %d, want %d", got, want)
	}

	state = resolveCollected(t, state, pickup.Event{ID: "power-one-event", BonusID: "power-one", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 2}}}).State
	state = resolveCollected(t, state, pickup.Event{ID: "power-two-event", BonusID: "power-two", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 3}}}).State
	alice = playerByID(t, state, "alice")
	if got, want := alice.PowerBonusCells, 2*constants.PowerRangeDeltaCells; got != want {
		t.Errorf("power addition = %d, want %d", got, want)
	}
	if got, want := alice.Equipment.BaseBombRangeCells+alice.PowerBonusCells, 3; got != want {
		t.Errorf("ordinary range = %d, want %d", got, want)
	}
	if got, want := 5+alice.PowerBonusCells, 7; got != want {
		t.Errorf("dynamite range = %d, want %d", got, want)
	}

	state = resolveCollected(t, state, pickup.Event{ID: "speed-event", BonusID: "speed", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 4}}}).State
	alice = playerByID(t, state, "alice")
	if got, want := alice.Equipment.SpeedMilliCellsPerSecond, 2500+constants.SpeedDeltaMilliCellsPS; got != want {
		t.Errorf("speed = %d milli-cells/s, want %d", got, want)
	}

	full := resolveCollected(t, state, pickup.Event{ID: "heal-full-event", BonusID: "heal-full", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 5}}})
	if full.Outcome.Kind != pickup.OutcomeCollected || full.Outcome.RecipientID != "alice" {
		t.Fatalf("full-health outcome = %#v, want consumed by alice", full.Outcome)
	}
	if got := playerByID(t, full.State, "alice").Equipment.Hero.Health; got != 15 {
		t.Errorf("full-health pickup health = %d, want cap 15", got)
	}
	if hasBonus(full.State, "heal-full") {
		t.Error("full-health automatic heal remained available, want consumed")
	}

	state = full.State
	state.Players[0].Equipment.Hero.Health = 12
	partial := resolveCollected(t, state, pickup.Event{ID: "heal-partial-event", BonusID: "heal-partial", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 6}}})
	if got, want := playerByID(t, partial.State, "alice").Equipment.Hero.Health, 15; got != want {
		t.Errorf("partial-health pickup = %d, want capped %d", got, want)
	}
}

func TestResolve_G10K01DeadPlayerCannotCollect(t *testing.T) {
	state := baseState([]pickup.Bonus{{ID: "heal", Kind: mapstate.BonusHeal}})
	state.Players[0].Equipment.Hero.Alive = false
	state.Players[0].Equipment.Hero.Health = 0
	before := cloneState(state)
	result := resolve(t, state, pickup.Event{ID: "dead-contact", BonusID: "heal", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}})
	if result.Outcome.Kind != pickup.OutcomeUncollected || result.Outcome.RecipientID != "" {
		t.Fatalf("dead contact outcome = %#v, want uncollected with no recipient", result.Outcome)
	}
	if !reflect.DeepEqual(result.State.Players, before.Players) || !hasBonus(result.State, "heal") {
		t.Fatalf("dead contact state = %#v, want all players and bonus unchanged", result.State)
	}
}

func TestResolve_G10K01PowerAndSpeedHaveNoGameplayCap(t *testing.T) {
	state := baseState([]pickup.Bonus{
		{ID: "large-power", Kind: mapstate.BonusPower},
		{ID: "large-speed", Kind: mapstate.BonusSpeed},
	})
	state.Players[0].PowerBonusCells = 10_000
	state.Players[0].Equipment.SpeedMilliCellsPerSecond = 10_000_000

	powered := resolveCollected(t, state, pickup.Event{ID: "large-power-event", BonusID: "large-power", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}})
	if got, want := playerByID(t, powered.State, "alice").PowerBonusCells, 10_001; got != want {
		t.Errorf("uncapped power = %d, want %d", got, want)
	}

	speed := resolveCollected(t, powered.State, pickup.Event{ID: "large-speed-event", BonusID: "large-speed", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 2}}})
	if got, want := playerByID(t, speed.State, "alice").Equipment.SpeedMilliCellsPerSecond, 10_000_125; got != want {
		t.Errorf("uncapped speed = %d, want %d", got, want)
	}
}

func TestResolve_G10K02ReplayPreservesLaterStateAndRejectsChangedIdentity(t *testing.T) {
	state := baseState([]pickup.Bonus{
		{ID: "first", Kind: mapstate.BonusCapacity},
		{ID: "second", Kind: mapstate.BonusSpeed},
	})
	firstEvent := pickup.Event{ID: "first-event", BonusID: "first", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 10}, {PlayerID: "bob", AtUS: 10}}, TieWinnerID: "alice"}
	first := resolveCollected(t, state, firstEvent)
	if got, want := first.Outcome.RecipientID, pickup.PlayerID("alice"); got != want {
		t.Fatalf("first recipient = %q, want %q", got, want)
	}
	secondEvent := pickup.Event{ID: "second-event", BonusID: "second", Entries: []pickup.CentreEntry{{PlayerID: "bob", AtUS: 11}}}
	later := resolveCollected(t, first.State, secondEvent)
	laterState := cloneState(later.State)
	if hasBonus(laterState, "first") || hasBonus(laterState, "second") {
		t.Fatalf("two successful pickups left addressed bonuses in %#v", laterState.Bonuses)
	}
	replay := resolve(t, laterState, firstEvent)
	wantReplay := first.Outcome
	wantReplay.Replayed = true
	if !reflect.DeepEqual(replay.State, laterState) || !reflect.DeepEqual(replay.Outcome, wantReplay) || len(replay.GoldIntents) != 0 {
		t.Fatalf("first replay after later pickup = %#v, want complete later state, replayed first outcome, and no intent", replay)
	}
	if got := playerByID(t, replay.State, "alice").Equipment.OrdinaryBombCapacity; got != 2 {
		t.Errorf("replayed first capacity = %d, want 2", got)
	}
	if got := playerByID(t, replay.State, "bob").Equipment.SpeedMilliCellsPerSecond; got != 2625 {
		t.Errorf("later speed after replay = %d, want 2625", got)
	}

	for _, tc := range []struct {
		name  string
		event pickup.Event
	}{
		{name: "bonus-id", event: pickup.Event{ID: firstEvent.ID, BonusID: "second", Entries: firstEvent.Entries, TieWinnerID: firstEvent.TieWinnerID}},
		{name: "entries", event: pickup.Event{ID: firstEvent.ID, BonusID: firstEvent.BonusID, Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 9}, {PlayerID: "bob", AtUS: 10}}, TieWinnerID: firstEvent.TieWinnerID}},
		{name: "tie-winner", event: pickup.Event{ID: firstEvent.ID, BonusID: firstEvent.BonusID, Entries: firstEvent.Entries, TieWinnerID: "bob"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforeState := cloneState(laterState)
			beforeEvent := cloneEvent(tc.event)
			result, err := pickup.Resolve(laterState, tc.event)
			if !errors.Is(err, pickup.ErrEventConflict) {
				t.Fatalf("changed %s EventID reuse error = %v, want ErrEventConflict", tc.name, err)
			}
			if !reflect.DeepEqual(result, pickup.Result{}) || !reflect.DeepEqual(laterState, beforeState) || !reflect.DeepEqual(tc.event, beforeEvent) {
				t.Fatalf("changed %s EventID reuse = result %#v state %#v event %#v, want zero result and unchanged inputs", tc.name, result, laterState, tc.event)
			}
		})
	}
}

func TestResolve_G10K03GoldIntentBelongsToPickerOnce(t *testing.T) {
	// The state deliberately carries no crate destroyer: opening a crate never
	// grants its concealed gold. Only this centre-entry recipient can receive
	// the prepared durable intent.
	state := baseState([]pickup.Bonus{{ID: "gold", Kind: mapstate.BonusGold, GoldAmount: 2}})
	event := pickup.Event{ID: "gold-event", BonusID: "gold", Entries: []pickup.CentreEntry{{PlayerID: "bob", AtUS: 30}}}
	first := resolveCollected(t, state, event)
	if got, want := first.GoldIntents, []pickup.GoldIntent{{EventID: "gold-event", RecipientID: "bob", Amount: 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("gold intent = %#v, want %#v", got, want)
	}
	if first.Outcome.RecipientID != "bob" || hasBonus(first.State, "gold") {
		t.Fatalf("gold pickup = %#v, want bob recipient and consumed bonus", first)
	}
	replay := resolve(t, first.State, event)
	if len(replay.GoldIntents) != 0 || !replay.Outcome.Replayed || replay.Outcome.RecipientID != "bob" {
		t.Fatalf("gold replay = %#v, want no second gold intent and a replayed bob outcome", replay)
	}
}

func TestResolveValidationDimensionsAreAtomic(t *testing.T) {
	base := baseState([]pickup.Bonus{{ID: "speed", Kind: mapstate.BonusSpeed}})
	base.Players[0].Equipment.SpeedMilliCellsPerSecond = math.MaxInt
	capacityOverflow := baseState([]pickup.Bonus{{ID: "capacity", Kind: mapstate.BonusCapacity}})
	capacityOverflow.Players[0].Equipment.OrdinaryBombCapacity = math.MaxInt
	powerOverflow := baseState([]pickup.Bonus{{ID: "power", Kind: mapstate.BonusPower}})
	powerOverflow.Players[0].PowerBonusCells = math.MaxInt
	for _, tc := range []struct {
		name  string
		state pickup.State
		event pickup.Event
		want  error
	}{
		{name: "unknown-bonus", state: baseState(nil), event: pickup.Event{ID: "missing", BonusID: "missing", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}}, want: pickup.ErrUnknownBonus},
		{name: "empty-event-id", state: baseState([]pickup.Bonus{{ID: "speed", Kind: mapstate.BonusSpeed}}), event: pickup.Event{BonusID: "speed", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}}, want: pickup.ErrInvalidEvent},
		{name: "tie-winner-not-in-earliest-tie", state: baseState([]pickup.Bonus{{ID: "speed", Kind: mapstate.BonusSpeed}}), event: pickup.Event{ID: "bad-tie", BonusID: "speed", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}, {PlayerID: "bob", AtUS: 1}}, TieWinnerID: "nobody"}, want: pickup.ErrInvalidEvent},
		{name: "capacity-overflow", state: capacityOverflow, event: pickup.Event{ID: "capacity-overflow", BonusID: "capacity", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}}, want: pickup.ErrOverflow},
		{name: "power-overflow", state: powerOverflow, event: pickup.Event{ID: "power-overflow", BonusID: "power", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}}, want: pickup.ErrOverflow},
		{name: "speed-overflow", state: base, event: pickup.Event{ID: "speed-overflow", BonusID: "speed", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}}, want: pickup.ErrOverflow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforeState := cloneState(tc.state)
			beforeEvent := cloneEvent(tc.event)
			result, err := pickup.Resolve(tc.state, tc.event)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Resolve error = %v, want %v", err, tc.want)
			}
			if !reflect.DeepEqual(result, pickup.Result{}) {
				t.Fatalf("rejected Resolve result = %#v, want zero result", result)
			}
			if !reflect.DeepEqual(tc.state, beforeState) || !reflect.DeepEqual(tc.event, beforeEvent) {
				t.Fatalf("rejected Resolve changed inputs: state=%#v event=%#v", tc.state, tc.event)
			}
		})
	}
}

func TestResolveRejectsInvalidStateAtomically(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state pickup.State
	}{
		{
			name: "player-id-does-not-match-equipment-owner",
			state: func() pickup.State {
				state := baseState([]pickup.Bonus{{ID: "speed", Kind: mapstate.BonusSpeed}})
				state.Players[0].Equipment.OwnerID = "another-owner"
				return state
			}(),
		},
		{
			name: "equipment-match-does-not-match-pickup-match",
			state: func() pickup.State {
				state := baseState([]pickup.Bonus{{ID: "speed", Kind: mapstate.BonusSpeed}})
				state.Players[0].Equipment.MatchID = "another-match"
				return state
			}(),
		},
		{
			name: "duplicate-bonus-id",
			state: func() pickup.State {
				state := baseState([]pickup.Bonus{{ID: "speed", Kind: mapstate.BonusSpeed}})
				state.Bonuses = append(state.Bonuses, pickup.Bonus{ID: "speed", Kind: mapstate.BonusHeal})
				return state
			}(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := cloneState(tc.state)
			result, err := pickup.Resolve(tc.state, pickup.Event{ID: "invalid-state-" + pickup.EventID(tc.name), BonusID: "speed", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}}})
			if !errors.Is(err, pickup.ErrInvalidState) {
				t.Fatalf("Resolve error = %v, want ErrInvalidState", err)
			}
			if !reflect.DeepEqual(result, pickup.Result{}) {
				t.Fatalf("invalid State result = %#v, want zero result", result)
			}
			if !reflect.DeepEqual(tc.state, before) {
				t.Fatalf("invalid State changed: got %#v, want %#v", tc.state, before)
			}
		})
	}
}

func TestResolveOutputOwnsNestedSlices(t *testing.T) {
	state := baseState([]pickup.Bonus{
		{ID: "capacity", Kind: mapstate.BonusCapacity, Cell: geometry.Cell{Col: 2, Row: 3}},
		{ID: "unaddressed-gold", Kind: mapstate.BonusGold, Cell: geometry.Cell{Col: 4, Row: 5}, GoldAmount: 2},
	})
	state.Receipts = []pickup.Receipt{{
		Event:   pickup.Event{ID: "seeded-event", BonusID: "seeded-bonus", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 7}, {PlayerID: "bob", AtUS: 8}}},
		Outcome: pickup.Outcome{EventID: "seeded-event", BonusID: "seeded-bonus", Kind: pickup.OutcomeCollected, RecipientID: "alice"},
	}}
	beforeState := cloneState(state)
	event := pickup.Event{ID: "ownership", BonusID: "capacity", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 10}, {PlayerID: "bob", AtUS: 11}}}
	beforeEvent := cloneEvent(event)
	result := resolveCollected(t, state, event)
	if got, want := len(result.State.Receipts), 2; got != want {
		t.Fatalf("receipts = %#v, want seeded plus current receipt", result.State.Receipts)
	}
	if got, want := result.State.Receipts[0], beforeState.Receipts[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("seeded receipt = %#v, want %#v", got, want)
	}
	if got, want := result.State.Receipts[1].Event, beforeEvent; !reflect.DeepEqual(got, want) {
		t.Fatalf("new receipt event = %#v, want %#v", got, want)
	}
	if got, want := playerByID(t, result.State, "bob"), playerByID(t, beforeState, "bob"); !reflect.DeepEqual(got, want) {
		t.Fatalf("nonrecipient player = %#v, want exact preservation %#v", got, want)
	}
	if got, want := bonusByID(t, result.State, "unaddressed-gold"), bonusByID(t, beforeState, "unaddressed-gold"); !reflect.DeepEqual(got, want) {
		t.Fatalf("unaddressed bonus = %#v, want exact preservation %#v", got, want)
	}

	state.Receipts[0].Event.Entries[0].AtUS = 70
	event.Entries[0].AtUS = 100
	if got, want := result.State.Receipts[0].Event, beforeState.Receipts[0].Event; !reflect.DeepEqual(got, want) {
		t.Fatalf("returned seeded receipt aliases caller receipt event: got %#v, want %#v", got, want)
	}
	if got, want := result.State.Receipts[1].Event, beforeEvent; !reflect.DeepEqual(got, want) {
		t.Fatalf("returned current receipt aliases caller event: got %#v, want %#v", got, want)
	}
	callerStateAfterMutation := cloneState(state)
	callerEventAfterMutation := cloneEvent(event)
	result.State.Receipts[0].Event.Entries[0].AtUS = 700
	result.State.Receipts[1].Event.Entries[0].AtUS = 1_000
	result.State.Players[0].Equipment.RemainingUses[0].Uses = 99
	result.State.Players[0].Equipment.Effects[0].ExpiresAtUS = 99
	result.State.Players[0].Equipment.Actions[0].Result.Effect.ExpiresAtUS = 99
	if !reflect.DeepEqual(state, callerStateAfterMutation) || !reflect.DeepEqual(event, callerEventAfterMutation) {
		t.Fatalf("returned state aliases caller-owned nested slices: state=%#v event=%#v", state, event)
	}
}

func TestResolve_G10K02SkipsDeadEntriesBeforeSequenceAndTie(t *testing.T) {
	sequential := baseState([]pickup.Bonus{{ID: "sequential", Kind: mapstate.BonusCapacity}})
	sequential.Players[0].Equipment.Hero = equipment.Hero{Health: 0, MaxHealth: 15, Alive: false}
	firstLive := resolveCollected(t, sequential, pickup.Event{ID: "dead-first", BonusID: "sequential", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 1}, {PlayerID: "bob", AtUS: 2}}})
	if got, want := firstLive.Outcome.RecipientID, pickup.PlayerID("bob"); got != want {
		t.Fatalf("dead-first recipient = %q, want live %q", got, want)
	}

	tied := baseState([]pickup.Bonus{{ID: "tied", Kind: mapstate.BonusSpeed}})
	tied.Players[0].Equipment.Hero = equipment.Hero{Health: 0, MaxHealth: 15, Alive: false}
	tieEvent := pickup.Event{ID: "dead-live-tie", BonusID: "tied", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 3}, {PlayerID: "bob", AtUS: 3}}, TieWinnerID: "bob"}
	tie := resolveCollected(t, tied, tieEvent)
	if got, want := tie.Outcome.RecipientID, pickup.PlayerID("bob"); got != want {
		t.Fatalf("dead-live tie recipient = %q, want only live %q", got, want)
	}

	deadChosen := baseState([]pickup.Bonus{{ID: "dead-chosen", Kind: mapstate.BonusSpeed}})
	deadChosen.Players[0].Equipment.Hero = equipment.Hero{Health: 0, MaxHealth: 15, Alive: false}
	invalidEvent := pickup.Event{ID: "dead-cannot-win", BonusID: "dead-chosen", Entries: []pickup.CentreEntry{{PlayerID: "alice", AtUS: 4}, {PlayerID: "bob", AtUS: 4}}, TieWinnerID: "alice"}
	beforeState := cloneState(deadChosen)
	beforeEvent := cloneEvent(invalidEvent)
	result, err := pickup.Resolve(deadChosen, invalidEvent)
	if !errors.Is(err, pickup.ErrInvalidEvent) || !reflect.DeepEqual(result, pickup.Result{}) || !reflect.DeepEqual(deadChosen, beforeState) || !reflect.DeepEqual(invalidEvent, beforeEvent) {
		t.Fatalf("dead tie winner = (%#v, %v), want ErrInvalidEvent, zero result, and unchanged inputs", result, err)
	}
}

func resolveCollected(t *testing.T, state pickup.State, event pickup.Event) pickup.Result {
	t.Helper()
	result := resolve(t, state, event)
	if result.Outcome.Kind != pickup.OutcomeCollected {
		t.Fatalf("Resolve outcome = %#v, want collected", result.Outcome)
	}
	return result
}

func resolve(t *testing.T, state pickup.State, event pickup.Event) pickup.Result {
	t.Helper()
	beforeState := cloneState(state)
	beforeEvent := cloneEvent(event)
	result, err := pickup.Resolve(state, event)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !reflect.DeepEqual(state, beforeState) || !reflect.DeepEqual(event, beforeEvent) {
		t.Fatalf("Resolve changed caller input: state=%#v event=%#v", state, event)
	}
	return result
}

func baseState(bonuses []pickup.Bonus) pickup.State {
	return pickup.State{
		MatchID: "match",
		Active:  true,
		Players: []pickup.Player{
			{ID: "alice", Equipment: equipment.State{MatchID: "match", OwnerID: "alice", Active: true, Hero: equipment.Hero{Health: 15, MaxHealth: 15, Alive: true}, OrdinaryBombCapacity: 1, AvailableOrdinaryBombs: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500, SelectedItem: equipment.Dynamite, RemainingUses: []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}}, Effects: []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 2}}, Actions: []equipment.ActionReceipt{{ActionID: "nested", Item: equipment.Chameleon, Result: equipment.Result{Effect: equipment.Effect{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 2}}}}}},
			{ID: "bob", Equipment: equipment.State{MatchID: "match", OwnerID: "bob", Active: true, Hero: equipment.Hero{Health: 15, MaxHealth: 15, Alive: true}, OrdinaryBombCapacity: 1, AvailableOrdinaryBombs: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500, SelectedItem: equipment.Dynamite}},
		},
		Bonuses: bonuses,
	}
}

func playerByID(t *testing.T, state pickup.State, id pickup.PlayerID) pickup.Player {
	t.Helper()
	for _, player := range state.Players {
		if player.ID == id {
			return player
		}
	}
	t.Fatalf("player %q not found in %#v", id, state.Players)
	return pickup.Player{}
}

func hasBonus(state pickup.State, id pickup.BonusID) bool {
	for _, bonus := range state.Bonuses {
		if bonus.ID == id {
			return true
		}
	}
	return false
}

func bonusByID(t *testing.T, state pickup.State, id pickup.BonusID) pickup.Bonus {
	t.Helper()
	for _, bonus := range state.Bonuses {
		if bonus.ID == id {
			return bonus
		}
	}
	t.Fatalf("bonus %q not found in %#v", id, state.Bonuses)
	return pickup.Bonus{}
}

func cloneState(state pickup.State) pickup.State {
	clone := state
	if state.Players != nil {
		clone.Players = make([]pickup.Player, len(state.Players))
		for index, player := range state.Players {
			clone.Players[index] = player
			clone.Players[index].Equipment = cloneEquipment(player.Equipment)
		}
	}
	if state.Bonuses != nil {
		clone.Bonuses = append([]pickup.Bonus(nil), state.Bonuses...)
	}
	if state.Receipts != nil {
		clone.Receipts = make([]pickup.Receipt, len(state.Receipts))
		for index, receipt := range state.Receipts {
			clone.Receipts[index] = receipt
			clone.Receipts[index].Event = cloneEvent(receipt.Event)
		}
	}
	return clone
}

func cloneEquipment(state equipment.State) equipment.State {
	clone := state
	if state.RemainingUses != nil {
		clone.RemainingUses = append([]equipment.ItemUses(nil), state.RemainingUses...)
	}
	if state.Effects != nil {
		clone.Effects = append([]equipment.Effect(nil), state.Effects...)
	}
	if state.Actions != nil {
		clone.Actions = append([]equipment.ActionReceipt(nil), state.Actions...)
	}
	return clone
}

func cloneEvent(event pickup.Event) pickup.Event {
	clone := event
	if event.Entries != nil {
		clone.Entries = append([]pickup.CentreEntry(nil), event.Entries...)
	}
	return clone
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(fixturePath))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var result fixture
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return result
}

func hasScenario(fixture fixture, id string) bool {
	for _, scenario := range fixture.Scenarios {
		if scenario.ID == id {
			return true
		}
	}
	return false
}
