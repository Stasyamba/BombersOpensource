package movement_test

import (
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
)

func TestHeroBodyStopsInsideArenaAndBeforeWalls(t *testing.T) {
	for _, tc := range []struct {
		name      string
		position  geometry.Point
		direction geometry.Direction
	}{
		{"left", point(0, 0), geometry.Left},
		{"up", point(0, 0), geometry.Up},
		{"right", point(80_000, 80_000), geometry.Right},
		{"down", point(80_000, 80_000), geometry.Down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := movement.State{Position: tc.position, Held: []geometry.Direction{tc.direction}}
			for range 40 {
				got, err := movement.Advance(movement.AdvanceRequest{State: state, Grid: openGrid(0, 0, 3, 3), SpeedUnitsPerSecond: 100_000, ElapsedUS: 25_000})
				if err != nil {
					t.Fatal(err)
				}
				if got.State.Position != tc.position {
					t.Fatalf("hero crossed edge: %+v", got.State.Position)
				}
				state = got.State
			}
		})
	}
	t.Run("wall after open cell", func(t *testing.T) {
		grid := openGrid(0, 0, 3, 1)
		grid.Passable[2] = false
		got, err := movement.Advance(movement.AdvanceRequest{State: movement.State{Held: []geometry.Direction{geometry.Right}}, Grid: grid, SpeedUnitsPerSecond: 100_000, ElapsedUS: 1_000_000})
		if err != nil {
			t.Fatal(err)
		}
		if got.State.Position != point(40_000, 0) {
			t.Fatalf("hero must stop one full cell before wall: %+v", got.State.Position)
		}
	})
}
