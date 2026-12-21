package game_test

import (
	"slices"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

func TestDynamiteOpensStoneAfterFireAndLeavesOtherStoneAndNextMatchIntact(t *testing.T) {
	t.Parallel()
	state, arena := worldWithDynamiteAndStones(t, 0)
	fractured := geometry.Cell{Col: 2}
	untouched := geometry.Cell{Col: 3}
	detonated := stepStoneWorld(t, state, 2_000_000)
	if len(detonated.State.Fires) != 1 || !slices.Contains(detonated.State.Fires[0].Cells, fractured) ||
		slices.Contains(detonated.State.Fires[0].Cells, untouched) {
		t.Fatalf("stone did not terminate the ray: %+v", detonated.State.Fires)
	}
	stillBlocked, err := game.Step(game.Request{
		State: detonated.State, UntilUS: 3_499_999,
		Commands: []game.Command{{
			ID: "move-to-stone", PlayerID: "anna", AtUS: 2_000_000,
			Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Up, Pressed: true}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []game.Result{detonated, stillBlocked} {
		if kind := mapCellKind(t, state.Snapshot.Map, fractured); kind != mapstate.CellHardWall {
			t.Fatalf("stone during danger is %s", kind)
		}
	}
	if position := stillBlocked.State.Players[0].Movement.Position; geometry.ResolveCell(position) == fractured {
		t.Fatalf("entered stone during danger: %+v", position)
	}
	opened := stepStoneWorld(t, stillBlocked.State, 3_500_000)
	if kind := mapCellKind(t, opened.Snapshot.Map, fractured); kind != mapstate.CellFloor || len(opened.State.Fires) != 0 {
		t.Fatalf("at fire expiry tile=%s remaining fire=%+v", kind, opened.State.Fires)
	}
	if kind := mapCellKind(t, opened.Snapshot.Map, untouched); kind != mapstate.CellHardWall {
		t.Fatalf("second stone turned into %s", kind)
	}
	crossed := stepStoneWorld(t, opened.State, 3_850_000)
	if position := crossed.State.Players[0].Movement.Position; geometry.ResolveCell(position) != fractured {
		t.Fatalf("failed to walk through opened tile: %+v", position)
	}
	fresh, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	if kind := mapCellKind(t, fresh.PublicSnapshot(), fractured); kind != mapstate.CellHardWall {
		t.Fatalf("base map was altered: %s", kind)
	}
	if kind := mapCellKind(t, state.Map.PublicSnapshot(), fractured); kind != mapstate.CellHardWall {
		t.Fatalf("input world was altered: %s", kind)
	}
}

func TestSpiralKeepsStoneBlockedWhenItReplacesPendingDestruction(t *testing.T) {
	t.Parallel()
	at := spiral.StartDelayUS + spiral.IntervalUS + 1
	state, _ := worldWithDynamiteAndStones(t, at-2_000_000)
	state.Dynamites[0].Cell = geometry.Cell{Col: 2, Row: 1}
	state.Players[0].Movement.Position = geometry.Point{X: 240_000, Y: 200_000}
	detonated := stepStoneWorld(t, state, at)
	if len(detonated.State.PendingDestructions) < 1 {
		t.Fatal("expected a pending stone destruction")
	}
	finished := stepStoneWorld(t, detonated.State, at+1_500_000)
	if kind := mapCellKind(t, finished.Snapshot.Map, geometry.Cell{Col: 2}); kind != mapstate.CellDeadlyWall {
		t.Fatalf("destruction expiry reopened spiral tile as %s", kind)
	}
}

func worldWithDynamiteAndStones(t *testing.T, placedAt int64) (game.World, catalog.Arena) {
	t.Helper()
	arena := catalog.Arena{
		Code: "stone-corridor", LocationCode: "fields", Width: 9, Height: 6,
		Rows:              []string{"..##+++++", ".+.++++++", ".++++++++", ".++++++++", "+++++++++", "++++++..."},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 1, Row: 0}, {Column: 2, Row: 1}, {Column: 8, Row: 5}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
	grid, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	state := stateWithItem(t, equipment.Dynamite)
	state.Map = grid
	state.Spiral = game.SpiralProgress{Config: spiral.Config{WidthCells: 9, HeightCells: 6}}
	state.Players[0].Movement.Position = geometry.Point{X: 80_000, Y: 40_000}
	state.Players[1].Movement.Position = geometry.Point{X: 320_000, Y: 200_000}
	state.Dynamites = []game.Dynamite{{
		ID: "stone-charge", OwnerID: "anna", Cell: geometry.Cell{}, PlacedAtUS: placedAt,
		Weapon: equipment.DynamiteResult{Damage: 15, BaseRangeCells: 7, FuseUS: 2_000_000, FireDurationUS: 1_500_000},
	}}
	return state, arena
}

func stepStoneWorld(t *testing.T, state game.World, at int64) game.Result {
	t.Helper()
	result, err := game.Step(game.Request{State: state, UntilUS: at})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
