package botbehavior

import "sort"

type potentialCandidate struct {
	kind, goal  int
	score, base float64
	productive  bool
	align       bool
	path        []Cell
	bonus       string
}

func potentialTie(candidates []potentialCandidate, memory *AdaptiveMemory) potentialCandidate {
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		ca, cb := adaptiveCell(a.goal), adaptiveCell(b.goal)
		if ca.Y != cb.Y {
			return ca.Y < cb.Y
		}
		return ca.X < cb.X
	})
	for _, c := range candidates {
		if c.kind == potentialCurrent {
			return c
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	if memory.RandomState == 0 {
		memory.RandomState = 1
	}
	m := Memory{RandomState: memory.RandomState}
	at := chooseTie(&m, len(candidates))
	memory.RandomState = m.RandomState
	return candidates[at]
}
func (board *adaptiveBoard) cancelPotential(memory *AdaptiveMemory) {
	if memory.Potential.Valid {
		board.audit.Potential.Cancelled++
	}
	memory.Potential = PotentialCommitment{}
}

// One scoring/admission pass and one final follow; all checks share the caller's
// cap12. The returned bool=false is the old E1 decision's exact continuation.
func (board *adaptiveBoard) decidePotential(memory *AdaptiveMemory, routes adaptiveRoutes, budget *adaptiveBudget) (AdaptiveResult, bool) {
	d := board.audit
	model := board.facts.potential
	if model == nil || model.legacy() {
		return AdaptiveResult{}, false
	}
	landscape := board.preparePotential(routes)
	root := adaptiveIndex(board.start)
	if !landscape.valid || !landscape.sites[root].known {
		d.Potential.Invalid++
		board.cancelPotential(memory)
		return AdaptiveResult{}, false
	}
	if memory.Potential.Valid && !memory.GoalValid {
		board.cancelPotential(memory)
	}
	// Old pending-centre completion precedes new scoring, without a shadow follow.
	if memory.RepeatPending && board.safeCentreStep(memory.RepeatPendingCentre) && board.centreDistance(memory.RepeatPendingCentre) > adaptiveCentreTolerance {
		c := potentialCandidate{kind: potentialCurrent, goal: root, path: []Cell{board.start}}
		result := board.finishPotential(c, memory, budget, "pending_centre")
		result.Intent = board.follow(c.path, memory, false)
		result.Memory = *memory
		result.Diagnostics.Action = "align"
		// This is the retained legacy centring step, not a scored WAIT intent.
		result.Diagnostics.Potential.Selected[potentialCurrent]--
		result.Diagnostics.Potential.Legacy++
		return result, true
	}
	d.Potential.Scored++
	current := potentialCandidate{kind: potentialCurrent, goal: root, score: landscape.sites[root].phi}
	budget.take()
	admitted := []potentialCandidate{current}
	// Existing safe-wait verification is preserved, but no-admission/budget wait
	// never performs an unbudgeted path search and never invents a verified path.
	if board.safeWait() {
		d.Safety = "verified"
	}
	weights := board.scoringWeights()
	bonuses, moves := []potentialCandidate{}, []potentialCandidate{}
	for _, goal := range routes.order {
		if goal == root {
			continue
		}
		site := landscape.sites[goal]
		if !site.known {
			d.Potential.Excluded++
			continue
		}
		if board.blocked[goal] || board.bomb[goal] || board.fire[goal] || board.mine[goal] {
			continue
		}
		cell := adaptiveCell(goal)
		depth := float64(routes.depth[goal])
		productive := site.benefit > 0 && board.self.Charges > 0 && !memory.BombPending
		score := site.phi - depth*weights.PathPenalty/potentialUnit
		if productive || score > current.score {
			moves = append(moves, potentialCandidate{kind: potentialMove, goal: goal, score: score, base: site.benefit, productive: productive})
		}
		value := board.bonusUtility(board.tiles[goal].Bonus)
		if value <= 0 || board.rivalWins(cell, routes.depth[goal], board.potentialObservation) {
			continue
		}
		penalty := weights.PathPenalty
		kind := potentialBonus
		if board.tiles[goal].Bonus == "heal" {
			penalty = board.facts.utility.definition.Weights.PathPenalty
			kind = potentialHeal
		}
		base := (value - depth*penalty) / potentialUnit
		if memory.GoalValid && memory.Goal == cell {
			base += weights.BonusStickiness / potentialUnit
		}
		// Usefulness is the positive pre-path value above. Travel cost may make
		// the net score negative without removing a reachable verified pickup.
		score = base
		if kind != potentialHeal {
			score += board.potentialResidual(2, site.features)
		}
		bonuses = append(bonuses, potentialCandidate{kind: kind, goal: goal, base: base, score: score, bonus: board.tiles[goal].Bonus})
	}
	less := func(xs []potentialCandidate) {
		sort.SliceStable(xs, func(i, j int) bool {
			if xs[i].score != xs[j].score {
				return xs[i].score > xs[j].score
			}
			if xs[i].kind != xs[j].kind {
				return xs[i].kind < xs[j].kind
			}
			a, b := adaptiveCell(xs[i].goal), adaptiveCell(xs[j].goal)
			if a.Y != b.Y {
				return a.Y < b.Y
			}
			return a.X < b.X
		})
	}
	less(bonuses)
	less(moves)
	// Multiple semantic candidates can name one cell. Reuse its fresh path
	// admission, including rejections, without spending another cap12 slot.
	var checked [adaptiveCells]bool
	var paths [adaptiveCells][]Cell
	checkPath := func(goal int) ([]Cell, bool) {
		if checked[goal] {
			return paths[goal], true
		}
		if !budget.take() {
			return nil, false
		}
		checked[goal] = true
		path := routes.path(goal)
		if board.validatePath(path, nil) {
			paths[goal] = path
		}
		return paths[goal], true
	}
	var useful *potentialCandidate
	// A first verified useful bonus is the mandatory fallback, regardless of the
	// sign of its learned score. Rejections may try another within the same cap.
	for _, c := range bonuses {
		path, available := checkPath(c.goal)
		if !available {
			break
		}
		if len(path) == 0 {
			continue
		}
		c.path = path
		useful = &c
		admitted = append(admitted, c)
		break
	}
	var checkedRoot *potentialCandidate
	var preparedRoot *potentialCandidate
	rootAttempted := false
	rootSite := landscape.sites[root]
	rootAvailable := rootSite.benefit > 0 && board.self.Charges > 0 && !memory.BombPending && (memory.BombIssuedUS == 0 || board.now-memory.BombIssuedUS >= adaptiveConfirmUS)
	centred := board.centred()
	rootPreparation := !memory.Potential.Valid || (memory.Potential.Kind == potentialBomb && memory.Potential.Goal == board.start)
	rootBlocked := board.blocked[root] || memory.BlockedValid && memory.Blocked == board.start && board.now < memory.BlockedUntilUS
	if rootAvailable && (centred || rootPreparation && !rootBlocked && board.safeWait()) {
		if budget.take() {
			rootAttempted = true
			path, visits := board.proposedRetreat(*memory, budget)
			d.Visits += visits
			if len(path) > 0 {
				c := potentialCandidate{kind: potentialBomb, goal: root, score: rootSite.benefit/potentialUnit + board.potentialResidual(0, rootSite.features), base: rootSite.benefit, productive: true, path: path}
				if centred {
					checkedRoot = &c
				} else {
					c.align, c.path = true, []Cell{board.start}
				}
				preparedRoot = &c
				admitted = append(admitted, c)
			}
		}
	}
	if memory.Potential.Valid && memory.Potential.Kind == potentialBomb {
		// An already selected ROOT preparation is the same bounded purpose.
		// It never grants off-centre ROOT preemption rights to another commitment.
		if memory.Potential.Goal != board.start || !rootAvailable || (!centred && (rootBlocked || !board.safeWait())) {
			board.cancelPotential(memory)
		} else if !rootAttempted || preparedRoot == nil && budget.exhausted {
			if useful != nil {
				board.cancelPotential(memory)
				return board.finishPotential(*useful, memory, budget, "budget_useful_preemption"), true
			}
			d.Potential.BudgetWait++
			return board.finishPotential(current, memory, budget, "commitment_budget_wait"), true
		} else if preparedRoot == nil {
			board.cancelPotential(memory) // fresh retreat rejection, not exhaustion
		} else if !centred {
			if useful != nil && useful.score > preparedRoot.score {
				board.cancelPotential(memory)
				return board.finishPotential(*useful, memory, budget, "productive_useful_preemption"), true
			}
			return board.finishPotential(*preparedRoot, memory, budget, "committed_root_alignment"), true
		} else {
			d.Potential.Completed++
			memory.Potential = PotentialCommitment{}
		}
	}
	if memory.Potential.Valid {
		committed := memory.Potential
		goal := adaptiveIndex(committed.Goal)
		if committed.Goal == board.start && board.centred() {
			d.Potential.Completed++
			memory.Potential = PotentialCommitment{}
		} else {
			valid := adaptiveInside(committed.Goal) && routes.visited[goal] && landscape.sites[goal].known && !board.blocked[goal] && !board.bomb[goal] && !board.fire[goal] && !board.mine[goal]
			if committed.Kind == potentialBonus || committed.Kind == potentialHeal {
				valid = valid && board.tiles[goal].Bonus == committed.Bonus && board.bonusUtility(committed.Bonus) > 0 && !board.rivalWins(committed.Goal, routes.depth[goal], board.potentialObservation)
			}
			productive := landscape.sites[goal].benefit > 0 && board.self.Charges > 0 && !memory.BombPending
			if committed.Productive && !productive {
				valid = false
			}
			preempt := checkedRoot
			if useful != nil && (preempt == nil || useful.score > preempt.score) {
				preempt = useful
			}
			if valid && preempt != nil && preempt.kind == committed.Kind && preempt.goal == goal {
				return board.finishPotential(*preempt, memory, budget, "committed_goal"), true
			}
			if !committed.Productive && preempt != nil {
				board.cancelPotential(memory)
				return board.finishPotential(*preempt, memory, budget, "useful_preemption"), true
			}
			if !valid {
				board.cancelPotential(memory)
			} else if path, available := checkPath(goal); !available {
				if preempt != nil {
					board.cancelPotential(memory)
					return board.finishPotential(*preempt, memory, budget, "budget_useful_preemption"), true
				}
				d.Potential.BudgetWait++
				return board.finishPotential(current, memory, budget, "commitment_budget_wait"), true
			} else {
				if len(path) == 0 {
					board.cancelPotential(memory)
				} else {
					score := landscape.sites[goal].phi - float64(routes.depth[goal])*weights.PathPenalty/potentialUnit
					if preempt != nil && preempt.score > score {
						board.cancelPotential(memory)
						return board.finishPotential(*preempt, memory, budget, "productive_useful_preemption"), true
					}
					c := potentialCandidate{kind: committed.Kind, goal: goal, score: score, path: path, productive: productive, bonus: committed.Bonus}
					return board.finishPotential(c, memory, budget, "committed_goal"), true
				}
			}
		}
	}
	// Rank and admit bounded remaining paths. CURRENT comparisons prevent empty
	// moves that do not improve one fixed-state potential by positive travel cost.
	pool := append([]potentialCandidate{}, moves...)
	for _, c := range bonuses {
		if useful != nil && c.goal == useful.goal {
			continue
		}
		pool = append(pool, c)
	}
	less(pool)
	for _, c := range pool {
		path, available := checkPath(c.goal)
		if !available {
			break
		}
		if len(path) > 0 {
			c.path = path
			admitted = append(admitted, c)
		}
	}
	if useful != nil {
		filtered := admitted[:0]
		for _, c := range admitted {
			if c.kind == potentialCurrent || (c.kind == potentialMove && !c.productive) {
				continue
			}
			filtered = append(filtered, c)
		}
		admitted = filtered
	}
	best := admitted[0].score
	tied := []potentialCandidate{}
	for _, c := range admitted {
		if c.score > best {
			best = c.score
			tied = tied[:0]
		}
		if c.score == best {
			tied = append(tied, c)
		}
	}
	selected := potentialTie(tied, memory)
	return board.finishPotential(selected, memory, budget, "candidate_preference"), true
}

func (board *adaptiveBoard) finishPotential(c potentialCandidate, memory *AdaptiveMemory, budget *adaptiveBudget, reason string) AdaptiveResult {
	d := board.audit
	d.Reason = reason
	d.Goal = adaptiveCell(c.goal)
	d.Candidates = budget.used
	d.BudgetExhausted = budget.exhausted
	d.Potential.Selected[c.kind]++
	result := AdaptiveResult{}
	if c.kind == potentialCurrent {
		d.Action = "wait"
		if reason != "commitment_budget_wait" && reason != "pending_centre" {
			clearRepeatPending(memory)
			memory.GoalValid, memory.WaypointValid, memory.Direction = false, false, ""
		}
		// Budget-wait must retain the old commitment/follow memory, but emitted input
		// releases movement rather than claiming an unverified continuation.
	} else {
		if c.kind == potentialBomb {
			if c.align {
				d.Action = "align"
				memory.Potential = PotentialCommitment{Valid: true, Kind: potentialBomb, Goal: board.start, Productive: true}
			} else {
				board.cancelPotential(memory)
				d.Action = "attack"
				memory.BombCell, memory.BombPending, memory.BombIssuedUS = board.start, true, board.now
				memory.PreviousCharges = board.self.Charges
			}
		}
		if c.kind == potentialMove {
			if c.productive {
				d.Potential.ProductiveMove++
			} else {
				d.Potential.EmptyMove++
			}
			d.Action = "position"
			memory.Potential = PotentialCommitment{Valid: true, Kind: c.kind, Goal: adaptiveCell(c.goal), Productive: c.productive}
		}
		if c.kind == potentialBonus || c.kind == potentialHeal {
			d.Action = "bonus"
			memory.Potential = PotentialCommitment{Valid: true, Kind: c.kind, Goal: adaptiveCell(c.goal), Bonus: c.bonus}
		}
		d.Safety = "verified"
		d.RouteCells = len(c.path)
		bomb := c.kind == potentialBomb && !c.align
		result.Intent = board.follow(c.path, memory, bomb)
		result.Intent.Bomb = bomb
	}
	result.Memory = *memory
	result.Diagnostics = *d
	return result
}
