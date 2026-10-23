package botbehavior

import "math"

type rayPhysicalCache struct {
	filled, open, known [adaptiveCells]bool
}

// Created only after the complete observed bomb map. Virtual origins are local
// overlays, never mutations of this cache or of the observed board.
func (board *adaptiveBoard) prepareRayConfinement(observation Observation) {
	if board.facts.utility.definition.Weights.AttackRayConfinement == 0 {
		return
	}
	board.rayPhysical = &rayPhysicalCache{}
	seen := [adaptiveCells]bool{}
	for _, player := range observation.Players {
		if player.Name == "" || player.Name == observation.Self || !player.Alive || player.Invulnerable || math.IsNaN(player.X) || math.IsNaN(player.Y) || math.IsInf(player.X, 0) || math.IsInf(player.Y, 0) {
			continue
		}
		cell := Cell{X: resolveCell(player.X), Y: resolveCell(player.Y)}
		if !adaptiveInside(cell) {
			continue
		}
		index := adaptiveIndex(cell)
		if board.enemy[index] && !seen[index] {
			board.rayEnemies = append(board.rayEnemies, index)
			seen[index] = true
		}
	}
}

func (board *adaptiveBoard) rayPhysicalCell(index int) (bool, bool) {
	if board.rayPhysical == nil {
		board.rayPhysical = &rayPhysicalCache{}
	}
	if board.audit != nil {
		board.audit.RayCachedLookups++
	}
	cache := board.rayPhysical
	if !cache.filled[index] {
		cache.open[index], cache.known[index] = board.exitPhysicalCell(index)
		cache.filled[index] = true // unknown is a cached result too
		if board.audit != nil {
			board.audit.RayPhysicalQueries++
		}
	}
	return cache.open[index], cache.known[index]
}

// A ready cardinal cross with blocked origin is four independent linear arms.
// Classify their known-open segments once; this is not a new BFS or ray trace.
func (board *adaptiveBoard) actionSiteRayConfinement(origin Cell, enemyHit *bool) (float64, int) {
	weights := board.facts.utility.definition.Weights
	board.lastRay = RaySelection{}
	if weights.AttackRayConfinement == 0 {
		return board.actionSiteBenefitWithEnemy(origin, enemyHit)
	}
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
	labels := [adaptiveCells]int{}
	unknown, escape := [adaptiveWidth + adaptiveHeight]bool{}, [adaptiveWidth + adaptiveHeight]bool{}
	components := 0
	if board.audit != nil {
		board.audit.RayScorerCalls++
		board.audit.RayBookkeeping += 2*adaptiveCells + 2*(adaptiveWidth+adaptiveHeight)
	}
	for _, direction := range directions {
		cell := origin
		active := 0
		for range board.self.OrdinaryPowerCells {
			cell = advance(cell, direction)
			if board.audit != nil {
				board.audit.RayBookkeeping++
			}
			if !adaptiveInside(cell) || !footprint[adaptiveIndex(cell)] {
				break
			}
			index := adaptiveIndex(cell)
			open, known := board.rayPhysicalCell(index)
			if !known || !open {
				active = 0
				continue
			}
			if active == 0 {
				components++
				active = components
			}
			labels[index] = active
			for _, neighborDirection := range directions {
				neighbor := advance(cell, neighborDirection)
				if !adaptiveInside(neighbor) || neighbor == origin {
					continue // virtual origin blocked, no self escape privilege
				}
				next := adaptiveIndex(neighbor)
				open, known := board.rayPhysicalCell(next)
				if !known {
					unknown[active] = true
				} else if open && !footprint[next] {
					escape[active] = true // even a one-cell outside pocket is escape
				}
			}
		}
	}
	confined := false
	known := true
	for _, index := range board.rayEnemies {
		if board.audit != nil {
			board.audit.RayEnemyLookups++
		}
		component := labels[index]
		if footprint[index] && component == 0 {
			known = false
		}
		if component != 0 && unknown[component] {
			known = false
		}
		if component != 0 && !unknown[component] && !escape[component] {
			confined = true
		}
	}
	if confined {
		value += float64(weights.AttackRayConfinement) // MAX(C), never actor count
	}
	board.lastRay = RaySelection{Evaluated: true, Known: known, Confined: confined, Site: origin}
	if confined {
		board.lastRay.Extra = float64(weights.AttackRayConfinement)
	}
	return value, visits
}
