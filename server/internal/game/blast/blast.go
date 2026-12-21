// Package blast resolves one already-selected simultaneous explosion group.
//
// The package is deliberately a pure prepared-data boundary. Its caller owns
// the match clock, map mutations, damage application, and result publication.
package blast

import (
	"errors"
	"math"
	"sort"
	"strconv"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

const (
	OrdinaryFireDurationUS int64 = 1_000_000
	DynamiteFireDurationUS int64 = 1_500_000
)

var (
	ErrInvalidTime   = errors.New("blast: invalid logical time")
	ErrInvalidArena  = errors.New("blast: invalid prepared arena")
	ErrInvalidSource = errors.New("blast: invalid explosion source")
)

// SourceKind determines the accepted fire duration of one already-selected
// source. Damage is deliberately absent: G06 resolves supplied damage input.
type SourceKind string

const (
	SourceOrdinaryBomb SourceKind = "ordinary_bomb"
	SourceDynamite     SourceKind = "dynamite"
)

// Source is prepared by the match world from an accepted selector result or a
// scheduled dynamite. RangeCells is the range at the supplied logical moment.
type Source struct {
	ID         string
	Kind       SourceKind
	Cell       geometry.Cell
	RangeCells int
}

// PreparedCell is the pre-group, public map fact relevant to ray traversal.
// A crate or stone remains a blocker for every source in the same Request.
type PreparedCell struct {
	Cell geometry.Cell
	Kind mapstate.CellKind
}

// PreparedArena is a complete zero-based rectangular snapshot. It contains no
// callbacks or mutable map handle; the caller applies Result afterwards.
type PreparedArena struct {
	WidthCells  int64
	HeightCells int64
	Cells       []PreparedCell
}

// Request identifies one group whose sources share AtUS and the same original
// PreparedArena. AtUS is signed match-relative microseconds.
type Request struct {
	GroupID string
	AtUS    int64
	Arena   PreparedArena
	Sources []Source
}

// Fire is one visible and dangerous area for a source. Cells are a full,
// deterministic set and ExpiresAtUS is an absolute logical time.
type Fire struct {
	ID          string
	SourceID    string
	Cells       []geometry.Cell
	ExpiresAtUS int64
}

// TileDestruction opens a crate or stone when the fire expires.
// SourceIDs records each same-group source that hit the original obstacle.
type TileDestruction struct {
	ID          string
	Cell        geometry.Cell
	SourceIDs   []string
	ExpiresAtUS int64
}

// Result contains only outputs for the world owner to apply. It never mutates
// Request, schedules work, or applies damage.
type Result struct {
	Fires        []Fire
	Destructions []TileDestruction
}

// Resolve calculates one already-selected simultaneous explosion group from a
// complete, pre-group arena snapshot. It does not mutate Request and leaves
// world mutation, timing, damage, and publication to its caller.
func Resolve(request Request) (Result, error) {
	if request.AtUS < 0 {
		return Result{}, ErrInvalidTime
	}
	if request.GroupID == "" {
		return Result{}, ErrInvalidSource
	}

	arena, err := preparedArena(request.Arena)
	if err != nil {
		return Result{}, err
	}
	sources, err := preparedSources(request.Sources, arena)
	if err != nil {
		return Result{}, err
	}

	fires := make([]Fire, 0, len(sources))
	destructions := make(map[geometry.Cell]*tileDestruction)
	for _, source := range sources {
		if source.Kind == SourceDynamite && arena[source.Cell] == mapstate.CellDeadlyWall {
			continue
		}
		expiresAtUS, ok := expiry(request.AtUS, source.Kind)
		if !ok {
			return Result{}, ErrInvalidTime
		}

		cells, obstacles := trace(source, arena)
		fires = append(fires, Fire{
			ID:          request.GroupID + "/fire/" + source.ID,
			SourceID:    source.ID,
			Cells:       cells,
			ExpiresAtUS: expiresAtUS,
		})
		for _, cell := range obstacles {
			destruction := destructions[cell]
			if destruction == nil {
				destruction = &tileDestruction{sourceIDs: make(map[string]struct{})}
				destructions[cell] = destruction
			}
			destruction.sourceIDs[source.ID] = struct{}{}
			if expiresAtUS > destruction.expiresAtUS {
				destruction.expiresAtUS = expiresAtUS
			}
		}
	}

	result := Result{
		Fires:        fires,
		Destructions: make([]TileDestruction, 0, len(destructions)),
	}
	for cell, destruction := range destructions {
		sourceIDs := make([]string, 0, len(destruction.sourceIDs))
		for sourceID := range destruction.sourceIDs {
			sourceIDs = append(sourceIDs, sourceID)
		}
		sort.Strings(sourceIDs)
		result.Destructions = append(result.Destructions, TileDestruction{
			ID:          destructionID(request.GroupID, cell),
			Cell:        cell,
			SourceIDs:   sourceIDs,
			ExpiresAtUS: destruction.expiresAtUS,
		})
	}
	sort.Slice(result.Destructions, func(left, right int) bool {
		return rowMajorLess(result.Destructions[left].Cell, result.Destructions[right].Cell)
	})
	return result, nil
}

type tileDestruction struct {
	sourceIDs   map[string]struct{}
	expiresAtUS int64
}

func preparedArena(input PreparedArena) (map[geometry.Cell]mapstate.CellKind, error) {
	if input.WidthCells <= 0 || input.HeightCells <= 0 || input.WidthCells > math.MaxInt64/input.HeightCells {
		return nil, ErrInvalidArena
	}
	wantCells := input.WidthCells * input.HeightCells
	if wantCells != int64(len(input.Cells)) {
		return nil, ErrInvalidArena
	}

	arena := make(map[geometry.Cell]mapstate.CellKind, len(input.Cells))
	for _, cell := range input.Cells {
		if cell.Cell.Col < 0 || cell.Cell.Col >= input.WidthCells || cell.Cell.Row < 0 || cell.Cell.Row >= input.HeightCells || !validCellKind(cell.Kind) {
			return nil, ErrInvalidArena
		}
		if _, duplicate := arena[cell.Cell]; duplicate {
			return nil, ErrInvalidArena
		}
		arena[cell.Cell] = cell.Kind
	}
	return arena, nil
}

func preparedSources(input []Source, arena map[geometry.Cell]mapstate.CellKind) ([]Source, error) {
	sources := append([]Source(nil), input...)
	seen := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		if source.ID == "" || source.RangeCells < 0 || !validSourceKind(source.Kind) {
			return nil, ErrInvalidSource
		}
		if _, duplicate := seen[source.ID]; duplicate {
			return nil, ErrInvalidSource
		}
		if _, exists := arena[source.Cell]; !exists {
			return nil, ErrInvalidSource
		}
		seen[source.ID] = struct{}{}
	}
	sort.Slice(sources, func(left, right int) bool { return sources[left].ID < sources[right].ID })
	return sources, nil
}

func validCellKind(kind mapstate.CellKind) bool {
	switch kind {
	case mapstate.CellFloor, mapstate.CellCrate, mapstate.CellHardWall, mapstate.CellDeadlyWall, mapstate.CellVisibleBonus:
		return true
	default:
		return false
	}
}

func validSourceKind(kind SourceKind) bool {
	return kind == SourceOrdinaryBomb || kind == SourceDynamite
}

func expiry(atUS int64, kind SourceKind) (int64, bool) {
	durationUS := OrdinaryFireDurationUS
	if kind == SourceDynamite {
		durationUS = DynamiteFireDurationUS
	}
	if atUS > math.MaxInt64-durationUS {
		return 0, false
	}
	return atUS + durationUS, true
}

var blastDirections = [...]geometry.Cell{{Row: -1}, {Col: -1}, {Col: 1}, {Row: 1}}

func trace(source Source, arena map[geometry.Cell]mapstate.CellKind) ([]geometry.Cell, []geometry.Cell) {
	seen := map[geometry.Cell]struct{}{source.Cell: {}}
	obstacles := make([]geometry.Cell, 0, 4)
	if source.Kind == SourceDynamite {
		for _, cell := range DynamiteCells(source.Cell, source.RangeCells, arena) {
			seen[cell] = struct{}{}
			if kind := arena[cell]; cell != source.Cell && (kind == mapstate.CellCrate || kind == mapstate.CellHardWall) {
				obstacles = append(obstacles, cell)
			}
		}
	} else {
		for _, direction := range blastDirections {
			current := source.Cell
			for steps := 0; steps < source.RangeCells; steps++ {
				next, ok := move(current, direction)
				if !ok {
					break
				}
				cell, exists := arena[next]
				if !exists || cell == mapstate.CellHardWall || cell == mapstate.CellDeadlyWall {
					break
				}
				seen[next] = struct{}{}
				current = next
				if cell == mapstate.CellCrate {
					obstacles = append(obstacles, next)
					break
				}
			}
		}
	}

	cells := make([]geometry.Cell, 0, len(seen))
	for cell := range seen {
		cells = append(cells, cell)
	}
	sort.Slice(cells, func(left, right int) bool { return rowMajorLess(cells[left], cells[right]) })
	sort.Slice(obstacles, func(left, right int) bool { return rowMajorLess(obstacles[left], obstacles[right]) })
	return cells, obstacles
}

func move(cell, direction geometry.Cell) (geometry.Cell, bool) {
	if direction.Col > 0 && cell.Col == math.MaxInt64 || direction.Col < 0 && cell.Col == math.MinInt64 || direction.Row > 0 && cell.Row == math.MaxInt64 || direction.Row < 0 && cell.Row == math.MinInt64 {
		return geometry.Cell{}, false
	}
	return geometry.Cell{Col: cell.Col + direction.Col, Row: cell.Row + direction.Row}, true
}

func rowMajorLess(left, right geometry.Cell) bool {
	return left.Row < right.Row || left.Row == right.Row && left.Col < right.Col
}

func destructionID(groupID string, cell geometry.Cell) string {
	return groupID + "/destroy/" + strconv.FormatInt(cell.Col, 10) + "," + strconv.FormatInt(cell.Row, 10)
}
