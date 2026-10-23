package game_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
)

// A 25ms actor may place dynamite between 100ms boundaries. The fire produced
// by Step itself must remain valid on the next Step, with its original exact
// fuse and expiry. A split advance must agree with one uninterrupted advance.
func TestDynamiteFireContinuesAcrossUnalignedPlacement(t *testing.T) {
	for _, placedAtUS := range []int64{0, 25_000, 50_000, 75_000, 100_000, 25_001} {
		t.Run(fmt.Sprintf("placed_%dus", placedAtUS), func(t *testing.T) {
			state := stateWithItem(t, equipment.Dynamite)
			placed, err := game.Step(game.Request{State: state, UntilUS: placedAtUS,
				Commands: []game.Command{{ID: "unaligned-dynamite", PlayerID: "anna", AtUS: placedAtUS,
					Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "unaligned-dynamite", Item: equipment.Dynamite, AtUS: placedAtUS}}}})
			if err != nil || len(placed.State.Dynamites) != 1 {
				t.Fatalf("placement dynamites=%d err=%v", len(placed.State.Dynamites), err)
			}
			fuseAt := placedAtUS + 2_000_000
			exploded, err := game.Step(game.Request{State: placed.State, UntilUS: fuseAt})
			if err != nil || len(exploded.State.Fires) != 1 || exploded.State.Fires[0].ExpiresAtUS != fuseAt+1_500_000 {
				t.Fatalf("explosion fires=%+v err=%v", exploded.State.Fires, err)
			}
			continued, err := game.Step(game.Request{State: exploded.State, UntilUS: fuseAt + 25_000})
			if err != nil {
				t.Fatalf("Step rejected its own fire at placement=%d: %v", placedAtUS, err)
			}
			direct, err := game.Step(game.Request{State: placed.State, UntilUS: fuseAt + 25_000})
			if err != nil || !reflect.DeepEqual(continued.State, direct.State) || !reflect.DeepEqual(continued.Snapshot, direct.Snapshot) {
				t.Fatalf("split advance differs from uninterrupted advance: %v", err)
			}
			expired, err := game.Step(game.Request{State: continued.State, UntilUS: fuseAt + 1_500_000})
			if err != nil || len(expired.State.Fires) != 0 || len(expired.Snapshot.Fires) != 0 {
				t.Fatalf("exact fire expiry state=%+v snapshot=%+v err=%v", expired.State.Fires, expired.Snapshot.Fires, err)
			}
		})
	}
}
