package botbehavior

import (
	"math"
	"sort"
)

// A maneuver changes attack or positional control. Several walking cells to
// one placement remain one maneuver. Safety routes are never budget limited.
type tacticConfig struct {
	depth, budget      int
	excludedWeapon     string
	noSpiral, noBonus  bool
	queryAudit         *[]RouteQueryRecord
	noRouteReuse       bool
	legacyRouteStorage bool
}

func configFor(profile Profile) tacticConfig {
	switch profile {
	case StandardV1:
		return tacticConfig{depth: 2, budget: 12}
	case AdvancedV1:
		return tacticConfig{depth: 3, budget: 24}
	default:
		return tacticConfig{depth: 1, budget: 4}
	}
}

type TacticalPlan struct {
	ExpectedCharge   bool
	ChargeSource     Cell
	Purpose          string // attack or spiral_position
	Weapon           string // empty/ordinary, dynamite, or mine
	UsesBefore       int
	Phase            string
	Attack           Cell
	Position         Cell
	Positions        [5]Cell
	Followup         Cell // preferred branch for diagnostics; execution uses Followups
	Followups        [5]Cell
	Profile          Profile
	Opponent         string
	Responses        [5]Cell
	ResponseCount    int
	SelectedResponse int
	StartedAtUS      int64
	BombConfirmed    bool
	ThreatSignature  uint64
	Power            int
	Score            int
}

type tacticChoice struct {
	direction step
	place     bool
	target    Cell
	score     int
	etaUS     int64
	plan      TacticalPlan
}

type attackSite struct {
	route  routeNode
	base   int
	weapon string
	field  *hazards
	self   Player
}

// Each placement, positional continuation, follow-up, and opponent response
// spends a node. Held direction is a one-step hypothesis, not future input.
func chooseTactic(o Observation, current Cell, self Player, field *hazards, memory *Memory, profile Profile) (tacticChoice, bool) {
	return chooseTacticConfigured(o, current, self, field, memory, profile, configFor(profile))
}

func chooseTacticConfigured(o Observation, current Cell, self Player, field *hazards, memory *Memory, profile Profile, cfg tacticConfig) (tacticChoice, bool) {
	opponent, found := closestVisibleOpponent(o, current)
	if !found {
		memory.TacticReason = "no_visible_opponent"
		return tacticChoice{}, false
	}
	at := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
	projected, projectedOK := visibleContinuation(opponent, field)
	routes := field.reachableQuery(current, self, memory.LastDirection, memory.RandomState, Cell{}, false, 0, 1_500_000)
	opponentArrival := make(map[Cell]int64)
	for _, route := range field.reachable(at, opponent, "", 0, Cell{}, false) {
		opponentArrival[route.cell] = route.elapsedUS
	}
	sites := make([]attackSite, 0, len(routes))
	weapons := []string{"ordinary", "dynamite", "mine"}
	for _, weapon := range weapons {
		if weapon == cfg.excludedWeapon || memory.Bombed || !planWeaponReady(o, self, memory, weapon) {
			continue
		}
		for index, route := range routes {
			if route.elapsedUS > 1_500_000 || route.cell == at || !field.safe(route.cell) || routeCrosses(routes, index, at) {
				continue
			}
			future, futureSelf := field.afterApproachPower(routes, index, self)
			power := planWeaponPower(futureSelf, weapon)
			currentHit := future.clearBlastLine(route.cell, at, power)
			projectedHit := projectedOK && future.clearBlastLine(route.cell, projected, power)
			if weapon == "mine" {
				currentHit = false
				projectedHit = usefulMineSite(route.cell, at, projected, projectedOK, future)
			}
			if !currentHit && !projectedHit {
				continue
			}
			base := 0
			if currentHit {
				base += 10
			}
			if projectedHit {
				base += 4
			}
			base -= int(route.elapsedUS / 250_000)
			sites = append(sites, attackSite{route: route, base: base, weapon: weapon, field: future, self: futureSelf})
		}
	}
	sort.SliceStable(sites, func(i, j int) bool {
		if (sites[i].route.depth == 0) != (sites[j].route.depth == 0) {
			return sites[i].route.depth == 0
		}
		return sites[i].base > sites[j].base
	})
	used := 0
	raced := 0
	best := tacticChoice{score: math.MinInt}
	for _, site := range sites {
		if used+1 > cfg.budget {
			memory.TacticLimited = true
			break
		}
		used++ // placement state
		if site.route.depth > 0 && projectedOK &&
			distance(projected, site.route.cell) < distance(at, site.route.cell) {
			if otherETA, canReach := opponentArrival[site.route.cell]; canReach &&
				otherETA <= site.route.elapsedUS+500_000 {
				raced++
				continue // cannot claim an intercept if the rival can occupy it first
			}
		}
		if !site.field.canPlacePlanWeapon(site.route.cell, current, site.self, site.weapon) {
			continue
		}
		responses := opponentResponses(at, projected, projectedOK, site.route.cell, site.field, profile)
		needed := len(responses)
		if cfg.depth > 1 {
			needed += len(responses)
		} // reply and conditional next position
		if cfg.depth > 2 {
			needed += len(responses) // conditional follow-up at each branch
		}
		if used+needed > cfg.budget {
			memory.TacticLimited = true
			continue
		}
		used += len(responses)
		power := planWeaponPower(site.self, site.weapon)
		pressure := pressureScore(site.route.cell, opponent, responses, site.field, power)
		if site.weapon == "mine" {
			pressure = minePressure(site.route.cell, at, projected, projectedOK, site.field)
		}
		if pressure <= 0 {
			continue
		}
		plan := TacticalPlan{Phase: "approach", Attack: site.route.cell,
			Opponent: opponent.Name, StartedAtUS: o.AtUS, ResponseCount: len(responses),
			SelectedResponse: -1, Power: power, Profile: profile, Weapon: site.weapon}
		copy(plan.Responses[:], responses)
		totalValue := 0
		viable := 0
		if cfg.depth == 1 {
			score := site.base + pressure
			if score > best.score {
				plan.Score = score
				best = tacticChoice{direction: site.route.firstDirection(), place: site.route.depth == 0, target: site.route.cell, score: score, etaUS: site.route.elapsedUS + 200_000, plan: plan}
			}
			continue
		}
		for index, response := range responses {
			position, value, ok := nextPosition(site.route.cell, at, response, site.field, site.self)
			used++ // conditional positional maneuver after this response
			if !ok || value <= 0 {
				continue
			}
			plan.Positions[index] = position
			totalValue += value
			viable++
			if plan.Position == (Cell{}) {
				plan.Position = position
			}
			if cfg.depth > 2 {
				// Each continuation starts from this observed response. Its
				// next possible exits are distinct search nodes; alternatives
				// to the first response cannot contribute to this branch.
				replyNodes := 1 + visibleExitCount(response, site.field)
				if used+replyNodes <= cfg.budget {
					used += replyNodes
					followup, gain := nextAttack(position, []Cell{response}, site.field, site.self)
					plan.Followups[index] = followup
					if plan.Followup == (Cell{}) && gain > 0 {
						plan.Followup = followup
					}
					totalValue += gain
				} else {
					memory.TacticLimited = true
				}
			}
		}
		if viable == 0 {
			continue
		}
		score := site.base + pressure + totalValue*3/len(responses)
		if score > best.score {
			plan.Score = score
			best = tacticChoice{direction: site.route.firstDirection(), place: site.route.depth == 0,
				target: site.route.cell, score: score, etaUS: site.route.elapsedUS + 200_000, plan: plan}
		}
	}
	if !cfg.noSpiral {
		if spiral, ok := chooseSpiralPosition(o, current, self, opponent, field, profile, memory, &used, cfg.budget); ok && spiral.score > best.score {
			best = spiral
		}
	}
	memory.TacticCandidates = used
	if best.score == math.MinInt {
		memory.TacticReason = "no_linked_safe_attack"
		if raced > 0 {
			memory.TacticReason = "attack_site_race"
		}
		return tacticChoice{}, false
	}
	memory.TacticTarget = best.target
	if best.place {
		memory.TacticReason = "linked_attack_now"
	} else {
		memory.TacticReason = "approach_linked_attack"
	}
	return best, true
}

func routeCrosses(routes []routeNode, index int, blocked Cell) bool {
	for index >= 0 {
		if routes[index].cell == blocked {
			return true
		}
		index = routes[index].parent
	}
	return false
}

func closestVisibleOpponent(o Observation, from Cell) (Player, bool) {
	best := math.MaxInt
	var selected Player
	for _, p := range o.Players {
		if !p.Alive || p.Name == o.Self {
			continue
		}
		if d := distance(from, Cell{resolveCell(p.X), resolveCell(p.Y)}); d < best {
			best, selected = d, p
		}
	}
	return selected, best != math.MaxInt
}

func opponentResponses(at, projected Cell, known bool, site Cell, field *hazards, profile Profile) []Cell {
	if profile == StandardV1 {
		if known && projected != site {
			return []Cell{projected}
		}
		return []Cell{at}
	}
	out := []Cell{at}
	for _, direction := range directions {
		cell := advance(at, direction)
		if cell != site && field.walkable(cell) {
			out = append(out, cell)
		}
	}
	return out
}

func visibleContinuation(opponent Player, field *hazards) (Cell, bool) {
	at := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
	for _, held := range opponent.Held {
		if direction := stepByName(held); direction.name != "" {
			if next := advance(at, direction); field.walkable(next) {
				return next, true
			}
		}
	}
	return Cell{}, false
}

// A visible corridor may be denied; an open field with three or four fuse-
// reachable exits is weak pressure. The opponent can choose any input.
func pressureScore(site Cell, opponent Player, responses []Cell, field *hazards, power int) int {
	at := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
	intercept := false
	for _, response := range responses {
		if field.clearBlastLine(site, response, max(1, power)) &&
			interceptBlocksVisibleExits(response, at, site, field) {
			intercept = true
		}
	}
	if !field.clearBlastLine(site, at, max(1, power)) && !intercept {
		return 0
	}
	safeExits := 0
	for _, direction := range directions {
		if cell := advance(at, direction); field.walkable(cell) &&
			opponentCanReachRefuge(cell, site, opponent, field, max(1, power)) {
			safeExits++
		}
	}
	if safeExits >= 3 {
		return 0
	}
	return 12 - safeExits*4
}

func opponentCanReachRefuge(first, bombSite Cell, opponent Player, field *hazards, power int) bool {
	if first == bombSite {
		return false
	}
	type node struct {
		cell    Cell
		elapsed int64
	}
	travel := field.cellTravelUS(opponent)
	queue := []node{{first, travel}}
	seen := map[Cell]bool{first: true}
	for head := 0; head < len(queue); head++ {
		at := queue[head]
		if !field.clearBlastLine(bombSite, at.cell, power) &&
			field.safeThrough(at.cell, field.nowUS+publicBombFuseUS+spiralClearanceUS) {
			return true
		}
		for _, direction := range directions {
			next := advance(at.cell, direction)
			if seen[next] || next == bombSite || !field.walkable(next) ||
				at.elapsed+travel >= publicBombFuseUS-250_000 {
				continue
			}
			seen[next] = true
			queue = append(queue, node{next, at.elapsed + travel})
		}
	}
	return false
}

func nextPosition(site, opponent, response Cell, field *hazards, self Player) (Cell, int, bool) {
	routes := field.reachable(site, self, "", 0, Cell{}, false)
	bestValue := math.MinInt
	var best Cell
	for _, route := range routes[1:] {
		if route.depth > 3 || route.cell == opponent ||
			!field.safeThrough(route.cell, field.nowUS+publicBombFuseUS+route.elapsedUS+spiralClearanceUS) {
			continue
		}
		value := positionValue(site, route.cell, response, field, self.OrdinaryPowerCells)
		if value <= 0 {
			continue
		}
		value -= route.depth - 1
		if value > bestValue {
			best, bestValue = route.cell, value
		}
	}
	return best, bestValue, bestValue > 0
}

func positionValue(site, position, response Cell, field *hazards, power int) int {
	distanceGain := distance(site, response) - distance(position, response)
	if distanceGain < 0 {
		return -1
	}
	// The second maneuver must improve control of a visible possible exit.
	// Mere Manhattan approach is not a linked offensive plan.
	control := blastControl(position, response, field, power) -
		blastControl(site, response, field, power)
	if control <= 0 {
		return -1
	}
	return control*4 + distanceGain
}

func blastControl(site, response Cell, field *hazards, power int) int {
	covered := 0
	if field.clearBlastLine(site, response, max(1, power)) {
		covered += 2
	}
	for _, direction := range directions {
		exit := advance(response, direction)
		if field.walkable(exit) && field.clearBlastLine(site, exit, max(1, power)) {
			covered++
		}
	}
	return covered
}

func nextAttack(position Cell, responses []Cell, field *hazards, self Player) (Cell, int) {
	if len(responses) == 0 {
		return Cell{}, 0
	}
	minimumGain := math.MaxInt
	for _, response := range responses {
		if !field.clearBlastLine(position, response, max(1, self.OrdinaryPowerCells)) {
			return Cell{}, 0
		}
		exits, covered := 0, 0
		for _, direction := range directions {
			next := advance(response, direction)
			if !field.walkable(next) {
				continue
			}
			exits++
			if field.clearBlastLine(position, next, max(1, self.OrdinaryPowerCells)) {
				covered++
			}
		}
		if covered < 2 || covered < exits-1 {
			return Cell{}, 0
		}
		minimumGain = min(minimumGain, covered*2)
	}
	current := Cell{resolveCell(self.X), resolveCell(self.Y)}
	if !field.canBombFrom(position, current, self) {
		return Cell{}, 0
	}
	return position, minimumGain
}

func visibleExitCount(response Cell, field *hazards) int {
	count := 0
	for _, direction := range directions {
		if field.walkable(advance(response, direction)) {
			count++
		}
	}
	return count
}

func interceptBlocksVisibleExits(projected, previous, site Cell, field *hazards) bool {
	for _, direction := range directions {
		next := advance(projected, direction)
		if next != previous && next != site && field.walkable(next) {
			return false
		}
	}
	return true
}

func (field *hazards) canBombFrom(site, current Cell, self Player) bool {
	return field.canPlanWeaponFrom(site, current, self, "ordinary")
}

func (field *hazards) hasConnectedRefuge(site Cell, player Player, before *hazards) bool {
	type node struct {
		cell    Cell
		elapsed int64
		mask    uint64
	}
	type key struct {
		cell Cell
		mask uint64
	}
	forecast, previous := forecastPower(field, player), forecastPower(before, player)
	queue := []node{{cell: site}}
	seen := map[key]bool{{site, 0}: true}
	for head := 0; head < len(queue); head++ {
		at := queue[head]
		for _, direction := range directions {
			next := advance(at.cell, direction)
			mask, represented := forecast.pickup(at.mask, next)
			future, prior := forecast.model(mask), previous.model(mask)
			travel := field.cellTravelUS(player)
			if head == 0 {
				travel = field.firstStepTravelUS(player, next)
			}
			arrival := at.elapsed + travel
			state := key{next, mask}
			if !represented || seen[state] || arrival > publicBombFuseUS-250_000 || !future.walkable(next) ||
				prior.danger[next] > 0 || !future.safeThrough(next, field.nowUS+arrival) ||
				mask != at.mask && prior.physicalDanger(pickupEntry(player, at.cell, direction)) > 0 {
				continue
			}
			seen[state] = true
			queue = append(queue, node{next, arrival, mask})
			if !future.safe(next) || !future.safeThrough(next, field.nowUS+publicBombFuseUS+publicBombFireUS) {
				continue
			}
			for _, exit := range directions {
				adjacent := advance(next, exit)
				adjMask, valid := forecast.pickup(mask, adjacent)
				area := forecast.model(adjMask)
				if valid && area.safe(adjacent) && area.safeThrough(adjacent, field.nowUS+publicBombFuseUS+publicBombFireUS) &&
					area.physicalDanger(pickupEntry(player, next, exit)) == 0 {
					return true
				}
			}
		}
	}
	return false
}

func externalThreatSignature(o Observation, plan TacticalPlan, field *hazards) uint64 {
	sum := uint64(0x74a9b8e6)
	for _, bomb := range o.Bombs {
		if bomb.Owner == o.SelfProfileID && (Cell{bomb.X, bomb.Y}) == plan.Attack && bombMatchesPlan(bomb, plan) {
			continue
		}
		cell := Cell{bomb.X, bomb.Y}
		if relevantPlanBlast(cell, plan, field) {
			sum ^= hazardCellHash(cell, 1)
		}
	}
	for _, mine := range o.Mines {
		if plan.Weapon == "mine" && mine == plan.Attack {
			continue
		}
		if nearPlan(mine, plan, 2) {
			sum ^= hazardCellHash(mine, 2)
		}
	}
	for _, tile := range o.Tiles {
		if tile.Kind == "deadly_wall" && nearPlan(Cell{tile.X, tile.Y}, plan, 1) {
			sum ^= hazardCellHash(Cell{tile.X, tile.Y}, 3)
		}
	}
	for _, fire := range o.Fires {
		if plan.BombConfirmed && o.AtUS-plan.StartedAtUS <= publicBombFuseUS+publicBombPulseUS+planFireUS(plan)+250_000 &&
			field.clearBlastLine(plan.Attack, fire, max(1, plan.Power)) {
			continue
		}
		if nearPlan(fire, plan, 1) {
			sum ^= hazardCellHash(fire, 4)
		}
	}
	return sum | 1
}

func nearPlan(cell Cell, plan TacticalPlan, radius int) bool {
	return distance(cell, plan.Attack) <= radius ||
		distance(cell, plan.Position) <= radius ||
		plan.Followup != (Cell{}) && distance(cell, plan.Followup) <= radius
}

func relevantPlanBlast(origin Cell, plan TacticalPlan, field *hazards) bool {
	return nearPlan(origin, plan, 2) ||
		field.clearBlastLine(origin, plan.Attack, math.MaxInt) ||
		field.clearBlastLine(origin, plan.Position, math.MaxInt) ||
		plan.Followup != (Cell{}) && field.clearBlastLine(origin, plan.Followup, math.MaxInt)
}

func publicOwnBombAt(o Observation, site Cell) bool {
	for _, bomb := range o.Bombs {
		if bomb.Owner == o.SelfProfileID && (Cell{bomb.X, bomb.Y}) == site {
			return true
		}
	}
	return false
}

func planOpponent(o Observation, name string) (Player, bool) {
	for _, player := range o.Players {
		if player.Name == name && player.Alive {
			return player, true
		}
	}
	return Player{}, false
}

func routeTo(site Cell, field *hazards, current Cell, self Player, memory Memory) (step, bool) {
	for _, route := range field.reachable(current, self, memory.LastDirection, memory.RandomState, Cell{}, false) {
		if route.cell == site && route.depth > 0 {
			return route.firstDirection(), true
		}
	}
	return step{}, false
}

// resumeTactic never overrides the common danger, spiral, or bonus branches.
// Its one-step output is checked against this observation, not a saved route.
func resumeTactic(o Observation, current Cell, self Player, field *hazards, memory Memory) (Intent, Memory, bool) {
	plan := &memory.Plan
	if plan.Phase == "" {
		return Intent{}, memory, false
	}
	if plan.Purpose == "spiral_position" && plan.ExpectedCharge && self.Charges <= 0 && o.AtUS-plan.StartedAtUS > 6_000_000 {
		memory.SpiralChargeBlocked = true
		memory.SpiralChargeSource = plan.ChargeSource
	}
	if o.AtUS < plan.StartedAtUS || o.AtUS-plan.StartedAtUS > 6_000_000 ||
		externalThreatSignature(o, *plan, field) != plan.ThreatSignature {
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "abort_threat_or_time"
		return Intent{}, memory, false
	}
	opponent, found := planOpponent(o, plan.Opponent)
	if !found {
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "abort_opponent_gone"
		return Intent{}, memory, false
	}
	if plan.Phase == "approach" {
		at := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
		projected, known := visibleContinuation(opponent, field)
		profile := plan.Profile
		if !SupportedProfile(profile) {
			profile = StandardV1
		}
		responses := opponentResponses(at, projected, known, plan.Attack, field, profile)
		pressure := pressureScore(plan.Attack, opponent, responses, field, planWeaponPower(self, plan.Weapon))
		if plan.Weapon == "mine" {
			pressure = minePressure(plan.Attack, at, projected, known, field)
		}
		if !planWeaponReady(o, self, &memory, plan.Weapon) || !field.canPlanWeaponFrom(plan.Attack, current, self, plan.Weapon) || pressure <= 0 {
			memory.Plan = TacticalPlan{}
			memory.PlanEvent = "abort_attack_no_longer_useful"
			return Intent{}, memory, false
		}
		if current == plan.Attack {
			intent, next, ok := placePlanBomb(o, current, self, field, memory)
			return intent, next, ok
		}
		if direction, ok := routeTo(plan.Attack, field, current, self, memory); ok && !field.imminentDanger(self, direction) {
			memory.TacticReason = "plan_approach"
			intent, next := move(current, direction, field, memory, false)
			return intent, next, true
		}
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "abort_attack_route"
		return Intent{}, memory, false
	}
	if plan.Phase == "await_blast" {
		if publicPlanWeaponConfirmed(o, *plan) {
			plan.BombConfirmed = true
			plan.Power = planWeaponPower(self, plan.Weapon)
		}
		if !plan.BombConfirmed {
			if o.AtUS-plan.StartedAtUS > 600_000 {
				memory.Plan = TacticalPlan{} // rejected or unobserved placement
				memory.PlanEvent = "abort_unconfirmed_bomb"
				return Intent{}, memory, false
			}
			memory.TacticReason = "await_bomb_confirmation"
			return Intent{}, memory, false
		}
		if plan.Weapon != "mine" && field.bombs[plan.Attack] {
			memory.TacticReason = "await_blast"
			return Intent{}, memory, false
		}
		plan.Phase = "position"
		memory.PlanEvent = "blast_to_position"
	}
	if plan.Phase == "position" && plan.Purpose == "spiral_position" {
		return resumeSpiralPosition(o, current, self, opponent, field, memory)
	}
	if plan.Phase == "position" {
		actual := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
		if plan.SelectedResponse < 0 && plan.ResponseCount > 0 {
			selected, bestDistance := -1, math.MaxInt
			for index := 0; index < plan.ResponseCount; index++ {
				if d := distance(actual, plan.Responses[index]); d < bestDistance {
					selected, bestDistance = index, d
				}
			}
			if selected >= 0 {
				if plan.Positions[selected] == (Cell{}) {
					memory.Plan = TacticalPlan{}
					memory.PlanEvent = "branch_short_attack"
					return Intent{}, memory, false
				}
				plan.SelectedResponse = selected
				plan.Position = plan.Positions[selected]
				plan.Followup = plan.Followups[selected]
				plan.ThreatSignature = externalThreatSignature(o, *plan, field)
			}
		}
		if field.fires[plan.Position] && plan.BombConfirmed &&
			field.clearBlastLine(plan.Attack, plan.Position, max(1, plan.Power)) &&
			o.AtUS-plan.StartedAtUS <= publicBombFuseUS+publicBombPulseUS+planFireUS(*plan)+250_000 {
			memory.TacticReason = "await_own_fire"
			return Intent{}, memory, false
		}
		if !field.safe(plan.Position) || !field.safeThrough(plan.Position, o.AtUS+field.cellTravelUS(self)) ||
			current != plan.Position && distance(plan.Position, actual) >= distance(current, actual) &&
				!field.clearBlastLine(plan.Position, actual, max(1, self.OrdinaryPowerCells)) {
			memory.Plan = TacticalPlan{}
			memory.PlanEvent = "abort_position_unhelpful"
			return Intent{}, memory, false
		}
		if current != plan.Position {
			if direction, ok := routeTo(plan.Position, field, current, self, memory); ok && !field.imminentDanger(self, direction) {
				memory.TacticReason = "plan_next_position"
				memory.PlanEvent = "next_position_issued"
				intent, next := move(current, direction, field, memory, false)
				return intent, next, true
			}
			if expectedOwnFire(o, *plan, field) {
				memory.TacticReason = "await_own_fire_route"
				return Intent{}, memory, false
			}
			memory.Plan = TacticalPlan{}
			memory.PlanEvent = "abort_position_route"
			return Intent{}, memory, false
		}
		if plan.Followup != (Cell{}) && self.Charges > 0 && current == plan.Followup &&
			field.clearBlastLine(current, Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}, max(1, self.OrdinaryPowerCells)) {
			memory.Plan.Weapon = "ordinary"
			intent, next, ok := placePlanBomb(o, current, self, field, memory)
			if ok {
				next.Plan = TacticalPlan{}
				next.TacticReason = "plan_followup_attack"
				next.PlanEvent = "followup_issued"
				return intent, next, true
			}
		}
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "position_completed"
	}
	return Intent{}, memory, false
}

func expectedOwnFire(o Observation, plan TacticalPlan, field *hazards) bool {
	if !plan.BombConfirmed ||
		o.AtUS-plan.StartedAtUS > publicBombFuseUS+publicBombPulseUS+planFireUS(plan)+250_000 {
		return false
	}
	for _, fire := range o.Fires {
		if field.clearBlastLine(plan.Attack, fire, max(1, plan.Power)) {
			return true
		}
	}
	return false
}

func placePlanBomb(o Observation, current Cell, self Player, field *hazards, memory Memory) (Intent, Memory, bool) {
	weapon := memory.Plan.Weapon
	if !placementCentered(self, current) || !planWeaponReady(o, self, &memory, weapon) || !field.canPlanWeaponFrom(current, current, self, weapon) {
		return Intent{}, memory, false
	}
	withWeapon := field.withPlanWeapon(current, self, weapon)
	choice := memory
	escape, ok := withWeapon.escapeForPlacement(current, len(field.tiles), self, memory.LastDirection, &choice, field)
	if !ok || field.imminentDanger(self, escape) {
		return Intent{}, memory, false
	}
	intent, next := move(current, escape, withWeapon, choice, weapon == "" || weapon == "ordinary")
	next.Plan.Power = planWeaponPower(self, weapon)
	if weapon == "mine" {
		next.MineCell, next.MinePendingTicks = current, pendingBombDecisions
		next.MineIssuedAtUS = max(1, o.AtUS)
	} else {
		next.Bombed = true
		next.LastBombCell = current
		next.PendingTicks = pendingBombDecisions
		next.PendingPowerCells = next.Plan.Power
		next.PendingDynamite = weapon == "dynamite"
		next.BombIssuedAtUS = max(1, o.AtUS)
	}
	if weapon == "mine" || weapon == "dynamite" {
		intent.Item = weapon
		next.Plan.UsesBefore = availableItem(o, weapon)
		markItem(o, &next, weapon)
	}
	next.Plan.Phase = "await_blast"
	next.Plan.StartedAtUS = o.AtUS
	next.TacticReason = "plan_attack"
	next.PlanEvent = "attack_issued"
	return intent, next, true
}

func planWeaponPower(self Player, weapon string) int {
	if weapon == "dynamite" {
		return ownDynamiteRange(self)
	}
	return max(1, self.OrdinaryPowerCells)
}

func planFireUS(plan TacticalPlan) int64 {
	if plan.Weapon == "dynamite" {
		return 1_500_000
	}
	if plan.Weapon == "mine" {
		return 0
	}
	return publicBombFireUS
}

func planWeaponReady(o Observation, self Player, memory *Memory, weapon string) bool {
	if weapon == "dynamite" || weapon == "mine" {
		return itemReady(o, memory, weapon)
	}
	return self.Charges > 0 && !memory.Bombed
}

func (field *hazards) withPlanWeapon(site Cell, self Player, weapon string) *hazards {
	with := field.clone()
	if weapon == "mine" {
		with.mines[site] = true
		with.danger[site] += 100
	} else {
		with.addBomb(site, planWeaponPower(self, weapon))
	}
	return with
}

func (field *hazards) canPlanWeaponFrom(site, current Cell, self Player, weapon string) bool {
	if site == current || field.powerCount == 0 {
		return field.canPlacePlanWeapon(site, current, self, weapon)
	}
	routes := field.reachable(current, self, "", 0, Cell{}, false)
	for index, route := range routes {
		if route.cell != site {
			continue
		}
		future, placement := field.afterApproachPower(routes, index, self)
		if future.canPlacePlanWeapon(site, current, placement, weapon) {
			return true
		}
	}
	return false
}

func (field *hazards) canPlacePlanWeapon(site, current Cell, self Player, weapon string) bool {
	if !field.safe(site) || field.tiles[site] != "floor" {
		return false
	}
	placement := self
	if site != current {
		placement.X, placement.Y = float64(site.X), float64(site.Y)
	}
	with := field.withPlanWeapon(site, self, weapon)
	_, ok := with.escapeForPlacement(site, len(field.tiles), placement, "", &Memory{}, field)
	return ok && (len(field.bombs) == 0 || with.hasConnectedRefuge(site, placement, field))
}

func bombMatchesPlan(bomb Bomb, plan TacticalPlan) bool {
	return plan.Weapon == "dynamite" && bomb.Kind == "dynamite" ||
		(plan.Weapon == "" || plan.Weapon == "ordinary") && bomb.Kind != "dynamite"
}

func publicPlanWeaponConfirmed(o Observation, plan TacticalPlan) bool {
	if plan.Weapon == "mine" {
		if availableItem(o, "mine") >= plan.UsesBefore {
			return false
		}
		for _, mine := range o.Mines {
			if mine == plan.Attack {
				return true
			}
		}
		return false
	}
	for _, bomb := range o.Bombs {
		if bomb.Owner == o.SelfProfileID && (Cell{bomb.X, bomb.Y}) == plan.Attack && bombMatchesPlan(bomb, plan) &&
			(plan.Weapon != "dynamite" || availableItem(o, "dynamite") < plan.UsesBefore) {
			return true
		}
	}
	return false
}

// A mine denies one cell after arming; it is never scored as an instant blast.
// Only a visible constrained continuation is useful, not an invented enemy input.
func usefulMineSite(site, opponent, projected Cell, known bool, field *hazards) bool {
	return known && site == projected && visibleExitCount(projected, field) <= 2 ||
		distance(site, opponent) == 1 && visibleExitCount(site, field) <= 2 && visibleExitCount(opponent, field) <= 2
}

func minePressure(site, opponent, projected Cell, known bool, field *hazards) int {
	if !usefulMineSite(site, opponent, projected, known, field) {
		return 0
	}
	return 8 + (2-min(2, visibleExitCount(site, field)))*4
}

// The optional positional maneuver stays inside the same node budget as
// weapon choices. Public closing times identify useful durable enemy exits;
// they do not reveal which direction the enemy will actually choose.
func chooseSpiralPosition(o Observation, current Cell, self, opponent Player, field *hazards, profile Profile, memory *Memory, used *int, budget int) (tacticChoice, bool) {
	at := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
	closing := field.spiralAt[at]
	if closing == 0 || closing > o.AtUS+12_000_000 {
		return tacticChoice{}, false
	}
	exits := []Cell{}
	for _, direction := range directions {
		exit := advance(at, direction)
		if field.safe(exit) && field.safeThrough(exit, o.AtUS+field.cellTravelUS(opponent)+2_500_000) && field.spiralAt[exit] > closing {
			exits = append(exits, exit)
		}
	}
	if len(exits) == 0 {
		return tacticChoice{}, false
	}
	best := tacticChoice{score: math.MinInt}
	for _, route := range field.reachable(current, self, "", 0, Cell{}, false) {
		if route.depth > 5 || route.cell == at || !field.safeThrough(route.cell, o.AtUS+route.elapsedUS+spiralLookaheadUS) {
			continue
		}
		control, approach := 0, math.MaxInt
		for _, exit := range exits {
			approach = min(approach, distance(route.cell, exit))
			if field.clearBlastLine(route.cell, exit, max(1, self.OrdinaryPowerCells)) {
				control++
			}
		}
		// Standard occupies a useful reachable pass, rather than a closing
		// outer cell or an unrelated geometric centre.
		if approach > 1 || control == 0 || visibleExitCount(route.cell, field) < 2 {
			continue
		}
		source, pending := publicOrdinaryChargeSource(o)
		expected := pending && (!memory.SpiralChargeBlocked || memory.SpiralChargeSource != source)
		if route.depth == 0 && self.Charges <= 0 && !expected {
			continue
		}
		if *used >= budget {
			break
		}
		*used++
		score := 30 - route.depth - approach*3
		if profile == StandardV1 {
			score += int(min(int64(6), max(int64(0), field.spiralAt[route.cell]-o.AtUS-spiralLookaheadUS)/12_000_000))
		}
		if profile == AdvancedV1 {
			score += control * 8
		}
		if score <= best.score {
			continue
		}
		plan := TacticalPlan{Purpose: "spiral_position", Phase: "position", Profile: profile,
			Attack: route.cell, Position: route.cell, Opponent: opponent.Name, StartedAtUS: o.AtUS, SelectedResponse: -1, Score: score, ExpectedCharge: expected, ChargeSource: source}
		if profile == AdvancedV1 && control > 0 && field.canBombFrom(route.cell, current, self) {
			if self.Charges > 0 || expected {
				plan.Followup = route.cell
				plan.ExpectedCharge = expected
				plan.ChargeSource = source
			}
		}
		best = tacticChoice{direction: route.firstDirection(), target: route.cell, score: score, etaUS: route.elapsedUS, plan: plan}
	}
	return best, best.score != math.MinInt
}

func resumeSpiralPosition(o Observation, current Cell, self, opponent Player, field *hazards, memory Memory) (Intent, Memory, bool) {
	plan := memory.Plan
	at := Cell{resolveCell(opponent.X), resolveCell(opponent.Y)}
	if !field.safe(plan.Position) || !field.safeThrough(plan.Position, o.AtUS+spiralLookaheadUS) ||
		field.spiralAt[at] > o.AtUS+12_000_000 {
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "abort_spiral_position"
		return Intent{}, memory, false
	}
	if current != plan.Position {
		if direction, ok := routeTo(plan.Position, field, current, self, memory); ok && !field.imminentDanger(self, direction) {
			memory.TacticReason = "spiral_exit_position"
			memory.PlanEvent = "spiral_position_issued"
			intent, next := move(current, direction, field, memory, false)
			return intent, next, true
		}
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "abort_spiral_route"
		return Intent{}, memory, false
	}
	// A reached position is useful only while it still covers a durable
	// public exit. Safety and a zero-length route alone do not justify waiting.
	closing := field.spiralAt[at]
	useful := false
	for _, direction := range directions {
		exit := advance(at, direction)
		if closing > 0 && field.safe(exit) && field.safeThrough(exit, o.AtUS+field.cellTravelUS(opponent)+2_500_000) &&
			field.spiralAt[exit] > closing && distance(current, exit) <= 1 &&
			field.clearBlastLine(current, exit, max(1, self.OrdinaryPowerCells)) {
			useful = true
		}
	}
	if !useful || visibleExitCount(current, field) < 2 ||
		self.Charges <= 0 && plan.ExpectedCharge && !publicOrdinaryChargeAt(o, plan.ChargeSource) {
		memory.Plan = TacticalPlan{}
		memory.PlanEvent = "abort_spiral_position_no_longer_useful"
		return Intent{}, memory, false
	}
	if plan.Profile == StandardV1 && plan.ExpectedCharge && self.Charges <= 0 {
		memory.TacticReason = "await_spiral_position_charge"
		memory.PlanEvent = "spiral_position_wait_charge"
		intent, next := stop(memory)
		return intent, next, true
	}
	if plan.Profile == AdvancedV1 && plan.Followup == current {
		projected, known := visibleContinuation(opponent, field)
		responses := opponentResponses(at, projected, known, current, field, AdvancedV1)
		if pressureScore(current, opponent, responses, field, self.OrdinaryPowerCells) > 0 && field.canBombFrom(current, current, self) {
			if self.Charges <= 0 && plan.ExpectedCharge {
				memory.TacticReason = "await_spiral_pressure_charge"
				memory.PlanEvent = "spiral_position_wait_charge"
				intent, next := stop(memory)
				return intent, next, true
			}
			memory.Plan.Weapon = "ordinary"
			if intent, next, ok := placePlanBomb(o, current, self, field, memory); ok {
				next.Plan = TacticalPlan{}
				next.PlanEvent = "spiral_pressure_issued"
				next.TacticReason = "spiral_exit_pressure"
				return intent, next, true
			}
		}
	}
	memory.Plan = TacticalPlan{}
	memory.PlanEvent = "spiral_position_completed"
	return Intent{}, memory, false
}

func placementCentered(self Player, cell Cell) bool {
	return math.Abs(self.X-float64(cell.X)) <= centreTolerance && math.Abs(self.Y-float64(cell.Y)) <= centreTolerance
}

func publicOrdinaryChargeSource(o Observation) (Cell, bool) {
	if o.SelfProfileID == "" {
		return Cell{}, false
	}
	for _, bomb := range o.Bombs {
		if bomb.Owner == o.SelfProfileID && (bomb.Kind == "ordinary" || bomb.Kind == "") {
			return Cell{bomb.X, bomb.Y}, true
		}
	}
	return Cell{}, false
}

func publicOrdinaryChargeAt(o Observation, cell Cell) bool {
	if o.SelfProfileID == "" {
		return false
	}
	for _, bomb := range o.Bombs {
		if bomb.Owner == o.SelfProfileID && (bomb.Kind == "ordinary" || bomb.Kind == "") && (Cell{bomb.X, bomb.Y}) == cell {
			return true
		}
	}
	return false
}
