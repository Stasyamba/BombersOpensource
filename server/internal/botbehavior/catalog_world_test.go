package botbehavior

import (
	"fmt"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	profile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"os"
	"testing"
)

func ordinaryWorld(t *testing.T, uses int64) game.World {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	people := []profile.Snapshot{{ID: "self", SelectedItemCode: "dynamite", SelectedCharacterCode: "joe", OwnedItems: []profile.OwnedItem{{Code: "dynamite", OwnedUses: uses}}}, {ID: "other", SelectedCharacterCode: "joe"}}
	w, err := match.NewWorldOnMap(release, "ordinary-world", "fields-1", 1, people)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func ordinaryObservation(s game.Snapshot) Observation {
	o := Observation{Self: "self", SelfProfileID: "self", AtUS: s.AtUS}
	for _, p := range s.Players {
		o.Players = append(o.Players, Player{Name: p.ID, Character: "joe", X: float64(p.Position.X) / 40000, Y: float64(p.Position.Y) / 40000, Alive: p.Alive, Health: p.Health, MaxHealth: p.MaxHealth, Speed: p.SpeedMilliCellsPerSecond, Charges: p.OrdinaryCharges, OrdinaryPowerCells: p.OrdinaryPowerCells})
	}
	for _, p := range s.Map.Cells {
		o.Tiles = append(o.Tiles, Tile{X: int(p.Cell.Col), Y: int(p.Cell.Row), Kind: string(p.Kind)})
	}
	for _, p := range s.Bombs {
		o.Bombs = append(o.Bombs, Bomb{X: int(p.Cell.Col), Y: int(p.Cell.Row), Kind: "ordinary", Owner: string(p.OwnerID)})
	}
	for _, fire := range s.Fires {
		for _, p := range fire.Cells {
			o.Fires = append(o.Fires, Cell{X: int(p.Col), Y: int(p.Row)})
		}
	}
	return o
}

func TestOrdinaryLiveWorldHalfBoundaryAndCarry(t *testing.T) {
	c, err := LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, direction := range []geometry.Direction{geometry.Left, geometry.Up} {
		for _, offset := range []int64{-1, 0, 1} {
			for _, carry := range []int64{0, 999999} {
				t.Run(fmt.Sprint(direction, "/", offset, "/", carry), func(t *testing.T) {
					w := ordinaryWorld(t, 0)
					p := geometry.Point{X: 20000 + offset}
					if direction == geometry.Up {
						p = geometry.Point{Y: 20000 + offset}
					}
					w.Players[0].Movement = movement.State{Position: p, Carry: carry, Held: []geometry.Direction{direction}}
					got, err := game.Step(game.Request{State: w, UntilUS: 1})
					if err != nil {
						t.Fatal(err)
					}
					o := ordinaryObservation(got.Snapshot)
					cell := geometry.ResolveCell(got.Snapshot.Players[0].Position)
					for slot := 1; slot <= 3; slot++ {
						binding, _ := c.Binding(slot, false)
						facts, _ := c.Resolve(binding)
						frame, err := facts.PrepareAdaptive(o)
						if err != nil {
							t.Fatal(err)
						}
						if frame.board.start != (Cell{int(cell.Col), int(cell.Row)}) || frame.board.self.X != o.Players[0].X || frame.board.self.Y != o.Players[0].Y {
							t.Fatal("adapter changed authoritative coordinates")
						}
						decision := frame.Decide(NewAdaptiveMemory("self", "ordinary-world"))
						if decision.Intent.Bomb {
							t.Fatal("boundary was treated as bomb centre")
						}
					}
				})
			}
		}
	}
}

func TestOrdinaryLiveDynamiteExplodesInsidePermanentHazard(t *testing.T) {
	c, err := LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	w := ordinaryWorld(t, 1)
	placed, err := game.Step(game.Request{State: w, UntilUS: 1, Commands: []game.Command{{ID: "human-dynamite", AtUS: 0, PlayerID: "self", Use: &equipment.UseRequest{MatchID: "ordinary-world", OwnerID: "self", ActionID: "human-dynamite", Item: equipment.Dynamite, AtUS: 0}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(placed.State.Dynamites) != 1 || placed.State.Dynamites[0].Weapon.FuseUS != 2000000 || placed.State.Dynamites[0].Weapon.BaseRangeCells != 5 {
		t.Fatal("actual live rules changed")
	}
	before, err := game.Step(game.Request{State: placed.State, UntilUS: 1999999})
	if err != nil {
		t.Fatal(err)
	}
	if len(before.State.Dynamites) != 1 || len(before.Snapshot.Fires) != 0 {
		t.Fatal("dynamite fired before live2s boundary")
	}
	exploded, err := game.Step(game.Request{State: before.State, UntilUS: 2000000})
	if err != nil {
		t.Fatal(err)
	}
	if len(exploded.State.Dynamites) != 0 || len(exploded.Snapshot.Fires) == 0 {
		t.Fatal("live2s dynamite missing")
	}
	o := ordinaryObservation(placed.Snapshot)
	// Match owner publishes this existing public bomb projection (no fuse).
	for _, p := range placed.State.Dynamites {
		o.Bombs = append(o.Bombs, Bomb{X: int(p.Cell.Col), Y: int(p.Cell.Row), Kind: "dynamite", Owner: p.OwnerID})
	}
	for slot := 1; slot <= 3; slot++ {
		b, _ := c.Binding(slot, false)
		f, _ := c.Resolve(b)
		// Public OrdinaryPowerCells=base1+upgrade: upgrades0 and3.
		for _, upgrade := range []int{0, 3} {
			power := 1 + upgrade
			o.Players[0].OrdinaryPowerCells = power
			frame, err := f.PrepareAdaptive(o)
			if err != nil {
				t.Fatal(err)
			}
			if len(frame.board.sources) != 1 {
				t.Fatal("missing immediate hazard")
			}
			for _, fire := range exploded.Snapshot.Fires {
				for _, cell := range fire.Cells {
					if !frame.board.sources[0].ray[adaptiveIndex(Cell{int(cell.Col), int(cell.Row)})] || frame.board.physicalRisk(float64(cell.Col), float64(cell.Row)) == 0 {
						t.Fatal("live fixed5 ray outside immediate hazard", slot, upgrade, cell)
					}
				}
			}
		}
	}
}
