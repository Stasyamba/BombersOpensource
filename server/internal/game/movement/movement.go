// Package movement defines the pure motion contract for a single hero.
package movement

import (
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

var ErrInvalidInput = errors.New("movement: invalid input")

var ErrInvalidAdvance = errors.New("movement: invalid advance request")

// MaxHeldDirections is the accepted limit for simultaneous cardinal holds. A
// third distinct press is ignored and leaves the existing priority unchanged.
const MaxHeldDirections = 2

// State is the complete per-hero motion state carried between pure calls.
// Held is ordered from oldest to newest press; the newest entry has priority.
// EscapeCells contains only bomb cells the hero may leave, never re-enter.
type State struct {
	Position    geometry.Point
	Carry       int64
	Held        []geometry.Direction
	EscapeCells []geometry.Cell
}

// InputAction changes one normalized held direction. Pressing an already held
// direction must not duplicate it or change its priority. A third distinct
// held direction is ignored under MaxHeldDirections.
type InputAction struct {
	Direction geometry.Direction
	Pressed   bool
}

// BlockerChange changes one local-grid cell's movement occupancy at an exact
// microsecond from the start of Advance. The complete request is finite and
// contains no callback into the world or map owner.
type BlockerChange struct {
	AtUS    int64
	Cell    geometry.Cell
	Blocked bool
}

// AdvanceRequest supplies the authoritative current speed, a prepared local
// passability snapshot, and every dynamic blocker relevant during this finite
// motion interval. It is not a network command or world-tick format.
type AdvanceRequest struct {
	State               State
	Grid                geometry.LocalGrid
	SpeedUnitsPerSecond int64
	ElapsedUS           int64
	Blockers            []BlockerChange
}

// Segment is one actually travelled axial part of a result. Its times are
// relative to the owning AdvanceRequest and include both endpoints.
type Segment struct {
	FromUS    int64
	ToUS      int64
	From      geometry.Point
	To        geometry.Point
	Direction geometry.Direction
}

// AdvanceResult reports the state after the whole requested interval and the
// axial path that was actually travelled. It never grants unspent blocked time
// to a later call.
type AdvanceResult struct {
	State    State
	Segments []Segment
}

// ApplyInput updates one held-direction transition without clocks, I/O,
// callbacks, locks, channels, random choice, or world ownership.
func ApplyInput(state State, action InputAction) (State, error) {
	if !validDirection(action.Direction) {
		return State{}, ErrInvalidInput
	}
	if err := validateHeld(state.Held); err != nil {
		return State{}, ErrInvalidInput
	}

	next := cloneState(state)
	index := directionIndex(next.Held, action.Direction)
	if action.Pressed {
		if index >= 0 || len(next.Held) == MaxHeldDirections {
			return next, nil
		}
		next.Held = append(next.Held, action.Direction)
		return next, nil
	}
	if index < 0 {
		return next, nil
	}

	next.Held = append(next.Held[:index:index], next.Held[index+1:]...)
	return next, nil
}

// Advance applies one finite pure movement interval against the supplied local
// grid and timed blocker changes.
func Advance(request AdvanceRequest) (AdvanceResult, error) {
	if err := validateRequest(request); err != nil {
		return AdvanceResult{}, ErrInvalidAdvance
	}

	state := cloneState(request.State)
	grid := cloneGrid(request.Grid)
	segments := make([]Segment, 0, 2)
	changeIndex := 0
	var plan *assistPlan
	for nowUS := int64(0); nowUS < request.ElapsedUS; {
		for changeIndex < len(request.Blockers) && request.Blockers[changeIndex].AtUS == nowUS {
			setBlocked(&grid, request.Blockers[changeIndex])
			changeIndex++
		}

		nextUS := request.ElapsedUS
		if changeIndex < len(request.Blockers) {
			nextUS = request.Blockers[changeIndex].AtUS
		}
		state, segments, plan = advanceInterval(state, grid, request.SpeedUnitsPerSecond, nowUS, nextUS-nowUS, segments, plan)
		nowUS = nextUS
	}
	for changeIndex < len(request.Blockers) && request.Blockers[changeIndex].AtUS == request.ElapsedUS {
		setBlocked(&grid, request.Blockers[changeIndex])
		changeIndex++
	}

	state.EscapeCells = remainingEscapeCells(state.Position, state.EscapeCells)
	return AdvanceResult{State: state, Segments: segments}, nil
}

func advanceInterval(state State, grid geometry.LocalGrid, speed, fromUS, elapsedUS int64, segments []Segment, plan *assistPlan) (State, []Segment, *assistPlan) {
	if elapsedUS <= 0 {
		return state, segments, plan
	}
	if plan != nil {
		return advancePlannedAssist(state, grid, speed, fromUS, elapsedUS, segments, plan)
	}
	direction, target, needsAssist, ok := nextRoute(state.Position, state.Held, grid)
	if !ok {
		return state, segments, nil
	}

	motion := geometry.AxisMotion{
		SpeedUnitsPerSecond: speed,
		ElapsedUS:           elapsedUS,
		StartingCarry:       state.Carry,
	}
	if !needsAssist {
		state, segments = traceInterval(state, grid, direction, motion, fromUS, segments)
		return state, segments, nil
	}
	return advancePlannedAssist(state, grid, speed, fromUS, elapsedUS, segments, &assistPlan{direction: direction, target: target})
}

type assistPlan struct {
	direction geometry.Direction
	target    geometry.Point
}

func advancePlannedAssist(state State, grid geometry.LocalGrid, speed, fromUS, elapsedUS int64, segments []Segment, plan *assistPlan) (State, []Segment, *assistPlan) {
	motion := geometry.AxisMotion{
		SpeedUnitsPerSecond: speed,
		ElapsedUS:           elapsedUS,
		StartingCarry:       state.Carry,
	}
	distance := axisDistance(state.Position, plan.target, plan.direction)
	reachUS, err := geometry.FirstReachedUS(motion, distance)
	if err != nil || reachUS > elapsedUS {
		state, segments, blocked := traceIntervalStatus(state, grid, plan.direction, motion, fromUS, segments)
		if blocked {
			return state, segments, nil
		}
		return state, segments, plan
	}

	assistMotion := motion
	assistMotion.ElapsedUS = reachUS
	trace, err := geometry.TraceAxis(geometry.TraceRequest{
		Grid:      grid,
		Start:     state.Position,
		Direction: plan.direction,
		Motion:    assistMotion,
	})
	if err != nil || trace.FirstBlocker != nil {
		state, segments, _ = traceIntervalStatus(state, grid, plan.direction, motion, fromUS, segments)
		return state, segments, nil
	}

	toUS := fromUS + reachUS
	segments = appendSegment(segments, Segment{
		FromUS:    fromUS,
		ToUS:      toUS,
		From:      state.Position,
		To:        plan.target,
		Direction: plan.direction,
	})
	state.Position = plan.target
	state.Carry = trace.NextCarry
	return advanceInterval(state, grid, speed, toUS, elapsedUS-reachUS, segments, nil)
}

func traceInterval(state State, grid geometry.LocalGrid, direction geometry.Direction, motion geometry.AxisMotion, fromUS int64, segments []Segment) (State, []Segment) {
	state, segments, _ = traceIntervalStatus(state, grid, direction, motion, fromUS, segments)
	return state, segments
}

func traceIntervalStatus(state State, grid geometry.LocalGrid, direction geometry.Direction, motion geometry.AxisMotion, fromUS int64, segments []Segment) (State, []Segment, bool) {
	trace, err := traceHeroAxis(geometry.TraceRequest{
		Grid:      grid,
		Start:     state.Position,
		Direction: direction,
		Motion:    motion,
	})
	if err != nil {
		return state, segments, true
	}

	toUS := fromUS + motion.ElapsedUS
	nextCarry := trace.NextCarry
	if trace.FirstBlocker != nil && trace.Travelled > 0 {
		if reachedUS, err := geometry.FirstReachedUS(motion, trace.Travelled); err == nil {
			toUS = fromUS + reachedUS
			traversedMotion := motion
			traversedMotion.ElapsedUS = reachedUS
			if traversed, err := geometry.TraceAxis(geometry.TraceRequest{
				Grid:      grid,
				Start:     state.Position,
				Direction: direction,
				Motion:    traversedMotion,
			}); err == nil {
				nextCarry = traversed.NextCarry
			}
		}
	} else if trace.FirstBlocker != nil {
		nextCarry = state.Carry
	}
	segments = appendSegment(segments, Segment{
		FromUS:    fromUS,
		ToUS:      toUS,
		From:      state.Position,
		To:        trace.Position,
		Direction: direction,
	})
	state.Position = trace.Position
	state.Carry = nextCarry
	return state, segments, trace.FirstBlocker != nil
}

// The geometric trace follows a point. A hero must stop at the last free
// cell's centre, as MapCoords.step* does in the original client; otherwise
// half of its cell-sized body enters the next wall or leaves the arena.
func traceHeroAxis(request geometry.TraceRequest) (geometry.TraceResult, error) {
	cell := geometry.ResolveCell(request.Start)
	blocked := directDestination(request.Start, request.Direction)
	for passable(request.Grid, blocked) {
		cell = blocked
		switch request.Direction {
		case geometry.Up:
			blocked.Row--
		case geometry.Down:
			blocked.Row++
		case geometry.Left:
			blocked.Col--
		case geometry.Right:
			blocked.Col++
		}
	}
	centre, err := geometry.CellCenter(cell)
	if err != nil {
		return geometry.TraceResult{}, err
	}
	target := request.Start
	if request.Direction == geometry.Left || request.Direction == geometry.Right {
		target.X = centre.X
	} else {
		target.Y = centre.Y
	}
	distance := axisDistance(request.Start, target, request.Direction)
	behind := request.Direction == geometry.Right && target.X < request.Start.X ||
		request.Direction == geometry.Left && target.X > request.Start.X ||
		request.Direction == geometry.Down && target.Y < request.Start.Y ||
		request.Direction == geometry.Up && target.Y > request.Start.Y
	if behind {
		// An obstacle may have appeared while the hero was already offset.
		// Do not teleport it backwards; only prevent deeper penetration.
		distance, target = 0, request.Start
	}
	reachedUS, err := geometry.FirstReachedUS(request.Motion, distance)
	if err != nil || reachedUS > request.Motion.ElapsedUS {
		return geometry.TraceAxis(request)
	}
	request.Motion.ElapsedUS = reachedUS
	trace, err := geometry.TraceAxis(request)
	if err != nil {
		return geometry.TraceResult{}, err
	}
	trace.Position, trace.Travelled, trace.FirstBlocker = target, distance, &blocked
	return trace, nil
}

func nextRoute(position geometry.Point, held []geometry.Direction, grid geometry.LocalGrid) (geometry.Direction, geometry.Point, bool, bool) {
	if len(held) == 0 {
		return 0, geometry.Point{}, false, false
	}
	intent := held[len(held)-1]
	if alignedToIntentAxis(position, intent) {
		if len(held) > 1 && perpendicular(held[len(held)-2], intent) && !passable(grid, directDestination(position, intent)) {
			return 0, geometry.Point{}, false, false
		}
		return intent, geometry.Point{}, false, true
	}

	candidates := assistCandidates(position, intent)
	chosen := assistCandidate{}
	found := false
	for _, candidate := range candidates {
		if !candidateAvailable(position, grid, candidate) {
			continue
		}
		if !found || candidate.distance < chosen.distance || candidate.distance == chosen.distance && candidate.preferred {
			chosen = candidate
			found = true
		}
	}
	if !found {
		return 0, geometry.Point{}, false, false
	}
	return chosen.direction, chosen.target, true, true
}

type assistCandidate struct {
	direction   geometry.Direction
	target      geometry.Point
	destination geometry.Cell
	distance    int64
	preferred   bool
}

func assistCandidates(position geometry.Point, intent geometry.Direction) []assistCandidate {
	current := geometry.ResolveCell(position)
	if intent == geometry.Up || intent == geometry.Down {
		lower := floorCellAxis(position.X)
		upper := lower + 1
		row := current.Row
		if intent == geometry.Up {
			row--
		} else {
			row++
		}
		return horizontalCandidates(position, lower, upper, row)
	}

	lower := floorCellAxis(position.Y)
	upper := lower + 1
	column := current.Col
	if intent == geometry.Left {
		column--
	} else {
		column++
	}
	return verticalCandidates(position, lower, upper, column)
}

func horizontalCandidates(position geometry.Point, lower, upper, destinationRow int64) []assistCandidate {
	lowerPoint, lowerErr := geometry.CellCenter(geometry.Cell{Col: lower})
	upperPoint, upperErr := geometry.CellCenter(geometry.Cell{Col: upper})
	if lowerErr != nil || upperErr != nil {
		return nil
	}
	return []assistCandidate{
		{
			direction:   geometry.Left,
			target:      geometry.Point{X: lowerPoint.X, Y: position.Y},
			destination: geometry.Cell{Col: lower, Row: destinationRow},
			distance:    axisDifference(position.X, lowerPoint.X),
		},
		{
			direction:   geometry.Right,
			target:      geometry.Point{X: upperPoint.X, Y: position.Y},
			destination: geometry.Cell{Col: upper, Row: destinationRow},
			distance:    axisDifference(position.X, upperPoint.X),
			preferred:   true,
		},
	}
}

func verticalCandidates(position geometry.Point, lower, upper, destinationColumn int64) []assistCandidate {
	lowerPoint, lowerErr := geometry.CellCenter(geometry.Cell{Row: lower})
	upperPoint, upperErr := geometry.CellCenter(geometry.Cell{Row: upper})
	if lowerErr != nil || upperErr != nil {
		return nil
	}
	return []assistCandidate{
		{
			direction:   geometry.Up,
			target:      geometry.Point{X: position.X, Y: lowerPoint.Y},
			destination: geometry.Cell{Col: destinationColumn, Row: lower},
			distance:    axisDifference(position.Y, lowerPoint.Y),
		},
		{
			direction:   geometry.Down,
			target:      geometry.Point{X: position.X, Y: upperPoint.Y},
			destination: geometry.Cell{Col: destinationColumn, Row: upper},
			distance:    axisDifference(position.Y, upperPoint.Y),
			preferred:   true,
		},
	}
}

func candidateAvailable(position geometry.Point, grid geometry.LocalGrid, candidate assistCandidate) bool {
	if !passable(grid, candidate.destination) {
		return false
	}
	return geometry.ResolveCell(position) == geometry.ResolveCell(candidate.target) || passable(grid, geometry.ResolveCell(candidate.target))
}

func directDestination(position geometry.Point, direction geometry.Direction) geometry.Cell {
	cell := geometry.ResolveCell(position)
	switch direction {
	case geometry.Up:
		cell.Row--
	case geometry.Down:
		cell.Row++
	case geometry.Left:
		cell.Col--
	case geometry.Right:
		cell.Col++
	}
	return cell
}

func perpendicular(left, right geometry.Direction) bool {
	leftVertical := left == geometry.Up || left == geometry.Down
	rightVertical := right == geometry.Up || right == geometry.Down
	return leftVertical != rightVertical
}

func validateRequest(request AdvanceRequest) error {
	if request.SpeedUnitsPerSecond <= 0 || request.ElapsedUS < 0 || request.State.Carry < 0 || request.State.Carry >= 1_000_000 {
		return ErrInvalidAdvance
	}
	if err := validateHeld(request.State.Held); err != nil {
		return ErrInvalidAdvance
	}
	if _, err := geometry.TraceAxis(geometry.TraceRequest{
		Grid:      request.Grid,
		Start:     request.State.Position,
		Direction: geometry.Right,
		Motion: geometry.AxisMotion{
			SpeedUnitsPerSecond: request.SpeedUnitsPerSecond,
			StartingCarry:       request.State.Carry,
		},
	}); err != nil {
		return ErrInvalidAdvance
	}

	previousUS := int64(-1)
	for _, change := range request.Blockers {
		if change.AtUS < previousUS || change.AtUS < 0 || change.AtUS > request.ElapsedUS || !insideGrid(request.Grid, change.Cell) {
			return ErrInvalidAdvance
		}
		previousUS = change.AtUS
	}
	return nil
}

func validateHeld(held []geometry.Direction) error {
	if len(held) > MaxHeldDirections {
		return ErrInvalidInput
	}
	for index, direction := range held {
		if !validDirection(direction) || directionIndex(held[:index], direction) >= 0 {
			return ErrInvalidInput
		}
	}
	return nil
}

func validDirection(direction geometry.Direction) bool {
	return direction == geometry.Up || direction == geometry.Down || direction == geometry.Left || direction == geometry.Right
}

func directionIndex(held []geometry.Direction, wanted geometry.Direction) int {
	for index, direction := range held {
		if direction == wanted {
			return index
		}
	}
	return -1
}

func cloneState(state State) State {
	state.Held = append([]geometry.Direction(nil), state.Held...)
	state.EscapeCells = append([]geometry.Cell(nil), state.EscapeCells...)
	return state
}

func cloneGrid(grid geometry.LocalGrid) geometry.LocalGrid {
	grid.Passable = append([]bool(nil), grid.Passable...)
	return grid
}

func setBlocked(grid *geometry.LocalGrid, change BlockerChange) {
	index, _ := gridCellIndex(*grid, change.Cell)
	grid.Passable[index] = !change.Blocked
}

func passable(grid geometry.LocalGrid, cell geometry.Cell) bool {
	index, ok := gridCellIndex(grid, cell)
	return ok && grid.Passable[index]
}

func insideGrid(grid geometry.LocalGrid, cell geometry.Cell) bool {
	_, ok := gridCellIndex(grid, cell)
	return ok
}

func gridCellIndex(grid geometry.LocalGrid, cell geometry.Cell) (int, bool) {
	if cell.Col < grid.Origin.Col || cell.Row < grid.Origin.Row {
		return 0, false
	}
	column := cell.Col - grid.Origin.Col
	row := cell.Row - grid.Origin.Row
	if column >= grid.WidthCells || row >= grid.HeightCells {
		return 0, false
	}
	return int(row*grid.WidthCells + column), true
}

func alignedToIntentAxis(position geometry.Point, intent geometry.Direction) bool {
	axis := position.X
	if intent == geometry.Left || intent == geometry.Right {
		axis = position.Y
	}
	return axis%geometry.UnitsPerCell == 0
}

func floorCellAxis(axis int64) int64 {
	quotient := axis / geometry.UnitsPerCell
	if axis < 0 && axis%geometry.UnitsPerCell != 0 {
		quotient--
	}
	return quotient
}

func axisDifference(left, right int64) int64 {
	if left >= right {
		return left - right
	}
	return right - left
}

func axisDistance(position, target geometry.Point, direction geometry.Direction) int64 {
	if direction == geometry.Left || direction == geometry.Right {
		return axisDifference(position.X, target.X)
	}
	return axisDifference(position.Y, target.Y)
}

func appendSegment(segments []Segment, segment Segment) []Segment {
	if segment.From == segment.To {
		return segments
	}
	if len(segments) > 0 {
		previous := &segments[len(segments)-1]
		if previous.Direction == segment.Direction && previous.ToUS == segment.FromUS && previous.To == segment.From {
			previous.ToUS = segment.ToUS
			previous.To = segment.To
			return segments
		}
	}
	return append(segments, segment)
}

func remainingEscapeCells(position geometry.Point, escapeCells []geometry.Cell) []geometry.Cell {
	current := geometry.ResolveCell(position)
	remaining := make([]geometry.Cell, 0, len(escapeCells))
	for _, escape := range escapeCells {
		if escape == current {
			remaining = append(remaining, escape)
		}
	}
	if len(remaining) == 0 {
		return nil
	}
	return remaining
}
