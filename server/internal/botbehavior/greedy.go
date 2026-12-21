// Package botbehavior implements game-observation-only bot decisions.
package botbehavior

import (
	"crypto/sha256"
	"encoding/binary"
	"math"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

type Cell struct{ X, Y int }
type Tile struct {
	X, Y  int
	Kind  string
	Bonus string
}
type Player struct {
	Name               string
	X, Y               float64
	Alive              bool
	Held               []string
	Health             int
	MaxHealth          int
	Speed              int
	Camouflage         bool
	Charges            int
	OrdinaryPowerCells int
	Invulnerable       bool
	Character          string
}
type Bomb struct {
	X, Y  int
	Kind  string
	Owner string
}
type Observation struct {
	Self             string // public nickname used to find the player
	SelfProfileID    string // trusted assignment ID used to recognize owned bombs
	AtUS             int64
	SpiralStartsAtUS int64
	SpiralActive     bool
	Players          []Player
	Tiles            []Tile
	Bombs            []Bomb
	Fires            []Cell
	Mines            []Cell
	Items            []Item
	Smoke            []Smoke
}
type Item struct {
	Code string
	Uses int
}
type Smoke struct {
	X, Y        int
	ExpiresAtUS int64
}
type Memory struct {
	RandomState         uint64
	Aligning            bool
	LastDirection       string
	TargetCell          Cell
	TargetRisk          int
	TargetHazards       uint64
	TargetTicks         int
	TargetValid         bool
	LastBombCell        Cell
	PendingTicks        int
	Bombed              bool
	BombIssuedAtUS      int64
	PendingPowerCells   int
	PendingDynamite     bool
	MineCell            Cell
	MineIssuedAtUS      int64
	MinePendingTicks    int
	LastItem            string
	LastItemUses        int
	ItemIssuedAtUS      int64
	ItemPendingTicks    int
	LastX, LastY        float64
	LastProgressUS      int64
	BlockedGoal         Cell
	BlockedUntilUS      int64
	Visited             [12]Cell
	VisitedCount        int
	VisitedIndex        int
	TacticCandidates    int
	TacticLimited       bool
	TacticTarget        Cell
	TacticReason        string
	PlanEvent           string
	SpiralChargeBlocked bool
	SpiralChargeSource  Cell
	Plan                TacticalPlan
	BonusOfferGoal      Cell
	BonusOfferAtUS      int64
	BonusOfferHazards   uint64
	BonusOfferValid     bool
}

// NewMemory gives one controller a reproducible tie breaker for one match.
// The zero-value Memory retains the original deterministic order for callers
// that do not opt into variation.
func NewMemory(profileID, matchID string) Memory {
	identity := sha256.Sum256([]byte(profileID + "\x00" + matchID))
	seed := binary.LittleEndian.Uint64(identity[:8])
	if seed == 0 {
		seed = 1
	}
	return Memory{RandomState: seed}
}

// ResetAfterRecovery discards movement and time claims from an earlier socket
// or owner epoch. The public match snapshot rebuilds hazards; tie variation
// remains individual and reproducible across reconnects.
func ResetAfterRecovery(m Memory) Memory {
	return Memory{RandomState: m.RandomState}
}

type Intent struct {
	Direction string
	Bomb      bool
	Item      string
}

type Profile string

const (
	BasicV1    Profile = "basic-v1"
	StandardV1 Profile = "standard-v1"
	AdvancedV1 Profile = "advanced-v1"
)

func SupportedProfile(profile Profile) bool {
	return profile == BasicV1 || profile == StandardV1 || profile == AdvancedV1
}

type step struct {
	name   string
	dx, dy int
}

var directions = []step{{"up", 0, -1}, {"right", 1, 0}, {"down", 0, 1}, {"left", -1, 0}}

const (
	pendingBombDecisions = 8
	targetDecisionLimit  = 6
	centreTolerance      = 0.18
)

// Decide gives visible damage risk priority over approaching an opponent.
// It never reads the world or its hidden bonus/fuse state.
func Decide(o Observation, m Memory) (Intent, Memory) {
	return decideLegacy(o, m)
}

// DecideProfile keeps the same survival and pickup path for all profiles.
// Only the offensive choice after those obligations depends on profile.
func DecideProfile(o Observation, m Memory, profile Profile) (Intent, Memory) {
	return decideProfileConfigured(o, m, profile, configFor(profile))
}

func decideProfileConfigured(o Observation, m Memory, profile Profile, cfg tacticConfig) (Intent, Memory) {
	if !SupportedProfile(profile) {
		return Intent{}, m
	}
	self, found := selfPlayer(o)
	if !found || !self.Alive {
		return Intent{}, m
	}
	current := Cell{resolveCell(self.X), resolveCell(self.Y)}
	if m.SpiralChargeBlocked && (self.Charges > 0 || !publicOrdinaryChargeAt(o, m.SpiralChargeSource)) {
		m.SpiralChargeBlocked = false
	}
	field := newField(o)
	field.addPublicHazards(o)
	m = observeProgress(o, self, current, m)
	m.TacticReason = ""
	m.TacticCandidates = 0
	m.TacticLimited = false
	m.PlanEvent = ""
	if m.Bombed {
		if field.bombs[m.LastBombCell] ||
			o.AtUS > 0 && m.BombIssuedAtUS > 0 && o.AtUS-m.BombIssuedAtUS > 2_500_000 ||
			o.AtUS == 0 && m.PendingTicks == 0 {
			m.Bombed = false
			m.PendingTicks = 0
			m.PendingDynamite = false
		} else {
			field.addPendingBomb(m, self)
			if m.PendingTicks > 0 {
				m.PendingTicks--
			}
		}
	}
	if m.MinePendingTicks > 0 && (o.AtUS == 0 || o.AtUS-m.MineIssuedAtUS <= 2_500_000) {
		if !field.mines[m.MineCell] {
			field.mines[m.MineCell] = true
			field.danger[m.MineCell] += 100
		}
		if o.AtUS == 0 {
			m.MinePendingTicks--
		}
	}
	if m.Plan.Phase == "await_blast" && publicPlanWeaponConfirmed(o, m.Plan) {
		m.Plan.BombConfirmed = true
		m.Plan.Power = planWeaponPower(self, m.Plan.Weapon)
	}
	if m.Plan.Phase != "" && externalThreatSignature(o, m.Plan, field) != m.Plan.ThreatSignature {
		m.Plan = TacticalPlan{}
		m.PlanEvent = "abort_new_threat"
	}

	field.queryAudit = cfg.queryAudit
	field.legacyRouteStorage = cfg.legacyRouteStorage
	if !cfg.noRouteReuse {
		field.routeReuse = &decisionRouteReuse{}
	}
	spiralDirection, spiralUrgent := field.spiralEscape(current, self, &m)
	dangerNow := field.physicalDanger(self)

	if dangerNow > 0 {
		if continueStep(self, field, m, dangerNow) &&
			field.safeThrough(m.TargetCell, o.AtUS+field.firstStepTravelUS(self, m.TargetCell)) {
			m.TargetTicks--
			return Intent{Direction: m.LastDirection}, m
		}
		// The centre cell can already be safe while the body still overlaps a
		// threatened neighbour. Keep moving away within that centre cell;
		// a cell-only search could otherwise turn back into the blast.
		if field.safe(current) {
			for _, direction := range orderedDirections(m.LastDirection) {
				at := self
				at.X += float64(direction.dx) * .25
				at.Y += float64(direction.dy) * .25
				if field.physicalDanger(at) < dangerNow {
					m.LastDirection = direction.name
					m.TargetValid = false
					return Intent{Direction: direction.name}, m
				}
			}
		}
		if next, ok := field.escape(current, len(field.tiles), self, m.LastDirection, &m); ok {
			return move(current, next, field, m, false)
		}
		m.TacticReason = "no_verified_escape"
		// There is no observed refuge. Minimize risk without walking into
		// active fire or another bomb; staying is a legitimate candidate.
		bestRisk := field.danger[current]
		bestSeparation := field.bombSeparation(current)
		var best step
		for _, next := range orderedDirections(m.LastDirection) {
			cell := advance(current, next)
			if !field.walkable(cell) {
				continue
			}
			separation := field.bombSeparation(cell)
			if field.danger[cell] < bestRisk || field.danger[cell] == bestRisk && separation > bestSeparation {
				bestRisk, bestSeparation, best = field.danger[cell], separation, next
			}
		}
		if best.name != "" {
			return move(current, best, field, m, false)
		}
		return stop(m)
	}

	if spiralUrgent {
		if spiralDirection.name != "" {
			return move(current, spiralDirection, field, m, false)
		}
		m.TacticReason = "spiral_no_verified_exit"
		return stop(m)
	}
	bonusMemory := m
	bonusProfile := profile
	if cfg.noBonus {
		bonusProfile = BasicV1
	}
	bonusStep, bonusScore, bonusETA, bonusGoal, hasBonus := field.bonusStepProfile(o, current, self, &bonusMemory, bonusProfile)
	if hasBonus && field.imminentDanger(self, bonusStep) {
		hasBonus = false
	}
	bonusPriority := actionPriority(bonusScore, bonusETA)
	var bonusDue bool
	m, bonusDue = observeBonusOffer(o, field, m, bonusGoal, hasBonus)
	bonusMemory.BonusOfferGoal = m.BonusOfferGoal
	bonusMemory.BonusOfferAtUS = m.BonusOfferAtUS
	bonusMemory.BonusOfferHazards = m.BonusOfferHazards
	bonusMemory.BonusOfferValid = m.BonusOfferValid
	if item, ok := chooseSupportItem(o, self, current, field, &m); ok {
		intent := Intent{Item: item}
		if continueStep(self, field, m, dangerNow) && field.safeThrough(m.TargetCell, o.AtUS+field.cellTravelUS(self)) {
			intent.Direction = m.LastDirection
		}
		return intent, m
	}
	if !bonusDue && continueStep(self, field, m, dangerNow) &&
		field.safeThrough(m.TargetCell, o.AtUS+field.cellTravelUS(self)) {
		m.TargetTicks--
		return Intent{Direction: m.LastDirection}, m
	}
	m.TargetValid = false
	if profile != BasicV1 {
		originalPlan := m.Plan
		intent, nextMemory, done := resumeTactic(o, current, self, field, m)
		m = nextMemory
		if done {
			planScore := max(30, nextMemory.Plan.Score)
			if !hasBonus || !bonusDue &&
				actionPriority(planScore, plannedActionETA(field, current, self, nextMemory, intent)) >= bonusPriority {
				return intent, nextMemory
			}
			if intent.Bomb || intent.Item != "" {
				bonusMemory.Plan = originalPlan
			} else {
				bonusMemory.Plan = nextMemory.Plan
				bonusMemory.PlanEvent = nextMemory.PlanEvent
			}
			return move(current, bonusStep, field, bonusMemory, false)
		}
	}
	target, hasOpponent := nearestOpponent(o, current, &m)
	if !hasOpponent {
		if hasBonus {
			bonusMemory.Plan = m.Plan
			return move(current, bonusStep, field, bonusMemory, false)
		}
		return stop(m)
	}
	closer, hasRoute := field.routeToward(current, target, self, &m)
	crateWorthOpening := field.usefulCrate(current, target)
	var tactic tacticChoice
	hasTactic := false
	if profile != BasicV1 && m.Plan.Phase == "" {
		tactic, hasTactic = chooseTacticConfigured(o, current, self, field, &m, profile, cfg)
	}
	if hasTactic && tactic.plan.Purpose == "spiral_position" && tactic.target == current && self.Charges > 0 && hasRoute {
		next := advance(current, closer)
		if distance(next, target) <= 1 && field.canBombFrom(next, current, self) {
			hasTactic = false
			m.TacticReason = "ready_short_attack_from_position"
		}
	}
	weaponIntent, weaponMemory, hasWeapon := chooseWeaponItemConfigured(o, self, current, target, field, m, crateWorthOpening, cfg.excludedWeapon)
	weaponScore, directScore := 0, 0
	attackPriority := int64(0)
	if hasTactic {
		attackPriority = max(attackPriority, actionPriority(tactic.score, tactic.etaUS))
	}
	if hasWeapon {
		weaponScore = 28
		attackPriority = max(attackPriority, actionPriority(weaponScore, 200_000))
	}
	if self.Charges > 0 && !m.Bombed && field.tiles[current] == "floor" && placementCentered(self, current) && (distance(current, target) <= 1 || crateWorthOpening) {
		withBomb := field.clone()
		withBomb.addBomb(current, self.OrdinaryPowerCells)
		if escape, ok := withBomb.escapeForPlacement(current, len(field.tiles), self, m.LastDirection, &Memory{}, field); ok &&
			!field.imminentDanger(self, escape) {
			if distance(current, target) <= 1 {
				directScore = 30
			} else {
				directScore = 22
			}
			attackPriority = max(attackPriority, actionPriority(directScore, 200_000))
		}
	}
	if hasBonus && (bonusDue || bonusPriority > attackPriority) {
		bonusMemory.Plan = m.Plan
		bonusMemory.PlanEvent = m.PlanEvent
		return move(current, bonusStep, field, bonusMemory, false)
	}
	if !placementCentered(self, current) && field.tiles[current] == "floor" &&
		(hasTactic && tactic.place || self.Charges > 0 && (distance(current, target) <= 1 || crateWorthOpening) ||
			cfg.excludedWeapon != "dynamite" && itemReady(o, &m, "dynamite") && (field.dynamiteHits(current, target) || crateWorthOpening) ||
			cfg.excludedWeapon != "mine" && itemReady(o, &m, "mine") && distance(current, target) <= 3) {
		if intent, next, ok := alignForPlacement(current, self, field, m); ok {
			return intent, next
		}
	}
	tacticalPlace := false
	if hasTactic && tactic.score >= max(weaponScore, directScore) {
		if tactic.plan.Purpose == "spiral_position" && tactic.target == current {
			m.Plan = tactic.plan
			m.Plan.ThreatSignature = externalThreatSignature(o, m.Plan, field)
			if intent, next, ok := resumeTactic(o, current, self, field, m); ok {
				return intent, next
			}
		}
		if tactic.place {
			tacticalPlace = true
		} else if tactic.direction.name != "" {
			m.Plan = tactic.plan
			m.Plan.ThreatSignature = externalThreatSignature(o, m.Plan, field)
			m.PlanEvent = "planned_approach"
			return move(current, tactic.direction, field, m, false)
		}
		if tactic.place {
			m.Plan = tactic.plan
			m.Plan.ThreatSignature = externalThreatSignature(o, m.Plan, field)
			m.PlanEvent = "planned_attack"
		}
	} else if hasTactic {
		m.TacticReason = "short_attack_preferred"
	}
	if tacticalPlace {
		if intent, next, ok := placePlanBomb(o, current, self, field, m); ok {
			return intent, next
		}
		m.Plan = TacticalPlan{}
	}
	if hasWeapon {
		intent, nextMemory := weaponIntent, weaponMemory
		nextMemory.Plan = TacticalPlan{}
		return intent, nextMemory
	}
	if self.Charges > 0 && !m.Bombed && field.tiles[current] == "floor" && placementCentered(self, current) && (distance(current, target) <= 1 || crateWorthOpening || tacticalPlace) {
		withBomb := field.clone()
		withBomb.addBomb(current, self.OrdinaryPowerCells)
		choiceMemory := m
		if escape, ok := withBomb.escapeForPlacement(current, len(field.tiles), self, m.LastDirection, &choiceMemory, field); ok && !field.imminentDanger(self, escape) {
			m = choiceMemory
			intent, nextMemory := move(current, escape, withBomb, m, true)
			if tacticalPlace && nextMemory.Plan.Phase == "approach" {
				nextMemory.Plan.Phase = "await_blast"
				nextMemory.Plan.StartedAtUS = o.AtUS
				nextMemory.PlanEvent = "attack_issued"
			} else {
				nextMemory.Plan = TacticalPlan{}
			}
			nextMemory.Bombed = true
			nextMemory.LastBombCell = current
			nextMemory.PendingTicks = pendingBombDecisions
			nextMemory.PendingPowerCells = self.OrdinaryPowerCells
			nextMemory.PendingDynamite = false
			nextMemory.BombIssuedAtUS = max(1, o.AtUS)
			return intent, nextMemory
		}
	}
	if tacticalPlace {
		m.Plan = TacticalPlan{}
	}
	if hasRoute {
		return move(current, closer, field, m, false)
	}
	if next, ok := field.crateStep(current, target, self, &m); ok {
		return move(current, next, field, m, false)
	}
	return stop(m)
}

func actionPriority(score int, etaUS int64) int64 {
	if score <= 0 {
		return 0
	}
	return int64(score) * 1_000_000 / max(int64(200_000), etaUS)
}

func observeBonusOffer(o Observation, field *hazards, memory Memory, goal Cell, available bool) (Memory, bool) {
	if !available {
		memory.BonusOfferValid = false
		return memory, false
	}
	signature := field.hazardSignature()
	if !memory.BonusOfferValid || memory.BonusOfferGoal != goal ||
		memory.BonusOfferHazards != signature || o.AtUS < memory.BonusOfferAtUS {
		memory.BonusOfferGoal = goal
		memory.BonusOfferAtUS = o.AtUS
		memory.BonusOfferHazards = signature
		memory.BonusOfferValid = true
	}
	// The offensive gate is effectively 200 ms. A stable reachable useful
	// pickup gets a due decision by 600-800 ms, irrespective of its travel
	// time. An immediate checked attack may win the first comparison; its
	// new hazard resets this unchanged-safety deadline on the next frame.
	return memory, o.AtUS-memory.BonusOfferAtUS >= 600_000
}

func plannedActionETA(field *hazards, current Cell, self Player, memory Memory, intent Intent) int64 {
	if intent.Bomb || intent.Item != "" {
		return 200_000
	}
	target := memory.Plan.Position
	if memory.Plan.Phase == "approach" {
		target = memory.Plan.Attack
	}
	for _, route := range field.reachable(current, self, memory.LastDirection, memory.RandomState, Cell{}, false) {
		if route.cell == target {
			return route.elapsedUS
		}
	}
	return int64(max(1, distance(current, target))) * field.cellTravelUS(self)
}

func selfPlayer(o Observation) (Player, bool) {
	for _, p := range o.Players {
		if p.Name == o.Self {
			return p, true
		}
	}
	return Player{}, false
}

func nearestOpponent(o Observation, current Cell, memory *Memory) (Cell, bool) {
	closest := math.MaxInt
	var nearest []Cell
	for _, p := range o.Players {
		if p.Name == o.Self || !p.Alive {
			continue
		}
		cell := Cell{resolveCell(p.X), resolveCell(p.Y)}
		d := distance(current, cell)
		if d < closest {
			closest, nearest = d, []Cell{cell}
		} else if d == closest {
			nearest = append(nearest, cell)
		}
	}
	if len(nearest) == 0 {
		return Cell{}, false
	}
	return nearest[chooseTie(memory, len(nearest))], true
}

// chooseTie advances only when a new choice has multiple equal candidates.
// Continuing a committed movement never calls it, so repeated snapshots do
// not reroll the bot's direction.
func chooseTie(memory *Memory, count int) int {
	if count <= 1 || memory.RandomState == 0 {
		return 0
	}
	memory.RandomState += 0x9e3779b97f4a7c15
	value := memory.RandomState
	value ^= value >> 30
	value *= 0xbf58476d1ce4e5b9
	value ^= value >> 27
	value *= 0x94d049bb133111eb
	return int((value ^ value>>31) % uint64(count))
}

func continueStep(self Player, field *hazards, m Memory, dangerNow int) bool {
	if !m.TargetValid || m.LastDirection == "" || m.TargetTicks <= 0 ||
		reachedTarget(self, m.TargetCell, m.LastDirection) || !field.walkable(m.TargetCell) ||
		m.TargetHazards != 0 && field.hazardSignature() != m.TargetHazards && !safeFinalEscapeStep(self, field, m, dangerNow) ||
		field.danger[m.TargetCell] > m.TargetRisk ||
		dangerNow == 0 && field.imminentDanger(self, stepByName(m.LastDirection)) {
		return false
	}
	// Once clear of the old ray, stop before continuing through an earlier
	// threatened step. A new danger ahead also invalidates this commitment.
	return dangerNow > 0 || m.TargetRisk == 0
}

// An unrelated fire expiration must not reverse the final committed step
// into a refuge. This exception never keeps an old threatened target: the
// complete short segment and its durable destination are checked afresh.
func safeFinalEscapeStep(self Player, field *hazards, memory Memory, dangerNow int) bool {
	if dangerNow <= 0 || memory.TargetRisk != 0 || !field.safe(memory.TargetCell) ||
		!field.safeThrough(memory.TargetCell, field.nowUS+field.horizonUS+field.firstStepTravelUS(self, memory.TargetCell)) {
		return false
	}
	direction := stepByName(memory.LastDirection)
	for _, travel := range []float64{.25, .5, .75} {
		at := self
		at.X += float64(direction.dx) * travel
		at.Y += float64(direction.dy) * travel
		if field.physicalDanger(at) > dangerNow {
			return false
		}
	}
	return true
}

// A decision may arrive after the character crossed a centre. Treat that
// crossing as arrival so a held direction cannot carry on for six decisions.
func reachedTarget(self Player, cell Cell, direction string) bool {
	switch direction {
	case "up":
		return self.Y <= float64(cell.Y)+centreTolerance
	case "right":
		return self.X >= float64(cell.X)-centreTolerance
	case "down":
		return self.Y >= float64(cell.Y)-centreTolerance
	case "left":
		return self.X <= float64(cell.X)+centreTolerance
	default:
		return true
	}
}

func move(current Cell, direction step, field *hazards, m Memory, bomb bool) (Intent, Memory) {
	next := advance(current, direction)
	m.Aligning = false
	m.LastDirection = direction.name
	m.TargetCell = next
	m.TargetRisk = field.danger[next]
	m.TargetHazards = field.hazardSignature()
	m.TargetTicks = targetDecisionLimit
	m.TargetValid = true
	return Intent{Direction: direction.name, Bomb: bomb}, m
}

func stop(m Memory) (Intent, Memory) {
	m.Aligning = false
	m.LastDirection = ""
	m.TargetValid = false
	m.TargetTicks = 0
	return Intent{}, m
}

func advance(cell Cell, direction step) Cell {
	return Cell{cell.X + direction.dx, cell.Y + direction.dy}
}

func orderedDirections(prefer string) []step {
	ordered := make([]step, 0, len(directions))
	for _, direction := range directions {
		if direction.name == prefer {
			ordered = append(ordered, direction)
			break
		}
	}
	for _, direction := range directions {
		if direction.name != prefer {
			ordered = append(ordered, direction)
		}
	}
	return ordered
}

func stepByName(name string) step {
	for _, direction := range directions {
		if direction.name == name {
			return direction
		}
	}
	return step{}
}

type hazards struct {
	tiles              map[Cell]string
	dynamiteTerrain    map[geometry.Cell]mapstate.CellKind
	bombs              map[Cell]bool
	fires              map[Cell]bool
	mines              map[Cell]bool
	danger             map[Cell]int
	spiralAt           map[Cell]int64
	nowUS              int64
	horizonUS          int64
	selfName           string
	ownedPowers        map[Cell]int
	powerBits          map[Cell]uint64
	powerCount         int
	powerOverflow      bool
	queryAudit         *[]RouteQueryRecord
	routeReuse         *decisionRouteReuse
	legacyRouteStorage bool
}

func newField(o Observation) *hazards {
	field := &hazards{tiles: make(map[Cell]string, len(o.Tiles)), bombs: make(map[Cell]bool, len(o.Bombs)),
		fires: make(map[Cell]bool, len(o.Fires)), mines: make(map[Cell]bool, len(o.Mines)),
		danger: make(map[Cell]int), spiralAt: make(map[Cell]int64, len(o.Tiles)), nowUS: o.AtUS, horizonUS: spiralLookaheadUS}
	field.selfName, field.ownedPowers, field.powerBits = o.Self, map[Cell]int{}, map[Cell]uint64{}
	for _, tile := range o.Tiles {
		cell := Cell{tile.X, tile.Y}
		field.tiles[cell] = tile.Kind
		if tile.Kind == "visible_bonus" && tile.Bonus == "power" {
			if _, exists := field.powerBits[cell]; !exists {
				if field.powerCount < 64 {
					field.powerBits[cell] = uint64(1) << field.powerCount
				} else {
					field.powerBits[cell] = 0
					field.powerOverflow = true
				}
				field.powerCount++
			}
		}
	}
	for _, fire := range o.Fires {
		field.fires[fire] = true
		field.danger[fire] += 100
	}
	self, _ := selfPlayer(o)
	for _, bomb := range o.Bombs {
		cell := Cell{bomb.X, bomb.Y}
		if bomb.Kind == "dynamite" {
			field.addDynamite(cell)
			continue
		}
		power := 0 // unknown owner's power: conservatively use the visible line
		if o.SelfProfileID != "" && bomb.Owner == o.SelfProfileID {
			power = self.OrdinaryPowerCells
		}
		field.addBomb(cell, power)
	}
	return field
}

func (field *hazards) addPendingBomb(memory Memory, self Player) {
	if memory.PendingDynamite {
		field.addDynamite(memory.LastBombCell)
		return
	}
	power := memory.PendingPowerCells
	if power <= 0 {
		power = self.OrdinaryPowerCells
	}
	field.addBomb(memory.LastBombCell, power)
}

func (field *hazards) addDynamite(origin Cell) {
	if field.bombs[origin] || field.tiles[origin] == "deadly_wall" {
		return
	}
	field.routeReuse = nil
	field.bombs[origin] = true
	field.danger[origin] += 100
	for _, cell := range field.dynamiteCells(origin) {
		if cell != origin {
			field.danger[cell]++
		}
	}
}

func (field *hazards) dynamiteHits(origin, target Cell) bool {
	for _, cell := range field.dynamiteCells(origin) {
		if cell == target {
			return true
		}
	}
	return false
}

func (field *hazards) dynamiteCells(origin Cell) []Cell {
	if field.dynamiteTerrain == nil {
		field.dynamiteTerrain = make(map[geometry.Cell]mapstate.CellKind, len(field.tiles))
		for cell, kind := range field.tiles {
			field.dynamiteTerrain[geometry.Cell{Col: int64(cell.X), Row: int64(cell.Y)}] = mapstate.CellKind(kind)
		}
	}
	footprint := blast.DynamiteCells(geometry.Cell{Col: int64(origin.X), Row: int64(origin.Y)}, blast.DynamiteRangeCells, field.dynamiteTerrain)
	cells := make([]Cell, 0, len(footprint))
	for _, cell := range footprint {
		cells = append(cells, Cell{int(cell.Col), int(cell.Row)})
	}
	return cells
}
func (field *hazards) clone() *hazards {
	copyField := &hazards{tiles: field.tiles, dynamiteTerrain: field.dynamiteTerrain, fires: field.fires,
		mines: make(map[Cell]bool, len(field.mines)), spiralAt: field.spiralAt, nowUS: field.nowUS, horizonUS: field.horizonUS,
		bombs: make(map[Cell]bool, len(field.bombs)+1), danger: make(map[Cell]int, len(field.danger)+8)}
	copyField.selfName, copyField.powerBits, copyField.powerCount, copyField.powerOverflow = field.selfName, field.powerBits, field.powerCount, field.powerOverflow
	copyField.legacyRouteStorage = field.legacyRouteStorage
	copyField.ownedPowers = make(map[Cell]int, len(field.ownedPowers)+1)
	for cell, power := range field.ownedPowers {
		copyField.ownedPowers[cell] = power
	}
	for cell := range field.mines {
		copyField.mines[cell] = true
	}
	for cell := range field.bombs {
		copyField.bombs[cell] = true
	}
	for cell, score := range field.danger {
		copyField.danger[cell] = score
	}
	return copyField
}

// For another player's bomb, power zero means the full visible line. Our own
// public ordinary power gives a bounded ray without tracking pickups.
func (field *hazards) addBomb(origin Cell, power int) {
	if field.bombs[origin] {
		return
	}
	field.routeReuse = nil
	field.bombs[origin] = true
	if power > 0 {
		if field.ownedPowers == nil {
			field.ownedPowers = map[Cell]int{}
		}
		field.ownedPowers[origin] = power
	}
	field.danger[origin] += 100
	for _, direction := range directions {
		for cell, distance := advance(origin, direction), 1; passable(field.tiles[cell]) && (power <= 0 || distance <= power); cell, distance = advance(cell, direction), distance+1 {
			field.danger[cell]++
		}
	}
}

func (field *hazards) walkable(cell Cell) bool {
	return passable(field.tiles[cell]) && !field.bombs[cell] && !field.fires[cell] && !field.mines[cell] && field.safeThrough(cell, field.nowUS)
}

func (field *hazards) safe(cell Cell) bool {
	return field.walkable(cell) && field.danger[cell] == 0
}

func (field *hazards) hazardSignature() uint64 {
	hash := uint64(0x9e3779b97f4a7c15)
	for cell, risk := range field.danger {
		hash ^= hazardCellHash(cell, uint64(risk)+1)
	}
	for cell := range field.bombs {
		hash ^= hazardCellHash(cell, 0xb0b)
	}
	for cell := range field.mines {
		hash ^= hazardCellHash(cell, 0x5eed)
	}
	return hash | 1
}

func hazardCellHash(cell Cell, kind uint64) uint64 {
	value := uint64(uint32(cell.X))*0x9e3779b185ebca87 ^ uint64(uint32(cell.Y))*0xc2b2ae3d27d4eb4f ^ kind
	value ^= value >> 33
	value *= 0xff51afd7ed558ccd
	return value ^ value>>29
}

func (field *hazards) bombSeparation(cell Cell) int {
	closest := math.MaxInt
	for bomb := range field.bombs {
		if separation := distance(cell, bomb); separation < closest {
			closest = separation
		}
	}
	return closest
}

// A direction remains held until the next observation. Look ahead by up to
// three quarters of a cell to avoid overshooting a safe centre into the
// quarter-cell damage band of a neighboring threatened cell.
func (field *hazards) imminentDanger(self Player, direction step) bool {
	for _, travel := range []float64{0.25, 0.5, 0.75} {
		at := self
		at.X += float64(direction.dx) * travel
		at.Y += float64(direction.dy) * travel
		if field.physicalDanger(at) > 0 {
			return true
		}
	}
	return false
}

// Account for the quarter-cell fire contact threshold near a border. A cell
// centre alone can say "safe" while part of the hero still overlaps an old
// threatened cell during a turn or escape step.
func (field *hazards) physicalDanger(self Player) int {
	score := 0
	for cell, risk := range field.danger {
		if risk > score && math.Abs(self.X-float64(cell.X)) < 0.75 &&
			math.Abs(self.Y-float64(cell.Y)) < 0.75 {
			score = risk
		}
	}
	return score
}

type pathNode struct {
	cell      Cell
	first     step
	depth     int
	firstRisk int
	totalRisk int
	elapsedUS int64
	powerMask uint64
}

// escape first looks for a refuge that survives the spiral planning horizon.
// If none exists it still takes the best immediate refuge. A bomb's unknown
// fuse is never inferred from its first appearance.
func (field *hazards) escape(start Cell, limit int, player Player, prefer string, memory *Memory) (step, bool) {
	if next, ok := field.findEscape(start, limit, player, prefer, memory, true, nil, 0); ok {
		return next, true
	}
	return field.findEscape(start, limit, player, prefer, memory, false, nil, 0)
}

// escapeForPlacement refuses every pre-existing observed damage ray along the
// entire route. New-bomb rays may be crossed only on the way to a refuge;
// foreign fuse is never guessed from its first visible frame.
func (field *hazards) escapeForPlacement(start Cell, limit int, player Player, prefer string, memory *Memory, before *hazards) (step, bool) {
	return field.findEscape(start, limit, player, prefer, memory, true, before, publicBombFuseUS-250_000)
}

func (field *hazards) findEscape(start Cell, limit int, player Player, prefer string, memory *Memory, stableOnly bool, before *hazards, maxTravelUS int64) (step, bool) {
	queue := []pathNode{{cell: start}}
	forecast := forecastPower(field, player)
	var previous powerForecast
	if before != nil {
		previous = forecastPower(before, player)
	}
	type pathLocation struct {
		cell  Cell
		first string
	}
	type bestPath struct {
		depth, firstRisk, risk int
		elapsedUS              int64
	}
	noWorse := func(a, b bestPath) bool {
		return a.depth <= b.depth && a.firstRisk <= b.firstRisk && a.risk <= b.risk && a.elapsedUS <= b.elapsedUS
	}
	// Labels are invocation-local and represent non-root cell centres.
	// Existing threats are frozen; only monotone spiral closure constrains time.
	visited := map[pathLocation]map[uint64]bestPath{}
	refugeDepth := 0
	bestFirstRisk, bestTotalRisk := math.MaxInt, math.MaxInt
	bestElapsedUS := int64(math.MaxInt64)
	var equal []step
	for index := 0; index < len(queue); index++ {
		node := queue[index]
		future := forecast.model(node.powerMask)
		if node.depth > 0 {
			best, retained := visited[pathLocation{node.cell, node.first.name}][node.powerMask]
			if !retained || node.depth != best.depth || node.firstRisk != best.firstRisk || node.totalRisk != best.risk || node.elapsedUS != best.elapsedUS {
				continue
			}
		}
		if refugeDepth > 0 && node.depth > refugeDepth {
			break
		}
		if node.depth > 0 && future.safe(node.cell) && future.safeThrough(node.cell, field.nowUS+node.elapsedUS) &&
			(!stableOnly || future.safeThrough(node.cell, field.nowUS+field.horizonUS)) {
			if refugeDepth == 0 {
				refugeDepth = node.depth
			}
			if node.firstRisk < bestFirstRisk || node.firstRisk == bestFirstRisk &&
				(node.totalRisk < bestTotalRisk || node.totalRisk == bestTotalRisk && node.elapsedUS < bestElapsedUS) {
				bestFirstRisk, bestTotalRisk, bestElapsedUS, equal = node.firstRisk, node.totalRisk, node.elapsedUS, []step{node.first}
			} else if node.firstRisk == bestFirstRisk && node.totalRisk == bestTotalRisk && node.elapsedUS == bestElapsedUS {
				seen := false
				for _, candidate := range equal {
					seen = seen || candidate.name == node.first.name
				}
				if !seen {
					equal = append(equal, node.first)
				}
			}
			continue
		}
		if node.depth >= limit || refugeDepth > 0 {
			continue
		}
		for _, direction := range orderedDirections(prefer) {
			next := advance(node.cell, direction)
			mask, representable := forecast.pickup(node.powerMask, next)
			nextField := forecast.model(mask)
			segmentUS := field.cellTravelUS(player)
			if node.depth == 0 {
				segmentUS = field.firstStepTravelUS(player, next)
			}
			arrivalUS := node.elapsedUS + segmentUS
			if !representable || !nextField.walkable(next) ||
				maxTravelUS > 0 && arrivalUS > maxTravelUS ||
				!nextField.safeThrough(next, field.nowUS+arrivalUS) {
				continue
			}
			if before != nil {
				prior := previous.model(mask)
				if prior.danger[next] > 0 || mask != node.powerMask && prior.physicalDanger(pickupEntry(player, node.cell, direction)) > 0 {
					continue
				}
			}
			first := node.first
			if node.depth == 0 {
				first = direction
			}
			location := pathLocation{next, first.name}
			risk := node.totalRisk + nextField.danger[next]
			firstRisk := node.firstRisk
			if node.depth == 0 {
				firstRisk = nextField.danger[next]
			}
			candidate := bestPath{node.depth + 1, firstRisk, risk, arrivalUS}
			labels := visited[location]
			dominated := false
			for oldMask, old := range labels {
				if oldMask&mask == oldMask && noWorse(old, candidate) {
					dominated = true
					break
				}
			}
			if dominated {
				continue
			}
			if labels == nil {
				labels = map[uint64]bestPath{}
				visited[location] = labels
			}
			for oldMask, old := range labels {
				if mask&oldMask == mask && noWorse(candidate, old) {
					delete(labels, oldMask)
				}
			}
			labels[mask] = candidate
			queue = append(queue, pathNode{cell: next, first: first, depth: node.depth + 1, firstRisk: firstRisk, totalRisk: risk, elapsedUS: arrivalUS, powerMask: mask})
		}
	}
	if len(equal) == 0 {
		return step{}, false
	}
	return equal[chooseTie(memory, len(equal))], true
}

func passable(kind string) bool { return kind == "floor" || kind == "visible_bonus" }
func resolveCell(v float64) int { return int(math.Floor(v + 0.5)) }
func distance(a, b Cell) int    { return abs(a.X-b.X) + abs(a.Y-b.Y) }
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// risk remains a small observation-level check for the behavior contract.
func risk(c Cell, o Observation) int { return newField(o).danger[c] }

// Placement at a centre is an optional tactical policy, not a movement snap.
// Ordinary input moves toward the current centre; each public frame observes
// progress so the offensive timer cannot overshoot the short alignment step.
func alignForPlacement(current Cell, self Player, field *hazards, memory Memory) (Intent, Memory, bool) {
	if !field.safe(current) || !field.safeThrough(current, field.nowUS+spiralLookaheadUS) {
		return Intent{}, memory, false
	}
	dx, dy := float64(current.X)-self.X, float64(current.Y)-self.Y
	var direction step
	if math.Abs(dx) > math.Abs(dy) {
		if dx > 0 {
			direction = stepByName("right")
		} else {
			direction = stepByName("left")
		}
	} else {
		if dy > 0 {
			direction = stepByName("down")
		} else {
			direction = stepByName("up")
		}
	}
	if field.imminentDanger(self, direction) {
		return Intent{}, memory, false
	}
	memory.Aligning = true
	memory.LastDirection = direction.name
	memory.TargetCell = current
	memory.TargetRisk = 0
	memory.TargetHazards = field.hazardSignature()
	memory.TargetTicks = targetDecisionLimit
	memory.TargetValid = true
	memory.TacticReason = "align_for_checked_placement"
	return Intent{Direction: direction.name}, memory, true
}
