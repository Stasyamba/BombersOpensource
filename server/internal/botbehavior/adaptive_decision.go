package botbehavior

import (
	"math"
	"sort"
)

type adaptiveCandidate struct {
	ray           RaySelection
	action        string
	goal          int
	score         float64
	baseScore     float64
	enemyHit      bool // collected during the same H12-enabled public ray walk
	contextActive bool
}

type adaptiveBudget struct {
	used      int
	exhausted bool
}

func (budget *adaptiveBudget) take() bool {
	if budget.used == adaptiveCandidates {
		budget.exhausted = true
		return false
	}
	budget.used++
	return true
}

// Decide evaluates at most twelve goals against the prepared map. Reachability
// has one label per cell; only a proposed placement adds one complete search.
type adaptiveNavigationHook func(*adaptiveBoard, adaptiveRoutes, *AdaptiveMemory, *AdaptiveDiagnostics) (Intent, bool)

func (frame AdaptiveFrame) Decide(memory AdaptiveMemory) AdaptiveResult {
	return frame.decide(memory, nil)
}

func (frame AdaptiveFrame) decide(memory AdaptiveMemory, hook adaptiveNavigationHook) AdaptiveResult {
	model := frame.board.facts.potential
	if model == nil || model.head == nil {
		return frame.decideV1(memory, hook)
	}
	// The receiver is decision-local and diagnostic only. Neutral delegates to
	// exactly the old decision path, including urgent/dead/local-zero returns.
	receiver := PotentialNonlinearAudit{V2EntryCalls: 1}
	if model.head.neutral {
		receiver.V1Delegations = 1
	}
	frame.board.nonlinearReceiver = &receiver
	result := frame.decideV1(memory, hook)
	result.Diagnostics.Potential.Nonlinear = receiver
	return result
}

func (frame AdaptiveFrame) decideV1(memory AdaptiveMemory, hook adaptiveNavigationHook) AdaptiveResult {
	board := frame.board
	board.potentialObservation = frame.observation
	board.centreBand = adaptiveCentreTolerance
	board.motionFrameGapUS = memory.ordinary.frameGapUS
	if board.facts.ordinary && !frame.Urgent {
		// At sparse delivery cadences the two nearest samples can both
		// miss the normal centre band. Keep the acceptance band within a
		// quarter-cell of centre; the planned retreat still uses the
		// actual public position and only the resolved cell can place.
		sampledHalfStep := float64(memory.ordinary.frameGapUS) * float64(board.self.Speed) / 2_000_000_000
		board.centreBand = max(adaptiveCentreTolerance, min(.25, sampledHalfStep+.02))
	}
	diagnostics := AdaptiveDiagnostics{Reason: "no_verified_action", Safety: "unverified", Action: "wait"}
	if board.facts.contextCounters {
		diagnostics.ContextMode = board.facts.utility.ContextCounterMode()
	}
	board.audit = &diagnostics
	if board.facts.potential != nil {
		diagnostics.Potential.Fresh = 1

	}
	budget := adaptiveBudget{}
	result := AdaptiveResult{Memory: memory, Diagnostics: diagnostics}
	if !board.self.Alive {
		if board.facts.potential != nil {
			board.cancelPotential(&memory)
		}
		clearRepeatPending(&memory)
		result.Memory = memory
		result.Diagnostics = diagnostics
		result.Diagnostics.Reason = "dead"
		return result
	}
	board.observeProgress(&memory, frame.Urgent)
	if memory.BombPending {
		for _, source := range board.sources {
			if source.own && source.cell == memory.BombCell {
				memory.BombPending = false
				diagnostics.BombConfirmed = true
			}
		}
		if board.self.Charges < memory.PreviousCharges {
			memory.BombPending = false
			diagnostics.BombConfirmed = true
		}
		if board.now-memory.BombIssuedUS > adaptiveConfirmUS {
			memory.BombPending = false
		}
	}
	diagnostics.ResearchExposureActive = board.facts.researchExposure && board.facts.utility.definition.Weights.AttackRayConfinement > 0
	avoidPower := false
	for _, source := range board.sources {
		avoidPower = avoidPower || source.own
	}
	if board.facts.ordinary && frame.Urgent {
		memory.BlockedValid = false
	}
	routes := board.routes(memory, avoidPower)
	diagnostics.Visits = routes.visits
	root := adaptiveIndex(board.start)
	if frame.Urgent {
		memory.ordinary.goal = ordinaryGoal{}
		if board.facts.potential != nil {
			diagnostics.Potential.Urgent++
			board.cancelPotential(&memory)
		}
		best := -1
		goals := board.refugeCandidates(routes)
		intent, applied, probe := board.trySpiralTransit(routes, goals, &memory, &budget, &diagnostics)
		if applied {
			result.Intent, result.Memory = intent, memory
			diagnostics.Candidates, diagnostics.BudgetExhausted = budget.used, budget.exhausted
			result.Diagnostics = diagnostics
			return result
		}
		for index, goal := range goals {
			cached := probe.checked && goal == probe.goal
			if !cached && !budget.take() {
				break
			}
			path := routes.path(goal)
			if board.facts.utility.definition.Weights.RefugeMobility {
				detail, valid := probe.detail, probe.valid
				if !cached {
					valid = board.validatePathWithAudit(path, nil, &detail)
				}
				if !valid {
					continue
				}
				best = board.refineRefuge(routes, goals, index, goal, detail, avoidPower, &budget, &diagnostics)
			} else {
				valid := probe.valid
				if !cached {
					valid = board.validatePath(path, nil)
				}
				if !valid {
					continue
				}
				best = goal
			}
			break
		}
		if best >= 0 {
			path := routes.path(best)
			diagnostics.Action, diagnostics.Reason = "escape", "leave_observed_danger"
			diagnostics.Safety = "verified"
			result.Intent = board.follow(path, &memory, true)
			diagnostics.Goal, diagnostics.RouteCells = adaptiveCell(best), len(path)
		} else {
			diagnostics.Reason, diagnostics.Safety = "no_verified_escape", "unverified"
			// Use the existing reachability map; do not claim a safe refuge or
			// launch an extra search when no complete route was admitted.
			bestRisk := board.potential(root)
			for _, goal := range routes.order {
				if routes.depth[goal] != 1 {
					continue
				}
				if risk := board.potential(goal); risk < bestRisk {
					bestRisk = risk
					result.Intent = board.follow(routes.path(goal), &memory, true)
				}
			}
		}
		diagnostics.Candidates, diagnostics.BudgetExhausted = budget.used, budget.exhausted
		result.Memory, result.Diagnostics = memory, diagnostics
		return result
	}

	board.resolveEvolution(len(routes.order))
	if board.facts.ordinary {
		if result, ok := board.continueOrdinaryGoal(&memory, routes, &budget); ok {
			return result
		}
	}

	if board.facts.potential != nil && board.facts.potential.legacy() {
		diagnostics.Potential.Legacy = 1
	}
	if board.facts.potential != nil {
		if chosen, handled := board.decidePotential(&memory, routes, &budget); handled {
			return board.finishOrdinary(chosen, routes)
		}
	}
	if hook != nil {
		if intent, handled := hook(&board, routes, &memory, &diagnostics); handled {
			result.Intent, result.Memory, result.Diagnostics = intent, memory, diagnostics
			return result
		}
	}

	// Verify the reserved short wait before offensive searches spend the shared
	// budget. It is used only when no higher-utility action passes safety.
	budget.take()
	if board.safeWait() {
		diagnostics.Safety, diagnostics.Reason = "verified", "safe_wait"
	}
	candidates := make([]adaptiveCandidate, 0, adaptiveCandidates-1)
	// Reserve the best reachable useful bonus and safe wait before positions.
	bonus, positions := board.goalCandidates(routes, memory, frame.observation)
	bestScore := float64(0)
	var selectedPath, verifiedBonusPath []Cell
	selectedAttack := false
	rootTried := false
	remoteScore := float64(0)
	selectedRemote := adaptiveCandidate{goal: -1}
	if bonus.goal >= 0 {
		// Mandatory bonus admission owns a real slot, before optional weapon
		// retreat candidates can consume the remaining budget. A rejected attack
		// retains this already-verified useful fallback instead of waiting forever.
		budget.take()
		path := routes.path(bonus.goal)
		if board.validatePath(path, nil) {
			selectedPath, verifiedBonusPath = path, path
			diagnostics.Action, diagnostics.Reason, diagnostics.Safety = "bonus", "useful_public_goal", "verified"
			diagnostics.Goal, diagnostics.RouteCells = adaptiveCell(bonus.goal), len(path)
			bestScore = bonus.score
		}
	}
	attackValue := board.attackUtility(board.start, frame.observation)
	rootRay := board.lastRay
	rootContext := board.lastContext
	canAttack := attackValue > 0 && board.self.Charges > 0 && !memory.BombPending
	canRetry := memory.BombIssuedUS == 0 || board.now-memory.BombIssuedUS >= adaptiveConfirmUS
	if canAttack && canRetry {
		candidates = append(candidates, adaptiveCandidate{action: "attack", goal: root, score: attackValue, ray: rootRay, contextActive: rootContext})
	}
	sort.SliceStable(positions, func(i, j int) bool { return positions[i].score > positions[j].score })
	remaining := adaptiveCandidates - budget.used - len(candidates)
	positionsTruncated := len(positions) > remaining
	if len(positions) > remaining {
		positions = positions[:remaining]
	}
	candidates = append(candidates, positions...)
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].score > candidates[j].score })
	if diagnostics.ResearchExposureActive {
		for _, candidate := range candidates {
			if candidate.score <= 0 || !candidate.ray.Evaluated {
				continue
			}
			diagnostics.ResearchCandidateEligible = true
			if !candidate.ray.Known {
				diagnostics.ResearchUnknownC1 = true
			} else if candidate.ray.Confined {
				diagnostics.ResearchPositiveC1 = true
			}
		}
	}
	for _, candidate := range candidates {
		if candidate.score <= bestScore {
			continue
		}
		if !budget.take() {
			break
		}
		path := routes.path(candidate.goal)
		if candidate.action == "attack" {
			rootTried = true
			searchMemory := memory
			// Runtime seeds are nonzero; preserve r1 zero-fixture normalization
			// without applying tentative bonus follow to accepted memory.
			if verifiedBonusPath != nil && searchMemory.RandomState == 0 {
				searchMemory.RandomState = 1
			}
			retreat, visits := board.proposedRetreat(searchMemory, &budget)
			diagnostics.Visits += visits
			if len(retreat) == 0 {
				continue
			}
			if !board.centred() {
				if !board.safeWait() {
					continue
				}
				selectedPath = []Cell{board.start}
				diagnostics.Action, diagnostics.Reason = "align", "align_for_checked_placement"
				diagnostics.Safety = "verified"
				diagnostics.Goal, diagnostics.RouteCells = board.start, 1
				break
			}
			selectedPath, selectedAttack = retreat, true
			diagnostics.Action, diagnostics.Reason = "attack", "checked_placement_and_retreat"
			diagnostics.Safety = "verified"
			diagnostics.Goal, diagnostics.RouteCells = retreat[len(retreat)-1], len(retreat)
			break
		}

		if !board.validatePath(path, nil) {
			continue
		}
		selectedPath = path
		remoteScore = candidate.score
		selectedRemote = candidate
		diagnostics.Action, diagnostics.Reason = candidate.action, "useful_public_goal"
		diagnostics.Safety = "verified"
		diagnostics.Goal, diagnostics.RouteCells = adaptiveCell(candidate.goal), len(path)
		break
	}
	if diagnostics.Action == "position" && verifiedBonusPath != nil && bonus.score > 0 {
		diagnostics.SuppressedScore = remoteScore
		if board.keepContextAttack(selectedRemote, bonus, memory, rootTried) {
			diagnostics.Reason = "keep_context_enemy_site_over_nonheal_bonus"
			diagnostics.ContextKept = board.facts.contextCounters
		} else if board.keepNearEnemyApproach(selectedRemote, bonus, routes, memory, rootTried, &diagnostics) {
			diagnostics.Reason = "keep_close_enemy_site_over_nonheal_bonus"
		} else {
			selectedPath, selectedAttack = board.protectVerifiedBonus(memory, &budget, &diagnostics, bonus, verifiedBonusPath, attackValue, canAttack && canRetry, rootTried)
		}
	}
	if selectedPath != nil {
		if selectedAttack {
			memory.BombCell, memory.BombPending, memory.BombIssuedUS = board.start, true, board.now
			memory.PreviousCharges = board.self.Charges
		}
		result.Intent = board.follow(selectedPath, &memory, selectedAttack)
		result.Intent.Bomb = selectedAttack
	}
	diagnostics.Candidates = budget.used
	diagnostics.BudgetExhausted = budget.exhausted || positionsTruncated && budget.used == adaptiveCandidates
	if diagnostics.Action == "wait" {
		if diagnostics.RawUsefulSites > 0 && diagnostics.PositiveSites == 0 {
			diagnostics.Reason = "all_action_site_net_scores_nonpositive"
		}
		if memory.RepeatPending && board.safeCentreStep(memory.RepeatPendingCentre) && board.centreDistance(memory.RepeatPendingCentre) > adaptiveCentreTolerance {
			// Reuse the already selected same-cell step when no utility candidate
			// supplied follow; a checked attack/retreat above still preempts it.
			result.Intent = board.follow([]Cell{board.start}, &memory, false)
			diagnostics.Action, diagnostics.Reason, diagnostics.Safety = "align", "finish_pending_repeat_centering", "verified"
			diagnostics.Goal, diagnostics.RouteCells = board.start, 1
		} else {
			clearRepeatPending(&memory)
			memory.GoalValid, memory.WaypointValid, memory.Direction = false, false, ""
		}
	}
	if diagnostics.Action == "attack" && selectedAttack {
		diagnostics.SelectedRay = rootRay
	}
	if diagnostics.Action == "position" {
		diagnostics.SelectedRay = selectedRemote.ray
	}
	if board.facts.contextCounters {
		switch diagnostics.Action {
		case "attack", "align":
			diagnostics.ContextSelected = rootContext && selectedPath != nil
		case "position":
			diagnostics.ContextSelected = selectedRemote.contextActive
		}
	}
	result.Memory, result.Diagnostics = memory, diagnostics
	return board.finishOrdinary(result, routes)
}

// Called only for the final, path-verified C that strictly beat admitted positive B.
// Eligible counts these contrasts for H12; kept counts the complete exception.
// Counts/reason are output diagnostics only, never inputs to policy/lifecycle.
func (board *adaptiveBoard) keepNearEnemyApproach(c, b adaptiveCandidate, routes adaptiveRoutes, memory AdaptiveMemory, rootTried bool, d *AdaptiveDiagnostics) bool {
	limit := board.facts.utility.definition.Weights.NearEnemyBonusOverrideDepth
	if limit == 0 {
		return false
	}
	d.NearEnemyEligible++
	if board.facts.utility.PolicyID() != StandardV2Preview || c.action != "position" || c.goal < 0 || b.goal < 0 || c.score <= b.score || b.score <= 0 || !c.enemyHit || board.self.Charges <= 0 || memory.BombPending || rootTried || board.tiles[b.goal].Bonus == "heal" || routes.depth[c.goal] < 1 || routes.depth[c.goal] > limit {
		return false
	}
	d.NearEnemyKept++
	return true
}

// Only a verified positive-net bonus can replace r1's remote proposal. This
// stage owns no budget/search map: actual root admission uses the same remainder.
func (board *adaptiveBoard) protectVerifiedBonus(memory AdaptiveMemory, budget *adaptiveBudget, diagnostics *AdaptiveDiagnostics, bonus adaptiveCandidate, bonusPath []Cell, attackValue float64, canRoot, rootTried bool) ([]Cell, bool) {
	diagnostics.BonusPriority = true
	diagnostics.SuppressedSite = diagnostics.Goal
	// Caller records the exact remote score separately from its final Goal.
	diagnostics.PriorityBonus, diagnostics.PriorityBonusScore = adaptiveCell(bonus.goal), bonus.score
	diagnostics.PriorityRootScore = attackValue
	diagnostics.Action, diagnostics.Reason, diagnostics.Safety = "bonus", "protected_verified_bonus", "verified"
	diagnostics.Goal, diagnostics.RouteCells = adaptiveCell(bonus.goal), len(bonusPath)
	reason := "root_not_available"
	switch {
	case attackValue <= bonus.score:
		reason = "root_not_higher_than_bonus"
	case !canRoot:
	case rootTried:
		reason = "root_already_rejected"
	case !board.centred():
		reason = "root_not_centred"
	default:
		if !budget.take() {
			reason = "root_budget_exhausted"
			break
		}
		if memory.RandomState == 0 {
			memory.RandomState = 1
		}
		retreat, visits := board.proposedRetreat(memory, budget)
		diagnostics.Visits += visits
		if len(retreat) == 0 {
			reason = "root_retreat_rejected"
			if budget.exhausted {
				reason = "root_retreat_budget_exhausted"
			}
			break
		}
		diagnostics.Action, diagnostics.Reason = "attack", "checked_placement_and_retreat"
		diagnostics.Goal, diagnostics.RouteCells = retreat[len(retreat)-1], len(retreat)
		diagnostics.BonusPriorityReason = "root_wins_shared_budget"
		return retreat, true
	}
	diagnostics.BonusPriorityReason = reason
	return bonusPath, false
}

// The actual retreat derivation owns its new bomb overlay and never shares an
// observed H17 physical cache. The old source/ray/path semantics are unchanged.
func (board *adaptiveBoard) proposedBombBoard() adaptiveBoard {
	proposed := *board
	proposed.rayPhysical = nil
	ray := board.makeRay(board.start, board.self.OrdinaryPowerCells)
	proposed.sources = append(append([]adaptiveSource{}, board.sources...), adaptiveSource{cell: board.start, own: true, occupied: true, ray: ray})
	proposed.bomb[adaptiveIndex(board.start)] = true
	return proposed
}
func (board *adaptiveBoard) proposedRetreat(memory AdaptiveMemory, budget *adaptiveBudget) ([]Cell, int) {
	proposed := board.proposedBombBoard()
	routes := proposed.routes(memory, true)
	for _, goal := range proposed.refugeCandidates(routes) {
		if goal == adaptiveIndex(board.start) {
			continue
		}
		if !budget.take() {
			break
		}
		path := routes.path(goal)
		if (!board.facts.ordinary || proposed.refugeMargin(routes, goal)) && board.validatePath(path, &board.start) {
			return path, routes.visits
		}
	}
	return nil, routes.visits
}

// Selecting by current endpoint risk, coarse cost and shelter horizon is cheap
// work on the one reachability map. Only shortlisted goals get full path checks.
func (board *adaptiveBoard) refugeCandidates(routes adaptiveRoutes) []int {
	goals := make([]int, 0, len(routes.order))
	var margin [adaptiveCells]bool
	for _, goal := range routes.order {
		if board.potential(goal) > 0 || board.blocked[goal] || board.bomb[goal] {
			continue
		}
		if board.now+board.travelUS(routes.depth[goal], adaptiveCell(goal))+adaptiveSpiralHorizonUS+adaptiveSpiralReserveUS >= board.closing[goal] {
			continue
		}
		goals = append(goals, goal)
		if board.facts.ordinary {
			margin[goal] = board.refugeMargin(routes, goal)
		}
	}
	sort.SliceStable(goals, func(i, j int) bool {
		if a, b := margin[goals[i]], margin[goals[j]]; a != b {
			return a
		}
		if routes.depth[goals[i]] != routes.depth[goals[j]] {
			return routes.depth[goals[i]] < routes.depth[goals[j]]
		}
		return board.closing[goals[i]] > board.closing[goals[j]]
	})
	return goals
}

func (board *adaptiveBoard) safeWait() bool {
	root := adaptiveIndex(board.start)
	if board.blocked[root] || board.bomb[root] || board.physicalRisk(board.self.X, board.self.Y) > 0 {
		return false
	}
	// Release is delivered as an ordinary command; it cannot instantly stop a
	// direction already held on the server. Check the conservative delivery tail.
	for _, held := range board.self.Held {
		for _, direction := range directions {
			if direction.name != held {
				continue
			}
			travel := float64(board.self.Speed) * float64(adaptiveDeliveryReserveUS) / 1_000_000_000
			for _, fraction := range []float64{.25, .5, .75, 1} {
				x := board.self.X + float64(direction.dx)*travel*fraction
				y := board.self.Y + float64(direction.dy)*travel*fraction
				if board.physicalRisk(x, y) > 0 {
					return false
				}
			}
		}
	}
	return board.now+180_000+adaptiveDeliveryReserveUS+adaptiveSpiralReserveUS < board.closing[root]
}

func clearRepeatPending(memory *AdaptiveMemory) {
	memory.RepeatPending = false
	memory.RepeatPendingGoal, memory.RepeatPendingCentre = Cell{}, Cell{}
}

func (board *adaptiveBoard) centreDistance(cell Cell) float64 {
	return math.Abs(board.self.X-float64(cell.X)) + math.Abs(board.self.Y-float64(cell.Y))
}

func (board *adaptiveBoard) safeCentreStep(cell Cell) bool {
	if !adaptiveInside(cell) || cell != board.start {
		return false
	}
	index := adaptiveIndex(cell)
	if board.blocked[index] || board.bomb[index] || board.potential(index) > 0 || !board.monotoneCentreStep(cell) {
		return false
	}
	arrival := int64(math.Ceil(board.centreDistance(cell) * 1_000_000_000 / float64(board.self.Speed)))
	return board.now+arrival+adaptiveDeliveryReserveUS+adaptiveSpiralReserveUS < board.closing[index] && board.now+adaptiveSpiralHorizonUS < board.closing[index]
}

func (board *adaptiveBoard) applyRepeat(memory *AdaptiveMemory, goal Cell) {
	memory.Blocked, memory.BlockedValid, memory.BlockedUntilUS = goal, true, board.now+1_000_000
	memory.GoalValid, memory.WaypointValid = false, false
	clearRepeatPending(memory)
	if board.audit != nil {
		board.audit.RepeatApplied = true
	}
}

func (board *adaptiveBoard) observeProgress(memory *AdaptiveMemory, urgent bool) {
	progressed := math.Abs(board.self.X-memory.LastX)+math.Abs(board.self.Y-memory.LastY) > .04 || memory.Direction == ""
	stalled := !progressed && board.now-memory.ProgressUS >= adaptiveStallUS && memory.GoalValid
	if progressed {
		memory.ProgressUS = board.now
	}
	memory.LastX, memory.LastY = board.self.X, board.self.Y
	skipRepeat := false
	if stalled {
		clearRepeatPending(memory)
		memory.Blocked, memory.BlockedValid, memory.BlockedUntilUS = memory.Waypoint, true, board.now+1_000_000
		memory.GoalValid, memory.WaypointValid = false, false
		memory.ProgressUS = board.now
		skipRepeat = true
		if board.audit != nil {
			board.audit.RepeatCancelled = "stall"
		}
	} else if urgent {
		clearRepeatPending(memory)
		memory.WaypointValid = false
		skipRepeat = true
		if board.audit != nil {
			board.audit.RepeatCancelled = "urgent"
		}
	} else if memory.RepeatPending {
		centre := memory.RepeatPendingCentre
		if !memory.WaypointValid || memory.Waypoint != centre || centre != board.start || !board.safeCentreStep(centre) {
			clearRepeatPending(memory)
			memory.WaypointValid = false
			skipRepeat = true
			if board.audit != nil {
				board.audit.RepeatCancelled = "invalid_or_unsafe_step"
			}
		} else if board.centreDistance(centre) <= adaptiveCentreTolerance {
			// Completion is applied BEFORE this frame can select a new waypoint.
			// The captured goal is never replaced by utility re-selection while waiting.
			board.applyRepeat(memory, memory.RepeatPendingGoal)
			skipRepeat = true
		}
	}
	if memory.VisitedCount == 0 || memory.Visited[(memory.VisitedIndex+11)%12] != board.start {
		memory.Visited[memory.VisitedIndex] = board.start
		memory.VisitedIndex = (memory.VisitedIndex + 1) % 12
		memory.VisitedCount = min(12, memory.VisitedCount+1)
		// A crossing of a recently visited junction does not by itself
		// invalidate an ordinary bot's verified destination.
		if !board.facts.ordinary && !skipRepeat && !memory.RepeatPending && memory.VisitedCount >= 6 {
			matches := 0
			for _, cell := range memory.Visited {
				if cell == board.start {
					matches++
				}
			}
			if matches >= 3 && memory.GoalValid {
				if board.audit != nil {
					board.audit.RepeatDetected = true
				}
				if memory.WaypointValid && board.safeCentreStep(memory.Waypoint) && board.centreDistance(memory.Waypoint) > adaptiveCentreTolerance {
					memory.RepeatPending = true
					memory.RepeatPendingGoal, memory.RepeatPendingCentre = memory.Goal, memory.Waypoint
				} else {
					board.applyRepeat(memory, memory.Goal)
				}
			}
		}
	}
}

func (board *adaptiveBoard) follow(path []Cell, memory *AdaptiveMemory, escape bool) Intent {
	goal := path[len(path)-1]
	waypoint := path[0]
	if len(path) > 1 {
		waypoint = path[1]
	}
	// A checked retreat/urgent route always preempts old centering. Holding
	// is permitted only for the same currently safe unfinished centre step.
	if escape {
		clearRepeatPending(memory)
		memory.WaypointValid = false
		if board.audit != nil {
			board.audit.RepeatCancelled = "escape_or_retreat"
		}
	} else if (!board.facts.ordinary || len(path) == 1 || !board.passedOrdinaryWaypoint(*memory)) &&
		memory.WaypointValid && board.safeCentreStep(memory.Waypoint) && board.centreDistance(memory.Waypoint) > board.centreTolerance() {
		waypoint = memory.Waypoint
		if board.audit != nil {
			board.audit.CentrePreserved = true
		}
	}

	dx, dy := float64(waypoint.X)-board.self.X, float64(waypoint.Y)-board.self.Y
	direction := ""
	tolerance := board.centreTolerance()
	if escape {
		tolerance = adaptiveCentreTolerance
	}
	if math.Abs(dx) > tolerance || math.Abs(dy) > tolerance {
		if math.Abs(dx) > math.Abs(dy) {
			if dx > 0 {
				direction = "right"
			} else {
				direction = "left"
			}
		} else {
			if dy > 0 {
				direction = "down"
			} else {
				direction = "up"
			}
		}
	}
	memory.Goal, memory.GoalValid, memory.Waypoint, memory.WaypointValid = goal, true, waypoint, true
	memory.Direction = direction
	if memory.RandomState == 0 {
		memory.RandomState = 1
	}
	// Per-match seeded order stays stable throughout a goal/escape episode.
	// Fresh observations change safety and utility, not every equal-route tie.
	return Intent{Direction: direction}
}

func (board *adaptiveBoard) monotoneCentreStep(cell Cell) bool {
	x, y := float64(cell.X), float64(cell.Y)
	if board.physicalRisk(x, y) > board.physicalRisk(board.self.X, board.self.Y) {
		return false
	}
	for _, source := range board.sources {
		if board.sourceOverlap(source, x, y) && !board.sourceOverlap(source, board.self.X, board.self.Y) {
			return false
		}
	}
	return true
}

func (board *adaptiveBoard) centreTolerance() float64 {
	return max(adaptiveCentreTolerance, board.centreBand)
}

func (board *adaptiveBoard) centred() bool {
	tolerance := board.centreTolerance()
	return math.Abs(board.self.X-float64(board.start.X)) <= tolerance &&
		math.Abs(board.self.Y-float64(board.start.Y)) <= tolerance
}

func (board *adaptiveBoard) fullHealthCombatBonusExtra() float64 {
	extra := board.facts.utility.definition.Weights.FullHealthCombatBonusExtra
	if extra != 0 && board.self.MaxHealth > 0 && board.self.Health == board.self.MaxHealth {
		return extra
	}
	return 0
}

func (board *adaptiveBoard) bonusUtility(kind string) float64 {
	weights := board.scoringWeights()
	switch kind {
	case "gold":
		return weights.Gold
	case "speed":
		return weights.Speed + board.fullHealthCombatBonusExtra()
	case "power":
		return weights.Power + board.fullHealthCombatBonusExtra()
	case "capacity":
		return weights.Capacity + board.fullHealthCombatBonusExtra()
	case "heal":
		if board.self.Health < board.self.MaxHealth {
			return weights.Heal + weights.HealDeficitPerHP*float64(board.self.MaxHealth-board.self.Health)
		}
	}
	return 0
}

func (board *adaptiveBoard) rivalWins(goal Cell, depth int, observation Observation) bool {
	weights := board.scoringWeights()
	selfTime := float64(depth) * 1000 / float64(board.self.Speed)
	for _, rival := range observation.Players {
		if !rival.Alive || rival.Name == observation.Self || rival.Speed <= 0 {
			continue
		}
		distance := math.Abs(rival.X-float64(goal.X)) + math.Abs(rival.Y-float64(goal.Y))
		if distance*1000/float64(rival.Speed)+weights.RivalRaceMarginSeconds < selfTime && distance < weights.RivalRaceDistanceCells {
			return true
		}
	}
	return false
}

func (board *adaptiveBoard) attackUtility(cell Cell, observation Observation) float64 {
	value, visits := board.actionSiteBenefit(cell)
	if board.audit != nil {
		board.audit.RootRayVisits += visits
	}
	return value
}

// actionSiteBenefit is shared by move sites and current-root attack. Availability
// is the same; hypothetical sites never reserve a charge or prove an escape.
func (board *adaptiveBoard) actionSiteBenefit(cell Cell) (float64, int) {
	return board.actionSiteBenefitWithEnemy(cell, nil)
}

func (board *adaptiveBoard) actionSiteBenefitWithEnemy(cell Cell, enemyHit *bool) (float64, int) {
	return board.actionSiteBenefitAtDepth(cell, 0, enemyHit)
}

func (board *adaptiveBoard) actionSiteBenefitAtDepth(cell Cell, depth int, enemyHit *bool) (float64, int) {
	board.lastContext = false
	if board.self.Charges <= 0 {
		board.lastRay = RaySelection{}
		return 0, 0
	}
	weights := board.scoringWeights()
	if weights.AttackRayConfinement != 0 {
		return board.actionSiteRayConfinement(cell, enemyHit)
	}
	if weights.AttackExitQualityWeight != 0 {
		return board.actionSiteExitQuality(cell, enemyHit)
	}
	value := float64(0)
	enemyValue, crateValue := float64(0), float64(0)
	actionVersion := board.facts.utility.ContextCounterMode() != "disabled"
	crateCount := 0
	visits := board.walkRay(cell, board.self.OrdinaryPowerCells, func(index int) {
		if board.enemy[index] {
			if enemyHit != nil {
				*enemyHit = true
			}
			benefit := weights.AttackEnemy
			if board.context != nil {
				var active bool
				benefit, active = board.contextEnemyBenefit(index, depth)
				board.lastContext = board.lastContext || active
			}
			if actionVersion {
				enemyValue = max(enemyValue, benefit)
			}
			value = max(value, benefit)
		}
		if board.tiles[index].Kind == "crate" {
			if weights.ExtraCrateUtility == 0 {
				// Basic/zero feature keeps the original max fast path: no map,
				// second ray walk or target counting.
				value = max(value, weights.AttackCrate)
				if actionVersion {
					crateValue = weights.AttackCrate
				}
			} else {
				// A reachable site is floor; the four cardinal rays visit distinct
				// cells, stopping after their first crate (at most four targets).
				crateCount++
			}
		}
	})
	if actionVersion && enemyHit != nil {
		*enemyHit = enemyValue > 0 && enemyValue >= crateValue
	}
	if board.lastContext && board.audit != nil && board.facts.contextCounters {
		board.audit.ContextScored = true
	}
	if weights.ExtraCrateUtility != 0 {
		oldValue := value
		if crateCount > 0 {
			oldValue = max(oldValue, weights.AttackCrate)
		}
		value = max(value, currentCrateBenefit(weights.AttackCrate, weights.ExtraCrateUtility, crateCount))
		if board.audit != nil {
			if crateCount >= 2 {
				board.audit.MultiCrateRays++
			}
			if value > oldValue {
				board.audit.RaisedCrateBenefits++
			}
		}
	}
	return value, visits
}

func currentCrateBenefit(base, extra float64, count int) float64 {
	if count == 0 {
		return 0
	}
	return base + extra*float64(count-1)
}

func (board *adaptiveBoard) goalCandidates(routes adaptiveRoutes, memory AdaptiveMemory, observation Observation) (adaptiveCandidate, []adaptiveCandidate) {
	weights := board.scoringWeights()
	root := adaptiveIndex(board.start)
	bonus := adaptiveCandidate{goal: -1}
	positions := make([]adaptiveCandidate, 0, len(routes.order))
	for _, goal := range routes.order {
		if goal == root || board.potential(goal) > 0 || board.blocked[goal] || board.bomb[goal] {
			continue
		}
		cell := adaptiveCell(goal)
		if value := board.bonusUtility(board.tiles[goal].Bonus); value > 0 {
			penalty := weights.PathPenalty
			if board.tiles[goal].Bonus == "heal" {
				penalty = board.facts.utility.definition.Weights.PathPenalty
			}
			score := value - float64(routes.depth[goal])*penalty
			if memory.GoalValid && memory.Goal == cell {
				score += weights.BonusStickiness
			}
			if !board.rivalWins(cell, routes.depth[goal], observation) && (bonus.goal < 0 || score > bonus.score) {
				bonus = adaptiveCandidate{action: "bonus", goal: goal, score: score, baseScore: score}
			}
		}
		if board.self.Charges <= 0 || memory.BombPending {
			continue
		}
		enemyHit := false
		var hit *bool
		if weights.NearEnemyBonusOverrideDepth != 0 || board.facts.utility.ContextCounterMode() != "disabled" {
			hit = &enemyHit
		}
		benefit, visits := board.actionSiteBenefitAtDepth(cell, routes.depth[goal], hit)
		if board.audit != nil {
			board.audit.ActionSites++
			board.audit.SiteRayVisits += visits
		}
		if benefit <= 0 {
			continue
		}
		if board.audit != nil {
			board.audit.RawUsefulSites++
		}
		score := benefit - float64(routes.depth[goal])*weights.PathPenalty
		if memory.GoalValid && memory.Goal == cell {
			score += weights.PositionStickiness
		}
		if score > 0 {
			base := score
			score = board.spiralPositionScore(score, routes.depth[goal], cell)
			if weights.SpiralPositionWeight != 0 && score <= 0 {
				continue
			}
			if board.audit != nil {
				board.audit.PositiveSites++
			}
			positions = append(positions, adaptiveCandidate{action: "position", goal: goal, score: score, baseScore: base, enemyHit: enemyHit, ray: board.lastRay, contextActive: board.lastContext})
		}
	}
	return bonus, positions
}
