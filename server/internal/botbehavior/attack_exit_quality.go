package botbehavior

// Actor-neutral current physics, independent from self fire/mine/escape/closing
// overlays. Unknown tile state invalidates that enemy's extra, never old benefit.
func (board *adaptiveBoard) exitPhysicalCell(index int) (open, known bool) {
	if index < 0 || index >= adaptiveCells || !board.present[index] {
		return false, false
	}
	switch board.tiles[index].Kind {
	case "floor", "visible_bonus":
		return !board.bomb[index], true
	case "hard_wall", "deadly_wall", "crate", "destroying_crate":
		return false, true
	default:
		return false, false
	}
}

// Positive feature only. Complete current footprint, including origin, is filled
// by the same single bounded ray that establishes the legacy enemy/crate hits.
func (board *adaptiveBoard) actionSiteExitQuality(origin Cell, enemyHit *bool) (float64, int) {
	weights := board.facts.utility.definition.Weights
	footprint := [adaptiveCells]bool{}
	value := float64(0)
	visits := board.walkRay(origin, board.self.OrdinaryPowerCells, func(index int) {
		footprint[index] = true
		if board.enemy[index] {
			if enemyHit != nil {
				*enemyHit = true
			}
			value = max(value, weights.AttackEnemy)
		}
		if board.tiles[index].Kind == "crate" {
			value = max(value, weights.AttackCrate)
		}
	})
	extra := float64(0)
	if board.exitEnemies != nil {
		for _, index := range board.exitEnemies.cells {
			if !footprint[index] {
				continue
			}
			if open, known := board.exitPhysicalCell(index); !known || !open {
				continue
			}
			cell := adaptiveCell(index)
			exits := 0
			consistent := true
			for _, direction := range directions {
				neighbor := advance(cell, direction)
				if !adaptiveInside(neighbor) {
					continue
				}
				if board.audit != nil {
					board.audit.ExitNeighborReads++
				}
				next := adaptiveIndex(neighbor)
				open, known := board.exitPhysicalCell(next)
				if !known {
					consistent = false
					break
				}
				if open && !footprint[next] {
					exits++
				}
			}
			if consistent {
				extra = max(extra, weights.AttackExitQualityWeight*float64(max(0, 2-exits)))
			}
		}
	}
	if extra > 0 {
		value += extra
	}
	return value, visits
}
