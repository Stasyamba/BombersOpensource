package game_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
)

const pickupPhaseAtUS int64 = 200_000

func TestPickupPhaseKeepsCurrentEquipmentFields(t *testing.T) {
	for _, tc := range []struct {
		name          string
		command       game.Command
		wantSmall     int
		wantSmoke     int
		wantChameleon int
		wantSelected  equipment.ItemCode
		wantEffects   int
		wantSmokeArea int
	}{
		{
			name:          "smoke",
			command:       phaseUse("smoke", equipment.Smoke),
			wantSmall:     2,
			wantSmoke:     1,
			wantChameleon: 2,
			wantSelected:  equipment.Smoke,
			wantSmokeArea: 1,
		},
		{
			name:          "chameleon",
			command:       phaseUse("camo", equipment.Chameleon),
			wantSmall:     2,
			wantSmoke:     2,
			wantChameleon: 1,
			wantSelected:  equipment.Chameleon,
			wantEffects:   1,
		},
		{
			name:          "select",
			command:       game.Command{ID: "select", AtUS: pickupPhaseAtUS, PlayerID: "anna", Select: &equipment.SelectRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "select", Item: equipment.Smoke}},
			wantSmall:     2,
			wantSmoke:     2,
			wantChameleon: 2,
			wantSelected:  equipment.Smoke,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := phaseOtherPlayerGold(t, "phase-"+tc.name)
			state.Players[0].Equipment.SelectedItem = tc.wantSelected
			got, err := game.Step(game.Request{State: state, UntilUS: 300_000, ReportCommandRejections: true, Commands: []game.Command{tc.command}})
			if err != nil {
				t.Fatal(err)
			}
			anna := got.State.Players[0].Equipment
			if anna.Hero.Health != 3 || anna.OrdinaryBombCapacity != 1 || anna.AvailableOrdinaryBombs != 1 || remainingItemUses(anna, equipment.SmallMedkit) != tc.wantSmall || remainingItemUses(anna, equipment.Smoke) != tc.wantSmoke || remainingItemUses(anna, equipment.Chameleon) != tc.wantChameleon || anna.SelectedItem != tc.wantSelected || len(anna.Effects) != tc.wantEffects || len(anna.Actions) != 1 || len(got.State.Smoke.Areas) != tc.wantSmokeArea {
				t.Fatalf("anna equipment after pickup=%#v smoke=%#v", anna, got.State.Smoke)
			}
			assertOtherPlayerGold(t, got)

			// The pickup reducer receives copies. These mutations must not leak
			// back into the pre-Step player or its retained nested slices.
			got.State.Players[0].Equipment.RemainingUses[0].Uses = 99
			if len(got.State.Players[0].Equipment.Effects) != 0 {
				got.State.Players[0].Equipment.Effects[0].ExpiresAtUS = 99
			}
			got.State.Players[0].Equipment.Actions[0].Result.Effect.ExpiresAtUS = 99
			if remainingItemUses(state.Players[0].Equipment, equipment.SmallMedkit) != 2 || len(state.Players[0].Equipment.Effects) != 0 || len(state.Players[0].Equipment.Actions) != 0 {
				t.Fatalf("pickup result aliases input equipment: input=%#v result=%#v", state.Players[0].Equipment, got.State.Players[0].Equipment)
			}
		})
	}
}

func TestPickupPhaseKeepsMedkitStockAndHealDelta(t *testing.T) {
	state := stateWithVisibleBonus(t, mapstate.BonusHeal, "phase-heal", 0)
	phaseEquipment(t, &state, 10)
	got, err := game.Step(game.Request{State: state, UntilUS: 300_000, ReportCommandRejections: true, Commands: []game.Command{phaseUse("heal", equipment.SmallMedkit)}})
	if err != nil {
		t.Fatal(err)
	}
	anna := got.State.Players[0].Equipment
	if anna.Hero.Health != 15 || remainingItemUses(anna, equipment.SmallMedkit) != 1 || len(anna.Actions) != 1 || len(got.Rejections) != 0 || len(got.PickupDeltas) != 1 || got.PickupDeltas[0] != (game.PickupDelta{PlayerID: "anna", HealedHealth: 5, Collected: game.PickupCollections{Health: 1}}) {
		t.Fatalf("same-player medkit/pickup=%#v deltas=%#v rejections=%#v", anna, got.PickupDeltas, got.Rejections)
	}
}

func TestPickupPhaseKeepsAcceptedCommandWhenLaterCommandIsRejected(t *testing.T) {
	state := phaseOtherPlayerGold(t, "phase-conflict")
	commands := []game.Command{
		{ID: "01-smoke", AtUS: pickupPhaseAtUS, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "same", Item: equipment.Smoke, AtUS: pickupPhaseAtUS}},
		{ID: "02-conflict", AtUS: pickupPhaseAtUS, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "same", Item: equipment.Chameleon, AtUS: pickupPhaseAtUS}},
	}
	got, err := game.Step(game.Request{State: state, UntilUS: 300_000, ReportCommandRejections: true, Commands: commands})
	if err != nil {
		t.Fatal(err)
	}
	anna := got.State.Players[0].Equipment
	if remainingItemUses(anna, equipment.SmallMedkit) != 2 || remainingItemUses(anna, equipment.Smoke) != 1 || remainingItemUses(anna, equipment.Chameleon) != 2 || len(anna.Actions) != 1 || len(anna.Effects) != 0 || len(got.State.Smoke.Areas) != 1 || len(got.Rejections) != 1 {
		t.Fatalf("accepted/rejected pickup phase=%#v smoke=%#v rejections=%#v", anna, got.State.Smoke, got.Rejections)
	}
	if len(got.Intents) != 1 || got.Intents[0].PlayerID != "boris" || len(got.PickupDeltas) != 1 || got.PickupDeltas[0] != (game.PickupDelta{PlayerID: "boris", Gold: 1, Collected: game.PickupCollections{Gold: 1}}) || len(got.State.Pickups.Receipts) != 1 {
		t.Fatalf("accepted/rejected pickup intents=%#v deltas=%#v receipts=%#v", got.Intents, got.PickupDeltas, got.State.Pickups.Receipts)
	}
}

func TestPickupPhaseLateInvalidPickupRollsBackWholeStep(t *testing.T) {
	state := phaseOtherPlayerGold(t, "phase-invalid")
	state.Pickups.Bonuses[0].Kind = mapstate.BonusKind("invalid")
	before, beforeMap := stateDigest(state), state.Map.PublicSnapshot()
	_, err := game.Step(game.Request{State: state, UntilUS: 300_000, Commands: []game.Command{phaseUse("smoke", equipment.Smoke)}})
	if !errors.Is(err, game.ErrInvalidStep) || stateDigest(state) != before || !reflect.DeepEqual(state.Map.PublicSnapshot(), beforeMap) {
		t.Fatalf("late invalid pickup error=%v state=%#v map=%#v", err, state, state.Map.PublicSnapshot())
	}
	got, err := game.Step(game.Request{State: state, UntilUS: 300_000, Commands: []game.Command{phaseUse("smoke", equipment.Smoke)}})
	if !errors.Is(err, game.ErrInvalidStep) || stateDigest(got.State) != before || !reflect.DeepEqual(got.State.Map.PublicSnapshot(), beforeMap) {
		t.Fatalf("late invalid pickup result=(%#v, %v)", got.State, err)
	}
}

func phaseOtherPlayerGold(t *testing.T, bonusID string) game.World {
	t.Helper()
	state := stateWithVisibleBonus(t, mapstate.BonusGold, pickup.BonusID(bonusID), 1)
	state.Players[0].Movement = movement.State{Position: geometry.Point{X: 120_000}}
	state.Players[1].Movement = movement.State{Position: geometry.Point{}, Held: []geometry.Direction{geometry.Right}}
	phaseEquipment(t, &state, 3)
	state.Players[0].Equipment.SelectedItem = equipment.Smoke
	return state
}

func phaseEquipment(t *testing.T, state *game.World, health int) {
	t.Helper()
	equipmentState, err := equipment.StartMatch("match-1", equipment.Profile{
		OwnerID:      "anna",
		Character:    equipment.CharacterStats{Code: "joe", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500},
		SelectedItem: equipment.SmallMedkit,
		OwnedUses:    []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 2}, {Item: equipment.Smoke, Uses: 2}, {Item: equipment.Chameleon, Uses: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	equipmentState.Hero.Health = health
	state.Players[0].Equipment = equipmentState
}

func phaseUse(actionID string, item equipment.ItemCode) game.Command {
	return game.Command{ID: actionID, AtUS: pickupPhaseAtUS, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: equipment.ActionID(actionID), Item: item, AtUS: pickupPhaseAtUS}}
}

func assertOtherPlayerGold(t *testing.T, got game.Result) {
	t.Helper()
	if len(got.Intents) != 1 || got.Intents[0].Kind != game.IntentGoldCredit || got.Intents[0].PlayerID != "boris" || len(got.PickupDeltas) != 1 || got.PickupDeltas[0] != (game.PickupDelta{PlayerID: "boris", Gold: 1, Collected: game.PickupCollections{Gold: 1}}) || len(got.State.Pickups.Receipts) != 1 || len(got.Rejections) != 0 {
		t.Fatalf("other-player gold intents=%#v deltas=%#v receipts=%#v rejections=%#v", got.Intents, got.PickupDeltas, got.State.Pickups.Receipts, got.Rejections)
	}
}
