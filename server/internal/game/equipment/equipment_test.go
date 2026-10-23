package equipment_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
)

const (
	joeOwner equipment.OwnerID = "joe-owner"
	matchOne equipment.MatchID = "match-one"
)

type equipmentFixture struct {
	Version string `json:"version"`
	Units   struct {
		LogicalTime string `json:"logical_time"`
		Health      string `json:"health"`
		Speed       string `json:"speed"`
		Range       string `json:"range"`
	} `json:"units"`
	Characters []fixtureCharacter `json:"characters"`
	Items      []fixtureItem      `json:"items"`
	Dynamite   struct {
		Damage         int   `json:"damage"`
		BaseRangeCells int   `json:"base_range_cells"`
		FuseUS         int64 `json:"fuse_us"`
		FireDurationUS int64 `json:"fire_duration_us"`
	} `json:"dynamite"`
	Chameleon struct {
		DurationUS int64 `json:"duration_us"`
	} `json:"chameleon"`
	Medkits struct {
		SmallHeal  int `json:"small_heal"`
		MediumHeal int `json:"medium_heal"`
	} `json:"medkits"`
	Scenarios []fixtureScenario `json:"scenarios"`
}

type fixtureCharacter struct {
	Code                     string `json:"code"`
	MaxHealth                int    `json:"max_health"`
	BaseBombCapacity         int    `json:"base_bomb_capacity"`
	BaseBombRangeCells       int    `json:"base_bomb_range_cells"`
	SpeedMilliCellsPerSecond int    `json:"speed_milli_cells_per_second"`
}

type fixtureItem struct {
	Code            string `json:"code"`
	MaxUsesPerMatch int    `json:"max_uses_per_match"`
}

type fixtureScenario struct {
	ID   string `json:"id"`
	Test string `json:"test"`
}

type matchStats struct {
	Health    int
	Capacity  int
	BaseRange int
	Speed     int
}

func TestFixture_G07HasCompleteAcceptedDataBeforeImplementation(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.Version != "g07-equipment/v1" {
		t.Fatalf("fixture version = %q, want g07-equipment/v1", fixture.Version)
	}
	if fixture.Units.LogicalTime != "microseconds" || fixture.Units.Health != "whole_game_units" || fixture.Units.Speed != "milli_cells_per_second" || fixture.Units.Range != "cells" {
		t.Fatalf("fixture units = %+v, want logical microseconds, whole health, milli-cell speed, and cell range", fixture.Units)
	}

	wantCharacters := []fixtureCharacter{
		{Code: "joe", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500},
		{Code: "r2-d3", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500},
		{Code: "zombie", MaxHealth: 20, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500},
	}
	if !reflect.DeepEqual(fixture.Characters, wantCharacters) {
		t.Fatalf("fixture characters = %#v, want %#v", fixture.Characters, wantCharacters)
	}
	wantItems := []fixtureItem{
		{Code: "dynamite", MaxUsesPerMatch: 5}, {Code: "mine", MaxUsesPerMatch: 5}, {Code: "smoke", MaxUsesPerMatch: 3},
		{Code: "chameleon", MaxUsesPerMatch: 3}, {Code: "small-medkit", MaxUsesPerMatch: 5}, {Code: "medium-medkit", MaxUsesPerMatch: 3},
	}
	if !reflect.DeepEqual(fixture.Items, wantItems) {
		t.Fatalf("fixture item limits = %#v, want %#v", fixture.Items, wantItems)
	}
	if fixture.Dynamite.Damage != 15 || fixture.Dynamite.BaseRangeCells != 5 || fixture.Dynamite.FuseUS != 2_000_000 || fixture.Dynamite.FireDurationUS != 1_500_000 {
		t.Fatalf("fixture dynamite = %#v, want damage=15, range=5, fuse=2000000us, fire=1500000us", fixture.Dynamite)
	}
	if fixture.Chameleon.DurationUS != 15_000_000 || fixture.Medkits.SmallHeal != 5 || fixture.Medkits.MediumHeal != 10 {
		t.Fatalf("fixture personal effects = chameleon:%d small:%d medium:%d, want 15000000/5/10", fixture.Chameleon.DurationUS, fixture.Medkits.SmallHeal, fixture.Medkits.MediumHeal)
	}
	assertScenarioMapping(t, fixture)
	assertFixtureMatchesAcceptedCatalog(t, fixture)
}

func TestStartMatch_G07K03EQU01CopiesChosenCharacterStats(t *testing.T) {
	fixture := loadFixture(t)
	wantTuples := map[string]matchStats{
		"joe":    {Health: 15, Capacity: 1, BaseRange: 1, Speed: 2500},
		"r2-d3":  {Health: 15, Capacity: 1, BaseRange: 1, Speed: 2500},
		"zombie": {Health: 20, Capacity: 1, BaseRange: 1, Speed: 2500},
	}
	for _, character := range fixture.Characters {
		t.Run(character.Code, func(t *testing.T) {
			profile := profileFor(fixture, character.Code, nil, equipment.Dynamite)
			state := mustStart(t, equipment.MatchID("stats-"+character.Code), profile)
			want := freshState(equipment.MatchID("stats-"+character.Code), profile)
			if !reflect.DeepEqual(state, want) {
				t.Fatalf("fresh state = %#v, want %#v", state, want)
			}
			if got, want := statsOf(state), wantTuples[character.Code]; got != want {
				t.Fatalf("%s current match stats = %#v, want complete tuple %#v", character.Code, got, want)
			}
			profile.Character.MaxHealth = 999
			if state.Hero.MaxHealth != character.MaxHealth || state.Hero.Health != character.MaxHealth {
				t.Fatalf("caller profile mutation changed match hero %#v, want immutable %d health", state.Hero, character.MaxHealth)
			}
		})
	}
}

func TestStartMatch_G07K03EQU02RestoresPersistentUsesForNewMatch(t *testing.T) {
	fixture := loadFixture(t)
	profile := profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Mine, Uses: 3}}, equipment.Mine)
	first := mustStart(t, matchOne, profile)
	first, _ = mustUse(t, first, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "mine-1", Item: equipment.Mine, AtUS: 1_000_000})
	first, _ = mustUse(t, first, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "mine-2", Item: equipment.Mine, AtUS: 2_000_000})
	if got, want := usesOf(first, equipment.Mine), 1; got != want {
		t.Fatalf("first-match mine remainder after two uses = %d, want %d", got, want)
	}

	second := mustStart(t, "match-two", profile)
	want := freshState("match-two", profile)
	if !reflect.DeepEqual(second, want) {
		t.Fatalf("new match state = %#v, want newly copied persistent loadout %#v", second, want)
	}
	if !reflect.DeepEqual(profile.OwnedUses, []equipment.ItemUses{{Item: equipment.Mine, Uses: 3}}) {
		t.Fatalf("match uses changed persistent profile: %#v", profile.OwnedUses)
	}
}

func TestStartMatch_G07K03EQU05DoesNotCarryPriorMatchHealthBoostsOrEffects(t *testing.T) {
	fixture := loadFixture(t)
	profile := profileFor(fixture, "zombie", []equipment.ItemUses{{Item: equipment.Chameleon, Uses: 2}, {Item: equipment.Mine, Uses: 3}}, equipment.Chameleon)
	prior := mustStart(t, matchOne, profile)
	prior.Hero.Health = 5
	prior.Hero.InvulnerableUntilUS = 9_000_000
	prior.OrdinaryBombCapacity = 3
	prior.AvailableOrdinaryBombs = 2
	prior.BaseBombRangeCells = 4
	prior.SpeedMilliCellsPerSecond = 2875
	prior.SelectedItem = equipment.Mine
	prior.RemainingUses[0].Uses = 0
	prior.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 15_000_001}}

	fresh := mustStart(t, "match-next", profile)
	want := freshState("match-next", profile)
	if !reflect.DeepEqual(fresh, want) {
		t.Fatalf("new match reused prior health, boosts, or effect: got %#v, want %#v", fresh, want)
	}
}

func TestSelectAndUse_ITM12AdditionalSelectionDoesNotReplaceOrdinaryAction(t *testing.T) {
	fixture := loadFixture(t)
	state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}, {Item: equipment.Smoke, Uses: 1}}, equipment.Smoke))
	beforeSelect := cloneState(state)
	selected, selection := mustSelect(t, state, equipment.SelectRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "select-smoke", Item: equipment.Smoke})
	if !reflect.DeepEqual(state, beforeSelect) {
		t.Fatalf("Select mutated caller state: got %#v, want %#v", state, beforeSelect)
	}
	if selection != (equipment.Result{ActionID: "select-smoke", Item: equipment.Smoke, Kind: equipment.SelectedItem}) {
		t.Fatalf("selection result = %#v, want selected smoke result", selection)
	}
	if selected.SelectedItem != equipment.Smoke || selected.OrdinaryBombCapacity != 1 || selected.AvailableOrdinaryBombs != 1 {
		t.Fatalf("selection changed ordinary action: %#v", selected)
	}
	if got := usesOf(selected, equipment.Dynamite); got != 1 {
		t.Fatalf("selection spent neighboring dynamite use = %d, want 1", got)
	}

	beforeUse := cloneState(selected)
	afterUse, result := mustUse(t, selected, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "smoke-1", Item: equipment.Smoke, AtUS: 1_000_000})
	if !reflect.DeepEqual(selected, beforeUse) {
		t.Fatalf("Use mutated caller state: got %#v, want %#v", selected, beforeUse)
	}
	if result.Kind != equipment.PreparedSmoke || result.Dynamite != (equipment.DynamiteResult{}) || result.Effect != (equipment.Effect{}) || result.Healing != 0 {
		t.Fatalf("smoke result = %#v, want opaque prepared smoke only", result)
	}
	if afterUse.OrdinaryBombCapacity != 1 || afterUse.AvailableOrdinaryBombs != 1 || usesOf(afterUse, equipment.Smoke) != 0 {
		t.Fatalf("smoke state = %#v, want one smoke use only and unchanged ordinary charges", afterUse)
	}
}

func TestSelect_G07K01RetainsReceiptReplaysAndScopesActionIDs(t *testing.T) {
	fixture := loadFixture(t)
	profile := profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}, {Item: equipment.Smoke, Uses: 1}}, equipment.Smoke)
	initial := mustStart(t, matchOne, profile)
	request := equipment.SelectRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "select-shared", Item: equipment.Smoke}
	selected, firstResult := mustSelect(t, initial, request)
	wantResult := equipment.Result{ActionID: request.ActionID, Item: equipment.Smoke, Kind: equipment.SelectedItem}
	wantSelected := freshState(matchOne, profile)
	wantSelected.SelectedItem = equipment.Smoke
	wantSelected.Actions = []equipment.ActionReceipt{{ActionID: request.ActionID, Item: equipment.Smoke, Select: true, Result: wantResult}}
	if !reflect.DeepEqual(firstResult, wantResult) || !reflect.DeepEqual(selected, wantSelected) {
		t.Fatalf("Select success = (%#v, %#v), want full receipt/result/state (%#v, %#v)", selected, firstResult, wantSelected, wantResult)
	}

	afterLaterUse, laterResult := mustUse(t, selected, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "later-smoke", Item: equipment.Smoke, AtUS: 1_000_000})
	wantAfterLaterUse := cloneState(wantSelected)
	wantAfterLaterUse.RemainingUses[1].Uses = 0
	wantAfterLaterUse.Actions = append(wantAfterLaterUse.Actions, equipment.ActionReceipt{ActionID: "later-smoke", Item: equipment.Smoke, AtUS: 1_000_000, Result: laterResult})
	if !reflect.DeepEqual(afterLaterUse, wantAfterLaterUse) {
		t.Fatalf("state after later action = %#v, want %#v", afterLaterUse, wantAfterLaterUse)
	}
	replayed, replayedResult := mustSelect(t, afterLaterUse, request)
	if !reflect.DeepEqual(replayedResult, wantResult) || !reflect.DeepEqual(replayed, afterLaterUse) {
		t.Fatalf("Select retry after later action = (%#v, %#v), want unchanged later state and original result", replayed, replayedResult)
	}

	beforeConflict := cloneState(afterLaterUse)
	changedItem, _, err := equipment.Select(afterLaterUse, equipment.SelectRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: request.ActionID, Item: equipment.Dynamite})
	assertSelectRejected(t, err, equipment.ErrActionConflict, afterLaterUse, beforeConflict, changedItem)
	changedKind, _, err := equipment.Use(afterLaterUse, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: request.ActionID, Item: equipment.Smoke, AtUS: 1_000_000})
	assertRejected(t, err, equipment.ErrActionConflict, afterLaterUse, beforeConflict, changedKind)

	for _, tc := range []struct {
		name      string
		matchID   equipment.MatchID
		ownerID   equipment.OwnerID
		character string
	}{
		{name: "both-match-and-owner-differ", matchID: "other-match", ownerID: "r2-owner", character: "r2-d3"},
		{name: "same-owner-other-match", matchID: "other-owner-match", ownerID: joeOwner, character: "joe"},
		{name: "same-match-other-owner", matchID: matchOne, ownerID: "other-owner", character: "r2-d3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			otherProfile := profileFor(fixture, tc.character, []equipment.ItemUses{{Item: equipment.Smoke, Uses: 1}}, equipment.Smoke)
			otherProfile.OwnerID = tc.ownerID
			other := mustStart(t, tc.matchID, otherProfile)
			otherRequest := equipment.SelectRequest{MatchID: tc.matchID, OwnerID: tc.ownerID, ActionID: request.ActionID, Item: equipment.Smoke}
			otherSelected, otherResult := mustSelect(t, other, otherRequest)
			wantOther := freshState(tc.matchID, otherProfile)
			wantOther.Actions = []equipment.ActionReceipt{{ActionID: request.ActionID, Item: equipment.Smoke, Select: true, Result: wantResult}}
			if !reflect.DeepEqual(otherResult, wantResult) || !reflect.DeepEqual(otherSelected, wantOther) {
				t.Fatalf("same ActionID independence = (%#v, %#v), want independent success (%#v, %#v)", otherSelected, otherResult, wantOther, wantResult)
			}
		})
	}
}

func TestValueOperations_G07DoNotAliasPersistentOrReplacementSlices(t *testing.T) {
	fixture := loadFixture(t)
	profile := profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Chameleon, Uses: 2}, {Item: equipment.Smoke, Uses: 1}}, equipment.Chameleon)
	started := mustStart(t, matchOne, profile)
	profile.OwnedUses[0].Uses = 77
	if usesOf(started, equipment.Chameleon) != 2 {
		t.Fatalf("StartMatch returned profile-owned RemainingUses: %#v", started.RemainingUses)
	}
	started.RemainingUses[1].Uses = 88
	if profile.OwnedUses[1].Uses != 1 {
		t.Fatalf("StartMatch returned state aliases profile uses: %#v", profile.OwnedUses)
	}

	inputForSelect := cloneState(started)
	inputForSelect.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 2}}
	inputForSelect.Actions = []equipment.ActionReceipt{{ActionID: "prior", Item: equipment.Chameleon, AtUS: 1, Result: equipment.Result{ActionID: "prior", Item: equipment.Chameleon, Kind: equipment.AppliedChameleon, Effect: equipment.Effect{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 2}}}}
	selected, _ := mustSelect(t, inputForSelect, equipment.SelectRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "select-smoke-isolation", Item: equipment.Chameleon})
	beforeInputMutation := cloneState(selected)
	inputForSelect.RemainingUses[0].Uses = 101
	inputForSelect.Effects[0].ExpiresAtUS = 102
	inputForSelect.Actions[0].Result.Effect.ExpiresAtUS = 103
	if !reflect.DeepEqual(selected, beforeInputMutation) {
		t.Fatalf("Select output aliases input slices: got %#v, want %#v", selected, beforeInputMutation)
	}
	beforeOutputMutation := cloneState(inputForSelect)
	selected.RemainingUses[0].Uses = 104
	selected.Effects[0].ExpiresAtUS = 105
	selected.Actions[0].Result.Effect.ExpiresAtUS = 106
	if !reflect.DeepEqual(inputForSelect, beforeOutputMutation) {
		t.Fatalf("Select input aliases output slices: got %#v, want %#v", inputForSelect, beforeOutputMutation)
	}

	advanceInput := cloneState(beforeInputMutation)
	advanceInput.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 10, ExpiresAtUS: 20}}
	advanced := mustAdvance(t, advanceInput, equipment.AdvanceRequest{MatchID: matchOne, AtUS: 19})
	beforeAdvanceInputMutation := cloneState(advanced)
	advanceInput.RemainingUses[0].Uses = 107
	advanceInput.Effects[0].ExpiresAtUS = 108
	advanceInput.Actions[0].Result.Effect.ExpiresAtUS = 109
	if !reflect.DeepEqual(advanced, beforeAdvanceInputMutation) {
		t.Fatalf("Advance output aliases input slices: got %#v, want %#v", advanced, beforeAdvanceInputMutation)
	}
	beforeAdvanceOutputMutation := cloneState(advanceInput)
	advanced.RemainingUses[0].Uses = 110
	advanced.Effects[0].ExpiresAtUS = 111
	advanced.Actions[0].Result.Effect.ExpiresAtUS = 112
	if !reflect.DeepEqual(advanceInput, beforeAdvanceOutputMutation) {
		t.Fatalf("Advance input aliases output slices: got %#v, want %#v", advanceInput, beforeAdvanceOutputMutation)
	}
}

func TestUse_G07DoesNotAliasPreexistingEffectsOrRetainedActions(t *testing.T) {
	fixture := loadFixture(t)
	state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 1}}, equipment.SmallMedkit))
	state.Hero.Health = 10
	state.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 20}}
	state.Actions = make([]equipment.ActionReceipt, 1, 4)
	state.Actions[0] = equipment.ActionReceipt{
		ActionID: "retained", Item: equipment.Chameleon, AtUS: 1,
		Result: equipment.Result{ActionID: "retained", Item: equipment.Chameleon, Kind: equipment.AppliedChameleon, Effect: equipment.Effect{Item: equipment.Chameleon, StartedAtUS: 1, ExpiresAtUS: 20}},
	}

	next, result := mustUse(t, state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "healing-with-history", Item: equipment.SmallMedkit, AtUS: 5})
	wantResult := equipment.Result{ActionID: "healing-with-history", Item: equipment.SmallMedkit, Kind: equipment.AppliedHealing, Healing: fixture.Medkits.SmallHeal}
	if !reflect.DeepEqual(result, wantResult) || len(next.Effects) != 1 || len(next.Actions) != 2 {
		t.Fatalf("successful Use = (%#v, %#v), want retained effect/action plus healing receipt", next, result)
	}

	inputBeforeOutputMutation := cloneState(state)
	next.Effects[0].ExpiresAtUS = 99
	next.Actions[0].Item = equipment.Dynamite
	next.Actions[0].Result.Effect.ExpiresAtUS = 98
	if !reflect.DeepEqual(state, inputBeforeOutputMutation) {
		t.Fatalf("Use output aliases input effects/actions: got %#v, want %#v", state, inputBeforeOutputMutation)
	}

	outputBeforeInputMutation := cloneState(next)
	state.Effects[0].ExpiresAtUS = 97
	state.Actions[0].Item = equipment.Smoke
	state.Actions[0].Result.Effect.ExpiresAtUS = 96
	if !reflect.DeepEqual(next, outputBeforeInputMutation) {
		t.Fatalf("Use input aliases output effects/actions: got %#v, want %#v", next, outputBeforeInputMutation)
	}
}

func TestUse_G07K01ITM01ActionReplayDoesNotSpendTwice(t *testing.T) {
	fixture := loadFixture(t)
	state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}, {Item: equipment.Smoke, Uses: 1}}, equipment.Dynamite))
	request := equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "same-dynamite", Item: equipment.Dynamite, AtUS: 1_000_000}
	afterUse, first := mustUse(t, state, request)
	afterOtherAction, _ := mustSelect(t, afterUse, equipment.SelectRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "later-select", Item: equipment.Dynamite})
	replayed, second := mustUse(t, afterOtherAction, request)
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("replayed result = %#v, want original %#v", second, first)
	}
	if !reflect.DeepEqual(replayed, afterOtherAction) {
		t.Fatalf("replayed action rolled back or changed later state: got %#v, want %#v", replayed, afterOtherAction)
	}
	if got := usesOf(replayed, equipment.Dynamite); got != 0 {
		t.Fatalf("same action id spent dynamite again; remaining = %d, want 0", got)
	}
}

func TestUse_G07K01ITM02DynamiteKeepsOrdinaryCharge(t *testing.T) {
	fixture := loadFixture(t)
	state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}}, equipment.Dynamite))
	before := cloneState(state)
	after, result := mustUse(t, state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "dynamite", Item: equipment.Dynamite, AtUS: 1_000_000})
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("dynamite use mutated caller state: got %#v, want %#v", state, before)
	}
	want := freshState(matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}}, equipment.Dynamite))
	want.RemainingUses = []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 0}}
	want.Actions = []equipment.ActionReceipt{{ActionID: "dynamite", Item: equipment.Dynamite, AtUS: 1_000_000, Result: result}}
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("dynamite state = %#v, want full state %#v", after, want)
	}
	if after.AvailableOrdinaryBombs != 1 || after.OrdinaryBombCapacity != 1 {
		t.Fatalf("dynamite changed ordinary charges = %d/%d, want 1/1", after.AvailableOrdinaryBombs, after.OrdinaryBombCapacity)
	}
}

func TestUse_G07K01ITM03DynamitePreparedResult(t *testing.T) {
	fixture := loadFixture(t)
	state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}}, equipment.Dynamite))
	_, result := mustUse(t, state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "dynamite-data", Item: equipment.Dynamite, AtUS: 1_000_000})
	want := equipment.Result{
		ActionID: "dynamite-data", Item: equipment.Dynamite, Kind: equipment.PreparedDynamite,
		Dynamite: equipment.DynamiteResult{Damage: fixture.Dynamite.Damage, BaseRangeCells: fixture.Dynamite.BaseRangeCells, FuseUS: fixture.Dynamite.FuseUS, FireDurationUS: fixture.Dynamite.FireDurationUS},
	}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("dynamite prepared result = %#v, want %#v", result, want)
	}
}

func TestUse_G07K02ITM09ChameleonExactExpiryAndProhibitedRepeat(t *testing.T) {
	fixture := loadFixture(t)
	state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Chameleon, Uses: 2}}, equipment.Chameleon))
	request := equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "camo-first", Item: equipment.Chameleon, AtUS: 1_000_000}
	active, result := mustUse(t, state, request)
	wantEffect := equipment.Effect{Item: equipment.Chameleon, StartedAtUS: request.AtUS, ExpiresAtUS: request.AtUS + fixture.Chameleon.DurationUS}
	if !reflect.DeepEqual(result, equipment.Result{ActionID: request.ActionID, Item: equipment.Chameleon, Kind: equipment.AppliedChameleon, Effect: wantEffect}) {
		t.Fatalf("chameleon result = %#v, want exact 15-second effect", result)
	}
	if !reflect.DeepEqual(active.Effects, []equipment.Effect{wantEffect}) || usesOf(active, equipment.Chameleon) != 1 {
		t.Fatalf("active chameleon state = %#v, want one active effect and one remaining use", active)
	}

	beforeRepeat := cloneState(active)
	rejected, _, err := equipment.Use(active, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "camo-prohibited", Item: equipment.Chameleon, AtUS: wantEffect.ExpiresAtUS - 1})
	assertRejected(t, err, equipment.ErrEffectActive, active, beforeRepeat, rejected)

	stillActive := mustAdvance(t, active, equipment.AdvanceRequest{MatchID: matchOne, AtUS: wantEffect.ExpiresAtUS - 1})
	if !reflect.DeepEqual(active, beforeRepeat) {
		t.Fatalf("Advance mutated caller state: got %#v, want %#v", active, beforeRepeat)
	}
	if !reflect.DeepEqual(stillActive.Effects, []equipment.Effect{wantEffect}) {
		t.Fatalf("effect expired before exact boundary: %#v", stillActive.Effects)
	}
	expired := mustAdvance(t, stillActive, equipment.AdvanceRequest{MatchID: matchOne, AtUS: wantEffect.ExpiresAtUS})
	if len(expired.Effects) != 0 {
		t.Fatalf("effect remained at exact 15-second expiry: %#v", expired.Effects)
	}
	secondRequest := equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "camo-second", Item: equipment.Chameleon, AtUS: wantEffect.ExpiresAtUS}
	fresh, secondResult := mustUse(t, expired, secondRequest)
	wantFreshEffect := equipment.Effect{Item: equipment.Chameleon, StartedAtUS: secondRequest.AtUS, ExpiresAtUS: secondRequest.AtUS + fixture.Chameleon.DurationUS}
	wantSecondResult := equipment.Result{ActionID: secondRequest.ActionID, Item: equipment.Chameleon, Kind: equipment.AppliedChameleon, Effect: wantFreshEffect}
	if !reflect.DeepEqual(secondResult, wantSecondResult) || !reflect.DeepEqual(fresh.Effects, []equipment.Effect{wantFreshEffect}) || usesOf(fresh, equipment.Chameleon) != 0 {
		t.Fatalf("post-expiry chameleon = (%#v, %#v), want one fresh effect, exact result, and zero remaining uses", fresh, secondResult)
	}
	if got, want := len(fresh.Actions), 2; got != want || fresh.Actions[0].ActionID != request.ActionID || fresh.Actions[1].ActionID != secondRequest.ActionID {
		t.Fatalf("post-expiry action history = %#v, want two distinct chameleon receipts", fresh.Actions)
	}
}

func TestUse_G07K02ChameleonExpiryInt64BoundaryIsAtomic(t *testing.T) {
	fixture := loadFixture(t)
	profile := profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Chameleon, Uses: 1}}, equipment.Chameleon)
	edgeState := mustStart(t, "chameleon-int64-edge", profile)
	edgeAtUS := int64(math.MaxInt64) - fixture.Chameleon.DurationUS
	edgeNext, edgeResult := mustUse(t, edgeState, equipment.UseRequest{MatchID: "chameleon-int64-edge", OwnerID: joeOwner, ActionID: "int64-edge", Item: equipment.Chameleon, AtUS: edgeAtUS})
	wantEdgeEffect := equipment.Effect{Item: equipment.Chameleon, StartedAtUS: edgeAtUS, ExpiresAtUS: math.MaxInt64}
	wantEdgeResult := equipment.Result{ActionID: "int64-edge", Item: equipment.Chameleon, Kind: equipment.AppliedChameleon, Effect: wantEdgeEffect}
	if !reflect.DeepEqual(edgeResult, wantEdgeResult) || !reflect.DeepEqual(edgeNext.Effects, []equipment.Effect{wantEdgeEffect}) || usesOf(edgeNext, equipment.Chameleon) != 0 {
		t.Fatalf("representable chameleon edge = (%#v, %#v), want MaxInt64 expiry and one debit", edgeNext, edgeResult)
	}

	overflowState := mustStart(t, "chameleon-int64-overflow", profile)
	overflowState.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 0, ExpiresAtUS: 1}}
	overflowState.Actions = []equipment.ActionReceipt{{ActionID: "retained", Item: equipment.Chameleon, Result: equipment.Result{ActionID: "retained", Item: equipment.Chameleon, Kind: equipment.AppliedChameleon, Effect: equipment.Effect{Item: equipment.Chameleon, StartedAtUS: 0, ExpiresAtUS: 1}}}}
	before := cloneState(overflowState)
	next, result, err := equipment.Use(overflowState, equipment.UseRequest{MatchID: "chameleon-int64-overflow", OwnerID: joeOwner, ActionID: "int64-overflow", Item: equipment.Chameleon, AtUS: edgeAtUS + 1})
	if !errors.Is(err, equipment.ErrInvalidAction) {
		t.Fatalf("unrepresentable chameleon expiry error = %v, want ErrInvalidAction", err)
	}
	if result != (equipment.Result{}) || !reflect.DeepEqual(next, before) || !reflect.DeepEqual(overflowState, before) {
		t.Fatalf("overflow rejection = (result:%#v next:%#v input:%#v), want zero result and unchanged complete state %#v", result, next, overflowState, before)
	}

	beforeOutputMutation := cloneState(overflowState)
	next.RemainingUses[0].Uses = 99
	next.Effects[0].ExpiresAtUS = 98
	next.Actions[0].Result.Effect.ExpiresAtUS = 97
	if !reflect.DeepEqual(overflowState, beforeOutputMutation) {
		t.Fatalf("overflow rejection returned an aliased state: got %#v, want %#v", overflowState, beforeOutputMutation)
	}
	beforeInputMutation := cloneState(next)
	overflowState.RemainingUses[0].Uses = 96
	overflowState.Effects[0].ExpiresAtUS = 95
	overflowState.Actions[0].Result.Effect.ExpiresAtUS = 94
	if !reflect.DeepEqual(next, beforeInputMutation) {
		t.Fatalf("overflow rejection state aliases input: got %#v, want %#v", next, beforeInputMutation)
	}
}

func TestUse_G07K02ITM10SmallMedkitCapsAndFullHealthRejects(t *testing.T) {
	fixture := loadFixture(t)
	for _, tc := range []struct {
		name       string
		health     int
		wantHealth int
	}{
		{name: "nominal-five", health: 9, wantHealth: 14},
		{name: "over-cap-to-maximum", health: 14, wantHealth: 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 1}}, equipment.SmallMedkit))
			state.Hero.Health = tc.health
			state.Hero.InvulnerableUntilUS = 9_000_000
			after, result := mustUse(t, state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: equipment.ActionID("small-" + tc.name), Item: equipment.SmallMedkit, AtUS: 1_000_000})
			wantResult := equipment.Result{ActionID: equipment.ActionID("small-" + tc.name), Item: equipment.SmallMedkit, Kind: equipment.AppliedHealing, Healing: fixture.Medkits.SmallHeal}
			if !reflect.DeepEqual(result, wantResult) || after.Hero.Health != tc.wantHealth || after.Hero.InvulnerableUntilUS != 9_000_000 || usesOf(after, equipment.SmallMedkit) != 0 {
				t.Fatalf("small medkit %s = (%#v, %#v), want health=%d, exact healing=5, unchanged immunity, one debit", tc.name, after, result, tc.wantHealth)
			}
		})
	}
	full := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 1}}, equipment.SmallMedkit))
	beforeFull := cloneState(full)
	rejected, _, err := equipment.Use(full, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "full-small-heal", Item: equipment.SmallMedkit, AtUS: 2_000_000})
	assertRejected(t, err, equipment.ErrHealthFull, full, beforeFull, rejected)
}

func TestUse_G07K02ITM11MediumMedkitHealsCapsAndCannotHealDead(t *testing.T) {
	fixture := loadFixture(t)
	for _, tc := range []struct {
		name       string
		health     int
		wantHealth int
	}{
		{name: "nominal-ten", health: 5, wantHealth: 15},
		{name: "over-cap-to-maximum", health: 19, wantHealth: 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := mustStart(t, matchOne, profileFor(fixture, "zombie", []equipment.ItemUses{{Item: equipment.MediumMedkit, Uses: 1}}, equipment.MediumMedkit))
			state.Hero.Health = tc.health
			state.Hero.InvulnerableUntilUS = 9_000_000
			after, result := mustUse(t, state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: equipment.ActionID("medium-" + tc.name), Item: equipment.MediumMedkit, AtUS: 1_000_000})
			wantResult := equipment.Result{ActionID: equipment.ActionID("medium-" + tc.name), Item: equipment.MediumMedkit, Kind: equipment.AppliedHealing, Healing: fixture.Medkits.MediumHeal}
			if !reflect.DeepEqual(result, wantResult) || after.Hero.Health != tc.wantHealth || after.Hero.InvulnerableUntilUS != 9_000_000 || usesOf(after, equipment.MediumMedkit) != 0 {
				t.Fatalf("medium medkit %s = (%#v, %#v), want health=%d, exact healing=10, unchanged immunity, one debit", tc.name, after, result, tc.wantHealth)
			}
		})
	}
	dead := mustStart(t, matchOne, profileFor(fixture, "zombie", []equipment.ItemUses{{Item: equipment.MediumMedkit, Uses: 1}}, equipment.MediumMedkit))
	dead.Hero.Health = 0
	dead.Hero.Alive = false
	beforeDead := cloneState(dead)
	rejected, _, err := equipment.Use(dead, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "dead-medium-heal", Item: equipment.MediumMedkit, AtUS: 1_000_000})
	assertRejected(t, err, equipment.ErrOwnerDead, dead, beforeDead, rejected)
}

func TestUse_RejectsEachDocumentedInputBoundaryWithoutStateChange(t *testing.T) {
	fixture := loadFixture(t)
	base := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}, {Item: equipment.Chameleon, Uses: 1}, {Item: equipment.SmallMedkit, Uses: 1}}, equipment.Dynamite))
	dead := cloneState(base)
	dead.Hero.Alive = false
	full := cloneState(base)
	full.SelectedItem = equipment.SmallMedkit
	active := cloneState(base)
	active.SelectedItem = equipment.Chameleon
	active.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 0, ExpiresAtUS: 15_000_000}}
	conflict := cloneState(base)
	conflict.Actions = []equipment.ActionReceipt{{ActionID: "occupied-id", Item: equipment.Dynamite, AtUS: 1, Result: equipment.Result{ActionID: "occupied-id", Item: equipment.Dynamite, Kind: equipment.PreparedDynamite}}}

	tests := []struct {
		name    string
		state   equipment.State
		request equipment.UseRequest
		wantErr error
	}{
		{"different-match", base, equipment.UseRequest{MatchID: "other-match", OwnerID: joeOwner, ActionID: "wrong-match", Item: equipment.Dynamite, AtUS: 1}, equipment.ErrInvalidMatch},
		{"different-owner", base, equipment.UseRequest{MatchID: matchOne, OwnerID: "other-owner", ActionID: "wrong-owner", Item: equipment.Dynamite, AtUS: 1}, equipment.ErrInvalidOwner},
		{"empty-action-id", base, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, Item: equipment.Dynamite, AtUS: 1}, equipment.ErrInvalidAction},
		{"action-id-with-different-payload", conflict, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "occupied-id", Item: equipment.Dynamite, AtUS: 2}, equipment.ErrActionConflict},
		{"unknown-item", base, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "unknown", Item: "not-first-pvp", AtUS: 1}, equipment.ErrUnknownItem},
		{"dead-owner", dead, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "dead", Item: equipment.Dynamite, AtUS: 1}, equipment.ErrOwnerDead},
		{"inactive-match", inactiveState(base), equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "inactive", Item: equipment.Dynamite, AtUS: 1}, equipment.ErrMatchInactive},
		{"zero-item-uses", noUsesState(base, equipment.Dynamite), equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "empty", Item: equipment.Dynamite, AtUS: 1}, equipment.ErrNoUses},
		{"effect-already-active", active, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "active", Item: equipment.Chameleon, AtUS: 1}, equipment.ErrEffectActive},
		{"health-already-full", full, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "full", Item: equipment.SmallMedkit, AtUS: 1}, equipment.ErrHealthFull},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := cloneState(tc.state)
			got, _, err := equipment.Use(tc.state, tc.request)
			assertRejected(t, err, tc.wantErr, tc.state, before, got)
		})
	}
}

func TestUse_MineAndSmokeReturnOnlyPreparedResultsForFutureComponents(t *testing.T) {
	fixture := loadFixture(t)
	for _, tc := range []struct {
		item equipment.ItemCode
		kind equipment.ResultKind
	}{
		{item: equipment.Mine, kind: equipment.PreparedMine},
		{item: equipment.Smoke, kind: equipment.PreparedSmoke},
	} {
		t.Run(string(tc.item), func(t *testing.T) {
			state := mustStart(t, matchOne, profileFor(fixture, "joe", []equipment.ItemUses{{Item: tc.item, Uses: 1}}, tc.item))
			after, result := mustUse(t, state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: equipment.ActionID("prepare-" + string(tc.item)), Item: tc.item, AtUS: 1_000_000})
			want := equipment.Result{ActionID: equipment.ActionID("prepare-" + string(tc.item)), Item: tc.item, Kind: tc.kind}
			if !reflect.DeepEqual(result, want) {
				t.Fatalf("%s result = %#v, want opaque prepared result %#v", tc.item, result, want)
			}
			if usesOf(after, tc.item) != 0 || after.Hero != state.Hero || after.OrdinaryBombCapacity != state.OrdinaryBombCapacity || after.AvailableOrdinaryBombs != state.AvailableOrdinaryBombs {
				t.Fatalf("%s preparation changed unrelated G08/G09 or ordinary state: %#v", tc.item, after)
			}
		})
	}
}

func loadFixture(t *testing.T) equipmentFixture {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "G07", "equipment-contract.json"))
	if err != nil {
		t.Fatalf("read G07 fixture: %v", err)
	}
	var fixture equipmentFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode G07 fixture: %v", err)
	}
	return fixture
}

func assertScenarioMapping(t *testing.T, fixture equipmentFixture) {
	t.Helper()
	want := []string{"ITM-01", "ITM-02", "ITM-03", "ITM-09", "ITM-10", "ITM-11", "ITM-12", "EQU-01", "EQU-02", "EQU-05"}
	got := make([]string, len(fixture.Scenarios))
	for index, scenario := range fixture.Scenarios {
		if scenario.Test == "" {
			t.Fatalf("scenario %q has no executable test mapping", scenario.ID)
		}
		got[index] = scenario.ID
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fixture scenarios = %v, want %v", got, want)
	}
}

func assertFixtureMatchesAcceptedCatalog(t *testing.T, fixture equipmentFixture) {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS(repositoryRoot(t)))
	if err != nil {
		t.Fatalf("load accepted F04 release: %v", err)
	}
	manifest := release.Manifest()
	if got, want := manifest.Characters, fixture.Characters; !sameCatalogCharacters(got, want) {
		t.Fatalf("F04 character stats do not match G07 fixture: %#v", got)
	}
	if !sameCatalogItems(manifest.Items, fixture.Items) {
		t.Fatalf("F04 item limits do not match G07 fixture: %#v", manifest.Items)
	}
}

func sameCatalogCharacters(got []catalog.Character, want []fixtureCharacter) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index].Code != want[index].Code || got[index].MaxHealth != want[index].MaxHealth || got[index].BaseBombCapacity != want[index].BaseBombCapacity || got[index].BaseBombRangeCells != want[index].BaseBombRangeCells || got[index].SpeedMilliCellsPerSecond != want[index].SpeedMilliCellsPerSecond {
			return false
		}
	}
	return true
}

func sameCatalogItems(got []catalog.Item, want []fixtureItem) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index].Code != want[index].Code || got[index].MaxUsesPerMatch != want[index].MaxUsesPerMatch {
			return false
		}
	}
	return true
}

func profileFor(fixture equipmentFixture, characterCode string, uses []equipment.ItemUses, selected equipment.ItemCode) equipment.Profile {
	for _, character := range fixture.Characters {
		if character.Code == characterCode {
			return equipment.Profile{
				OwnerID:   joeOwner,
				Character: equipment.CharacterStats{Code: character.Code, MaxHealth: character.MaxHealth, BaseBombCapacity: character.BaseBombCapacity, BaseBombRangeCells: character.BaseBombRangeCells, SpeedMilliCellsPerSecond: character.SpeedMilliCellsPerSecond},
				OwnedUses: append([]equipment.ItemUses(nil), uses...), SelectedItem: selected,
			}
		}
	}
	panic("fixture character is absent: " + characterCode)
}

func freshState(matchID equipment.MatchID, profile equipment.Profile) equipment.State {
	return equipment.State{
		MatchID: matchID, OwnerID: profile.OwnerID, Active: true,
		Hero:                 equipment.Hero{Health: profile.Character.MaxHealth, MaxHealth: profile.Character.MaxHealth, Alive: true},
		OrdinaryBombCapacity: profile.Character.BaseBombCapacity, AvailableOrdinaryBombs: profile.Character.BaseBombCapacity,
		BaseBombRangeCells: profile.Character.BaseBombRangeCells, SpeedMilliCellsPerSecond: profile.Character.SpeedMilliCellsPerSecond,
		SelectedItem: profile.SelectedItem, RemainingUses: append([]equipment.ItemUses(nil), profile.OwnedUses...),
	}
}

func statsOf(state equipment.State) matchStats {
	return matchStats{Health: state.Hero.MaxHealth, Capacity: state.OrdinaryBombCapacity, BaseRange: state.BaseBombRangeCells, Speed: state.SpeedMilliCellsPerSecond}
}

func mustStart(t *testing.T, matchID equipment.MatchID, profile equipment.Profile) equipment.State {
	t.Helper()
	state, err := equipment.StartMatch(matchID, profile)
	if err != nil {
		t.Fatalf("StartMatch(%q) error = %v", matchID, err)
	}
	return state
}

func mustSelect(t *testing.T, state equipment.State, request equipment.SelectRequest) (equipment.State, equipment.Result) {
	t.Helper()
	next, result, err := equipment.Select(state, request)
	if err != nil {
		t.Fatalf("Select(%#v) error = %v", request, err)
	}
	return next, result
}

func mustUse(t *testing.T, state equipment.State, request equipment.UseRequest) (equipment.State, equipment.Result) {
	t.Helper()
	next, result, err := equipment.Use(state, request)
	if err != nil {
		t.Fatalf("Use(%#v) error = %v", request, err)
	}
	return next, result
}

func mustAdvance(t *testing.T, state equipment.State, request equipment.AdvanceRequest) equipment.State {
	t.Helper()
	next, err := equipment.Advance(state, request)
	if err != nil {
		t.Fatalf("Advance(%#v) error = %v", request, err)
	}
	return next
}

func assertRejected(t *testing.T, err, want error, input, inputBefore, got equipment.State) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("rejection error = %v, want %v", err, want)
	}
	if !reflect.DeepEqual(input, inputBefore) {
		t.Fatalf("rejected action mutated input: got %#v, want %#v", input, inputBefore)
	}
	if !reflect.DeepEqual(got, inputBefore) {
		t.Fatalf("rejected action returned %#v, want unchanged %#v", got, inputBefore)
	}
}

func assertSelectRejected(t *testing.T, err, want error, input, inputBefore, got equipment.State) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("selection rejection error = %v, want %v", err, want)
	}
	if !reflect.DeepEqual(input, inputBefore) {
		t.Fatalf("rejected selection mutated input: got %#v, want %#v", input, inputBefore)
	}
	if !reflect.DeepEqual(got, inputBefore) {
		t.Fatalf("rejected selection returned %#v, want unchanged %#v", got, inputBefore)
	}
}

func usesOf(state equipment.State, item equipment.ItemCode) int {
	for _, remaining := range state.RemainingUses {
		if remaining.Item == item {
			return remaining.Uses
		}
	}
	return 0
}

func cloneState(state equipment.State) equipment.State {
	clone := state
	clone.RemainingUses = append([]equipment.ItemUses(nil), state.RemainingUses...)
	clone.Effects = append([]equipment.Effect(nil), state.Effects...)
	clone.Actions = append([]equipment.ActionReceipt(nil), state.Actions...)
	return clone
}

func inactiveState(state equipment.State) equipment.State {
	state = cloneState(state)
	state.Active = false
	return state
}

func noUsesState(state equipment.State, item equipment.ItemCode) equipment.State {
	state = cloneState(state)
	for index := range state.RemainingUses {
		if state.RemainingUses[index].Item == item {
			state.RemainingUses[index].Uses = 0
		}
	}
	return state
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate G07 test source")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(source), "..", "..", "..", ".."))
}
