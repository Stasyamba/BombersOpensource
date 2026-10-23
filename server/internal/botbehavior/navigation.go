package botbehavior

import (
	"math"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

const (
	spiralLookaheadUS = 6_000_000
	spiralClearanceUS = 500_000
	progressLimitUS   = 1_500_000
	publicBombFuseUS  = 2_000_000
	publicBombPulseUS = 800_000
	publicBombFireUS  = 1_000_000
)

// addPublicHazards derives future walls solely from the public arena rectangle,
// match time and the published start time. The game scheduler is a pure copy of
// the published rule; no World, placement seed or concealed map state is read.
func (field *hazards) addPublicHazards(o Observation) {
	field.routeReuse = nil
	for _, mine := range o.Mines {
		field.mines[mine] = true
		field.danger[mine] += 100
	}
	width, height := 0, 0
	for _, tile := range o.Tiles {
		width = max(width, tile.X+1)
		height = max(height, tile.Y+1)
	}
	if width == 0 || height == 0 || width*height > 4096 {
		return
	}
	schedule, err := spiral.New(spiral.Config{WidthCells: int64(width), HeightCells: int64(height)})
	if err != nil {
		return
	}
	last := spiral.StartDelayUS + int64(width*height-1)*spiral.IntervalUS
	events, err := schedule.AdvanceTo(last)
	if err != nil {
		return
	}
	start := o.SpiralStartsAtUS
	if start <= 0 {
		start = spiral.StartDelayUS
	}
	for _, event := range events {
		field.spiralAt[Cell{int(event.Cell.Col), int(event.Cell.Row)}] = start + event.AppearedAtUS - spiral.StartDelayUS
	}
}

func (field *hazards) safeThrough(cell Cell, untilUS int64) bool {
	closing, known := field.spiralAt[cell]
	return !known || untilUS+spiralClearanceUS < closing
}

func (field *hazards) cellTravelUS(player Player) int64 {
	speed := player.Speed
	if speed <= 0 {
		speed = 2500
	}
	// Milli-cells/second -> microseconds for one cell; include a small turn
	// allowance because a direction may be committed between cell centres.
	return (1_000_000_000+int64(speed)-1)/int64(speed) + 100_000
}

func (field *hazards) firstStepTravelUS(player Player, next Cell) int64 {
	speed := player.Speed
	if speed <= 0 {
		speed = 2500
	}
	// A turn can require alignment to the cell axis before crossing to the
	// next centre. Use the full Manhattan distance from the observed position.
	distanceCells := math.Abs(player.X-float64(next.X)) + math.Abs(player.Y-float64(next.Y))
	return int64(math.Ceil(distanceCells*1_000_000_000/float64(speed))) + 100_000
}

type routeNode struct {
	cell      Cell
	first     *step
	depth     int
	parent    int
	elapsedUS int64
	powerMask uint64
}

// Direction records belong to the immutable query result, not to each label.
func (route routeNode) firstDirection() step {
	if route.first == nil {
		return step{}
	}
	return *route.first
}

func (field *hazards) reachable(start Cell, player Player, prefer string, seed uint64, blocked Cell, avoidBlocked bool) []routeNode {
	return field.reachableQuery(start, player, prefer, seed, blocked, avoidBlocked, 0, 0)
}

func (field *hazards) reachableWithPower(start Cell, player Player, prefer string, seed uint64, blocked Cell, avoidBlocked bool, initialMask uint64) []routeNode {
	return field.reachableQuery(start, player, prefer, seed, blocked, avoidBlocked, initialMask, 0)
}

func (field *hazards) reachableQuery(start Cell, player Player, prefer string, seed uint64, blocked Cell, avoidBlocked bool, initialMask uint64, maxTravelUS int64) []routeNode {
	forecast := forecastPower(field, player)
	if !forecast.enabled {
		initialMask = 0
	}
	identity := RouteQueryIdentity{Start: start, Blocked: blocked, Name: player.Name, Prefer: prefer, X: player.X, Y: player.Y, Speed: player.Speed, Power: player.OrdinaryPowerCells, Seed: seed, InitialMask: initialMask, AvoidBlocked: avoidBlocked, MaxTravelUS: maxTravelUS, NowUS: field.nowUS, HorizonUS: field.horizonUS}
	reuse := field.routeReuse != nil && player.Name == field.selfName && initialMask == 0 && maxTravelUS == 0
	if reuse && field.routeReuse.populated && field.routeReuse.identity == identity {
		if field.queryAudit != nil {
			*field.queryAudit = append(*field.queryAudit, RouteQueryRecord{Identity: identity, Labels: len(field.routeReuse.routes), Reused: true})
		}
		return field.routeReuse.routes
	}
	queue := routeBuffer{legacyMode: field.legacyRouteStorage}
	queue.append(routeNode{cell: start, first: &step{}, parent: -1, powerMask: initialMask})
	seen := newRouteSeen(field.tiles, field.legacyRouteStorage)
	seen.add(routeStateKey{start, initialMask})
	lookup := newRouteQueryLookup(field, &seen)
	travelUS := field.cellTravelUS(player)
	baseOrder := orderedDirections(prefer)
	for head := 0; head < queue.length; head++ {
		node := queue.at(head)
		order := baseOrder
		if node.depth == 0 && prefer == "" && seed != 0 {
			rotate := int(seed % uint64(len(order)))
			order = append(order[rotate:], order[:rotate]...)
		}
		for directionIndex := range order {
			direction := order[directionIndex]
			next := advance(node.cell, direction)
			segmentUS := travelUS
			if node.depth == 0 {
				segmentUS = field.firstStepTravelUS(player, next)
			}
			arrivalUS := node.elapsedUS + segmentUS
			if maxTravelUS > 0 && arrivalUS > maxTravelUS {
				continue
			}
			mask, representable := lookup.pickup(&forecast, node.powerMask, next)
			future, model := lookup.model(&forecast, mask)
			key := routeStateKey{next, mask}
			if !representable || seen.contains(key) || avoidBlocked && next == blocked || !lookup.safe(model, future, next) ||
				!lookup.safeThrough(model, future, next, field.nowUS+arrivalUS+travelUS) ||
				mask != node.powerMask && future.physicalDanger(pickupEntry(player, node.cell, direction)) > 0 {
				continue
			}
			seen.add(key)
			first := node.first
			if node.depth == 0 {
				first = &order[directionIndex]
			}
			queue.append(routeNode{cell: next, first: first, depth: node.depth + 1, parent: head, elapsedUS: arrivalUS, powerMask: mask})
		}
	}
	if field.queryAudit != nil {
		*field.queryAudit = append(*field.queryAudit, RouteQueryRecord{Identity: identity, Labels: queue.length})
	}
	result := queue.result()
	if reuse && !field.routeReuse.populated {
		field.routeReuse.identity, field.routeReuse.routes, field.routeReuse.populated = identity, result, true
	}
	return result
}

func (field *hazards) spiralEscape(start Cell, player Player, memory *Memory) (step, bool) {
	closing, known := field.spiralAt[start]
	if !known {
		return step{}, false
	}
	routes := field.reachable(start, player, memory.LastDirection, memory.RandomState, Cell{}, false)
	maximumClosing := closing
	for _, route := range routes[1:] {
		maximumClosing = max(maximumClosing, field.spiralAt[route.cell])
	}
	// A nearby cell that closes just after our current cell can still be in
	// the same pocket. Seek the nearest route into the longest-lived connected
	// area. The fallback below reports unavoidable closure rather than a fake
	// safe exit when that area cannot be reached.
	threshold := max(closing+spiralLookaheadUS, maximumClosing-spiralLookaheadUS)
	exit := -1
	bestDepth := math.MaxInt
	for index := 1; index < len(routes); index++ {
		route := routes[index]
		travel := route.elapsedUS
		horizon := max(spiralLookaheadUS, travel+2_500_000)
		if field.spiralAt[route.cell] >= threshold &&
			field.safeThrough(route.cell, field.nowUS+horizon) && route.depth < bestDepth {
			exit, bestDepth = index, route.depth
		}
	}
	if exit < 0 {
		for index := 1; index < len(routes); index++ {
			if exit < 0 || field.spiralAt[routes[index].cell] > field.spiralAt[routes[exit].cell] ||
				field.spiralAt[routes[index].cell] == field.spiralAt[routes[exit].cell] && routes[index].depth < routes[exit].depth {
				exit = index
			}
		}
	}
	if exit < 0 {
		return step{}, closing <= field.nowUS+spiralLookaheadUS
	}
	exitETA := routes[exit].elapsedUS
	field.horizonUS = max(spiralLookaheadUS, exitETA+2_500_000)
	urgent := false
	for index := exit; index >= 0; index = routes[index].parent {
		if field.spiralAt[routes[index].cell] <= field.nowUS+field.horizonUS {
			urgent = true
			break
		}
	}
	if !urgent {
		return step{}, false
	}
	return routes[exit].firstDirection(), true
}

func usefulBonus(tile Tile, player Player) int {
	if tile.Kind != "visible_bonus" {
		return 0
	}
	switch tile.Bonus {
	case "heal":
		if player.MaxHealth > 0 && player.Health >= player.MaxHealth {
			return 0
		}
		return 7
	case "speed", "power", "capacity":
		return 6
	case "gold":
		return 3
	default:
		return 2 // a visible marker in a reduced observation is still useful
	}
}

func (field *hazards) bonusStepProfile(o Observation, start Cell, player Player, memory *Memory, profile Profile) (step, int, int64, Cell, bool) {
	bonuses := make(map[Cell]int)
	for _, tile := range o.Tiles {
		if value := usefulBonus(tile, player); value > 0 {
			bonuses[Cell{tile.X, tile.Y}] = value
		}
	}
	if len(bonuses) == 0 {
		return step{}, 0, 0, Cell{}, false
	}
	avoidBlocked := o.AtUS > 0 && o.AtUS < memory.BlockedUntilUS
	routes := field.reachable(start, player, memory.LastDirection, memory.RandomState, memory.BlockedGoal, avoidBlocked)
	opponentETA := make(map[Cell]int64, len(bonuses))
	for _, opponent := range o.Players {
		if !opponent.Alive || opponent.Name == o.Self {
			continue
		}
		otherStart := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
		for _, route := range field.reachable(otherStart, opponent, "", 0, Cell{}, false) {
			if bonuses[route.cell] == 0 {
				continue
			}
			eta := route.elapsedUS
			if previous, found := opponentETA[route.cell]; !found || eta < previous {
				opponentETA[route.cell] = eta
			}
		}
	}
	bestScore := math.MinInt
	type choice struct {
		first step
		etaUS int64
		goal  Cell
	}
	var equal []choice
	forecast := forecastPower(field, player)
	for _, route := range routes[1:] {
		value := bonuses[route.cell]
		if value == 0 || !field.safeThrough(route.cell, field.nowUS+route.elapsedUS+spiralLookaheadUS) {
			continue
		}
		if other, found := opponentETA[route.cell]; found && other+300_000 < route.elapsedUS {
			continue
		}
		score := value*10 - route.depth
		if profile != BasicV1 {
			if second := field.secondVisibleBonus(route, bonuses, opponentETA, player); second > 0 {
				score += second
			}
			if profile == AdvancedV1 {
				if other, found := opponentETA[route.cell]; found && other <= route.elapsedUS+100_000 {
					score -= 32 // a close race can lose the whole first pickup
				}
				score += forecast.model(route.powerMask).postBonusPositionValue(route.cell, player, route.elapsedUS)
			}
		}
		if score > bestScore {
			bestScore, equal = score, []choice{{route.firstDirection(), route.elapsedUS, route.cell}}
		} else if score == bestScore {
			equal = append(equal, choice{route.firstDirection(), route.elapsedUS, route.cell})
		}
	}
	if len(equal) == 0 {
		return step{}, 0, 0, Cell{}, false
	}
	switch profile {
	case StandardV1:
		memory.TacticReason = "bonus_two_goals"
	case AdvancedV1:
		memory.TacticReason = "bonus_contest_and_position"
	}
	selected := equal[chooseTie(memory, len(equal))]
	return selected.first, max(1, bestScore), selected.etaUS, selected.goal, true
}

func (field *hazards) secondVisibleBonus(first routeNode, bonuses map[Cell]int, opponentETA map[Cell]int64, player Player) int {
	from := player
	from.X, from.Y = float64(first.cell.X), float64(first.cell.Y)
	best := 0
	for _, route := range field.reachableWithPower(first.cell, from, "", 0, Cell{}, false, first.powerMask)[1:] {
		value := bonuses[route.cell]
		arrival := first.elapsedUS + route.elapsedUS
		if value == 0 || route.cell == first.cell ||
			field.powerBits[route.cell]&first.powerMask != 0 ||
			!field.safeThrough(route.cell, field.nowUS+arrival+spiralLookaheadUS) {
			continue
		}
		if other, found := opponentETA[route.cell]; found && other+300_000 < arrival {
			continue
		}
		best = max(best, value*4-route.depth*2)
	}
	return best
}

func (field *hazards) postBonusPositionValue(bonus Cell, player Player, arrivalUS int64) int {
	value := 0
	for _, direction := range directions {
		next := advance(bonus, direction)
		if field.safe(next) &&
			field.safeThrough(next, field.nowUS+arrivalUS+field.cellTravelUS(player)+spiralLookaheadUS) {
			value++
		}
	}
	return value
}

func (field *hazards) routeToward(start, target Cell, player Player, memory *Memory) (step, bool) {
	if start == target || distance(start, target) <= 1 {
		return step{}, false
	}
	avoidBlocked := field.nowUS > 0 && field.nowUS < memory.BlockedUntilUS
	routes := field.reachable(start, player, memory.LastDirection, memory.RandomState, memory.BlockedGoal, avoidBlocked)
	best := math.MaxInt
	bestDepth := math.MaxInt
	var equal []step
	for _, route := range routes[1:] {
		d := distance(route.cell, target)
		if d < best || d == best && route.depth < bestDepth {
			best, bestDepth, equal = d, route.depth, []step{route.firstDirection()}
		} else if d == best && route.depth == bestDepth {
			equal = append(equal, route.firstDirection())
		}
	}
	if best >= distance(start, target) || len(equal) == 0 {
		return step{}, false
	}
	return equal[chooseTie(memory, len(equal))], true
}

func (field *hazards) usefulCrate(start, target Cell) bool {
	for _, direction := range directions {
		crate := advance(start, direction)
		beyond := advance(crate, direction)
		if field.tiles[crate] == "crate" && (passable(field.tiles[beyond]) || field.tiles[beyond] == "crate") && distance(beyond, target) < distance(start, target) {
			return true
		}
	}
	return false
}

func (field *hazards) clearBlastLine(start, target Cell, power int) bool {
	if start.X != target.X && start.Y != target.Y || distance(start, target) > power {
		return false
	}
	dx, dy := 0, 0
	if target.X > start.X {
		dx = 1
	} else if target.X < start.X {
		dx = -1
	}
	if target.Y > start.Y {
		dy = 1
	} else if target.Y < start.Y {
		dy = -1
	}
	for cell := (Cell{start.X + dx, start.Y + dy}); cell != target; cell = (Cell{cell.X + dx, cell.Y + dy}) {
		if !passable(field.tiles[cell]) {
			return false
		}
	}
	return true
}

func (field *hazards) crateStep(start, target Cell, player Player, memory *Memory) (step, bool) {
	routes := field.reachable(start, player, memory.LastDirection, memory.RandomState, memory.BlockedGoal, field.nowUS > 0 && field.nowUS < memory.BlockedUntilUS)
	best := math.MaxInt
	var chosen step
	for _, route := range routes[1:] {
		if field.usefulCrate(route.cell, target) && field.canOpenCrateSafely(route.cell, player) && route.depth < best {
			best, chosen = route.depth, route.firstDirection()
		}
	}
	return chosen, chosen.name != ""
}

func (field *hazards) canOpenCrateSafely(at Cell, player Player) bool {
	if !field.safe(at) {
		return false
	}
	withBomb := field.clone()
	withBomb.addBomb(at, player.OrdinaryPowerCells)
	fromCentre := player
	fromCentre.X, fromCentre.Y = float64(at.X), float64(at.Y)
	_, ok := withBomb.escapeForPlacement(at, len(field.tiles), fromCentre, "", &Memory{}, field)
	return ok
}

func observeProgress(o Observation, player Player, current Cell, memory Memory) Memory {
	if o.AtUS <= 0 {
		return memory
	}
	moved := math.Abs(player.X-memory.LastX)+math.Abs(player.Y-memory.LastY) > .08
	if memory.LastProgressUS == 0 || moved {
		memory.LastProgressUS = o.AtUS
		memory.LastX, memory.LastY = player.X, player.Y
	}
	if memory.LastDirection != "" && o.AtUS-memory.LastProgressUS >= progressLimitUS {
		memory.BlockedGoal = memory.TargetCell
		memory.BlockedUntilUS = o.AtUS + 2_000_000
		memory.TargetValid = false
		memory.LastProgressUS = o.AtUS
	}
	if memory.VisitedCount == 0 || memory.Visited[(memory.VisitedIndex+7)%len(memory.Visited)] != current {
		memory.Visited[memory.VisitedIndex] = current
		memory.VisitedIndex = (memory.VisitedIndex + 1) % len(memory.Visited)
		memory.VisitedCount = min(memory.VisitedCount+1, len(memory.Visited))
		for period := 2; period <= 4; period++ {
			if memory.VisitedCount < period*2+1 {
				continue
			}
			repeated := true
			for offset := 0; offset <= period; offset++ {
				left := (memory.VisitedIndex + len(memory.Visited) - 1 - offset) % len(memory.Visited)
				right := (memory.VisitedIndex + len(memory.Visited) - 1 - offset - period) % len(memory.Visited)
				if memory.Visited[left] != memory.Visited[right] {
					repeated = false
					break
				}
			}
			if repeated {
				memory.BlockedGoal = memory.TargetCell
				memory.BlockedUntilUS = o.AtUS + 2_000_000
				memory.TargetValid = false
				break
			}
		}
	}
	return memory
}

func availableItem(o Observation, code string) int {
	for _, item := range o.Items {
		if item.Code == code {
			return item.Uses
		}
	}
	return 0
}

func itemReady(o Observation, memory *Memory, code string) bool {
	uses := availableItem(o, code)
	if uses <= 0 {
		return false
	}
	if memory.LastItem != code || uses < memory.LastItemUses {
		return true
	}
	if o.AtUS > 0 && memory.ItemIssuedAtUS > 0 {
		return o.AtUS-memory.ItemIssuedAtUS > 2_500_000
	}
	return memory.ItemPendingTicks == 0
}

func markItem(o Observation, memory *Memory, code string) {
	memory.LastItem = code
	memory.LastItemUses = availableItem(o, code)
	memory.ItemIssuedAtUS = max(1, o.AtUS)
	memory.ItemPendingTicks = 8
}

func chooseSupportItem(o Observation, player Player, current Cell, field *hazards, memory *Memory) (string, bool) {
	if memory.ItemPendingTicks > 0 {
		memory.ItemPendingTicks--
	}
	if player.MaxHealth > player.Health && player.MaxHealth > 0 {
		missing := player.MaxHealth - player.Health
		for _, code := range []string{"small-medkit", "medium-medkit"} {
			if code == "small-medkit" && missing > 5 && availableItem(o, "medium-medkit") > 0 {
				continue
			}
			if code == "medium-medkit" && missing < 6 {
				continue
			}
			if itemReady(o, memory, code) {
				markItem(o, memory, code)
				if memory.Plan.Phase != "" {
					memory.TacticReason = "plan_heal_then_recheck"
				}
				return code, true
			}
		}
	}
	nearest := math.MaxInt
	for _, opponent := range o.Players {
		if opponent.Alive && opponent.Name != o.Self {
			nearest = min(nearest, distance(current, Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}))
		}
	}
	plannedRoute := false
	if memory.Plan.Phase != "" {
		goal := memory.Plan.Position
		if memory.Plan.Phase == "approach" {
			goal = memory.Plan.Attack
		}
		if direction, ok := routeTo(goal, field, current, player, *memory); ok && !field.imminentDanger(player, direction) {
			plannedRoute = true
		}
	}
	if (nearest <= 3 || plannedRoute) && field.safe(current) {
		if !player.Camouflage && itemReady(o, memory, "chameleon") {
			markItem(o, memory, "chameleon")
			if plannedRoute {
				memory.TacticReason = "plan_route_chameleon"
			}
			return "chameleon", true
		}
		covered := false
		for _, cloud := range o.Smoke {
			// Avoid overlapping a nearby active visual cloud, including its
			// diagonal neighbours. This is no collision/immunity assumption.
			if max(abs(current.X-cloud.X), abs(current.Y-cloud.Y)) <= 1 && cloud.ExpiresAtUS > o.AtUS {
				covered = true
				break
			}
		}
		if !covered && itemReady(o, memory, "smoke") && (memory.LastItem != "smoke" || o.AtUS-memory.ItemIssuedAtUS > 10_000_000) {
			markItem(o, memory, "smoke")
			if plannedRoute {
				memory.TacticReason = "plan_route_smoke"
			}
			return "smoke", true
		}
	}
	return "", false
}

func chooseWeaponItem(o Observation, player Player, current, target Cell, field *hazards, memory Memory, crateUseful bool) (Intent, Memory, bool) {
	return chooseWeaponItemConfigured(o, player, current, target, field, memory, crateUseful, "")
}

func chooseWeaponItemConfigured(o Observation, player Player, current, target Cell, field *hazards, memory Memory, crateUseful bool, excluded string) (Intent, Memory, bool) {
	if memory.Bombed || field.danger[current] != 0 || field.tiles[current] != "floor" || !placementCentered(player, current) {
		return Intent{}, memory, false
	}
	dynamiteRange := ownDynamiteRange(player)
	if excluded != "dynamite" && (field.clearBlastLine(current, target, dynamiteRange) || crateUseful) && itemReady(o, &memory, "dynamite") {
		withDynamite := field.clone()
		withDynamite.addBomb(current, dynamiteRange)
		if escape, ok := withDynamite.escapeForPlacement(current, len(field.tiles), player, memory.LastDirection, &memory, field); ok && !field.imminentDanger(player, escape) {
			intent, next := move(current, escape, withDynamite, memory, false)
			intent.Item = "dynamite"
			next.Bombed = true
			next.LastBombCell = current
			next.PendingTicks = pendingBombDecisions
			next.PendingPowerCells = dynamiteRange
			next.PendingDynamite = true
			next.BombIssuedAtUS = max(1, o.AtUS)
			markItem(o, &next, "dynamite")
			return intent, next, true
		}
	}
	if excluded != "mine" && distance(current, target) <= 3 && !field.mines[current] && itemReady(o, &memory, "mine") {
		withMine := field.clone()
		withMine.mines[current] = true
		if escape, ok := withMine.escapeForPlacement(current, len(field.tiles), player, memory.LastDirection, &memory, field); ok && !field.imminentDanger(player, escape) {
			intent, next := move(current, escape, withMine, memory, false)
			intent.Item = "mine"
			next.MineCell = current
			next.MineIssuedAtUS = max(1, o.AtUS)
			next.MinePendingTicks = pendingBombDecisions
			markItem(o, &next, "mine")
			return intent, next, true
		}
	}
	return Intent{}, memory, false
}

// Urgent bypasses the offensive decision interval when a newly received
// observation threatens the current body or committed next step. It is cheap
// enough to run for each snapshot and uses exactly the same public hazards as
// Decide; no fuse estimate is inferred from the first sighting of a bomb.
func Urgent(o Observation, memory Memory) bool {
	self, found := selfPlayer(o)
	if !found || !self.Alive {
		return false
	}
	field := newField(o)
	field.addPublicHazards(o)
	pendingBomb := memory.Bombed && (o.AtUS > 0 && memory.BombIssuedAtUS > 0 && o.AtUS-memory.BombIssuedAtUS <= 2_500_000 || o.AtUS == 0 && memory.PendingTicks > 0)
	if pendingBomb && !field.bombs[memory.LastBombCell] {
		power := memory.PendingPowerCells
		if memory.PendingDynamite {
			power = ownDynamiteRange(self)
		} else if power <= 0 {
			power = self.OrdinaryPowerCells
		}
		field.addBomb(memory.LastBombCell, power)
	}
	if memory.Aligning {
		return true
	}
	current := Cell{resolveCell(self.X), resolveCell(self.Y)}
	_, spiralUrgent := field.spiralEscape(current, self, &memory)
	if field.physicalDanger(self) > 0 || spiralUrgent {
		return true
	}
	return memory.LastDirection != "" && (field.imminentDanger(self, stepByName(memory.LastDirection)) ||
		!field.safeThrough(memory.TargetCell, o.AtUS+field.cellTravelUS(self)))
}
