// Package botbehavior implements game-observation-only bot decisions.
package legacybotbehavior

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
)

type Cell struct{ X, Y int }
type Tile struct {
	X, Y int
	Kind string
}
type Player struct {
	Name               string
	X, Y               float64
	Alive              bool
	Charges            int
	OrdinaryPowerCells int
}
type Bomb struct {
	X, Y  int
	Kind  string
	Owner string
}
type Observation struct {
	Self          string // public nickname used to find the player
	SelfProfileID string // trusted assignment ID used to recognize owned bombs
	Players       []Player
	Tiles         []Tile
	Bombs         []Bomb
	Fires         []Cell
}
type Memory struct {
	RandomState   uint64
	LastDirection string
	TargetCell    Cell
	TargetRisk    int
	TargetTicks   int
	TargetValid   bool
	LastBombCell  Cell
	PendingTicks  int
	Bombed        bool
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

type Intent struct {
	Direction string
	Bomb      bool
}

type step struct {
	name   string
	dx, dy int
}

var directions = []step{{"up", 0, -1}, {"right", 1, 0}, {"down", 0, 1}, {"left", -1, 0}}

const (
	maxBombEscapeSteps   = 4
	pendingBombDecisions = 8
	targetDecisionLimit  = 6
	centreTolerance      = 0.18
)

// Decide gives visible damage risk priority over approaching an opponent.
// It never reads the world or its hidden bonus/fuse state.
func Decide(o Observation, m Memory) (Intent, Memory) {
	self, found := selfPlayer(o)
	if !found || !self.Alive {
		return Intent{}, m
	}
	current := Cell{resolveCell(self.X), resolveCell(self.Y)}
	field := newField(o)
	if m.Bombed {
		if field.bombs[m.LastBombCell] || m.PendingTicks == 0 {
			m.Bombed = false
			m.PendingTicks = 0
		} else {
			field.addBomb(m.LastBombCell, self.OrdinaryPowerCells)
			m.PendingTicks--
		}
	}

	dangerNow := field.physicalDanger(self)
	if continueStep(self, field, m, dangerNow) {
		m.TargetTicks--
		return Intent{Direction: m.LastDirection}, m
	}
	m.TargetValid = false

	if dangerNow > 0 {
		if next, ok := field.escape(current, len(field.tiles), m.LastDirection, &m); ok {
			return move(current, next, field, m, false)
		}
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

	target, hasOpponent := nearestOpponent(o, current, &m)
	if !hasOpponent {
		return stop(m)
	}
	currentDistance := distance(current, target)
	var closer step
	var equallyClose []step
	for _, next := range orderedDirections(m.LastDirection) {
		cell := advance(current, next)
		if field.safe(cell) && !field.imminentDanger(self, next) && distance(cell, target) < distance(current, target) {
			newDistance := distance(cell, target)
			if newDistance < currentDistance {
				closer, currentDistance = next, newDistance
				equallyClose = []step{next}
			} else if newDistance == currentDistance {
				equallyClose = append(equallyClose, next)
			}
		}
	}
	if len(equallyClose) > 1 {
		closer = equallyClose[chooseTie(&m, len(equallyClose))]
	}
	localMinimum := closer.name == ""
	if self.Charges > 0 && !m.Bombed && (distance(current, target) <= 1 || localMinimum) {
		withBomb := field.clone()
		withBomb.addBomb(current, self.OrdinaryPowerCells)
		choiceMemory := m
		if escape, ok := withBomb.escape(current, maxBombEscapeSteps, m.LastDirection, &choiceMemory); ok && !field.imminentDanger(self, escape) {
			m = choiceMemory
			intent, nextMemory := move(current, escape, withBomb, m, true)
			nextMemory.Bombed = true
			nextMemory.LastBombCell = current
			nextMemory.PendingTicks = pendingBombDecisions
			return intent, nextMemory
		}
	}
	if closer.name != "" {
		return move(current, closer, field, m, false)
	}
	return stop(m)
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
		field.danger[m.TargetCell] > m.TargetRisk ||
		dangerNow == 0 && field.imminentDanger(self, stepByName(m.LastDirection)) {
		return false
	}
	// Once clear of the old ray, stop before continuing through an earlier
	// threatened step. A new danger ahead also invalidates this commitment.
	return dangerNow > 0 || m.TargetRisk == 0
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
	m.LastDirection = direction.name
	m.TargetCell = next
	m.TargetRisk = field.danger[next]
	m.TargetTicks = targetDecisionLimit
	m.TargetValid = true
	return Intent{Direction: direction.name, Bomb: bomb}, m
}

func stop(m Memory) (Intent, Memory) {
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
	tiles  map[Cell]string
	bombs  map[Cell]bool
	fires  map[Cell]bool
	danger map[Cell]int
}

func newField(o Observation) *hazards {
	field := &hazards{tiles: make(map[Cell]string, len(o.Tiles)), bombs: make(map[Cell]bool, len(o.Bombs)),
		fires: make(map[Cell]bool, len(o.Fires)), danger: make(map[Cell]int)}
	for _, tile := range o.Tiles {
		field.tiles[Cell{tile.X, tile.Y}] = tile.Kind
	}
	for _, fire := range o.Fires {
		field.fires[fire] = true
		field.danger[fire] += 100
	}
	self, _ := selfPlayer(o)
	for _, bomb := range o.Bombs {
		power := 0 // unknown owner's power: conservatively use the visible line
		if o.SelfProfileID != "" && bomb.Owner == o.SelfProfileID {
			power = self.OrdinaryPowerCells
		}
		field.addBomb(Cell{bomb.X, bomb.Y}, power)
	}
	return field
}

func (field *hazards) clone() *hazards {
	copyField := &hazards{tiles: field.tiles, fires: field.fires,
		bombs: make(map[Cell]bool, len(field.bombs)+1), danger: make(map[Cell]int, len(field.danger)+8)}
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
	field.bombs[origin] = true
	field.danger[origin] += 100
	for _, direction := range directions {
		for cell, distance := advance(origin, direction), 1; passable(field.tiles[cell]) && (power <= 0 || distance <= power); cell, distance = advance(cell, direction), distance+1 {
			field.danger[cell]++
		}
	}
}

func (field *hazards) walkable(cell Cell) bool {
	return passable(field.tiles[cell]) && !field.bombs[cell] && !field.fires[cell]
}

func (field *hazards) safe(cell Cell) bool {
	return field.walkable(cell) && field.danger[cell] == 0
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
}

// escape keeps the original breadth-first nearest-refuge rule. Randomness only
// resolves equal-length routes with the same visible risk; it cannot choose an
// active fire, a bomb body, or a higher-risk route over an equal-length safer one.
func (field *hazards) escape(start Cell, limit int, prefer string, memory *Memory) (step, bool) {
	queue := []pathNode{{cell: start}}
	type pathKey struct {
		cell  Cell
		first string
	}
	type bestPath struct{ depth, risk int }
	visited := map[pathKey]bestPath{}
	refugeDepth := 0
	bestFirstRisk, bestTotalRisk := math.MaxInt, math.MaxInt
	var equal []step
	for index := 0; index < len(queue); index++ {
		node := queue[index]
		if node.depth > 0 {
			best := visited[pathKey{cell: node.cell, first: node.first.name}]
			if node.depth != best.depth || node.totalRisk != best.risk {
				continue
			}
		}
		if refugeDepth > 0 && node.depth > refugeDepth {
			break
		}
		if node.depth > 0 && field.safe(node.cell) {
			if refugeDepth == 0 {
				refugeDepth = node.depth
			}
			if node.firstRisk < bestFirstRisk || node.firstRisk == bestFirstRisk && node.totalRisk < bestTotalRisk {
				bestFirstRisk, bestTotalRisk, equal = node.firstRisk, node.totalRisk, []step{node.first}
			} else if node.firstRisk == bestFirstRisk && node.totalRisk == bestTotalRisk {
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
			if !field.walkable(next) {
				continue
			}
			first := node.first
			if node.depth == 0 {
				first = direction
			}
			key := pathKey{cell: next, first: first.name}
			risk := node.totalRisk + field.danger[next]
			if best, found := visited[key]; found && (best.depth < node.depth+1 || best.depth == node.depth+1 && best.risk <= risk) {
				continue
			}
			visited[key] = bestPath{depth: node.depth + 1, risk: risk}
			firstRisk := node.firstRisk
			if node.depth == 0 {
				firstRisk = field.danger[next]
			}
			queue = append(queue, pathNode{cell: next, first: first, depth: node.depth + 1, firstRisk: firstRisk, totalRisk: risk})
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
