//go:build integration

package g13_test

import (
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

func TestIntegrationG13_WorldStepReturnsCompleteSnapshotAndDeferredIntent(t *testing.T) {
	anna := equipment.State{MatchID: "match-1", OwnerID: "anna", Active: true, Hero: equipment.Hero{Health: 15, MaxHealth: 15, Alive: true}, OrdinaryBombCapacity: 1, AvailableOrdinaryBombs: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500}
	boris := equipment.State{MatchID: "match-1", OwnerID: "boris", Active: true, Hero: equipment.Hero{Health: 15, MaxHealth: 15, Alive: true}, OrdinaryBombCapacity: 1, AvailableOrdinaryBombs: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500}
	result, err := game.Step(game.Request{
		State: game.World{
			Scope: game.Scope{MatchID: "match-1", RoundID: "round-1"}, Rewards: catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, SimultaneousFinalDefeat: 7}, Map: testMap(t),
			Players: []game.Player{{ID: "anna", Movement: worldMovement(geometry.Point{}), Equipment: anna}, {ID: "boris", Movement: worldMovement(geometry.Point{X: 40_000}), Equipment: boris}},
			Bombs:   game.BombState{Active: true}, Pickups: game.PickupState{Active: true}, Round: round.State{Result: round.Result{Status: round.InProgress}, Participants: []round.Participant{{ID: "anna", Status: round.Alive}, {ID: "boris", Status: round.Alive}}},
		},
		UntilUS:  1_000_000,
		Commands: []game.Command{{ID: "place", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "ordinary-1", TargetCell: geometry.Cell{}}}},
	})
	if err != nil {
		t.Fatalf("Step() error = %v, want a composed world result", err)
	}
	if result.Snapshot.AtUS != 1_000_000 || len(result.State.Bombs.Bombs) != 1 || result.State.Players[0].Equipment.AvailableOrdinaryBombs != 0 {
		t.Fatalf("result = %#v, want placed occupied bomb and one canonical charge debit", result)
	}
}

func worldMovement(position geometry.Point) movement.State { return movement.State{Position: position} }

func testMap(t *testing.T) *mapstate.State {
	t.Helper()
	arena := catalog.Arena{Code: "g13-contract", LocationCode: "fields", Width: 9, Height: 5, Rows: []string{"....+++++", "+++++++++", "+++++++++", "+++++++++", "++++....."}, Spawns: []catalog.Cell{{Column: 0, Row: 0}, {Column: 1, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}}, HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	return state
}
