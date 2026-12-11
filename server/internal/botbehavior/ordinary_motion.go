package botbehavior

import "math"

type ordinaryMemory struct {
	goal       ordinaryGoal
	fire       ordinaryFire
	fireRandom uint64
	frameGapUS int64
	hasFrame   bool
}

type ordinaryGoal struct {
	expiresUS  int64
	cell       Cell
	action     string
	bonus      string
	productive bool
}

// Keep one chosen position or bonus across changes in relative scores as the
// bot moves. Reachability, the timed safety checks and the stall detector
// can revoke the goal before any direction is kept.
func (board *adaptiveBoard) continueOrdinaryGoal(memory *AdaptiveMemory, routes adaptiveRoutes, budget *adaptiveBudget) (AdaptiveResult, bool) {
	goal := memory.ordinary.goal
	memory.ordinary.goal = ordinaryGoal{}
	if goal.action == "" || !memory.GoalValid || !routes.visited[adaptiveIndex(goal.cell)] {
		return AdaptiveResult{}, false
	}
	index := adaptiveIndex(goal.cell)
	if goal.bonus != "" &&
		(board.tiles[index].Bonus != goal.bonus || board.rivalWins(goal.cell, routes.depth[index], board.potentialObservation)) {
		return AdaptiveResult{}, false
	}
	if goal.productive {
		if benefit, _ := board.actionSiteBenefitAtDepth(goal.cell, routes.depth[index], nil); benefit <= 0 || memory.BombPending {
			return AdaptiveResult{}, false
		}
	}
	if goal.expiresUS != 0 && board.now >= goal.expiresUS {
		return AdaptiveResult{}, false
	}
	if goal.cell == board.start && (board.centred() || board.passedOrdinaryWaypoint(*memory) || !board.safeCentreStep(goal.cell)) {
		return AdaptiveResult{}, false
	}
	path := routes.path(index)
	if !budget.take() || !board.validatePath(path, nil) {
		return AdaptiveResult{}, false
	}
	memory.ordinary.goal = goal
	intent := board.follow(path, memory, false)
	d := board.audit
	d.Action, d.Reason, d.Safety = goal.action, "continue_verified_goal", "verified"
	d.Goal, d.RouteCells, d.Candidates = goal.cell, len(path), budget.used
	return AdaptiveResult{Intent: intent, Memory: *memory, Diagnostics: *d}, true
}

// Crossing a transit waypoint is sufficient for taking the next verified edge.
// Sparse snapshots can land past the centre without ever landing in its band.
func (board *adaptiveBoard) passedOrdinaryWaypoint(memory AdaptiveMemory) bool {
	if !memory.WaypointValid || memory.Waypoint != board.start {
		return false
	}
	direction := stepByName(memory.Direction)
	dx := board.self.X - float64(memory.Waypoint.X)
	dy := board.self.Y - float64(memory.Waypoint.Y)
	return dx*float64(direction.dx)+dy*float64(direction.dy) > 0 &&
		math.Abs(dx*float64(direction.dy)+dy*float64(direction.dx)) <= adaptiveCentreTolerance
}

func (board *adaptiveBoard) finishOrdinary(result AdaptiveResult, routes adaptiveRoutes) AdaptiveResult {
	if !board.facts.ordinary {
		return result
	}
	memory := &result.Memory
	switch result.Diagnostics.Action {
	case "position", "bonus":
		if result.Intent.Direction != "" && memory.GoalValid {
			goal := ordinaryGoal{action: result.Diagnostics.Action, cell: memory.Goal}
			if goal.action == "bonus" {
				goal.bonus = board.tiles[adaptiveIndex(goal.cell)].Bonus
			} else if !memory.Potential.Valid || memory.Potential.Productive {
				goal.productive = true
			} else {
				// Refresh speculative positioning periodically as its utility
				// can change even when the destination remains traversable.
				goal.expiresUS = board.now + 1_500_000
			}
			memory.ordinary.goal = goal
		}
	case "wait":
		if result.Intent.Direction == "" && result.Diagnostics.Safety == "verified" && result.Diagnostics.Reason != "commitment_budget_wait" {
			board.tryLateFire(&result, routes)
		}
	}
	return result
}

// A refuge needs braking room when a held direction can reach a second hazard
// before the next snapshot and input can stop it. A solid movement blocker
// just beyond the centre stops the actor already. In a forced escape the
// normal planner can still choose the best remaining refuge.
func (board *adaptiveBoard) refugeMargin(routes adaptiveRoutes, goal int) bool {
	if routes.depth[goal] == 0 || int64(board.self.Speed)*(board.motionFrameGapUS+50_000) <= 250_000_000 {
		return true
	}
	end, prior := adaptiveCell(goal), adaptiveCell(routes.parent[goal])
	beyond := Cell{2*end.X - prior.X, 2*end.Y - prior.Y}
	if !adaptiveInside(beyond) {
		return true
	}
	index := adaptiveIndex(beyond)
	if !passable(board.tiles[index].Kind) || board.bomb[index] {
		return true
	}
	return !board.fire[index] && !board.mine[index] && board.potential(index) == 0 &&
		board.closing[index] > board.now+board.travelUS(routes.depth[goal], end)+adaptiveSpiralReserveUS
}
