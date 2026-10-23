package geometry_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

type fixture struct {
	Version    string       `json:"version"`
	Units      fixtureUnits `json:"units"`
	CellCases  []cellCase   `json:"cell_cases"`
	FireCases  []fireCase   `json:"fire_cases"`
	TraceCases []traceCase  `json:"trace_cases"`
	SweepCases []traceCase  `json:"sweep_cases"`
	TimeCases  []timeCase   `json:"time_cases"`
}

type fixtureUnits struct {
	CoordinateUnitsPerCell int64  `json:"coordinate_units_per_cell"`
	Time                   string `json:"time"`
}

type point struct {
	X int64 `json:"x"`
	Y int64 `json:"y"`
}

type cell struct {
	Col int64 `json:"col"`
	Row int64 `json:"row"`
}

type cellCase struct {
	ID    string `json:"id"`
	Point point  `json:"point"`
	Cell  cell   `json:"cell"`
}

type fireCase struct {
	ID        string `json:"id"`
	Fire      cell   `json:"fire"`
	Point     point  `json:"point"`
	Direction string `json:"direction"`
	Contact   bool   `json:"contact"`
}

type fixtureGrid struct {
	Origin      cell   `json:"origin"`
	WidthCells  int64  `json:"width_cells"`
	HeightCells int64  `json:"height_cells"`
	Passable    []bool `json:"passable"`
}

type expectedContact struct {
	Cell     cell  `json:"cell"`
	AtUS     int64 `json:"at_us"`
	Position point `json:"position"`
}

type expectedTrace struct {
	Position     point             `json:"position"`
	Travelled    int64             `json:"travelled"`
	Remaining    int64             `json:"remaining"`
	FirstBlocker *cell             `json:"first_blocker"`
	Contacts     []expectedContact `json:"contacts"`
	NextCarry    int64             `json:"next_carry"`
}

type motion struct {
	SpeedUnitsPerSecond int64 `json:"speed_units_per_second"`
	ElapsedUS           int64 `json:"elapsed_us"`
	StartingCarry       int64 `json:"starting_carry"`
}

type traceCase struct {
	ID        string        `json:"id"`
	Grid      fixtureGrid   `json:"grid"`
	Start     point         `json:"start"`
	Direction string        `json:"direction"`
	Motion    motion        `json:"motion"`
	FireCells []cell        `json:"fire_cells"`
	Expect    expectedTrace `json:"expect"`
}

type timeCase struct {
	ID         string `json:"id"`
	Motion     motion `json:"motion"`
	Distance   int64  `json:"distance"`
	AtUS       int64  `json:"at_us"`
	NotReached bool   `json:"not_reached"`
}

func TestResolveCell_G01K01HalfOpenBoundaries(t *testing.T) {
	cases := loadFixture(t).CellCases
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			got := geometry.ResolveCell(toPoint(tc.Point))
			want := toCell(tc.Cell)
			if got != want {
				t.Errorf("ResolveCell(%+v) = %+v, want %+v", tc.Point, got, want)
			}
		})
	}
}

func TestResolveCell_G01K01SMO19BombCellOwnership(t *testing.T) {
	tests := []struct {
		name string
		x    int64
		col  int64
	}{
		{name: "point-049-stays-in-A", x: 19_600, col: 0},
		{name: "point-050-belongs-to-B", x: 20_000, col: 1},
		{name: "point-051-stays-in-B", x: 20_400, col: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := geometry.ResolveCell(geometry.Point{X: tc.x}); got != (geometry.Cell{Col: tc.col}) {
				t.Errorf("ResolveCell(%d) = %+v, want cell %d", tc.x, got, tc.col)
			}
		})
	}
}

func TestCellCenter_G01K01ExactAndOverflow(t *testing.T) {
	got, err := geometry.CellCenter(geometry.Cell{Col: -1, Row: 1})
	if err != nil {
		t.Fatalf("CellCenter(-1, 1): %v", err)
	}
	if want := (geometry.Point{X: -40_000, Y: 40_000}); got != want {
		t.Errorf("CellCenter(-1, 1) = %+v, want %+v", got, want)
	}

	_, err = geometry.CellCenter(geometry.Cell{Col: math.MaxInt64/geometry.UnitsPerCell + 1})
	if !errors.Is(err, geometry.ErrCoordinateRange) {
		t.Errorf("CellCenter(overflow) error = %v, want ErrCoordinateRange", err)
	}
}

func TestFireBand_G01K01EntryAndExitThresholds(t *testing.T) {
	cases := loadFixture(t).FireCases
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			got, err := geometry.FireBand(toCell(tc.Fire), toPoint(tc.Point), direction(t, tc.Direction))
			if err != nil {
				t.Fatalf("FireBand(%+v, %+v, %s): %v", tc.Fire, tc.Point, tc.Direction, err)
			}
			if got != tc.Contact {
				t.Errorf("FireBand(%+v, %+v, %s) = %t, want %t", tc.Fire, tc.Point, tc.Direction, got, tc.Contact)
			}
		})
	}
}

func TestTraceAxis_G01K02InspectsEveryIntermediateCell(t *testing.T) {
	cases := loadFixture(t).TraceCases
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			got, err := geometry.TraceAxis(toRequest(t, tc))
			if err != nil {
				t.Fatalf("TraceAxis(): %v", err)
			}
			assertTrace(t, got, tc.Expect)
		})
	}
}

func TestTraceAxis_G01K02RejectsMalformedLocalView(t *testing.T) {
	_, err := geometry.TraceAxis(geometry.TraceRequest{
		Grid: geometry.LocalGrid{
			WidthCells:  2,
			HeightCells: 1,
			Passable:    []bool{true},
		},
		Direction: geometry.Right,
		Motion:    geometry.AxisMotion{SpeedUnitsPerSecond: 1, ElapsedUS: 1},
	})
	if !errors.Is(err, geometry.ErrInvalidGrid) {
		t.Errorf("TraceAxis(malformed LocalGrid) error = %v, want ErrInvalidGrid", err)
	}
}

func TestTraceAxis_G01K03LargeStepsKeepContactsAndRemainder(t *testing.T) {
	cases := loadFixture(t).SweepCases
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			request := toRequest(t, tc)
			got, err := geometry.TraceAxis(request)
			if err != nil {
				t.Fatalf("TraceAxis(): %v", err)
			}
			assertTrace(t, got, tc.Expect)

			for repeat := 0; repeat < 8; repeat++ {
				again, err := geometry.TraceAxis(request)
				if err != nil {
					t.Fatalf("repeat %d TraceAxis(): %v", repeat, err)
				}
				if !reflect.DeepEqual(again, got) {
					t.Fatalf("repeat %d TraceAxis() = %+v, want deterministic %+v", repeat, again, got)
				}
			}
		})
	}
}

func TestFirstReachedUS_G01K03ExactCarryAndOverflowSafeCeil(t *testing.T) {
	cases := loadFixture(t).TimeCases
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			got, err := geometry.FirstReachedUS(toMotion(tc.Motion), tc.Distance)
			if tc.NotReached {
				if !errors.Is(err, geometry.ErrNotReached) {
					t.Errorf("FirstReachedUS() error = %v, want ErrNotReached", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("FirstReachedUS(): %v", err)
			}
			if got != tc.AtUS {
				t.Errorf("FirstReachedUS() = %d, want %d", got, tc.AtUS)
			}
		})
	}
}

func TestFirstReachedUS_G01K03AcceptsHighestCarry(t *testing.T) {
	got, err := geometry.FirstReachedUS(geometry.AxisMotion{
		SpeedUnitsPerSecond: 100_000,
		ElapsedUS:           1,
		StartingCarry:       999_999,
	}, 1)
	if err != nil {
		t.Fatalf("FirstReachedUS(highest valid carry): %v", err)
	}
	if got != 1 {
		t.Errorf("FirstReachedUS(highest valid carry) = %d, want 1", got)
	}
}

func TestFirstReachedUS_G01K03RejectsOutOfRangeCarry(t *testing.T) {
	for _, carry := range []int64{-1, 1_000_000} {
		t.Run("carry="+strconv.FormatInt(carry, 10), func(t *testing.T) {
			_, err := geometry.FirstReachedUS(geometry.AxisMotion{
				SpeedUnitsPerSecond: 100_000,
				ElapsedUS:           1,
				StartingCarry:       carry,
			}, 1)
			if !errors.Is(err, geometry.ErrInvalidTrace) {
				t.Errorf("FirstReachedUS(carry=%d) error = %v, want ErrInvalidTrace", carry, err)
			}
		})
	}
}

func TestTraceAxis_G01K03RejectsOutOfRangeCarry(t *testing.T) {
	for _, carry := range []int64{-1, 1_000_000} {
		t.Run("carry="+strconv.FormatInt(carry, 10), func(t *testing.T) {
			_, err := geometry.TraceAxis(geometry.TraceRequest{
				Grid:      geometry.LocalGrid{WidthCells: 1, HeightCells: 1, Passable: []bool{true}},
				Direction: geometry.Right,
				Motion: geometry.AxisMotion{
					SpeedUnitsPerSecond: 100_000,
					ElapsedUS:           1,
					StartingCarry:       carry,
				},
			})
			if !errors.Is(err, geometry.ErrInvalidTrace) {
				t.Errorf("TraceAxis(carry=%d) error = %v, want ErrInvalidTrace", carry, err)
			}
		})
	}
}

func TestTraceAxis_G01K03DoesNotOverflowBeforeNearBlocker(t *testing.T) {
	got, err := geometry.TraceAxis(geometry.TraceRequest{
		Grid: geometry.LocalGrid{
			WidthCells:  2,
			HeightCells: 1,
			Passable:    []bool{true, false},
		},
		Start:     geometry.Point{},
		Direction: geometry.Right,
		Motion: geometry.AxisMotion{
			SpeedUnitsPerSecond: math.MaxInt64,
			ElapsedUS:           1,
		},
	})
	if err != nil {
		t.Fatalf("TraceAxis(near blocker with max values): %v", err)
	}
	if got.Travelled != 19_999 || got.Remaining != math.MaxInt64/1_000_000-19_999 {
		t.Errorf("TraceAxis max-value remainder = travelled %d, remaining %d; want 19999 and %d", got.Travelled, got.Remaining, math.MaxInt64/1_000_000-19_999)
	}
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate geometry test source")
	}
	path := filepath.Join(filepath.Dir(sourceFile), "../../../../tests/fixtures/G01/geometry-contract.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var got fixture
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	if got.Version != "g01-geometry/v1" || got.Units.CoordinateUnitsPerCell != geometry.UnitsPerCell || got.Units.Time != "microseconds" {
		t.Fatalf("fixture units/version are not the accepted geometry contract: %+v", got)
	}
	if len(got.CellCases) == 0 || len(got.FireCases) == 0 || len(got.TraceCases) == 0 || len(got.SweepCases) == 0 || len(got.TimeCases) == 0 {
		t.Fatalf("fixture must provide non-empty G01-K01, K02, and K03 cases")
	}
	return got
}

func direction(t *testing.T, value string) geometry.Direction {
	t.Helper()
	switch value {
	case "up":
		return geometry.Up
	case "down":
		return geometry.Down
	case "left":
		return geometry.Left
	case "right":
		return geometry.Right
	default:
		t.Fatalf("unknown fixture direction %q", value)
		return 0
	}
}

func toRequest(t *testing.T, tc traceCase) geometry.TraceRequest {
	t.Helper()
	fire := make([]geometry.Cell, len(tc.FireCells))
	for index, value := range tc.FireCells {
		fire[index] = toCell(value)
	}
	return geometry.TraceRequest{
		Grid: geometry.LocalGrid{
			Origin:      toCell(tc.Grid.Origin),
			WidthCells:  tc.Grid.WidthCells,
			HeightCells: tc.Grid.HeightCells,
			Passable:    append([]bool(nil), tc.Grid.Passable...),
		},
		Start:     toPoint(tc.Start),
		Direction: direction(t, tc.Direction),
		Motion:    toMotion(tc.Motion),
		FireCells: fire,
	}
}

func assertTrace(t *testing.T, got geometry.TraceResult, want expectedTrace) {
	t.Helper()
	if got.Position != toPoint(want.Position) || got.Travelled != want.Travelled || got.Remaining != want.Remaining || got.NextCarry != want.NextCarry {
		t.Errorf("TraceAxis() = position %+v, travelled %d, remaining %d, carry %d; want position %+v, travelled %d, remaining %d, carry %d", got.Position, got.Travelled, got.Remaining, got.NextCarry, want.Position, want.Travelled, want.Remaining, want.NextCarry)
	}
	if !sameOptionalCell(got.FirstBlocker, want.FirstBlocker) {
		t.Errorf("TraceAxis() first blocker = %+v, want %+v", got.FirstBlocker, want.FirstBlocker)
	}
	if len(got.Contacts) != len(want.Contacts) {
		t.Errorf("TraceAxis() contact count = %d, want %d", len(got.Contacts), len(want.Contacts))
		return
	}
	for index, expected := range want.Contacts {
		if gotContact := got.Contacts[index]; gotContact.Cell != toCell(expected.Cell) || gotContact.AtUS != expected.AtUS || gotContact.Position != toPoint(expected.Position) {
			t.Errorf("TraceAxis() contact[%d] = %+v, want cell %+v at %d position %+v", index, gotContact, expected.Cell, expected.AtUS, expected.Position)
		}
	}
}

func sameOptionalCell(got *geometry.Cell, want *cell) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == toCell(*want)
}

func toPoint(value point) geometry.Point { return geometry.Point{X: value.X, Y: value.Y} }

func toCell(value cell) geometry.Cell { return geometry.Cell{Col: value.Col, Row: value.Row} }

func toMotion(value motion) geometry.AxisMotion {
	return geometry.AxisMotion{
		SpeedUnitsPerSecond: value.SpeedUnitsPerSecond,
		ElapsedUS:           value.ElapsedUS,
		StartingCarry:       value.StartingCarry,
	}
}
