package g07_test

import (
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
)

// TestEquipmentPublicContract keeps a consumer at the value boundary. Mine and
// smoke are prepared results only; geometry, timers, and world ordering are not
// emulated by this consumer test.
func TestEquipmentPublicContract(t *testing.T) {
	profile := equipment.Profile{
		OwnerID:      "zombie-owner",
		Character:    equipment.CharacterStats{Code: "zombie", MaxHealth: 20, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500},
		OwnedUses:    []equipment.ItemUses{{Item: equipment.Dynamite, Uses: 1}, {Item: equipment.MediumMedkit, Uses: 1}},
		SelectedItem: equipment.Dynamite,
	}
	state, err := equipment.StartMatch("external-contract-match", profile)
	if err != nil {
		t.Fatalf("StartMatch: %v", err)
	}
	placed, dynamite, err := equipment.Use(state, equipment.UseRequest{MatchID: "external-contract-match", OwnerID: "zombie-owner", ActionID: "external-dynamite", Item: equipment.Dynamite, AtUS: 1_000_000})
	if err != nil {
		t.Fatalf("Use(dynamite): %v", err)
	}
	if want := (equipment.Result{ActionID: "external-dynamite", Item: equipment.Dynamite, Kind: equipment.PreparedDynamite, Dynamite: equipment.DynamiteResult{Damage: 15, BaseRangeCells: 5, FuseUS: 2_000_000, FireDurationUS: 1_500_000}}); !reflect.DeepEqual(dynamite, want) {
		t.Fatalf("dynamite result = %#v, want %#v", dynamite, want)
	}
	if placed.Hero != (equipment.Hero{Health: 20, MaxHealth: 20, Alive: true}) || placed.OrdinaryBombCapacity != 1 || placed.AvailableOrdinaryBombs != 1 || placed.BaseBombRangeCells != 1 || placed.SpeedMilliCellsPerSecond != 2500 || len(placed.RemainingUses) != 2 || placed.RemainingUses[0].Uses != 0 {
		t.Fatalf("dynamite state = %#v, want full zombie stats, untouched ordinary charge, and depleted dynamite only", placed)
	}
}
