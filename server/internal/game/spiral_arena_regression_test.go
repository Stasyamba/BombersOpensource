package game_test

import (
	"os"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

// SUDDEN-02: the fixed route crosses the hard wall at (4,0) at 95 seconds.
// This previously rejected the step forever on the real fields-1 arena.
func TestSpiralCrossesHardWallAndFinishesIdleFieldsMatch(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	arena, ok := release.Map("fields-1")
	if !ok {
		t.Fatal("fields-1 is missing")
	}
	state := canonicalState(t)
	state.Map, err = mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	state.Spiral.Config = spiral.Config{WidthCells: int64(arena.Width), HeightCells: int64(arena.Height)}
	for i, cell := range state.Map.Starts() {
		state.Players[i].Movement.Position = geometry.Point{X: cell.Col * 40_000, Y: cell.Row * 40_000}
	}
	got, err := game.Step(game.Request{State: state, UntilUS: 95_000_000})
	if err != nil {
		t.Fatalf("spiral stopped at first hard wall: %v", err)
	}
	wall := geometry.Cell{Col: 4, Row: 0}
	if !hasCellKind(got.Snapshot.Map, wall, mapstate.CellDeadlyWall) || got.State.Map.Passability().Passable[4] {
		t.Fatal("spiral must replace the hard wall without opening a passage")
	}
	state = got.State
	for state.Round.Result.Status == round.InProgress && state.NowUS < 180_000_000 {
		got, err = game.Step(game.Request{State: state, UntilUS: state.NowUS + 25_000})
		if err != nil {
			t.Fatalf("idle match stopped at %d: %v", state.NowUS, err)
		}
		state = got.State
	}
	if state.Round.Result.Status != round.Finished {
		t.Fatalf("idle match never finished: %+v", state.Round.Result)
	}
}

func TestApprovedCastleArenasFinishIdleMatch(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"castle-1", "castle-2"} {
		t.Run(code, func(t *testing.T) {
			arena, ok := release.Map(code)
			if !ok {
				t.Fatal("castle arena absent")
			}
			state := canonicalState(t)
			state.Map, err = mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 9})
			if err != nil {
				t.Fatal(err)
			}
			state.Spiral.Config = spiral.Config{WidthCells: int64(arena.Width), HeightCells: int64(arena.Height)}
			for index, cell := range state.Map.Starts() {
				state.Players[index].Movement.Position = geometry.Point{X: cell.Col * 40_000, Y: cell.Row * 40_000}
			}
			for state.Round.Result.Status == round.InProgress && state.NowUS < 180_000_000 {
				until := state.NowUS + 5_000_000
				got, err := game.Step(game.Request{State: state, UntilUS: until})
				if err != nil {
					t.Fatalf("world step at %d: %v", until, err)
				}
				state = got.State
			}
			if state.Round.Result.Status != round.Finished || len(state.Round.Participants) != 2 {
				t.Fatalf("terminal=%+v", state.Round)
			}
		})
	}
}
