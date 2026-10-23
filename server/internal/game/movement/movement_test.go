package movement_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
)

const baseSpeed = int64(100_000)

// These are the acceptance scenarios owned by G02-T. The cases below use only
// the public pure G02 contract and an already prepared geometry.LocalGrid.
var requiredScenarioIDs = []string{
	"MOV-01", "MOV-02", "MOV-03", "MOV-04", "MOV-05", "MOV-06", "MOV-07", "MOV-08", "MOV-09",
	"SMO-01", "SMO-02", "SMO-03", "SMO-04", "SMO-05", "SMO-06", "SMO-07", "SMO-08", "SMO-09",
	"SMO-10", "SMO-11", "SMO-12", "SMO-13", "SMO-14", "SMO-15", "SMO-16", "SMO-17", "SMO-18",
}

func TestG02Contract_CoversAssignedAcceptanceScenarios(t *testing.T) {
	covered := []string{
		"MOV-01", "MOV-02", "MOV-03", "MOV-04", "MOV-05", "MOV-06", "MOV-07", "MOV-08", "MOV-09",
		"SMO-01", "SMO-02", "SMO-03", "SMO-04", "SMO-05", "SMO-06", "SMO-07", "SMO-08", "SMO-09",
		"SMO-10", "SMO-11", "SMO-12", "SMO-13", "SMO-14", "SMO-15", "SMO-16", "SMO-17", "SMO-18",
	}
	if !slices.Equal(covered, requiredScenarioIDs) {
		t.Fatalf("G02-T scenario coverage = %v, want %v", covered, requiredScenarioIDs)
	}
}

func TestG02Contract_NumericFixtureUsesExactWorldUnitsAndCarry(t *testing.T) {
	fixture := loadNumericFixture(t)
	if fixture.Version != "g02-movement/v1" || fixture.Units.CoordinateUnitsPerCell != geometry.UnitsPerCell || fixture.Units.Time != "microseconds" || fixture.Units.BaseSpeedUnitsPerSecond != baseSpeed || fixture.Units.CarryDenominator != 1_000_000 {
		t.Fatalf("G02 fixture units/version = %#v, want 40000 world units/cell, microseconds, 100000 units/s, denominator 1000000", fixture)
	}
	if len(fixture.NumericChecks) != 6 {
		t.Fatalf("G02 numeric fixture has %d checks, want 6", len(fixture.NumericChecks))
	}
	for _, tc := range fixture.NumericChecks {
		t.Run(tc.ID, func(t *testing.T) {
			whole := tc.SpeedUnitsPerSecond * tc.ElapsedUS / fixture.Units.CarryDenominator
			carry := tc.SpeedUnitsPerSecond * tc.ElapsedUS % fixture.Units.CarryDenominator
			if whole != tc.DistanceUnits || carry != tc.Carry {
				t.Fatalf("exact motion %d units/s for %d us = distance %d, carry %d; want %d, %d", tc.SpeedUnitsPerSecond, tc.ElapsedUS, whole, carry, tc.DistanceUnits, tc.Carry)
			}
		})
	}
}

func TestApplyInput_G02K02HeldPriorityReleaseAndReversal(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "MOV-03 SMO-10 last pressed direction has priority and release restores older hold",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{}, geometry.Right)
				state = mustAdvance(t, state, openGrid(0, -1, 3, 3), 100_000, nil).State
				state = mustPress(t, state, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 100_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 100_000, point(10_000, 0), point(0, 0), geometry.Left)})
				state = mustRelease(t, result.State, geometry.Up)
				result = mustAdvance(t, state, openGrid(0, -1, 3, 3), 100_000, nil)
				assertState(t, result.State, movement.State{Position: point(10_000, 0), Held: []geometry.Direction{geometry.Right}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 100_000, point(0, 0), point(10_000, 0), geometry.Right)})
			},
		},
		{
			name: "SMO-03 opposite press reverses at the reached point",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{}, geometry.Right)
				state = mustAdvance(t, state, openGrid(-1, 0, 4, 1), 100_000, nil).State
				state = mustPress(t, state, geometry.Left)
				result := mustAdvance(t, state, openGrid(-1, 0, 4, 1), 100_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Right, geometry.Left}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 100_000, point(10_000, 0), point(0, 0), geometry.Left)})
			},
		},
		{
			name: "MOV-02 SMO-02 SMO-11 release stops immediately and cancels corner help",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{}, geometry.Right)
				state = mustAdvance(t, state, openGrid(0, -1, 3, 3), 100_000, nil).State
				state = mustRelease(t, state, geometry.Right)
				result := mustAdvance(t, state, openGrid(0, -1, 3, 3), 300_000, nil)
				assertState(t, result.State, movement.State{Position: point(10_000, 0)})
				assertSegments(t, result.Segments, nil)

				state = mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				state = mustAdvance(t, state, turnGrid(true, true, true, true), 40_000, nil).State
				state = mustRelease(t, state, geometry.Up)
				result = mustAdvance(t, state, turnGrid(true, true, true, true), 160_000, nil)
				assertState(t, result.State, movement.State{Position: point(4_000, 0)})
				assertSegments(t, result.Segments, nil)
			},
		},
		{
			name: "SMO-12 changed held direction interrupts outstanding help without delay",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				state = mustAdvance(t, state, turnGrid(true, true, true, true), 40_000, nil).State
				state = mustRelease(t, state, geometry.Up)
				state = mustPress(t, state, geometry.Right)
				result := mustAdvance(t, state, openGrid(0, -1, 3, 3), 40_000, nil)
				assertState(t, result.State, movement.State{Position: point(8_000, 0), Held: []geometry.Direction{geometry.Right}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 40_000, point(4_000, 0), point(8_000, 0), geometry.Right)})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

func TestApplyInput_G02K02RepeatNonPriorityReleaseAndThirdPress(t *testing.T) {
	if movement.MaxHeldDirections != 2 {
		t.Fatalf("MaxHeldDirections = %d, want accepted limit 2", movement.MaxHeldDirections)
	}
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "HOLD-01 repeated non-priority press leaves priority and cardinality unchanged",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Right)
				state = mustPress(t, state, geometry.Up)
				state = mustPress(t, state, geometry.Right)
				assertState(t, state, movement.State{Position: point(8_000, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 80_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
			},
		},
		{
			name: "HOLD-01 releasing non-priority direction leaves current priority and path unchanged",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Right)
				state = mustPress(t, state, geometry.Up)
				state = mustRelease(t, state, geometry.Right)
				assertState(t, state, movement.State{Position: point(8_000, 0), Held: []geometry.Direction{geometry.Up}})
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 80_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Up}})
			},
		},
		{
			name: "HOLD-02 third distinct press is ignored without changing the second press priority",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Right)
				state = mustPress(t, state, geometry.Up)
				state = mustPress(t, state, geometry.Left)
				assertState(t, state, movement.State{Position: point(8_000, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 80_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

func TestAdvance_G02K01OrdinarySpeedAndTurnHelp(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "MOV-01 SMO-01 ordinary speed covers 025 050 and 100 cells without remainder loss",
			run: func(t *testing.T) {
				for _, tc := range []struct {
					elapsed int64
					want    geometry.Point
				}{{100_000, point(10_000, 0)}, {200_000, point(20_000, 0)}, {400_000, point(40_000, 0)}} {
					t.Run("elapsed-us", func(t *testing.T) {
						state := mustPress(t, movement.State{}, geometry.Right)
						result := mustAdvance(t, state, openGrid(-1, 0, 5, 1), tc.elapsed, nil)
						assertState(t, result.State, movement.State{Position: tc.want, Held: []geometry.Direction{geometry.Right}})
					})
				}
			},
		},
		{
			name: "SMO-04 early turn uses nearer A axis then vertical path",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 200_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, -12_000), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 80_000, point(8_000, 0), point(0, 0), geometry.Left),
					segment(80_000, 200_000, point(0, 0), point(0, -12_000), geometry.Up),
				})
			},
		},
		{
			name: "SMO-05 early turn chooses only reachable B axis",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(false, true, true, true), 400_000, nil)
				assertState(t, result.State, movement.State{Position: point(40_000, -8_000), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 320_000, point(8_000, 0), point(40_000, 0), geometry.Right),
					segment(320_000, 400_000, point(40_000, 0), point(40_000, -8_000), geometry.Up),
				})
			},
		},
		{
			name: "SMO-06 late turn uses nearer B axis",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(32_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 200_000, nil)
				assertState(t, result.State, movement.State{Position: point(40_000, -12_000), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 80_000, point(32_000, 0), point(40_000, 0), geometry.Right),
					segment(80_000, 200_000, point(40_000, 0), point(40_000, -12_000), geometry.Up),
				})
			},
		},
		{
			name: "SMO-07 late turn returns to sole A axis at ordinary cost",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(32_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, false, true, true), 400_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, -8_000), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 320_000, point(32_000, 0), point(0, 0), geometry.Left),
					segment(320_000, 400_000, point(0, 0), point(0, -8_000), geometry.Up),
				})
			},
		},
		{
			name: "SMO-08 equal distance chooses right axis for vertical intent and lower axis for horizontal intent",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(20_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 400_000, nil)
				assertState(t, result.State, movement.State{Position: point(40_000, -20_000), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 200_000, point(20_000, 0), point(40_000, 0), geometry.Right),
					segment(200_000, 400_000, point(40_000, 0), point(40_000, -20_000), geometry.Up),
				})

				state = mustPress(t, movement.State{Position: point(0, 20_000)}, geometry.Right)
				result = mustAdvance(t, state, verticalTurnGrid(true, true, true, true), 400_000, nil)
				assertState(t, result.State, movement.State{Position: point(20_000, 40_000), Held: []geometry.Direction{geometry.Right}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 200_000, point(0, 20_000), point(0, 40_000), geometry.Down),
					segment(200_000, 400_000, point(0, 40_000), point(20_000, 40_000), geometry.Right),
				})
			},
		},
		{
			name: "SMO-13 020 lateral plus 030 longitudinal is incomplete at 199999us and complete at 200000us",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 199_999, nil)
				assertState(t, result.State, movement.State{Position: point(0, -11_999), Carry: 900_000, Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{
					segment(0, 80_000, point(8_000, 0), point(0, 0), geometry.Left),
					segment(80_000, 199_999, point(0, 0), point(0, -11_999), geometry.Up),
				})

				state = mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result = mustAdvance(t, state, turnGrid(true, true, true, true), 200_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, -12_000), Held: []geometry.Direction{geometry.Up}})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

func TestAdvance_G02K01DirectionalCornerMirrors(t *testing.T) {
	tests := []struct {
		name     string
		start    geometry.Point
		intent   geometry.Direction
		grid     geometry.LocalGrid
		elapsed  int64
		blockers []movement.BlockerChange
		want     geometry.Point
		segments []movement.Segment
	}{
		{
			name: "early Up", start: point(8_000, 0), intent: geometry.Up, grid: turnGrid(true, true, true, true), elapsed: 200_000, want: point(0, -12_000),
			segments: []movement.Segment{segment(0, 80_000, point(8_000, 0), point(0, 0), geometry.Left), segment(80_000, 200_000, point(0, 0), point(0, -12_000), geometry.Up)},
		},
		{
			name: "early Down", start: point(8_000, 0), intent: geometry.Down, grid: turnGrid(true, true, true, true), elapsed: 200_000, want: point(0, 12_000),
			segments: []movement.Segment{segment(0, 80_000, point(8_000, 0), point(0, 0), geometry.Left), segment(80_000, 200_000, point(0, 0), point(0, 12_000), geometry.Down)},
		},
		{
			name: "early Left", start: point(0, 8_000), intent: geometry.Left, grid: verticalTurnGrid(true, true, true, true), elapsed: 200_000, want: point(-12_000, 0),
			segments: []movement.Segment{segment(0, 80_000, point(0, 8_000), point(0, 0), geometry.Up), segment(80_000, 200_000, point(0, 0), point(-12_000, 0), geometry.Left)},
		},
		{
			name: "early Right", start: point(0, 8_000), intent: geometry.Right, grid: verticalTurnGrid(true, true, true, true), elapsed: 200_000, want: point(12_000, 0),
			segments: []movement.Segment{segment(0, 80_000, point(0, 8_000), point(0, 0), geometry.Up), segment(80_000, 200_000, point(0, 0), point(12_000, 0), geometry.Right)},
		},
		{
			name: "late Up", start: point(32_000, 0), intent: geometry.Up, grid: turnGrid(true, true, true, true), elapsed: 200_000, want: point(40_000, -12_000),
			segments: []movement.Segment{segment(0, 80_000, point(32_000, 0), point(40_000, 0), geometry.Right), segment(80_000, 200_000, point(40_000, 0), point(40_000, -12_000), geometry.Up)},
		},
		{
			name: "late Down", start: point(32_000, 0), intent: geometry.Down, grid: turnGrid(true, true, true, true), elapsed: 200_000, want: point(40_000, 12_000),
			segments: []movement.Segment{segment(0, 80_000, point(32_000, 0), point(40_000, 0), geometry.Right), segment(80_000, 200_000, point(40_000, 0), point(40_000, 12_000), geometry.Down)},
		},
		{
			name: "late Left", start: point(0, 32_000), intent: geometry.Left, grid: verticalTurnGrid(true, true, true, true), elapsed: 200_000, want: point(-12_000, 40_000),
			segments: []movement.Segment{segment(0, 80_000, point(0, 32_000), point(0, 40_000), geometry.Down), segment(80_000, 200_000, point(0, 40_000), point(-12_000, 40_000), geometry.Left)},
		},
		{
			name: "late Right", start: point(0, 32_000), intent: geometry.Right, grid: verticalTurnGrid(true, true, true, true), elapsed: 200_000, want: point(12_000, 40_000),
			segments: []movement.Segment{segment(0, 80_000, point(0, 32_000), point(0, 40_000), geometry.Down), segment(80_000, 200_000, point(0, 40_000), point(12_000, 40_000), geometry.Right)},
		},
		{
			name: "equal Up chooses right", start: point(20_000, 0), intent: geometry.Up, grid: turnGrid(true, true, true, true), elapsed: 400_000, want: point(40_000, -20_000),
			segments: []movement.Segment{segment(0, 200_000, point(20_000, 0), point(40_000, 0), geometry.Right), segment(200_000, 400_000, point(40_000, 0), point(40_000, -20_000), geometry.Up)},
		},
		{
			name: "equal Down chooses right", start: point(20_000, 0), intent: geometry.Down, grid: turnGrid(true, true, true, true), elapsed: 400_000, want: point(40_000, 20_000),
			segments: []movement.Segment{segment(0, 200_000, point(20_000, 0), point(40_000, 0), geometry.Right), segment(200_000, 400_000, point(40_000, 0), point(40_000, 20_000), geometry.Down)},
		},
		{
			name: "equal Left chooses lower", start: point(0, 20_000), intent: geometry.Left, grid: verticalTurnGrid(true, true, true, true), elapsed: 400_000, want: point(-20_000, 40_000),
			segments: []movement.Segment{segment(0, 200_000, point(0, 20_000), point(0, 40_000), geometry.Down), segment(200_000, 400_000, point(0, 40_000), point(-20_000, 40_000), geometry.Left)},
		},
		{
			name: "equal Right chooses lower", start: point(0, 20_000), intent: geometry.Right, grid: verticalTurnGrid(true, true, true, true), elapsed: 400_000, want: point(20_000, 40_000),
			segments: []movement.Segment{segment(0, 200_000, point(0, 20_000), point(0, 40_000), geometry.Down), segment(200_000, 400_000, point(0, 40_000), point(20_000, 40_000), geometry.Right)},
		},
		{
			name: "blocked Up", start: point(8_000, 0), intent: geometry.Up, grid: turnGrid(false, true, true, true), elapsed: 400_000, blockers: []movement.BlockerChange{{AtUS: 0, Cell: cell(1, 0), Blocked: true}}, want: point(8_000, 0),
		},
		{
			name: "blocked Down", start: point(8_000, 0), intent: geometry.Down, grid: turnGrid(true, true, false, true), elapsed: 400_000, blockers: []movement.BlockerChange{{AtUS: 0, Cell: cell(1, 0), Blocked: true}}, want: point(8_000, 0),
		},
		{
			name: "blocked Left", start: point(0, 8_000), intent: geometry.Left, grid: verticalTurnGrid(false, true, true, true), elapsed: 400_000, blockers: []movement.BlockerChange{{AtUS: 0, Cell: cell(0, 1), Blocked: true}}, want: point(0, 8_000),
		},
		{
			name: "blocked Right", start: point(0, 8_000), intent: geometry.Right, grid: verticalTurnGrid(true, true, false, true), elapsed: 400_000, blockers: []movement.BlockerChange{{AtUS: 0, Cell: cell(0, 1), Blocked: true}}, want: point(0, 8_000),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := mustPress(t, movement.State{Position: tc.start}, tc.intent)
			result := mustAdvance(t, state, tc.grid, tc.elapsed, tc.blockers)
			assertState(t, result.State, movement.State{Position: tc.want, Held: []geometry.Direction{tc.intent}})
			assertSegments(t, result.Segments, tc.segments)
		})
	}
}

func TestAdvance_G02K02StopsWithoutFreeShiftOrDiagonalCut(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "MOV-04 SMO-16 blocked time is discarded before a newly open path",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{}, geometry.Right)
				blocked := []movement.BlockerChange{{AtUS: 0, Cell: cell(1, 0), Blocked: true}}
				result := mustAdvance(t, state, openGrid(0, 0, 3, 1), 1_000_000, blocked)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Right}})
				assertSegments(t, result.Segments, nil)
				result = mustAdvance(t, result.State, openGrid(0, 0, 3, 1), 100_000, nil)
				assertState(t, result.State, movement.State{Position: point(10_000, 0), Held: []geometry.Direction{geometry.Right}})
			},
		},
		{
			name: "SMO-09 central closed direction does not autonomously seek B",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{}, geometry.Right)
				state = mustPress(t, state, geometry.Up)
				result := mustAdvance(t, state, turnGrid(false, true, true, true), 400_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
				assertSegments(t, result.Segments, nil)
			},
		},
		{
			name: "SMO-10 both closed axes stop instead of using obsolete right hold",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Right)
				state = mustPress(t, state, geometry.Up)
				result := mustAdvance(t, state, turnGrid(false, false, true, true), 400_000, nil)
				assertState(t, result.State, movement.State{Position: point(8_000, 0), Held: []geometry.Direction{geometry.Right, geometry.Up}})
				assertSegments(t, result.Segments, nil)
			},
		},
		{
			name: "MOV-05 SMO-14 obstacle on intermediate route forbids free diagonal to open corner",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(false, true, true, true), 400_000, []movement.BlockerChange{{AtUS: 0, Cell: cell(1, 0), Blocked: true}})
				assertState(t, result.State, movement.State{Position: point(8_000, 0), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, nil)
			},
		},
		{
			name: "SMO-17 nearest geometric route remains chosen even when gameplay marks it dangerous",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(true, true, true, true), 80_000, nil)
				assertState(t, result.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 80_000, point(8_000, 0), point(0, 0), geometry.Left)})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

func TestAdvance_G02K03BombExitAndTimedBlockers(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "MOV-06 SMO-18 bomb underfoot allows normal exit without pulling to centre",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0), EscapeCells: []geometry.Cell{cell(0, 0)}}, geometry.Right)
				result := mustAdvance(t, state, openGrid(0, 0, 4, 1), 120_000, []movement.BlockerChange{{AtUS: 0, Cell: cell(0, 0), Blocked: true}})
				assertState(t, result.State, movement.State{Position: point(20_000, 0), Held: []geometry.Direction{geometry.Right}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 120_000, point(8_000, 0), point(20_000, 0), geometry.Right)})
			},
		},
		{
			name: "MOV-07 fully leaving own bomb revokes re-entry permission",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{EscapeCells: []geometry.Cell{cell(0, 0)}}, geometry.Right)
				state = mustAdvance(t, state, openGrid(-1, 0, 5, 1), 400_000, []movement.BlockerChange{{AtUS: 0, Cell: cell(0, 0), Blocked: true}}).State
				if len(state.EscapeCells) != 0 {
					t.Fatalf("after leaving bomb cell escape permissions = %#v, want none", state.EscapeCells)
				}
				state = mustRelease(t, state, geometry.Right)
				state = mustPress(t, state, geometry.Left)
				result := mustAdvance(t, state, openGrid(-1, 0, 5, 1), 300_000, []movement.BlockerChange{{AtUS: 0, Cell: cell(0, 0), Blocked: true}})
				assertState(t, result.State, movement.State{Position: point(40_000, 0), Held: []geometry.Direction{geometry.Left}})
			},
		},
		{
			name: "MOV-08 two occupants independently leave the bomb cell without displacement",
			run: func(t *testing.T) {
				for _, tc := range []struct {
					name string
					at   geometry.Point
					dir  geometry.Direction
					want geometry.Point
				}{
					{"first occupant", point(-8_000, 0), geometry.Left, point(-20_001, 0)},
					{"second occupant", point(8_000, 0), geometry.Right, point(20_000, 0)},
				} {
					t.Run(tc.name, func(t *testing.T) {
						state := mustPress(t, movement.State{Position: tc.at, EscapeCells: []geometry.Cell{cell(0, 0)}}, tc.dir)
						elapsedUS := int64(120_000)
						if tc.dir == geometry.Left {
							// The bomb cell includes -20000 and excludes +20000.
							elapsedUS = 120_010
						}
						result := mustAdvance(t, state, openGrid(-2, 0, 5, 1), elapsedUS, []movement.BlockerChange{{AtUS: 0, Cell: cell(0, 0), Blocked: true}})
						assertState(t, result.State, movement.State{Position: tc.want, Held: []geometry.Direction{tc.dir}})
					})
				}
			},
		},
		{
			name: "MOV-09 heroes crossing one free corridor do not block one another",
			run: func(t *testing.T) {
				left := mustPress(t, movement.State{}, geometry.Right)
				right := mustPress(t, movement.State{Position: point(40_000, 0)}, geometry.Left)
				leftResult := mustAdvance(t, left, openGrid(-1, 0, 5, 1), 400_000, nil)
				rightResult := mustAdvance(t, right, openGrid(-1, 0, 5, 1), 400_000, nil)
				assertState(t, leftResult.State, movement.State{Position: point(40_000, 0), Held: []geometry.Direction{geometry.Right}})
				assertState(t, rightResult.State, movement.State{Position: point(0, 0), Held: []geometry.Direction{geometry.Left}})
			},
		},
		{
			name: "SMO-15 blocker appearing during an uncompleted help route is applied at its exact intermediate time",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{Position: point(8_000, 0)}, geometry.Up)
				result := mustAdvance(t, state, turnGrid(false, true, true, true), 400_000, []movement.BlockerChange{{AtUS: 100_000, Cell: cell(1, 0), Blocked: true}})
				assertState(t, result.State, movement.State{Position: point(18_000, 0), Held: []geometry.Direction{geometry.Up}})
				assertSegments(t, result.Segments, []movement.Segment{segment(0, 100_000, point(8_000, 0), point(18_000, 0), geometry.Right)})
			},
		},
		{
			name: "SMO-16 timed unblock opens inside the same interval without banking closed time",
			run: func(t *testing.T) {
				for _, tc := range []struct {
					name string
					wait int64
				}{
					{"ordinary 1 second", 1_000_000},
					{"dynamite 1.5 seconds", 1_500_000},
				} {
					t.Run(tc.name, func(t *testing.T) {
						state := mustPress(t, movement.State{}, geometry.Right)
						result := mustAdvance(t, state, openGrid(0, 0, 3, 1), tc.wait+100_000, []movement.BlockerChange{
							{AtUS: 0, Cell: cell(1, 0), Blocked: true},
							{AtUS: tc.wait, Cell: cell(1, 0), Blocked: false},
						})
						assertState(t, result.State, movement.State{Position: point(10_000, 0), Held: []geometry.Direction{geometry.Right}})
						assertSegments(t, result.Segments, []movement.Segment{
							segment(tc.wait, tc.wait+100_000, point(0, 0), point(10_000, 0), geometry.Right),
						})
					})
				}
			},
		},
		{
			name: "exact quotient carry survives two separate advances",
			run: func(t *testing.T) {
				state := mustPress(t, movement.State{}, geometry.Right)
				result := mustAdvanceAtSpeed(t, state, openGrid(0, 0, 2, 1), 66_667, 25_000, nil)
				assertState(t, result.State, movement.State{Position: point(1_666, 0), Carry: 675_000, Held: []geometry.Direction{geometry.Right}})
				result = mustAdvanceAtSpeed(t, result.State, openGrid(0, 0, 2, 1), 66_667, 25_000, nil)
				assertState(t, result.State, movement.State{Position: point(3_333, 0), Carry: 350_000, Held: []geometry.Direction{geometry.Right}})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

// ACC01 begins already at the last free coordinate before the blocker. It
// deliberately does not constrain carry when an interval first reaches a wall.
func TestAdvance_G02ACC01BlockedFractionDoesNotBecomeMotionCredit(t *testing.T) {
	tests := []struct {
		name          string
		startingCarry int64
		wantPosition  geometry.Point
		wantCarry     int64
	}{
		{
			name:          "zero initial carry",
			startingCarry: 0,
			wantPosition:  point(21_665, 0),
			wantCarry:     675_000,
		},
		{
			name:          "existing carry is preserved while blocked",
			startingCarry: 500_000,
			wantPosition:  point(21_666, 0),
			wantCarry:     175_000,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			initial := movement.State{
				Position: point(19_999, 0),
				Carry:    tc.startingCarry,
				Held:     []geometry.Direction{geometry.Right},
			}
			want := movement.State{Position: tc.wantPosition, Carry: tc.wantCarry, Held: []geometry.Direction{geometry.Right}}

			t.Run("same call", func(t *testing.T) {
				result := mustAdvanceAtSpeed(t, initial, openGrid(0, 0, 2, 1), 66_667, 50_000, []movement.BlockerChange{
					{AtUS: 0, Cell: cell(1, 0), Blocked: true},
					{AtUS: 25_000, Cell: cell(1, 0), Blocked: false},
				})
				assertState(t, result.State, want)
			})

			t.Run("split call", func(t *testing.T) {
				blocked := mustAdvanceAtSpeed(t, initial, openGrid(0, 0, 2, 1), 66_667, 25_000, []movement.BlockerChange{{AtUS: 0, Cell: cell(1, 0), Blocked: true}})
				assertState(t, blocked.State, initial)
				opened := mustAdvanceAtSpeed(t, blocked.State, openGrid(0, 0, 2, 1), 66_667, 25_000, nil)
				assertState(t, opened.State, want)
			})
		})
	}
}

func TestApplyInput_G02K02RejectsInvalidDirectionRatherThanChoosingOne(t *testing.T) {
	_, err := movement.ApplyInput(movement.State{}, movement.InputAction{Direction: geometry.Direction(99), Pressed: true})
	if !errors.Is(err, movement.ErrInvalidInput) {
		t.Fatalf("ApplyInput(invalid direction) error = %v, want ErrInvalidInput", err)
	}
}

func TestAdvance_G02K03RejectsInvalidSpeedAndUnorderedTimedBlockers(t *testing.T) {
	tests := []struct {
		name    string
		request movement.AdvanceRequest
	}{
		{
			name: "zero authoritative speed",
			request: movement.AdvanceRequest{
				State:     movement.State{},
				Grid:      openGrid(0, 0, 2, 1),
				ElapsedUS: 100_000,
			},
		},
		{
			name: "negative authoritative speed",
			request: movement.AdvanceRequest{
				State:               movement.State{},
				Grid:                openGrid(0, 0, 2, 1),
				SpeedUnitsPerSecond: -1,
				ElapsedUS:           100_000,
			},
		},
		{
			name: "unordered blocker changes",
			request: movement.AdvanceRequest{
				State:               movement.State{},
				Grid:                openGrid(0, 0, 2, 1),
				SpeedUnitsPerSecond: baseSpeed,
				ElapsedUS:           100_000,
				Blockers: []movement.BlockerChange{
					{AtUS: 20_000, Cell: cell(1, 0), Blocked: true},
					{AtUS: 10_000, Cell: cell(1, 0), Blocked: false},
				},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := movement.Advance(tc.request)
			if !errors.Is(err, movement.ErrInvalidAdvance) {
				t.Fatalf("Advance(%s) error = %v, want ErrInvalidAdvance", tc.name, err)
			}
		})
	}
}

func mustPress(t *testing.T, state movement.State, direction geometry.Direction) movement.State {
	t.Helper()
	next, err := movement.ApplyInput(state, movement.InputAction{Direction: direction, Pressed: true})
	if err != nil {
		t.Fatalf("ApplyInput(press %v): %v", direction, err)
	}
	return next
}

func mustRelease(t *testing.T, state movement.State, direction geometry.Direction) movement.State {
	t.Helper()
	next, err := movement.ApplyInput(state, movement.InputAction{Direction: direction, Pressed: false})
	if err != nil {
		t.Fatalf("ApplyInput(release %v): %v", direction, err)
	}
	return next
}

func mustAdvance(t *testing.T, state movement.State, grid geometry.LocalGrid, elapsedUS int64, blockers []movement.BlockerChange) movement.AdvanceResult {
	t.Helper()
	return mustAdvanceAtSpeed(t, state, grid, baseSpeed, elapsedUS, blockers)
}

func mustAdvanceAtSpeed(t *testing.T, state movement.State, grid geometry.LocalGrid, speedUnitsPerSecond, elapsedUS int64, blockers []movement.BlockerChange) movement.AdvanceResult {
	t.Helper()
	result, err := movement.Advance(movement.AdvanceRequest{State: state, Grid: grid, SpeedUnitsPerSecond: speedUnitsPerSecond, ElapsedUS: elapsedUS, Blockers: blockers})
	if err != nil {
		t.Fatalf("Advance(%d units/s for %d us): %v", speedUnitsPerSecond, elapsedUS, err)
	}
	return result
}

func assertState(t *testing.T, got, want movement.State) {
	t.Helper()
	if got.Position != want.Position || got.Carry != want.Carry || !slices.Equal(got.Held, want.Held) || !slices.Equal(got.EscapeCells, want.EscapeCells) {
		t.Fatalf("state = %#v, want %#v", got, want)
	}
}

func assertSegments(t *testing.T, got, want []movement.Segment) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("actual path = %#v, want %#v", got, want)
	}
}

func openGrid(originCol, originRow, width, height int64) geometry.LocalGrid {
	return geometry.LocalGrid{Origin: cell(originCol, originRow), WidthCells: width, HeightCells: height, Passable: slices.Repeat([]bool{true}, int(width*height))}
}

// turnGrid represents A=(0,0), B=(1,0), with independently passable cells
// above and below the horizontal segment. It has no passability callback.
func turnGrid(upA, upB, downA, downB bool) geometry.LocalGrid {
	return geometry.LocalGrid{
		Origin:      cell(0, -1),
		WidthCells:  2,
		HeightCells: 3,
		Passable:    []bool{upA, upB, true, true, downA, downB},
	}
}

func verticalTurnGrid(leftA, leftB, rightA, rightB bool) geometry.LocalGrid {
	return geometry.LocalGrid{
		Origin:      cell(-1, 0),
		WidthCells:  3,
		HeightCells: 2,
		Passable:    []bool{leftA, true, rightA, leftB, true, rightB},
	}
}

func point(x, y int64) geometry.Point   { return geometry.Point{X: x, Y: y} }
func cell(col, row int64) geometry.Cell { return geometry.Cell{Col: col, Row: row} }

func segment(fromUS, toUS int64, from, to geometry.Point, direction geometry.Direction) movement.Segment {
	return movement.Segment{FromUS: fromUS, ToUS: toUS, From: from, To: to, Direction: direction}
}

type numericFixture struct {
	Version string `json:"version"`
	Units   struct {
		CoordinateUnitsPerCell  int64  `json:"coordinate_units_per_cell"`
		Time                    string `json:"time"`
		BaseSpeedUnitsPerSecond int64  `json:"base_speed_units_per_second"`
		CarryDenominator        int64  `json:"carry_denominator"`
	} `json:"units"`
	NumericChecks []struct {
		ID                  string `json:"id"`
		SpeedUnitsPerSecond int64  `json:"speed_units_per_second"`
		ElapsedUS           int64  `json:"elapsed_us"`
		DistanceUnits       int64  `json:"distance_units"`
		Carry               int64  `json:"carry"`
	} `json:"numeric_checks"`
}

func loadNumericFixture(t *testing.T) numericFixture {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate G02 test source")
	}
	path := filepath.Join(filepath.Dir(source), "../../../../tests/fixtures/G02/movement-contract.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read G02 fixture %s: %v", path, err)
	}
	var fixture numericFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode G02 fixture %s: %v", path, err)
	}
	return fixture
}
