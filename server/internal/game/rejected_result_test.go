package game_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

func TestStepRejectedResultIsDeeplyIndependent(t *testing.T) {
	state := stateWithItem(t, equipment.SmallMedkit)
	state.Players[0].Movement.Held = []geometry.Direction{geometry.Right}
	before, beforeMap := rejectedWorldEqualSnapshot(state)
	request := game.Request{State: state, UntilUS: 0, Commands: []game.Command{{ID: "full-health", AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "full-health", Item: equipment.SmallMedkit, AtUS: 0}}}}
	got, err := game.Step(request)
	if !errors.Is(err, game.ErrInvalidStep) || !rejectedWorldEqual(state, got.State) || state.Map == got.State.Map {
		t.Fatalf("rejected result err=%v input=%#v result=%#v", err, state, got.State)
	}

	got.State.Players[0].Movement.Held[0] = geometry.Left
	got.State.Players[0].Equipment.RemainingUses[0].Uses = 99
	if err := got.State.Map.StartEffect(mapstate.Effect{ID: "rejected-result-effect", Kind: mapstate.EffectFire, Cells: []geometry.Cell{{}}, EndsAtUS: 1}); err != nil {
		t.Fatal(err)
	}
	if state.Players[0].Movement.Held[0] != geometry.Right || state.Players[0].Equipment.RemainingUses[0].Uses == 99 || !reflect.DeepEqual(state.Map.PublicSnapshot(), beforeMap) || !rejectedWorldEqualSnapshotMatches(state, before) {
		t.Fatalf("rejected result aliases input: input=%#v result=%#v", state, got.State)
	}
}

func TestStepRejectedResultPreservesInvalidNilAndEmptyShapes(t *testing.T) {
	for _, state := range []game.World{
		{},
		{
			Players:             []game.Player{},
			Bombs:               game.BombState{Bombs: []bomb.Bomb{}},
			Pickups:             game.PickupState{Bonuses: []pickup.Bonus{}, Receipts: []pickup.Receipt{}},
			Fires:               []game.ActiveFire{},
			PendingDestructions: []blast.CrateDestruction{},
			Round:               round.State{Participants: []round.Participant{}},
		},
	} {
		got, err := game.Step(game.Request{State: state})
		if !errors.Is(err, game.ErrInvalidStep) || !rejectedWorldEqual(state, got.State) {
			t.Fatalf("invalid shape err=%v input=%#v result=%#v", err, state, got.State)
		}
	}
}

func rejectedWorldEqualSnapshot(state game.World) (game.World, mapstate.PublicSnapshot) {
	return state, state.Map.PublicSnapshot()
}

func rejectedWorldEqualSnapshotMatches(state, before game.World) bool {
	return rejectedWorldEqual(state, before)
}

func rejectedWorldEqual(left, right game.World) bool {
	if !reflect.DeepEqual(left, right) {
		return false
	}
	if left.Map == nil || right.Map == nil {
		return left.Map == right.Map
	}
	return reflect.DeepEqual(left.Map.PublicSnapshot(), right.Map.PublicSnapshot())
}
