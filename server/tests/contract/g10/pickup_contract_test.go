package g10_test

import (
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
)

// TestPickupPublicContract holds a consumer to one prepared, pure pickup
// result. It deliberately does not emulate G01 centre detection, G03 map
// mutation, G13 world ordering, or a durable gold acknowledgement.
func TestPickupPublicContract(t *testing.T) {
	state := pickup.State{
		MatchID: "contract-match",
		Active:  true,
		Players: []pickup.Player{{
			ID: "picker",
			Equipment: equipment.State{
				MatchID: "contract-match", OwnerID: "picker", Active: true,
				Hero:                 equipment.Hero{Health: 15, MaxHealth: 15, Alive: true},
				OrdinaryBombCapacity: 1, AvailableOrdinaryBombs: 0,
				BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500,
			},
		}},
		Bonuses: []pickup.Bonus{{ID: "contract-capacity", Kind: mapstate.BonusCapacity}},
	}
	before := cloneState(state)
	result, err := pickup.Resolve(state, pickup.Event{ID: "contract-event", BonusID: "contract-capacity", Entries: []pickup.CentreEntry{{PlayerID: "picker", AtUS: 500}}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got, want := result.Outcome, (pickup.Outcome{EventID: "contract-event", BonusID: "contract-capacity", Kind: pickup.OutcomeCollected, RecipientID: "picker"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcome = %#v, want %#v", got, want)
	}
	if len(result.State.Bonuses) != 0 || result.State.Players[0].Equipment.OrdinaryBombCapacity != 2 || result.State.Players[0].Equipment.AvailableOrdinaryBombs != 1 {
		t.Fatalf("replacement state = %#v, want consumed bonus, capacity 2, and one free charge", result.State)
	}
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("public Resolve mutated input: got %#v, want %#v", state, before)
	}
}

func cloneState(state pickup.State) pickup.State {
	clone := state
	if state.Players != nil {
		clone.Players = append([]pickup.Player(nil), state.Players...)
		for index := range clone.Players {
			if state.Players[index].Equipment.RemainingUses != nil {
				clone.Players[index].Equipment.RemainingUses = append([]equipment.ItemUses(nil), state.Players[index].Equipment.RemainingUses...)
			}
			if state.Players[index].Equipment.Effects != nil {
				clone.Players[index].Equipment.Effects = append([]equipment.Effect(nil), state.Players[index].Equipment.Effects...)
			}
			if state.Players[index].Equipment.Actions != nil {
				clone.Players[index].Equipment.Actions = append([]equipment.ActionReceipt(nil), state.Players[index].Equipment.Actions...)
			}
		}
	}
	if state.Bonuses != nil {
		clone.Bonuses = append([]pickup.Bonus(nil), state.Bonuses...)
	}
	if state.Receipts != nil {
		clone.Receipts = append([]pickup.Receipt(nil), state.Receipts...)
	}
	return clone
}
