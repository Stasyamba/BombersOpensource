package botbehavior

import "math"

const (
	// Time the bot may underestimate the end of a visible ordinary blast.
	lateFireLeadUS          = 180_000
	maxFireObservationGapUS = 250_000
)

type fireCells [(adaptiveCells + 63) / 64]uint64

func (cells *fireCells) add(index int) {
	cells[index/64] |= uint64(1) << (index % 64)
}

func (cells fireCells) has(index int) bool {
	return cells[index/64]&(uint64(1)<<(index%64)) != 0
}

func (cells fireCells) within(other fireCells) bool {
	for index := range cells {
		if cells[index]&^other[index] != 0 {
			return false
		}
	}
	return true
}

type ordinaryFire struct {
	cells      fireCells
	bombRay    fireCells
	previousUS int64
	anchor     Cell
	bomb       Cell
	hadBomb    bool
	bombOwn    bool
	firstUS    int64
	own        bool
	considered bool
}

// ObservePublicFire tracks ignition on each delivered public frame, including
// frames between decisions. A gap, overlapping explosions or a new source
// makes the age ambiguous. Reconnection discards the preceding history.
func (frame AdaptiveFrame) ObservePublicFire(memory AdaptiveMemory) AdaptiveMemory {
	board := &frame.board
	if !board.facts.ordinary {
		return memory
	}
	fire := &memory.ordinary.fire
	gap := board.now - fire.previousUS
	if memory.ordinary.hasFrame && gap > 0 && gap <= maxFireObservationGapUS {
		memory.ordinary.frameGapUS = gap
	}
	memory.ordinary.hasFrame = true
	sameArea := absCellDelta(fire.anchor, board.start) <= 1
	fresh := gap >= 0 && gap <= maxFireObservationGapUS && sameArea
	if !sameArea || !fire.hadBomb && fire.firstUS == 0 && fire.cells == (fireCells{}) {
		fire.anchor = board.start
	}

	// Treat flames and bomb rays in the approach area as one episode.
	// Independent activity elsewhere in the arena says nothing about it.
	var cells fireCells
	var local [13]int
	count := 0
	for y := fire.anchor.Y - 2; y <= fire.anchor.Y+2; y++ {
		for x := fire.anchor.X - 2; x <= fire.anchor.X+2; x++ {
			cell := Cell{x, y}
			if !adaptiveInside(cell) || absCellDelta(fire.anchor, cell) > 2 {
				continue
			}
			index := adaptiveIndex(cell)
			local[count] = index
			count++
			if board.fire[index] {
				cells.add(index)
			}
		}
	}
	burning := cells != fireCells{}
	var nearby *adaptiveSource
	var ray fireCells
	nearSources := 0
	for i := range board.sources {
		source := &board.sources[i]
		var sourceRay fireCells
		for _, index := range local[:count] {
			if source.ray[index] {
				sourceRay.add(index)
			}
		}
		if sourceRay != (fireCells{}) {
			nearSources++
			nearby, ray = source, sourceRay
		}
	}
	if !burning || !fresh || nearSources != 0 {
		fire.firstUS, fire.considered = 0, false
	} else if cells != fire.cells {
		ignited := fire.cells == (fireCells{}) && fire.hadBomb && board.fire[adaptiveIndex(fire.bomb)] && cells.within(fire.bombRay)
		fire.firstUS = 0
		if ignited {
			fire.firstUS, fire.own = board.now, fire.bombOwn
		}
	}
	fire.cells, fire.previousUS = cells, board.now
	fire.hadBomb = !burning && nearSources == 1 && nearby.kind == "ordinary"
	if fire.hadBomb {
		fire.bomb, fire.bombRay, fire.bombOwn = nearby.cell, ray, nearby.own
	}
	return memory
}

func (board *adaptiveBoard) tryLateFire(result *AdaptiveResult, routes adaptiveRoutes) {
	memory := &result.Memory
	fire := &memory.ordinary.fire
	if board.facts.lateFirePercent == 0 || memory.ordinary.fireRandom == 0 || memory.BombPending ||
		fire.firstUS == 0 || fire.considered || board.self.Health <= board.facts.definition.Ordinary.Damage {
		return
	}
	end := fire.firstUS + board.facts.definition.Ordinary.FireUS
	if board.now >= end || board.now < end-2*lateFireLeadUS {
		return
	}
	for _, direction := range directions {
		next := advance(board.start, direction)
		if !adaptiveInside(next) {
			continue
		}
		index := adaptiveIndex(next)
		if !fire.cells.has(index) || !board.fire[index] || !passable(board.tiles[index].Kind) || board.mine[index] ||
			board.closing[index] <= board.now+adaptiveSpiralHorizonUS+adaptiveSpiralReserveUS || !board.fireOpensRoute(next, routes, fire.own) {
			continue
		}
		dx, dy := math.Abs(board.self.X-float64(next.X)), math.Abs(board.self.Y-float64(next.Y))
		// At most a quarter cell of ordinary movement assistance into the
		// same lane, then the remaining distance to the visible flame band.
		if min(dx, dy) > .25 {
			continue
		}
		contactUS := board.now + int64((dx+dy-.75)*1_000_000_000/float64(board.self.Speed))
		if contactUS < end-lateFireLeadUS || contactUS >= end {
			continue
		}
		fire.considered = true
		random := Memory{RandomState: memory.ordinary.fireRandom}
		draw := chooseTie(&random, 100)
		memory.ordinary.fireRandom = random.RandomState
		result.Diagnostics.Reason = "late_fire_wait"
		if draw < board.facts.lateFirePercent {
			memory.GoalValid, memory.WaypointValid = false, false
			memory.Direction = direction.name
			result.Intent.Direction = direction.name
			result.Diagnostics.Action, result.Diagnostics.Reason, result.Diagnostics.Safety = "advance", "late_fire_advance", "accepted_risk"
			result.Diagnostics.Goal = next
		}
		return
	}
}

func (board *adaptiveBoard) fireOpensRoute(cell Cell, routes adaptiveRoutes, own bool) bool {
	// Crossing one's own flame is useful only when there is a nearby
	// opponent to pursue. Isolated crate clearing can finish its wait.
	if !own && board.bonusUtility(board.tiles[adaptiveIndex(cell)].Bonus) > 0 {
		return true
	}
	if board.opponentShortcut(cell, routes) {
		return true
	}
	if own {
		return false
	}
	for _, direction := range directions {
		next := advance(cell, direction)
		if next == board.start || !adaptiveInside(next) {
			continue
		}
		index := adaptiveIndex(next)
		if (!routes.visited[index] || routes.depth[index] >= 4) && !board.blocked[index] && board.closing[index] > board.now+adaptiveSpiralHorizonUS+adaptiveSpiralReserveUS {
			return true
		}
	}
	return false
}

func (board *adaptiveBoard) opponentShortcut(cell Cell, routes adaptiveRoutes) bool {
	for _, opponent := range board.potentialObservation.Players {
		if !opponent.Alive || opponent.Name == board.potentialObservation.Self ||
			math.IsNaN(opponent.X) || math.IsNaN(opponent.Y) ||
			math.IsInf(opponent.X, 0) || math.IsInf(opponent.Y, 0) {
			continue
		}
		target := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
		if !adaptiveInside(target) {
			continue
		}
		distance, throughFire := absCellDelta(board.start, target), 1+absCellDelta(cell, target)
		index := adaptiveIndex(target)
		if distance <= 6 && throughFire == distance &&
			(!routes.visited[index] || routes.depth[index] >= throughFire+2) && board.clearShortApproach(cell, target) {
			return true
		}
	}
	return false
}

// Check shortest approaches of at most six cells; only the first (already
// admitted) opening can be on fire. No other wall or hazard may be bypassed
// by a Manhattan-distance assumption.
func (board *adaptiveBoard) clearShortApproach(opening, rival Cell) bool {
	dx, dy := rival.X-opening.X, rival.Y-opening.Y
	width, height := max(dx, -dx), max(dy, -dy)
	stepX, stepY := 1, 1
	if dx < 0 {
		stepX = -1
	}
	if dy < 0 {
		stepY = -1
	}
	var reachable [7][7]bool
	reachable[0][0] = true
	for y := 0; y <= height; y++ {
		for x := 0; x <= width; x++ {
			if (x == 0 || !reachable[y][x-1]) && (y == 0 || !reachable[y-1][x]) {
				continue
			}
			cell := Cell{opening.X + x*stepX, opening.Y + y*stepY}
			index := adaptiveIndex(cell)
			reachable[y][x] = !board.blocked[index] && !board.bomb[index] && board.potential(index) == 0 &&
				board.closing[index] > board.now+board.travelUS(x+y+1, cell)+adaptiveSpiralHorizonUS
		}
	}
	return reachable[height][width]
}

func absCellDelta(a, b Cell) int {
	return max(a.X-b.X, b.X-a.X) + max(a.Y-b.Y, b.Y-a.Y)
}
