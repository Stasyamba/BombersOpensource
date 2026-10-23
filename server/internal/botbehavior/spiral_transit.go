package botbehavior

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"math"
)

// Cache the selected candidate so fallback never validates that goal twice.
// An unsuccessful early probe can add real work before an earlier refuge wins;
// that work remains charged and reported. Probing only the old cap12 prefix
// preserves its candidate coverage and cap for the admitted A0 fallback.
type spiralTransitProbe struct {
	goal           int
	checked, valid bool
	detail         adaptivePathAudit
}

func (board *adaptiveBoard) pureSpiralTransitThreat() bool {
	if board.facts.installedSafetyVersion != botcontrol.SafetySpiralTransit || board.facts.potential == nil || !board.self.Alive {
		return false
	}
	if board.blocked[adaptiveIndex(board.start)] || board.closing[adaptiveIndex(board.start)] > board.now+adaptiveSpiralHorizonUS {
		return false
	}
	for index := range adaptiveCells {
		cell := adaptiveCell(index)
		if math.Abs(board.self.X-float64(cell.X)) <= .75 && math.Abs(board.self.Y-float64(cell.Y)) <= .75 && (board.fire[index] || board.mine[index] || board.potential(index) > 0) {
			return false
		}
	}
	return true
}

// Alignment is transit, not a standalone refuge. The COMPLETE suffix still
// passes validatePath; only the local six-second endpoint horizon is avoided.
func (board *adaptiveBoard) transitAlignment(path []Cell) (Cell, bool) {
	if len(path) < 2 {
		return Cell{}, false
	}
	centre := board.start
	next := path[1]
	perpendicular := math.Abs(board.self.X - float64(centre.X))
	if next.X != centre.X {
		perpendicular = math.Abs(board.self.Y - float64(centre.Y))
	}
	if perpendicular <= adaptiveCentreTolerance {
		return next, true
	}
	index := adaptiveIndex(centre)
	if board.blocked[index] || board.bomb[index] || board.fire[index] || board.mine[index] || board.potential(index) > 0 || !board.monotoneCentreStep(centre) {
		return Cell{}, false
	}
	arrival := int64(math.Ceil(board.centreDistance(centre) * 1_000_000_000 / float64(board.self.Speed)))
	if board.now+arrival+adaptiveDeliveryReserveUS+adaptiveSpiralReserveUS >= board.closing[index] {
		return Cell{}, false
	}
	return centre, true
}
func (board *adaptiveBoard) trySpiralTransit(routes adaptiveRoutes, goals []int, memory *AdaptiveMemory, budget *adaptiveBudget, diagnostics *AdaptiveDiagnostics) (Intent, bool, spiralTransitProbe) {
	probe := spiralTransitProbe{goal: -1}
	if !board.pureSpiralTransitThreat() || len(goals) == 0 {
		return Intent{}, false, probe
	}
	maximum := board.closing[adaptiveIndex(board.start)]
	for _, goal := range goals {
		maximum = max(maximum, board.closing[goal])
	}
	threshold := max(board.closing[adaptiveIndex(board.start)]+adaptiveSpiralHorizonUS, maximum-adaptiveSpiralHorizonUS)
	chosen := -1
	for i, goal := range goals {
		if i >= adaptiveCandidates {
			break
		}
		if board.closing[goal] < threshold {
			continue
		}
		if chosen < 0 {
			chosen = goal
		}
		if memory.GoalValid && adaptiveCell(goal) == memory.Goal {
			chosen = goal
			break
		}
	}
	if chosen < 0 || !budget.take() {
		return Intent{}, false, probe
	}
	probe.goal, probe.checked = chosen, true
	path := routes.path(chosen)
	probe.valid = board.validatePathWithAudit(path, nil, &probe.detail)
	if !probe.valid {
		return Intent{}, false, probe
	}
	waypoint, aligned := board.transitAlignment(path)
	if !aligned {
		return Intent{}, false, probe
	}
	diagnostics.SpiralTransitTrigger = true
	// The same ordinary follow owns goal/direction and clears unsafe pending
	// claims. For perpendicular fractional position, finish that admitted centre
	// before turning; retain the validated far endpoint as the actual goal.
	intent := board.follow(path, memory, true)
	if waypoint == board.start {
		intent = board.follow([]Cell{board.start}, memory, true)
		memory.Goal, memory.GoalValid = adaptiveCell(chosen), true
	}
	diagnostics.SpiralTransitApplied = true
	diagnostics.Action, diagnostics.Reason, diagnostics.Safety = "escape", "spiral_verified_transit", "verified"
	diagnostics.Goal, diagnostics.RouteCells = adaptiveCell(chosen), len(path)
	return intent, true, probe
}
