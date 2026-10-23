// Package spiral schedules the arena cells claimed by sudden death.
//
// The scheduler has no clock or world loop. Callers advance it with
// match-relative logical microseconds, apply returned cells through mapstate,
// and pass terminal events to the later result resolver.
package spiral

import (
	"errors"
	"math"
	"math/bits"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

const (
	StartDelayUS int64 = 90_000_000
	IntervalUS   int64 = 1_250_000
)

var (
	ErrInvalidGeometry = errors.New("spiral: invalid geometry")
	ErrInvalidTime     = errors.New("spiral: invalid logical time")
)

// Config is the complete arena geometry needed to calculate a clockwise path.
// Dimensions are measured in cells.
type Config struct {
	WidthCells  int64
	HeightCells int64
}

// Event claims one cell permanently at its explicit match-relative time.
// Terminal distinguishes sudden-death elimination from ordinary damage: later
// G12/G13 resolution must not use ordinary-damage immunity for this event.
type Event struct {
	Cell         geometry.Cell
	AppearedAtUS int64
	Terminal     bool
}

// Scheduler owns one match's independent sudden-death progress.
type Scheduler struct {
	widthCells  int64
	heightCells int64
	nextIndex   int64
	lastTimeUS  int64
}

// New constructs a scheduler for one match. Non-positive dimensions return
// ErrInvalidGeometry and no scheduler.
func New(config Config) (*Scheduler, error) {
	if config.WidthCells <= 0 || config.HeightCells <= 0 {
		return nil, ErrInvalidGeometry
	}

	return &Scheduler{
		widthCells:  config.WidthCells,
		heightCells: config.HeightCells,
	}, nil
}

// AdvanceTo returns every cell due at or before nowUS, in route order. A
// negative or decreasing time returns ErrInvalidTime and changes no progress.
func (scheduler *Scheduler) AdvanceTo(nowUS int64) ([]Event, error) {
	if nowUS < 0 || nowUS < scheduler.lastTimeUS {
		return nil, ErrInvalidTime
	}

	scheduler.lastTimeUS = nowUS
	events := make([]Event, 0)
	for {
		appearedAtUS, ok := appearanceTime(scheduler.nextIndex)
		if !ok || appearedAtUS > nowUS {
			return events, nil
		}

		cell, ok := scheduler.cellAt(scheduler.nextIndex)
		if !ok {
			return events, nil
		}
		events = append(events, Event{Cell: cell, AppearedAtUS: appearedAtUS, Terminal: true})
		scheduler.nextIndex++
	}
}

func appearanceTime(index int64) (int64, bool) {
	if index < 0 || index > (math.MaxInt64-StartDelayUS)/IntervalUS {
		return 0, false
	}
	return StartDelayUS + index*IntervalUS, true
}

func (scheduler *Scheduler) cellAt(index int64) (geometry.Cell, bool) {
	if index < 0 {
		return geometry.Cell{}, false
	}

	width, height := uint64(scheduler.widthCells), uint64(scheduler.heightCells)
	totalHi, totalLo := bits.Mul64(width, height)
	if compareUint128ToUint64(totalHi, totalLo, uint64(index)) <= 0 {
		return geometry.Cell{}, false
	}

	layer := spiralLayer(width, height, uint64(index))
	beforeHi, beforeLo := claimedBeforeLayer(width, height, layer)
	offset, borrow := bits.Sub64(uint64(index), beforeLo, 0)
	_, borrow = bits.Sub64(0, beforeHi, borrow)
	if borrow != 0 {
		return geometry.Cell{}, false
	}

	left, top := int64(layer), int64(layer)
	right, bottom := scheduler.widthCells-1-left, scheduler.heightCells-1-top
	return ringCell(left, top, right, bottom, offset), true
}

func spiralLayer(width, height, index uint64) uint64 {
	maxLayer := (minUint64(width, height) - 1) / 2
	low, high := uint64(0), maxLayer
	for low < high {
		middle := low + (high-low)/2
		claimedHi, claimedLo := claimedThroughLayer(width, height, middle)
		if compareUint128ToUint64(claimedHi, claimedLo, index) > 0 {
			high = middle
		} else {
			low = middle + 1
		}
	}
	return low
}

func claimedBeforeLayer(width, height, layer uint64) (uint64, uint64) {
	if layer == 0 {
		return 0, 0
	}
	return claimedThroughLayer(width, height, layer-1)
}

func claimedThroughLayer(width, height, layer uint64) (uint64, uint64) {
	totalHi, totalLo := bits.Mul64(width, height)
	inset := 2 * (layer + 1)
	innerWidth, innerHeight := uint64(0), uint64(0)
	if inset < width {
		innerWidth = width - inset
	}
	if inset < height {
		innerHeight = height - inset
	}
	innerHi, innerLo := bits.Mul64(innerWidth, innerHeight)
	claimedLo, borrow := bits.Sub64(totalLo, innerLo, 0)
	claimedHi, _ := bits.Sub64(totalHi, innerHi, borrow)
	return claimedHi, claimedLo
}

func ringCell(left, top, right, bottom int64, offset uint64) geometry.Cell {
	if top == bottom {
		return geometry.Cell{Col: left + int64(offset), Row: top}
	}
	if left == right {
		return geometry.Cell{Col: left, Row: top + int64(offset)}
	}

	topLength := uint64(right - left + 1)
	if offset < topLength {
		return geometry.Cell{Col: left + int64(offset), Row: top}
	}
	offset -= topLength
	rightLength := uint64(bottom - top)
	if offset < rightLength {
		return geometry.Cell{Col: right, Row: top + 1 + int64(offset)}
	}
	offset -= rightLength
	bottomLength := uint64(right - left)
	if offset < bottomLength {
		return geometry.Cell{Col: right - 1 - int64(offset), Row: bottom}
	}
	offset -= bottomLength
	return geometry.Cell{Col: left, Row: bottom - 1 - int64(offset)}
}

func compareUint128ToUint64(high, low, value uint64) int {
	if high != 0 {
		return 1
	}
	if low < value {
		return -1
	}
	if low > value {
		return 1
	}
	return 0
}

func minUint64(first, second uint64) uint64 {
	if first < second {
		return first
	}
	return second
}
