package blast_test

import (
	"slices"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

func TestDynamiteBranchAndObstacleRules(t *testing.T) {
	t.Parallel()
	const side = 17
	origin := geometry.Cell{Col: 8, Row: 8}
	terrain := make(map[geometry.Cell]mapstate.CellKind, side*side)
	for row := int64(0); row < side; row++ {
		for col := int64(0); col < side; col++ {
			terrain[geometry.Cell{Col: col, Row: row}] = mapstate.CellFloor
		}
	}
	at := func(dx, dy int64) geometry.Cell { return geometry.Cell{Col: 8 + dx, Row: 8 + dy} }
	cells := blast.DynamiteCells(origin, 40, terrain)
	if len(cells) != 45 {
		t.Fatalf("open dynamite footprint has %d cells", len(cells))
	}
	for _, hit := range []geometry.Cell{at(7, 0), at(3, 1), at(3, -1), at(-1, 6), at(1, -6)} {
		if !slices.Contains(cells, hit) {
			t.Fatalf("open footprint misses %+v", hit)
		}
	}
	for _, miss := range []geometry.Cell{at(8, 0), at(3, 2), at(2, 6), at(-4, -1)} {
		if slices.Contains(cells, miss) {
			t.Fatalf("open footprint extends to %+v", miss)
		}
	}

	stone, nextStone := at(3, 0), at(4, 0)
	stubStone, stubCrate := at(1, -3), at(-1, -3)
	deadly := at(0, 3)
	terrain[stone], terrain[nextStone], terrain[stubStone] = mapstate.CellHardWall, mapstate.CellHardWall, mapstate.CellHardWall
	terrain[stubCrate], terrain[deadly] = mapstate.CellCrate, mapstate.CellDeadlyWall
	request := blast.Request{GroupID: "same-moment", AtUS: 2_000_000, Arena: blast.PreparedArena{WidthCells: side, HeightCells: side}}
	for cell, kind := range terrain {
		request.Arena.Cells = append(request.Arena.Cells, blast.PreparedCell{Cell: cell, Kind: kind})
	}
	request.Sources = []blast.Source{
		{ID: "one", Kind: blast.SourceDynamite, Cell: origin, RangeCells: 7},
		{ID: "two", Kind: blast.SourceDynamite, Cell: origin, RangeCells: 7},
		{ID: "other", Kind: blast.SourceOrdinaryBomb, Cell: origin, RangeCells: 7},
		{ID: "covered", Kind: blast.SourceDynamite, Cell: deadly, RangeCells: 7},
	}
	result, err := blast.Resolve(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Fires) != 3 || len(result.Destructions) != 2 {
		t.Fatalf("group result = %+v", result)
	}
	for _, fire := range result.Fires {
		if fire.SourceID == "other" {
			if slices.Contains(fire.Cells, stone) {
				t.Fatal("ordinary bomb burned the stone")
			}
			continue
		}
		if fire.ExpiresAtUS != 3_500_000 || !slices.Contains(fire.Cells, stone) || !slices.Contains(fire.Cells, stubCrate) {
			t.Fatalf("dynamite failed to hit a destructible obstacle: %+v", fire)
		}
		for _, miss := range []geometry.Cell{nextStone, stubStone, deadly, at(3, -1), at(3, 1), at(0, 4)} {
			if slices.Contains(fire.Cells, miss) {
				t.Fatalf("source %s unexpectedly hits %+v", fire.SourceID, miss)
			}
		}
	}
	for _, destruction := range result.Destructions {
		if destruction.ExpiresAtUS != 3_500_000 || !slices.Equal(destruction.SourceIDs, []string{"one", "two"}) {
			t.Fatalf("destruction did not retain both sources: %+v", destruction)
		}
	}
}
