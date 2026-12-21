package blast

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

const (
	DynamiteRangeCells     = 7
	dynamiteBranchInterval = 3
)

// DynamiteCells traces the blast on a stable terrain snapshot. Missing cells
// mark the bounds. The identical geometry is available to public-view bots.
func DynamiteCells(origin geometry.Cell, rangeCells int, terrain map[geometry.Cell]mapstate.CellKind) []geometry.Cell {
	if terrain[origin] == mapstate.CellDeadlyWall || terrain[origin] == "" {
		return nil
	}
	cells := make([]geometry.Cell, 1, 45)
	cells[0] = origin
	for _, direction := range blastDirections {
		current := origin
		for distance := 1; distance <= min(rangeCells, DynamiteRangeCells); distance++ {
			next, ok := move(current, direction)
			if !ok {
				break
			}
			kind := terrain[next]
			if kind == "" || kind == mapstate.CellDeadlyWall {
				break
			}
			cells = append(cells, next)
			if kind == mapstate.CellCrate || kind == mapstate.CellHardWall {
				break
			}
			current = next
			if distance%dynamiteBranchInterval == 0 {
				left := geometry.Cell{Col: direction.Row, Row: direction.Col}
				right := geometry.Cell{Col: -left.Col, Row: -left.Row}
				for _, offset := range [...]geometry.Cell{left, right} {
					cell, ok := move(current, offset)
					if !ok {
						continue
					}
					switch terrain[cell] {
					case mapstate.CellFloor, mapstate.CellVisibleBonus, mapstate.CellCrate:
						cells = append(cells, cell)
					}
				}
			}
		}
	}
	return cells
}
