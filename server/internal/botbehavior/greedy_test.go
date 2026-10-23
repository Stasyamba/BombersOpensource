package botbehavior

import (
	"fmt"
	"reflect"
	"testing"
)

func board() []Tile {
	var tiles []Tile
	for y := 0; y < 5; y++ {
		for x := 0; x < 5; x++ {
			tiles = append(tiles, Tile{X: x, Y: y, Kind: "floor"})
		}
	}
	return tiles
}

func TestDecide(t *testing.T) {
	cases := []struct {
		name        string
		observation Observation
		want        Intent
	}{
		{"approach", Observation{Self: "self", Players: []Player{{Name: "self", X: 1.5, Y: 1.5, Alive: true, Charges: 1}, {Name: "enemy", X: 3.5, Y: 1.5, Alive: true}}, Tiles: board()}, Intent{Direction: "right"}},
		{"bomb adjacent", Observation{Self: "self", Players: []Player{{Name: "self", X: 1.5, Y: 1.5, Alive: true, Charges: 1}, {Name: "enemy", X: 2.5, Y: 1.5, Alive: true}}, Tiles: board()}, Intent{Direction: "up", Bomb: true}},
		{"flee visible bomb", Observation{Self: "self", Players: []Player{{Name: "self", X: 1.5, Y: 1.5, Alive: true, Charges: 1}, {Name: "enemy", X: 3.5, Y: 1.5, Alive: true}}, Tiles: board(), Bombs: []Bomb{{X: 1, Y: 2}}}, Intent{Direction: "up"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := Decide(tc.observation, Memory{})
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestBombNotRepeatedAcrossSameSnapshot(t *testing.T) {
	o := Observation{Self: "self", Players: []Player{{Name: "self", X: 1.5, Y: 1.5, Alive: true, Charges: 1}, {Name: "enemy", X: 2.5, Y: 1.5, Alive: true}}, Tiles: board()}
	first, m := Decide(o, Memory{})
	second, _ := Decide(o, m)
	if !first.Bomb || second.Bomb {
		t.Fatalf("repeat bomb: first=%+v second=%+v", first, second)
	}
}

func TestVisibleBonusAndNearestCenter(t *testing.T) {
	tiles := board()
	for i := range tiles {
		if tiles[i].X == 2 && tiles[i].Y == 1 {
			tiles[i].Kind = "visible_bonus"
		}
	}
	o := Observation{Self: "self", Players: []Player{{Name: "self", X: 1.8, Y: 1, Alive: true}, {Name: "enemy", X: 4, Y: 1, Alive: true}}, Tiles: tiles}
	got, _ := Decide(o, Memory{})
	if got.Direction != "right" {
		t.Fatalf("visible bonus step: %+v", got)
	}
}

func TestPowerRangeAndEscapeAfterPlacement(t *testing.T) {
	o := Observation{Self: "self", Players: []Player{{Name: "self", X: 2, Y: 2, Alive: true, Charges: 1, OrdinaryPowerCells: 4}, {Name: "enemy", X: 4, Y: 2, Alive: true, OrdinaryPowerCells: 4}}, Tiles: board(), Bombs: []Bomb{{X: 2, Y: 0, Kind: "ordinary"}}}
	if risk(Cell{2, 4}, o) == 0 {
		t.Fatal("visible four-cell blast omitted")
	}
	o.Bombs = nil
	got, _ := Decide(o, Memory{Bombed: true, LastBombCell: Cell{2, 2}})
	if got.Bomb || got.Direction == "" {
		t.Fatalf("bot must flee its just-placed bomb: %+v", got)
	}
}

func tilesFromRows(rows ...string) []Tile {
	tiles := make([]Tile, 0)
	for y, row := range rows {
		for x, r := range row {
			kind := "hard_wall"
			if r == '.' {
				kind = "floor"
			}
			if r == '+' {
				kind = "crate"
			}
			tiles = append(tiles, Tile{X: x, Y: y, Kind: kind})
		}
	}
	return tiles
}

func TestGreedySafetyFirst(t *testing.T) {
	for _, tc := range []struct {
		name          string
		observation   Observation
		memory        Memory
		wantDirection string
		wantBomb      bool
	}{
		{name: "corridor finds refuge beyond threatened neighbor without opponent",
			observation: Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 2, Alive: true}},
				Tiles: tilesFromRows("#######", "#######", "....###", "###.###", "#######"), Bombs: []Bomb{{X: 0, Y: 2}}},
			wantDirection: "right"},
		{name: "visible fire cannot be crossed to reach a refuge",
			observation: Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 2, Alive: true}},
				Tiles: tilesFromRows("#####", "#####", ".....", "###.#", "#####"), Bombs: []Bomb{{X: 0, Y: 2}}, Fires: []Cell{{X: 2, Y: 2}}},
			wantDirection: ""},
		{name: "unknown bomb in a straight corridor means flee farther along its ray",
			observation: Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 1, Alive: true}},
				Tiles: tilesFromRows("#######", ".....##", "#######"), Bombs: []Bomb{{X: 0, Y: 1, Owner: "other"}}},
			wantDirection: "right"},
		{name: "safe waiting beats stepping into a possible blast",
			observation: Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 1, Alive: true}, {Name: "enemy", X: 3, Y: 1, Alive: true}},
				Tiles: board(), Bombs: []Bomb{{X: 2, Y: 0}}},
			wantDirection: ""},
		{name: "sealed corridor forbids bomb without a refuge",
			observation: Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 0, Alive: true, Charges: 1}, {Name: "enemy", X: 3, Y: 0, Alive: true}},
				Tiles: tilesFromRows("..++", "####")},
			wantDirection: ""},
		{name: "own unconfirmed bomb is escaped without an opponent",
			observation:   Observation{Self: "self", Players: []Player{{Name: "self", X: 2, Y: 1, Alive: true}}, Tiles: board()},
			memory:        Memory{Bombed: true, LastBombCell: Cell{X: 2, Y: 2}, PendingTicks: 8},
			wantDirection: "right"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := Decide(tc.observation, tc.memory)
			if got.Direction != tc.wantDirection || got.Bomb != tc.wantBomb {
				t.Fatalf("got %+v want direction=%q bomb=%v", got, tc.wantDirection, tc.wantBomb)
			}
		})
	}
}

func TestOwnBombStartsEscapeAndPendingRiskIsBounded(t *testing.T) {
	initial := Observation{Self: "self", Players: []Player{{Name: "self", X: 2, Y: 2, Alive: true, Charges: 1}, {Name: "enemy", X: 3, Y: 2, Alive: true}}, Tiles: board()}
	first, m := Decide(initial, Memory{})
	if !first.Bomb || first.Direction == "" || m.PendingTicks == 0 {
		t.Fatalf("bomb lacked immediate escape: intent=%+v memory=%+v", first, m)
	}
	noEnemy := Observation{Self: "self", Players: []Player{{Name: "self", X: 2, Y: 1, Alive: true}}, Tiles: board()}
	next, m := Decide(noEnemy, m)
	if next.Direction == "" || next.Bomb {
		t.Fatalf("pending own bomb was forgotten after leaving origin: %+v", next)
	}
	for i := 0; i < pendingBombDecisions+1; i++ {
		_, m = Decide(noEnemy, m)
	}
	if m.Bombed || m.PendingTicks != 0 {
		t.Fatalf("rejected bomb left permanent phantom danger: %+v", m)
	}
}

func TestIntercellDirectionHeldUntilTargetCentre(t *testing.T) {
	first := Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 1, Alive: true}, {Name: "enemy", X: 4, Y: 1, Alive: true}}, Tiles: board()}
	got, m := Decide(first, Memory{})
	if got.Direction != "right" {
		t.Fatalf("first direction=%q", got.Direction)
	}
	changedTarget := Observation{Self: "self", Players: []Player{{Name: "self", X: 1.6, Y: 1, Alive: true}, {Name: "enemy", X: 1, Y: 3, Alive: true}}, Tiles: board()}
	got, m = Decide(changedTarget, m)
	if got.Direction != "right" {
		t.Fatalf("premature intercell reversal: %+v", got)
	}
	changedTarget.Players[0].X = 1.92
	got, _ = Decide(changedTarget, m)
	if got.Direction == "right" {
		t.Fatalf("never replanned after reaching centre: %+v", got)
	}
	// A 180 ms observation can skip the tolerance band entirely. The target
	// change must still take effect after crossing the centre in open floor.
	changedTarget.Players[0].X = 2.25
	got, _ = Decide(changedTarget, m)
	if got.Direction == "right" {
		t.Fatalf("continued old direction after crossing centre: %+v", got)
	}
}

func TestPhysicalDangerPersistsAcrossHalfCellBoundary(t *testing.T) {
	o := Observation{Self: "self", Players: []Player{{Name: "self", X: 1.6, Y: 1, Alive: true}}, Tiles: board(), Bombs: []Bomb{{X: 1, Y: 0}}}
	m := Memory{LastDirection: "right", TargetCell: Cell{X: 2, Y: 1}, TargetRisk: 0, TargetTicks: 3, TargetValid: true}
	got, _ := Decide(o, m)
	if got.Direction != "right" {
		t.Fatalf("stopped in overlapping threatened cell after round(): %+v", got)
	}
}

func TestNewMemoryUsesProfileAndMatchAndReplays(t *testing.T) {
	first := NewMemory("profile-a", "match-a")
	if first.RandomState == 0 || !reflect.DeepEqual(first, NewMemory("profile-a", "match-a")) {
		t.Fatalf("unstable seed=%+v", first)
	}
	if first.RandomState == NewMemory("profile-b", "match-a").RandomState || first.RandomState == NewMemory("profile-a", "match-b").RandomState {
		t.Fatal("profile or match did not separate PRNG streams")
	}
}

func TestSeededEqualSafeApproachVariesAndDoesNotRerollMidCell(t *testing.T) {
	o := Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 1, Alive: true}, {Name: "enemy", X: 3, Y: 3, Alive: true}}, Tiles: board()}
	seen := map[string]bool{}
	for index := 0; index < 32; index++ {
		memory := NewMemory(fmt.Sprintf("profile-%d", index), "match-a")
		first, next := Decide(o, memory)
		if first.Direction != "right" && first.Direction != "down" || first.Bomb {
			t.Fatalf("unsafe/nonapproaching tie=%+v", first)
		}
		seen[first.Direction] = true
		again, after := Decide(o, next)
		if again.Direction != first.Direction || after.RandomState != next.RandomState {
			t.Fatalf("same cell rerolled %s → %s", first.Direction, again.Direction)
		}
		replay, _ := Decide(o, NewMemory(fmt.Sprintf("profile-%d", index), "match-a"))
		if replay != first {
			t.Fatalf("seeded replay=%+v want %+v", replay, first)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("seeded tie saw %v", seen)
	}
}

func TestSeededOverlapAndVisibleDanger(t *testing.T) {
	o := Observation{Self: "Bot A", Players: []Player{{Name: "Bot A", X: 2, Y: 2, Alive: true, Charges: 1, OrdinaryPowerCells: 1}, {Name: "Bot B", X: 2, Y: 2, Alive: true, Charges: 1, OrdinaryPowerCells: 1}}, Tiles: board()}
	first, firstMemory := Decide(o, NewMemory("bot-profile-a", "shared-match"))
	o.Self = "Bot B"
	second, secondMemory := Decide(o, NewMemory("bot-profile-b", "shared-match"))
	if !first.Bomb || !second.Bomb || first.Direction == "" || second.Direction == "" {
		t.Fatalf("overlap intents=%+v/%+v", first, second)
	}
	if firstMemory.RandomState == secondMemory.RandomState {
		t.Fatal("bot streams converged")
	}
	for index := 0; index < 32; index++ {
		corridor := Observation{Self: "self", Players: []Player{{Name: "self", X: 1, Y: 2, Alive: true}, {Name: "enemy", X: 3, Y: 2, Alive: true}}, Tiles: tilesFromRows("#######", "#######", "....###", "###.###", "#######"), Bombs: []Bomb{{X: 0, Y: 2}}}
		intent, _ := Decide(corridor, NewMemory(fmt.Sprintf("safety-%d", index), "match"))
		if intent.Direction != "right" {
			t.Fatalf("seed %d chose dangerous path %+v", index, intent)
		}
	}
}
