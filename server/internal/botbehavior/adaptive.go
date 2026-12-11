package botbehavior

import (
	"crypto/sha256"
	"encoding/binary"
	"math"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

const (
	adaptiveWidth                   = 17
	adaptiveHeight                  = 11
	adaptiveCells                   = adaptiveWidth * adaptiveHeight
	adaptiveCandidates              = 12
	adaptiveSpiralHorizonUS   int64 = 6_000_000
	adaptivePocketReserveUS   int64 = 2_500_000
	adaptiveSpiralReserveUS   int64 = 500_000
	adaptiveDeliveryReserveUS int64 = 250_000
	adaptiveStepReserveUS     int64 = 100_000
	adaptiveStallUS           int64 = 300_000
	adaptiveConfirmUS         int64 = 800_000
	adaptiveCentreTolerance         = 0.10
)

// AdaptiveMemory stores observed progress and one current claim, never a
// tactical sequence, pickup subset or predicted opponent response.
type AdaptiveMemory struct {
	ordinary                                            ordinaryMemory
	Potential                                           PotentialCommitment `json:"-"`
	RandomState                                         uint64
	Goal, Waypoint, BombCell, Blocked                   Cell
	GoalValid, WaypointValid, BombPending, BlockedValid bool
	Direction                                           string
	LastX, LastY                                        float64
	ProgressUS, BombIssuedUS, BlockedUntilUS            int64
	PreviousCharges                                     int
	Visited                                             [12]Cell
	VisitedCount, VisitedIndex                          int
	RepeatPending                                       bool
	RepeatPendingGoal, RepeatPendingCentre              Cell
}

// RaySelection is provenance from the scorer that supplied the admitted site.
// No second score/decision is computed to produce it.
type RaySelection struct {
	Evaluated, Known, Confined bool
	Site                       Cell
	Extra                      float64
}

type AdaptiveDiagnostics struct {
	SpiralTransitTrigger, SpiralTransitApplied                                            bool           `json:",omitempty"`
	Potential                                                                             PotentialAudit `json:"-"`
	ContextMode                                                                           string         `json:"-"`
	ContextKept, ContextScored, ContextSelected                                           bool           `json:"-"`
	ResearchExposureActive                                                                bool           `json:"-"`
	ResearchPositiveC1                                                                    bool           `json:"-"`
	ResearchCandidateEligible                                                             bool           `json:"-"`
	ResearchUnknownC1                                                                     bool           `json:"-"`
	SelectedRay                                                                           RaySelection   `json:"-"`
	Action, Reason, Safety                                                                string
	Candidates, Visits                                                                    int
	BudgetExhausted                                                                       bool
	Goal                                                                                  Cell
	RouteCells                                                                            int
	BombConfirmed                                                                         bool
	RepeatDetected, RepeatApplied                                                         bool
	RepeatCancelled                                                                       string
	CentrePreserved                                                                       bool
	PathChecks, PathCellChecks, PathSourceChecks                                          int
	ActionSites, SiteRayVisits, RawUsefulSites, PositiveSites                             int
	RootRayVisits                                                                         int
	MultiCrateRays                                                                        int `json:",omitempty"`
	RayScorerCalls, RayPhysicalQueries, RayCachedLookups, RayEnemyLookups, RayBookkeeping int `json:",omitempty"`
	ExitNeighborReads                                                                     int `json:",omitempty"`
	NearEnemyEligible, NearEnemyKept                                                      int `json:",omitempty"`
	RaisedCrateBenefits                                                                   int `json:",omitempty"`
	RefugeAttempts, RefugeEligible, RefugeChecks, RefugeReplacements, RefugeBudgetStops   int `json:",omitempty"`
	BonusPriority                                                                         bool
	BonusPriorityReason                                                                   string
	SuppressedSite, PriorityBonus                                                         Cell
	SuppressedScore, PriorityBonusScore, PriorityRootScore                                float64
}

type AdaptiveResult struct {
	Intent      Intent
	Memory      AdaptiveMemory
	Diagnostics AdaptiveDiagnostics
}

func NewAdaptiveMemory(profileID, matchID string) AdaptiveMemory {
	identity := sha256.Sum256([]byte(profileID + "\x00" + matchID))
	return AdaptiveMemory{RandomState: max(uint64(1), binary.LittleEndian.Uint64(identity[:8]))}
}

// NewOrdinaryAdaptiveMemory uses an independent stream for late flame timing.
func NewOrdinaryAdaptiveMemory(profileID, matchID string) AdaptiveMemory {
	identity := sha256.Sum256([]byte(profileID + "\x00" + matchID))
	return AdaptiveMemory{
		RandomState: max(uint64(1), binary.LittleEndian.Uint64(identity[:8])),
		ordinary:    ordinaryMemory{fireRandom: max(uint64(1), binary.LittleEndian.Uint64(identity[8:16]))},
	}
}

func ResetAdaptiveMemory(memory AdaptiveMemory) AdaptiveMemory {
	return AdaptiveMemory{RandomState: memory.RandomState, ordinary: ordinaryMemory{fireRandom: memory.ordinary.fireRandom}}
}

type adaptiveSource struct {
	owner, kind string
	cell        Cell
	own         bool
	occupied    bool
	base, power int
	ray         [adaptiveCells]bool
}
type adaptiveExitEnemies struct {
	count [adaptiveCells]int
	cells []int
}

type adaptiveBoard struct {
	nonlinearReceiver                                 *PotentialNonlinearAudit
	potentialObservation                              Observation
	effectiveWeights                                  *UtilityWeights
	evolutionNames                                    [4]string
	evolutionPlayers, evolutionAlive, evolutionCrates int
	evolutionUnknown                                  bool
	context                                           *actionContext
	lastContext                                       bool
	foreignPublicMax                                  int
	foreignMissing                                    bool
	lastRay                                           RaySelection
	rayPhysical                                       *rayPhysicalCache
	rayEnemies                                        []int
	exitEnemies                                       *adaptiveExitEnemies
	tiles                                             [adaptiveCells]Tile
	enemy                                             [adaptiveCells]bool
	present, blocked, fire, mine, bomb                [adaptiveCells]bool
	closing                                           [adaptiveCells]int64
	sources                                           []adaptiveSource
	now                                               int64
	centreBand                                        float64
	motionFrameGapUS                                  int64
	self                                              Player
	start                                             Cell
	facts                                             PreviewFacts
	audit                                             *AdaptiveDiagnostics
}

// AdaptiveFrame prepares one risk map for the shared offline/WS dispatcher.
// Only public observations and pre-admitted fixed facts enter this boundary.
type AdaptiveFrame struct {
	board       adaptiveBoard
	observation Observation
	Urgent      bool
}

// A held direction must be reconsidered before it can pass its selected cell
// centre. Normal cadence otherwise retains its existing 180ms decision limit.
func (frame AdaptiveFrame) NeedsFreshDecision(memory AdaptiveMemory) bool {
	if frame.Urgent {
		return true
	}
	if !memory.WaypointValid || memory.Direction == "" {
		return false
	}
	if memory.GoalValid && frame.board.now-memory.ProgressUS >= adaptiveStallUS &&
		math.Abs(frame.board.self.X-memory.LastX)+math.Abs(frame.board.self.Y-memory.LastY) <= .04 {
		return true
	}
	distance := math.Abs(frame.board.self.X-float64(memory.Waypoint.X)) + math.Abs(frame.board.self.Y-float64(memory.Waypoint.Y))
	return distance <= float64(frame.board.self.Speed)*280_000/1_000_000_000
}

func (facts PreviewFacts) PrepareAdaptive(observation Observation) (AdaptiveFrame, error) {
	if !facts.valid || !facts.utility.Valid() || observation.AtUS < 0 || len(observation.Tiles) != adaptiveCells || len(observation.Bombs) > adaptiveCells {
		return AdaptiveFrame{}, ErrPreviewCompatibility
	}
	board := adaptiveBoard{facts: facts, now: observation.AtUS, sources: make([]adaptiveSource, 0, len(observation.Bombs))}
	if facts.utility.Definition().Version == StandardContextUtilityVersion && len(observation.Players) <= 4 {
		board.context = &actionContext{}
	}
	found := false
	maxPower := 1
	for _, player := range observation.Players {
		board.observeEvolution(player)
		if board.context != nil {
			board.context.observe(player, observation.Self)
		}
		if player.Name == observation.Self {
			board.self, found = player, true
		}
		// Pending sources outlive their owner. Dead participants' published
		// power remains relevant; missing power uses the whole arena bound.
		maxPower = max(maxPower, player.OrdinaryPowerCells)
		if player.OrdinaryPowerCells < 1 {
			board.foreignMissing = true
			maxPower = adaptiveWidth + adaptiveHeight
		}
	}
	if !found || board.self.Speed <= 0 || board.self.OrdinaryPowerCells < 1 || board.self.MaxHealth != 15 ||
		math.IsNaN(board.self.X) || math.IsNaN(board.self.Y) || math.IsInf(board.self.X, 0) || math.IsInf(board.self.Y, 0) {
		return AdaptiveFrame{}, ErrPreviewCompatibility
	}
	// The ordinary pool admits R2-D3 on the same combat stats as Joe. The
	// pinned preview/research loadout remains Joe.
	supportedCharacter := board.self.Character == "" || board.self.Character == "joe" ||
		(facts.ordinary && board.self.Character == "r2-d3")
	if !supportedCharacter {
		return AdaptiveFrame{}, ErrPreviewCompatibility
	}
	for _, item := range observation.Items {
		if item.Uses > 0 && !facts.ordinary {
			return AdaptiveFrame{}, ErrPreviewCompatibility
		}
	}
	board.start = Cell{X: resolveCell(board.self.X), Y: resolveCell(board.self.Y)}
	if !adaptiveInside(board.start) {
		return AdaptiveFrame{}, ErrPreviewCompatibility
	}
	for _, rival := range observation.Players {
		cell := Cell{X: resolveCell(rival.X), Y: resolveCell(rival.Y)}
		if rival.Alive && rival.Name != observation.Self && adaptiveInside(cell) {
			board.enemy[adaptiveIndex(cell)] = true
		}
	}
	for _, tile := range observation.Tiles {
		cell := Cell{X: tile.X, Y: tile.Y}
		if !adaptiveInside(cell) {
			return AdaptiveFrame{}, ErrPreviewCompatibility
		}
		index := adaptiveIndex(cell)
		if board.present[index] {
			return AdaptiveFrame{}, ErrPreviewCompatibility
		}
		board.present[index], board.tiles[index] = true, tile
		board.blocked[index] = !passable(tile.Kind)
		if facts.evolution != nil && tile.Kind == "crate" {
			board.evolutionCrates++
		}
	}
	if facts.utility.definition.Weights.AttackExitQualityWeight != 0 {
		board.exitEnemies = &adaptiveExitEnemies{}
		for _, p := range observation.Players {
			if p.Name == "" || p.Name == observation.Self || !p.Alive || p.Invulnerable || math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
				continue
			}
			cell := Cell{resolveCell(p.X), resolveCell(p.Y)}
			if !adaptiveInside(cell) {
				continue
			}
			index := adaptiveIndex(cell)
			if !board.enemy[index] {
				continue
			}
			if open, known := board.exitPhysicalCell(index); !known || !open {
				continue
			}
			if board.exitEnemies.count[index] == 0 {
				board.exitEnemies.cells = append(board.exitEnemies.cells, index)
			}
			board.exitEnemies.count[index]++
		}
	}
	board.prepareSpiral(observation.SpiralStartsAtUS)
	for _, cell := range observation.Fires {
		if adaptiveInside(cell) {
			board.fire[adaptiveIndex(cell)], board.blocked[adaptiveIndex(cell)] = true, true
		}
	}
	for _, cell := range observation.Mines {
		if adaptiveInside(cell) {
			board.mine[adaptiveIndex(cell)], board.blocked[adaptiveIndex(cell)] = true, true
		}
	}
	var dynamiteTerrain map[geometry.Cell]mapstate.CellKind
	for _, bomb := range observation.Bombs {
		cell := Cell{X: bomb.X, Y: bomb.Y}
		if !adaptiveInside(cell) {
			return AdaptiveFrame{}, ErrPreviewCompatibility
		}
		base := facts.definition.Ordinary.BaseRangeCells
		if bomb.Kind != "ordinary" {
			known := false
			for _, item := range facts.definition.Items {
				if item.Key == bomb.Kind && item.Charge != nil {
					base, known = item.Charge.BaseRangeCells, true
				}
			}
			if !known {
				return AdaptiveFrame{}, ErrPreviewCompatibility
			}
		}
		own := observation.SelfProfileID != "" && bomb.Owner == observation.SelfProfileID
		power := maxPower // foreign identity is unavailable: max public range + one policy reserve cell
		if own {
			power = board.self.OrdinaryPowerCells - facts.definition.Ordinary.BaseRangeCells
		}
		source := adaptiveSource{owner: bomb.Owner, kind: bomb.Kind, cell: cell, own: own, base: base, power: min(adaptiveWidth+adaptiveHeight, max(0, power))}
		if bomb.Kind == "dynamite" {
			source.base, source.power = blast.DynamiteRangeCells, 0
			if dynamiteTerrain == nil {
				dynamiteTerrain = make(map[geometry.Cell]mapstate.CellKind, len(observation.Tiles))
				for _, tile := range observation.Tiles {
					dynamiteTerrain[geometry.Cell{Col: int64(tile.X), Row: int64(tile.Y)}] = mapstate.CellKind(tile.Kind)
				}
			}
			origin := geometry.Cell{Col: int64(cell.X), Row: int64(cell.Y)}
			for _, hit := range blast.DynamiteCells(origin, source.base, dynamiteTerrain) {
				source.ray[adaptiveIndex(Cell{int(hit.Col), int(hit.Row)})] = true
			}
		} else {
			source.ray = board.makeRay(cell, min(adaptiveWidth+adaptiveHeight, base+source.power))
		}
		source.occupied = board.sourceOverlap(source, board.self.X, board.self.Y)
		board.sources = append(board.sources, source)
		board.bomb[adaptiveIndex(cell)] = true
	}
	board.foreignPublicMax = maxPower
	board.prepareRayConfinement(observation)
	urgent := !board.self.Alive || board.physicalRisk(board.self.X, board.self.Y) > 0 ||
		board.closing[adaptiveIndex(board.start)] <= observation.AtUS+adaptiveSpiralHorizonUS
	return AdaptiveFrame{board: board, observation: observation, Urgent: urgent}, nil
}

func (board *adaptiveBoard) prepareSpiral(startsAt int64) {
	if startsAt <= 0 {
		startsAt = board.facts.definition.Spiral.StartUS
	}
	index := int64(0)
	put := func(x, y int) {
		board.closing[y*adaptiveWidth+x] = startsAt + index*board.facts.definition.Spiral.IntervalUS
		index++
	}
	for left, top, right, bottom := 0, 0, adaptiveWidth-1, adaptiveHeight-1; left <= right && top <= bottom; {
		for x := left; x <= right; x++ {
			put(x, top)
		}
		for y := top + 1; y <= bottom; y++ {
			put(right, y)
		}
		if top < bottom {
			for x := right - 1; x >= left; x-- {
				put(x, bottom)
			}
		}
		if left < right {
			for y := bottom - 1; y > top; y-- {
				put(left, y)
			}
		}
		left++
		top++
		right--
		bottom--
	}
}

func (board *adaptiveBoard) makeRay(origin Cell, radius int) [adaptiveCells]bool {
	ray := [adaptiveCells]bool{}
	board.walkRay(origin, radius, func(index int) { ray[index] = true })
	return ray
}

// walkRay visits only the current bounded ray. Its work count includes inspected
// wall cells; walls never enter the ray, and the first crate enters then stops it.
func (board *adaptiveBoard) walkRay(origin Cell, radius int, visit func(int)) int {
	visits := 1
	visit(adaptiveIndex(origin))
	for _, direction := range directions {
		cell := origin
		for range radius {
			cell = advance(cell, direction)
			if !adaptiveInside(cell) {
				break
			}
			index := adaptiveIndex(cell)
			visits++
			kind := board.tiles[index].Kind
			if kind == "hard_wall" || kind == "deadly_wall" {
				break
			}
			visit(index)
			if kind == "crate" || kind == "destroying_crate" {
				break
			}
		}
	}
	return visits
}

func (board *adaptiveBoard) potential(index int) int {
	risk := 0
	for _, source := range board.sources {
		if source.ray[index] {
			risk++
		}
	}
	return risk
}

func (board *adaptiveBoard) physicalRisk(x, y float64) int {
	risk := 0
	for index := range adaptiveCells {
		cell := adaptiveCell(index)
		if math.Abs(x-float64(cell.X)) <= .75 && math.Abs(y-float64(cell.Y)) <= .75 {
			value := board.potential(index)
			if board.fire[index] || board.mine[index] || board.closing[index] <= board.now {
				value += adaptiveCells
			}
			risk = max(risk, value)
		}
	}
	return risk
}

type adaptiveRoutes struct {
	parent, depth [adaptiveCells]int
	visited       [adaptiveCells]bool
	order         []int
	visits        int
}

func (board *adaptiveBoard) routes(memory AdaptiveMemory, avoidPower bool) adaptiveRoutes {
	routes := adaptiveRoutes{order: make([]int, 0, adaptiveCells)}
	root := adaptiveIndex(board.start)
	routes.visited[root], routes.parent[root] = true, -1
	routes.order = append(routes.order, root)
	rotation := int(memory.RandomState % 4)
	for head := 0; head < len(routes.order); head++ {
		from := routes.order[head]
		routes.visits++
		for offset := range 4 {
			direction := directions[(offset+rotation)%4]
			cell := advance(adaptiveCell(from), direction)
			if !adaptiveInside(cell) {
				continue
			}
			next := adaptiveIndex(cell)
			if routes.visited[next] || board.blocked[next] || board.bomb[next] ||
				memory.BlockedValid && cell == memory.Blocked && board.now < memory.BlockedUntilUS {
				continue
			}
			if avoidPower && board.tiles[next].Bonus == "power" {
				continue
			}
			allowed := true
			for _, source := range board.sources {
				// Every source remains unknown-age. A ray can be left but never
				// entered/re-entered; the root also includes current physical overlap.
				occupied := source.ray[root] || source.occupied
				fromIn := source.ray[from] || from == root && occupied
				if source.ray[next] && (!occupied || !fromIn) {
					allowed = false
					break
				}
			}
			depth := routes.depth[from] + 1
			arrival := board.travelUS(depth, cell)
			if !allowed || board.now+arrival+adaptiveSpiralReserveUS >= board.closing[next] {
				continue
			}
			routes.visited[next], routes.parent[next], routes.depth[next] = true, from, depth
			routes.order = append(routes.order, next)
		}
	}
	return routes
}

func (board *adaptiveBoard) sourceOverlap(source adaptiveSource, x, y float64) bool {
	for index, danger := range source.ray {
		cell := adaptiveCell(index)
		if danger && math.Abs(x-float64(cell.X)) <= .75 && math.Abs(y-float64(cell.Y)) <= .75 {
			return true
		}
	}
	return false
}

func (board *adaptiveBoard) travelUS(depth int, target Cell) int64 {
	if depth == 0 {
		return 0
	}
	distance := float64(depth) + math.Abs(board.self.X-float64(board.start.X)) + math.Abs(board.self.Y-float64(board.start.Y))
	return int64(math.Ceil(distance*1_000_000_000/float64(board.self.Speed))) + int64(depth)*adaptiveStepReserveUS
}

func (routes *adaptiveRoutes) path(goal int) []Cell {
	path := make([]Cell, routes.depth[goal]+1)
	for index := len(path) - 1; index >= 0; index-- {
		path[index], goal = adaptiveCell(goal), routes.parent[goal]
	}
	return path
}

// validatePath checks exactly the selected path. Power is counted once per
// visible cell; no subset states or recursive re-search are materialized.
func (board *adaptiveBoard) validatePath(path []Cell, proposed *Cell) bool {
	return board.validatePathWithAudit(path, proposed, nil)
}

func (board *adaptiveBoard) validatePathWithAudit(path []Cell, proposed *Cell, detail *adaptivePathAudit) bool {
	if detail != nil {
		*detail = adaptivePathAudit{}
	}

	if board.audit != nil {
		board.audit.PathChecks++
		board.audit.PathCellChecks += len(path)
	}
	if len(path) == 0 {
		return false
	}
	gain := 0
	seen := [adaptiveCells]bool{}
	for _, cell := range path {
		index := adaptiveIndex(cell)
		if !seen[index] && board.tiles[index].Bonus == "power" {
			gain += board.facts.definition.Bonuses.PowerCells
			seen[index] = true
		}
	}
	if detail != nil {
		detail.gain = gain
	}
	sources := make([]adaptiveSource, len(board.sources))
	copy(sources, board.sources)
	for index := range sources {
		if sources[index].own && sources[index].kind != "dynamite" && gain > 0 {
			sources[index].ray = board.makeRay(sources[index].cell, min(adaptiveWidth+adaptiveHeight, sources[index].base+sources[index].power+gain))
		}
	}
	if proposed != nil {
		power := min(adaptiveWidth+adaptiveHeight, board.self.OrdinaryPowerCells) + min(adaptiveWidth+adaptiveHeight, gain)
		sources = append(sources, adaptiveSource{cell: *proposed, own: true, ray: board.makeRay(*proposed, min(adaptiveWidth+adaptiveHeight, power))})
	}
	if detail != nil {
		detail.sources = make([]adaptivePathSourceAudit, len(sources))
	}
	for sourceIndex, source := range sources {
		if board.audit != nil {
			board.audit.PathSourceChecks += len(path)
		}
		occupied := source.ray[adaptiveIndex(path[0])] || board.sourceOverlap(source, board.self.X, board.self.Y)
		left := !occupied
		lastIn := 0
		hasIn := false
		for index, cell := range path {
			in := source.ray[adaptiveIndex(cell)]
			if index > 0 && in && left {
				return false
			}
			if !in {
				left = true
			} else {
				lastIn = index
				hasIn = true
			}
		}
		if detail != nil {
			detail.sources[sourceIndex] = adaptivePathSourceAudit{occupied: occupied, hasIn: hasIn, lastIn: lastIn}
		}
		if source.ray[adaptiveIndex(path[len(path)-1])] {
			return false
		}
		if proposed != nil && sourceIndex == len(sources)-1 {
			// Clearing the last threatened centre requires another half cell to
			// clear the quarter-cell contact band. Deliver/tick reserve is separate.
			exitUS := board.travelUS(lastIn+1, path[lastIn+1])
			if exitUS+adaptiveDeliveryReserveUS >= board.facts.definition.Explosions.ReadinessUS {
				return false
			}
		}
	}
	horizon := adaptiveSpiralHorizonUS
	if proposed != nil {
		horizon = max(horizon, board.facts.definition.Explosions.ReadinessUS+board.facts.definition.Explosions.PulseUS+
			board.facts.definition.Ordinary.FireUS+adaptivePocketReserveUS)
	}
	for index, cell := range path {
		at := board.now + board.travelUS(index, cell) + adaptiveSpiralReserveUS
		if at >= board.closing[adaptiveIndex(cell)] {
			return false
		}
	}
	goal := adaptiveIndex(path[len(path)-1])
	valid := board.now+board.travelUS(len(path)-1, path[len(path)-1])+horizon+adaptiveSpiralReserveUS < board.closing[goal]
	if detail != nil {
		detail.complete = valid
	}
	return valid
}

func adaptiveInside(cell Cell) bool {
	return cell.X >= 0 && cell.Y >= 0 && cell.X < adaptiveWidth && cell.Y < adaptiveHeight
}
func adaptiveIndex(cell Cell) int { return cell.Y*adaptiveWidth + cell.X }
func adaptiveCell(index int) Cell { return Cell{X: index % adaptiveWidth, Y: index / adaptiveWidth} }
