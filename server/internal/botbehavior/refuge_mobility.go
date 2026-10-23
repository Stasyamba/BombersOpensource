package botbehavior

import "math"

type adaptivePathSourceAudit struct {
	occupied, hasIn bool
	lastIn          int
}
type adaptivePathAudit struct {
	complete bool
	gain     int
	sources  []adaptivePathSourceAudit
}

func (board *adaptiveBoard) refugeAuditKnown(a adaptivePathAudit) bool {
	if !a.complete || a.gain != 0 || len(a.sources) != len(board.sources) {
		return false
	}
	for _, s := range a.sources {
		if s.hasIn && (s.lastIn < 0 || s.lastIn >= adaptiveCells) {
			return false
		}
	}
	return true
}
func (board *adaptiveBoard) refugeAuditComparable(baseline, alternative adaptivePathAudit) bool {
	if !board.refugeAuditKnown(baseline) || !board.refugeAuditKnown(alternative) {
		return false
	}
	for i, b := range baseline.sources {
		a := alternative.sources[i]
		if a.occupied != b.occupied {
			return false
		}
		if !b.occupied {
			continue
		}
		bi, ai := -1, -1
		if b.hasIn {
			bi = b.lastIn
		}
		if a.hasIn {
			ai = a.lastIn
		}
		if ai > bi {
			return false
		}
	}
	return true
}

// This quality describes current potential endpoints, never a future verified
// transition or actual native departure time. Membership is the original pool.
func (board *adaptiveBoard) refugeQuality(goal, depth int, membership *[adaptiveCells]bool, avoidPower bool) (int, bool) {
	if goal < 0 || goal >= adaptiveCells || depth < 0 || depth >= adaptiveCells || board.now < 0 || board.self.Speed <= 0 || math.IsNaN(board.self.X) || math.IsNaN(board.self.Y) || math.IsInf(board.self.X, 0) || math.IsInf(board.self.Y, 0) {
		return 0, false
	}
	count := 0
	for _, direction := range directions {
		cell := advance(adaptiveCell(goal), direction)
		if !adaptiveInside(cell) {
			continue
		} // known closed map boundary
		next := adaptiveIndex(cell)
		open, known := board.exitPhysicalCell(next)
		if !known {
			return 0, false
		}
		if !open || next == adaptiveIndex(board.start) || !membership[next] || avoidPower && board.tiles[next].Bonus == "power" {
			continue
		}
		arrival := board.travelUS(depth+1, cell)
		if arrival < 0 || board.closing[next] <= 0 {
			return 0, false
		}
		until := board.now
		for _, delta := range []int64{arrival, adaptiveSpiralHorizonUS, adaptiveSpiralReserveUS} {
			if delta < 0 || until > math.MaxInt64-delta {
				return 0, false
			}
			until += delta
		}
		if until < board.closing[next] {
			count++
		}
	}
	return count, true
}

func (board *adaptiveBoard) refineRefuge(routes adaptiveRoutes, goals []int, baselineIndex, baseline int, audit adaptivePathAudit, avoidPower bool, budget *adaptiveBudget, diagnostics *AdaptiveDiagnostics) int {
	diagnostics.RefugeAttempts++
	best := baseline
	if !board.refugeAuditKnown(audit) {
		return best
	}
	membership := [adaptiveCells]bool{}
	for _, goal := range goals {
		membership[goal] = true
	}
	depth := routes.depth[baseline]
	quality, known := board.refugeQuality(baseline, depth, &membership, avoidPower)
	if !known {
		return best
	}
	diagnostics.RefugeEligible++
	for _, goal := range goals[baselineIndex+1:] {
		if routes.depth[goal] != depth || quality == 4 {
			break
		}
		if !budget.take() {
			diagnostics.RefugeBudgetStops++
			break
		}
		nextQuality, nextKnown := board.refugeQuality(goal, depth, &membership, avoidPower)
		if !nextKnown || nextQuality <= quality {
			continue
		}
		diagnostics.RefugeChecks++
		detail := adaptivePathAudit{}
		if !board.validatePathWithAudit(routes.path(goal), nil, &detail) || !board.refugeAuditComparable(audit, detail) {
			continue
		}
		best, quality = goal, nextQuality
	}
	if best != baseline {
		diagnostics.RefugeReplacements++
	}
	return best
}
