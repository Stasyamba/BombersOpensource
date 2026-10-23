// Package geometry defines the pure, integer grid primitives shared by world
// movement and contact resolution.
package geometry

import (
	"errors"
	"math"
	"math/bits"
	"sort"
)

const UnitsPerCell int64 = 40_000

const (
	halfCell           int64  = UnitsPerCell / 2
	fireBandOffset     int64  = UnitsPerCell * 3 / 4
	microsecondsPerSec uint64 = 1_000_000
)

var (
	ErrCoordinateRange  = errors.New("geometry: coordinate range")
	ErrInvalidGrid      = errors.New("geometry: invalid local grid")
	ErrInvalidDirection = errors.New("geometry: invalid direction")
	ErrInvalidTrace     = errors.New("geometry: invalid trace")
	ErrNotReached       = errors.New("geometry: distance not reached in elapsed time")
)

// Point is an exact coordinate in world units.
type Point struct {
	X int64
	Y int64
}

// Cell is a zero-based grid coordinate. Negative coordinates are allowed in a
// local view so geometry can be evaluated independently of an arena origin.
type Cell struct {
	Col int64
	Row int64
}

// Direction selects one axis and its sign. It deliberately has no diagonal
// value because geometry traverses one axis at a time.
type Direction uint8

const (
	Up Direction = iota + 1
	Down
	Left
	Right
)

// LocalGrid is a prepared rectangular, row-major local view. Passable has one
// entry for every cell; no callback or external lookup occurs while tracing.
type LocalGrid struct {
	Origin      Cell
	WidthCells  int64
	HeightCells int64
	Passable    []bool
}

// AxisMotion carries the exact rational motion available to one trace. The
// starting carry is the preserved numerator remainder in units·microseconds;
// it is in [0, 1_000_000). It is state supplied by G02, not a tick policy.
type AxisMotion struct {
	SpeedUnitsPerSecond int64
	ElapsedUS           int64
	StartingCarry       int64
}

// TraceRequest is one already-authorized axial path. Motion determines the
// integer path budget exactly. It selects no tick frequency or input transport
// policy.
type TraceRequest struct {
	Grid      LocalGrid
	Start     Point
	Direction Direction
	Motion    AxisMotion
	FireCells []Cell
}

// Contact records the exact threshold position and the first reached whole
// microsecond for a fire cell encountered along a trace.
type Contact struct {
	Cell     Cell
	AtUS     int64
	Position Point
}

// TraceResult preserves the unspent path when a blocking cell is encountered.
// FirstBlocker is nil when the requested path is fully traversed. NextCarry is
// only the next fractional numerator in [0, 1_000_000); Remaining is separate
// unspent whole distance and must not become future motion credit.
type TraceResult struct {
	Position     Point
	Travelled    int64
	Remaining    int64
	FirstBlocker *Cell
	Contacts     []Contact
	NextCarry    int64
}

// ResolveCell maps a point to the containing half-open cell.
func ResolveCell(point Point) Cell {
	return Cell{
		Col: coordinateCell(point.X),
		Row: coordinateCell(point.Y),
	}
}

// CellCenter returns the exact centre of a cell or a range error when a centre
// cannot be represented in int64 world units.
func CellCenter(cell Cell) (Point, error) {
	x, ok := multiplyCell(cell.Col)
	if !ok {
		return Point{}, ErrCoordinateRange
	}
	y, ok := multiplyCell(cell.Row)
	if !ok {
		return Point{}, ErrCoordinateRange
	}

	return Point{X: x, Y: y}, nil
}

// FireBand reports whether a point contacts fire in the stated cell under the
// accepted one-quarter entry and three-quarter exit boundary for this axis.
func FireBand(fire Cell, point Point, direction Direction) (bool, error) {
	axis, err := axisForDirection(point, direction)
	if err != nil {
		return false, err
	}

	center, err := CellCenter(fire)
	if err != nil {
		return false, err
	}
	fireAxis, err := axisForDirection(center, direction)
	if err != nil {
		return false, err
	}
	lower, ok := checkedAdd(fireAxis, -fireBandOffset)
	if !ok {
		return false, ErrCoordinateRange
	}
	upper, ok := checkedAdd(fireAxis, fireBandOffset)
	if !ok {
		return false, ErrCoordinateRange
	}

	return lower <= axis && axis <= upper, nil
}

// FirstReachedUS returns the first whole microsecond at which an exact motion
// reaches distance world units from its starting position. It preserves the
// starting carry and uses ceiling rounding without float conversion. It returns
// ErrNotReached when that distance is outside Motion.ElapsedUS.
func FirstReachedUS(motion AxisMotion, distance int64) (int64, error) {
	if err := validateMotion(motion); err != nil {
		return 0, err
	}
	if distance < 0 {
		return 0, ErrInvalidTrace
	}
	if distance == 0 {
		return 0, nil
	}

	targetHi, targetLo := bits.Mul64(uint64(distance), microsecondsPerSec)
	availableHi, availableLo := motionNumerator(motion)
	if compare128(targetHi, targetLo, availableHi, availableLo) > 0 {
		return 0, ErrNotReached
	}

	differenceHi, differenceLo := subtract128(targetHi, targetLo, uint64(motion.StartingCarry))
	quotient, remainder := bits.Div64(differenceHi, differenceLo, uint64(motion.SpeedUnitsPerSecond))
	if remainder != 0 {
		quotient++
	}

	return int64(quotient), nil
}

// TraceAxis traverses a prepared axial segment, inspecting each intermediate
// cell and recording contacts without clocks, I/O, locks, channels, or RNG.
func TraceAxis(request TraceRequest) (TraceResult, error) {
	if err := validateGrid(request.Grid); err != nil {
		return TraceResult{}, err
	}
	if !validDirection(request.Direction) {
		return TraceResult{}, ErrInvalidDirection
	}
	if err := validateMotion(request.Motion); err != nil {
		return TraceResult{}, err
	}

	budget, nextCarry, err := motionBudget(request.Motion)
	if err != nil {
		return TraceResult{}, err
	}
	current := ResolveCell(request.Start)
	if _, ok := gridIndex(request.Grid, current); !ok {
		return TraceResult{}, ErrInvalidGrid
	}

	travelled := budget
	var blocker *Cell
	for budget > 0 {
		boundary, representable, err := nextBoundary(current, request.Direction)
		if err != nil {
			return TraceResult{}, err
		}
		if !representable {
			if _, err := movePoint(request.Start, request.Direction, budget); err != nil {
				return TraceResult{}, err
			}
			break
		}

		crossDistance, err := distanceToCross(request.Start, boundary, request.Direction)
		if err != nil {
			return TraceResult{}, err
		}
		if budget < crossDistance {
			break
		}

		next, err := nextCell(current, request.Direction)
		if err != nil {
			return TraceResult{}, err
		}
		index, ok := gridIndex(request.Grid, next)
		if !ok {
			return TraceResult{}, ErrInvalidGrid
		}
		if !request.Grid.Passable[index] {
			travelled = crossDistance - 1
			blocked := next
			blocker = &blocked
			break
		}
		current = next
	}

	position, err := movePoint(request.Start, request.Direction, travelled)
	if err != nil {
		return TraceResult{}, err
	}
	contacts, err := traceContacts(request, travelled)
	if err != nil {
		return TraceResult{}, err
	}

	return TraceResult{
		Position:     position,
		Travelled:    travelled,
		Remaining:    budget - travelled,
		FirstBlocker: blocker,
		Contacts:     contacts,
		NextCarry:    nextCarry,
	}, nil
}

func coordinateCell(coordinate int64) int64 {
	quotient := coordinate / UnitsPerCell
	remainder := coordinate % UnitsPerCell
	if remainder < 0 {
		quotient--
		remainder += UnitsPerCell
	}
	if remainder >= halfCell {
		quotient++
	}
	return quotient
}

func multiplyCell(value int64) (int64, bool) {
	if value > math.MaxInt64/UnitsPerCell || value < math.MinInt64/UnitsPerCell {
		return 0, false
	}
	return value * UnitsPerCell, true
}

func axisForDirection(point Point, direction Direction) (int64, error) {
	switch direction {
	case Left, Right:
		return point.X, nil
	case Up, Down:
		return point.Y, nil
	default:
		return 0, ErrInvalidDirection
	}
}

func validDirection(direction Direction) bool {
	return direction == Up || direction == Down || direction == Left || direction == Right
}

func validateMotion(motion AxisMotion) error {
	if motion.SpeedUnitsPerSecond <= 0 || motion.ElapsedUS < 0 || motion.StartingCarry < 0 || motion.StartingCarry >= int64(microsecondsPerSec) {
		return ErrInvalidTrace
	}
	return nil
}

func motionNumerator(motion AxisMotion) (uint64, uint64) {
	hi, lo := bits.Mul64(uint64(motion.SpeedUnitsPerSecond), uint64(motion.ElapsedUS))
	lo, carry := bits.Add64(lo, uint64(motion.StartingCarry), 0)
	return hi + carry, lo
}

func motionBudget(motion AxisMotion) (int64, int64, error) {
	hi, lo := motionNumerator(motion)
	maxHi, maxLo := bits.Mul64(uint64(math.MaxInt64), microsecondsPerSec)
	maxLo, carry := bits.Add64(maxLo, microsecondsPerSec-1, 0)
	maxHi += carry
	if compare128(hi, lo, maxHi, maxLo) > 0 {
		return 0, 0, ErrInvalidTrace
	}

	budget, carry := bits.Div64(hi, lo, microsecondsPerSec)
	return int64(budget), int64(carry), nil
}

func compare128(leftHi, leftLo, rightHi, rightLo uint64) int {
	if leftHi < rightHi {
		return -1
	}
	if leftHi > rightHi {
		return 1
	}
	if leftLo < rightLo {
		return -1
	}
	if leftLo > rightLo {
		return 1
	}
	return 0
}

func subtract128(hi, lo, value uint64) (uint64, uint64) {
	lo, borrow := bits.Sub64(lo, value, 0)
	hi, _ = bits.Sub64(hi, 0, borrow)
	return hi, lo
}

func validateGrid(grid LocalGrid) error {
	if grid.WidthCells <= 0 || grid.HeightCells <= 0 || grid.WidthCells > math.MaxInt64/grid.HeightCells {
		return ErrInvalidGrid
	}
	if grid.WidthCells*grid.HeightCells != int64(len(grid.Passable)) {
		return ErrInvalidGrid
	}
	if _, ok := checkedAdd(grid.Origin.Col, grid.WidthCells-1); !ok {
		return ErrInvalidGrid
	}
	if _, ok := checkedAdd(grid.Origin.Row, grid.HeightCells-1); !ok {
		return ErrInvalidGrid
	}
	return nil
}

func gridIndex(grid LocalGrid, cell Cell) (int, bool) {
	lastCol, _ := checkedAdd(grid.Origin.Col, grid.WidthCells-1)
	lastRow, _ := checkedAdd(grid.Origin.Row, grid.HeightCells-1)
	if cell.Col < grid.Origin.Col || cell.Col > lastCol || cell.Row < grid.Origin.Row || cell.Row > lastRow {
		return 0, false
	}

	column := cell.Col - grid.Origin.Col
	row := cell.Row - grid.Origin.Row
	return int(row*grid.WidthCells + column), true
}

func nextCell(cell Cell, direction Direction) (Cell, error) {
	switch direction {
	case Up:
		row, ok := checkedAdd(cell.Row, -1)
		if !ok {
			return Cell{}, ErrCoordinateRange
		}
		return Cell{Col: cell.Col, Row: row}, nil
	case Down:
		row, ok := checkedAdd(cell.Row, 1)
		if !ok {
			return Cell{}, ErrCoordinateRange
		}
		return Cell{Col: cell.Col, Row: row}, nil
	case Left:
		column, ok := checkedAdd(cell.Col, -1)
		if !ok {
			return Cell{}, ErrCoordinateRange
		}
		return Cell{Col: column, Row: cell.Row}, nil
	case Right:
		column, ok := checkedAdd(cell.Col, 1)
		if !ok {
			return Cell{}, ErrCoordinateRange
		}
		return Cell{Col: column, Row: cell.Row}, nil
	default:
		return Cell{}, ErrInvalidDirection
	}
}

func nextBoundary(cell Cell, direction Direction) (int64, bool, error) {
	center, err := CellCenter(cell)
	if err != nil {
		return 0, false, err
	}
	axis, err := axisForDirection(center, direction)
	if err != nil {
		return 0, false, err
	}
	offset := halfCell
	if direction == Up || direction == Left {
		offset = -halfCell
	}
	boundary, ok := checkedAdd(axis, offset)
	return boundary, ok, nil
}

func distanceToCross(start Point, boundary int64, direction Direction) (int64, error) {
	axis, err := axisForDirection(start, direction)
	if err != nil {
		return 0, err
	}
	switch direction {
	case Right, Down:
		if boundary <= axis {
			return 0, ErrCoordinateRange
		}
		return boundary - axis, nil
	case Left, Up:
		if boundary > axis {
			return 0, ErrCoordinateRange
		}
		if axis-boundary == math.MaxInt64 {
			return 0, ErrCoordinateRange
		}
		return axis - boundary + 1, nil
	default:
		return 0, ErrInvalidDirection
	}
}

func movePoint(start Point, direction Direction, distance int64) (Point, error) {
	if distance < 0 {
		return Point{}, ErrInvalidTrace
	}
	point := start
	var (
		coordinate int64
		ok         bool
	)
	switch direction {
	case Right:
		coordinate, ok = checkedAdd(start.X, distance)
		point.X = coordinate
	case Down:
		coordinate, ok = checkedAdd(start.Y, distance)
		point.Y = coordinate
	case Left:
		coordinate, ok = checkedAdd(start.X, -distance)
		point.X = coordinate
	case Up:
		coordinate, ok = checkedAdd(start.Y, -distance)
		point.Y = coordinate
	default:
		return Point{}, ErrInvalidDirection
	}
	if !ok {
		return Point{}, ErrCoordinateRange
	}
	return point, nil
}

func checkedAdd(left, right int64) (int64, bool) {
	if right > 0 && left > math.MaxInt64-right {
		return 0, false
	}
	if right < 0 && left < math.MinInt64-right {
		return 0, false
	}
	return left + right, true
}

type contactCandidate struct {
	contact  Contact
	distance int64
}

func traceContacts(request TraceRequest, travelled int64) ([]Contact, error) {
	contacts := make([]contactCandidate, 0, len(request.FireCells))
	seen := make(map[Cell]struct{}, len(request.FireCells))
	pathCell := ResolveCell(request.Start)
	for _, fire := range request.FireCells {
		if _, duplicate := seen[fire]; duplicate {
			continue
		}
		seen[fire] = struct{}{}
		if !sharesPathAxis(pathCell, fire, request.Direction) {
			continue
		}

		entry, err := fireEntry(fire, request.Direction)
		if err != nil {
			return nil, err
		}
		distance, ahead, err := pathDistance(request.Start, entry, request.Direction)
		if err != nil {
			return nil, err
		}
		position := request.Start
		if !ahead {
			inside, err := FireBand(fire, request.Start, request.Direction)
			if err != nil {
				return nil, err
			}
			if !inside {
				continue
			}
			distance = 0
		} else {
			if distance > travelled {
				continue
			}
			position, err = movePoint(request.Start, request.Direction, distance)
			if err != nil {
				return nil, err
			}
		}

		atUS, err := FirstReachedUS(request.Motion, distance)
		if err != nil {
			return nil, err
		}
		contacts = append(contacts, contactCandidate{
			contact:  Contact{Cell: fire, AtUS: atUS, Position: position},
			distance: distance,
		})
	}

	sort.Slice(contacts, func(left, right int) bool {
		if contacts[left].distance != contacts[right].distance {
			return contacts[left].distance < contacts[right].distance
		}
		return beforeOnPath(contacts[left].contact.Cell, contacts[right].contact.Cell, request.Direction)
	})
	result := make([]Contact, 0, len(contacts))
	for _, candidate := range contacts {
		result = append(result, candidate.contact)
	}
	return result, nil
}

func beforeOnPath(left, right Cell, direction Direction) bool {
	switch direction {
	case Right:
		if left.Col != right.Col {
			return left.Col < right.Col
		}
		return left.Row < right.Row
	case Left:
		if left.Col != right.Col {
			return left.Col > right.Col
		}
		return left.Row > right.Row
	case Down:
		if left.Row != right.Row {
			return left.Row < right.Row
		}
		return left.Col < right.Col
	case Up:
		if left.Row != right.Row {
			return left.Row > right.Row
		}
		return left.Col > right.Col
	default:
		return false
	}
}

func sharesPathAxis(path Cell, fire Cell, direction Direction) bool {
	switch direction {
	case Left, Right:
		return path.Row == fire.Row
	case Up, Down:
		return path.Col == fire.Col
	default:
		return false
	}
}

func fireEntry(fire Cell, direction Direction) (int64, error) {
	center, err := CellCenter(fire)
	if err != nil {
		return 0, err
	}
	axis, err := axisForDirection(center, direction)
	if err != nil {
		return 0, err
	}
	offset := -fireBandOffset
	if direction == Up || direction == Left {
		offset = fireBandOffset
	}
	entry, ok := checkedAdd(axis, offset)
	if !ok {
		return 0, ErrCoordinateRange
	}
	return entry, nil
}

func pathDistance(start Point, target int64, direction Direction) (int64, bool, error) {
	axis, err := axisForDirection(start, direction)
	if err != nil {
		return 0, false, err
	}
	switch direction {
	case Right, Down:
		if target < axis {
			return 0, false, nil
		}
		return target - axis, true, nil
	case Left, Up:
		if target > axis {
			return 0, false, nil
		}
		return axis - target, true, nil
	default:
		return 0, false, ErrInvalidDirection
	}
}
