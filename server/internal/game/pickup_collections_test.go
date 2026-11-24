package game_test

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"testing"
)

func TestPickupCollectionsConfirmZeroGainConsumptionAndNeverRepeat(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for _, kind := range []mapstate.BonusKind{mapstate.BonusHeal, mapstate.BonusGold} {
		t.Run(string(kind), func(t *testing.T) {
			state := stateWithVisibleBonus(t, kind, pickup.BonusID("zero-gain"), 0)
			if kind == mapstate.BonusGold {
				state.Pickups.Bonuses[0].GoldAmount = 0
			}
			before := stateDigest(state)
			got, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.CentreContactAtUS})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.State.Pickups.Bonuses) != 0 || len(got.PickupDeltas) != 1 || stateDigest(state) != before {
				t.Fatal("actual collection missing or original state changed")
			}
			delta := got.PickupDeltas[0]
			if delta.HealedHealth != 0 || delta.Gold != 0 {
				t.Fatal("zero-gain collection must not invent HP or gold")
			}
			want := game.PickupCollections{Health: 1}
			if kind == mapstate.BonusGold {
				want = game.PickupCollections{Gold: 1}
			}
			if delta.PlayerID != "anna" || delta.Collected != want {
				t.Fatalf("own consumed receipt=%+v", delta)
			}
			next, err := game.Step(game.Request{State: got.State, UntilUS: fixture.Segment.CentreContactAtUS + 100000})
			if err != nil || len(next.PickupDeltas) != 0 {
				t.Fatal("consumed object replayed")
			}
		})
	}
}

func TestInventoryMedkitAndRejectedUseNeverCreateFieldPickupReceipt(t *testing.T) {
	state := stateWithItem(t, equipment.SmallMedkit)
	setFixtureHealth(&state, 0, 10)
	use := func(id string, at int64) game.Command {
		return game.Command{ID: id, AtUS: at, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: equipment.ActionID(id), Item: equipment.SmallMedkit, AtUS: at}}
	}
	got, err := game.Step(game.Request{State: state, UntilUS: 0, Commands: []game.Command{use("item-heal", 0)}, ReportCommandRejections: true})
	if err != nil || len(got.Rejections) != 0 || len(got.PickupDeltas) != 0 || got.State.Players[0].Equipment.Hero.Health <= 10 {
		t.Fatal("confirmed item heal mixed with field pickup")
	}
	rejected, err := game.Step(game.Request{State: got.State, UntilUS: 1, Commands: []game.Command{use("rejected-heal", 1)}, ReportCommandRejections: true})
	if err != nil || len(rejected.Rejections) != 1 || len(rejected.PickupDeltas) != 0 {
		t.Fatal("rejected item use created a field pickup")
	}
}
