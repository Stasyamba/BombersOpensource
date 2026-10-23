package spiral_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

type spiralFixture struct {
	Version      string `json:"version"`
	Units        string `json:"units"`
	StartDelayUS int64  `json:"start_delay_us"`
	IntervalUS   int64  `json:"interval_us"`
	OrderFixture struct {
		WidthCells  int64           `json:"width_cells"`
		HeightCells int64           `json:"height_cells"`
		Cells       []geometry.Cell `json:"cells"`
	} `json:"order_fixture"`
	ExactEdges struct {
		BeforeFirstUS          int64 `json:"before_first_us"`
		FirstUS                int64 `json:"first_us"`
		BeforeSecondUS         int64 `json:"before_second_us"`
		SecondUS               int64 `json:"second_us"`
		SkippedFrameUS         int64 `json:"skipped_frame_us"`
		DueThroughSkippedFrame int   `json:"due_through_skipped_frame"`
	} `json:"exact_edges"`
	MapstateOverlap struct {
		MapCode       string        `json:"map_code"`
		Cell          geometry.Cell `json:"cell"`
		CrateEffectID string        `json:"crate_effect_id"`
		DueAtUS       int64         `json:"due_at_us"`
	} `json:"mapstate_overlap"`
}

func TestFixture_G11IndependentSpiralExpectations(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.Version != "g11-spiral/v1" || fixture.Units != "match_relative_microseconds" {
		t.Fatalf("fixture identity = version %q, units %q", fixture.Version, fixture.Units)
	}
	if fixture.StartDelayUS != spiral.StartDelayUS || fixture.IntervalUS != spiral.IntervalUS {
		t.Fatalf("fixture timing = %d/%d, want %d/%d", fixture.StartDelayUS, fixture.IntervalUS, spiral.StartDelayUS, spiral.IntervalUS)
	}
	if got, want := len(fixture.OrderFixture.Cells), int(fixture.OrderFixture.WidthCells*fixture.OrderFixture.HeightCells); got != want {
		t.Fatalf("fixture route length = %d, want every one of %d cells", got, want)
	}
	if fixture.ExactEdges.FirstUS != fixture.StartDelayUS || fixture.ExactEdges.SecondUS != fixture.StartDelayUS+fixture.IntervalUS || fixture.ExactEdges.SkippedFrameUS != fixture.StartDelayUS+4*fixture.IntervalUS || fixture.ExactEdges.DueThroughSkippedFrame != 5 {
		t.Fatalf("fixture exact edges are inconsistent: %+v", fixture.ExactEdges)
	}
}

func TestScheduler_G11K01CompleteClockwiseOrderAndTerminalRepeat(t *testing.T) {
	fixture := loadFixture(t)
	scheduler := mustNew(t, fixture)

	lastDueUS := fixture.StartDelayUS + int64(len(fixture.OrderFixture.Cells)-1)*fixture.IntervalUS
	events := mustAdvance(t, scheduler, lastDueUS)
	want := expectedEvents(fixture.OrderFixture.Cells, fixture.StartDelayUS, fixture.IntervalUS)
	if !reflect.DeepEqual(events, want) {
		t.Errorf("full clockwise events = %#v, want %#v", events, want)
	}
	if repeated := mustAdvance(t, scheduler, lastDueUS); len(repeated) != 0 {
		t.Errorf("repeat at terminal time emitted %#v, want no duplicate cells", repeated)
	}
	if afterTerminal := mustAdvance(t, scheduler, lastDueUS+fixture.IntervalUS); len(afterTerminal) != 0 {
		t.Errorf("after all arena cells were claimed emitted %#v, want none", afterTerminal)
	}
}

func TestScheduler_G11K01ExactEdgesAndSkippedFramesCatchEveryDueCell(t *testing.T) {
	fixture := loadFixture(t)
	scheduler := mustNew(t, fixture)

	for _, atUS := range []int64{fixture.ExactEdges.BeforeFirstUS} {
		if events := mustAdvance(t, scheduler, atUS); len(events) != 0 {
			t.Errorf("AdvanceTo(%d) emitted %#v before the 90-second boundary", atUS, events)
		}
	}
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.FirstUS), expectedEvents(fixture.OrderFixture.Cells[:1], fixture.StartDelayUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("first exact boundary events = %#v, want %#v", got, want)
	}
	if events := mustAdvance(t, scheduler, fixture.ExactEdges.BeforeSecondUS); len(events) != 0 {
		t.Errorf("AdvanceTo(%d) emitted %#v before the next 1.25-second boundary", fixture.ExactEdges.BeforeSecondUS, events)
	}
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.SecondUS), expectedEvents(fixture.OrderFixture.Cells[1:2], fixture.ExactEdges.SecondUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("second exact boundary events = %#v, want %#v", got, want)
	}
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.SkippedFrameUS), expectedEvents(fixture.OrderFixture.Cells[2:fixture.ExactEdges.DueThroughSkippedFrame], fixture.ExactEdges.SecondUS+fixture.IntervalUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("skipped-frame catch-up events = %#v, want %#v", got, want)
	}
}

func TestScheduler_RefusesNonPositiveGeometry(t *testing.T) {
	for _, test := range []struct {
		name   string
		config spiral.Config
	}{
		{name: "zero-width", config: spiral.Config{WidthCells: 0, HeightCells: 4}},
		{name: "negative-width", config: spiral.Config{WidthCells: -1, HeightCells: 4}},
		{name: "zero-height", config: spiral.Config{WidthCells: 4, HeightCells: 0}},
		{name: "negative-height", config: spiral.Config{WidthCells: 4, HeightCells: -1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			scheduler, err := spiral.New(test.config)
			if !errors.Is(err, spiral.ErrInvalidGeometry) {
				t.Fatalf("New(%+v) error = %v, want ErrInvalidGeometry", test.config, err)
			}
			if scheduler != nil {
				t.Errorf("New(%+v) scheduler = %p, want nil after rejected geometry", test.config, scheduler)
			}
		})
	}
}

func TestScheduler_AcceptsDegeneratePositiveRoutes(t *testing.T) {
	for _, test := range []struct {
		name   string
		config spiral.Config
		events []spiral.Event
	}{
		{
			name:   "one-by-one",
			config: spiral.Config{WidthCells: 1, HeightCells: 1},
			events: []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: spiral.StartDelayUS, Terminal: true}},
		},
		{
			name:   "one-by-three",
			config: spiral.Config{WidthCells: 1, HeightCells: 3},
			events: []spiral.Event{
				{Cell: geometry.Cell{Col: 0, Row: 0}, AppearedAtUS: 90_000_000, Terminal: true},
				{Cell: geometry.Cell{Col: 0, Row: 1}, AppearedAtUS: 91_250_000, Terminal: true},
				{Cell: geometry.Cell{Col: 0, Row: 2}, AppearedAtUS: 92_500_000, Terminal: true},
			},
		},
		{
			name:   "three-by-one",
			config: spiral.Config{WidthCells: 3, HeightCells: 1},
			events: []spiral.Event{
				{Cell: geometry.Cell{Col: 0, Row: 0}, AppearedAtUS: 90_000_000, Terminal: true},
				{Cell: geometry.Cell{Col: 1, Row: 0}, AppearedAtUS: 91_250_000, Terminal: true},
				{Cell: geometry.Cell{Col: 2, Row: 0}, AppearedAtUS: 92_500_000, Terminal: true},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			scheduler := mustNewConfig(t, test.config)
			lastDueUS := test.events[len(test.events)-1].AppearedAtUS
			if got := mustAdvance(t, scheduler, lastDueUS); !reflect.DeepEqual(got, test.events) {
				t.Errorf("full positive-degenerate route = %#v, want %#v", got, test.events)
			}
			if repeated := mustAdvance(t, scheduler, lastDueUS+spiral.IntervalUS); len(repeated) != 0 {
				t.Errorf("complete positive-degenerate route repeated %#v", repeated)
			}
		})
	}
}

func TestScheduler_AcceptsZeroLogicalTimeBeforeSuddenDeath(t *testing.T) {
	fixture := loadFixture(t)
	scheduler := mustNew(t, fixture)
	if events := mustAdvance(t, scheduler, 0); len(events) != 0 {
		t.Errorf("AdvanceTo(0) emitted %#v, want no cell before sudden death", events)
	}
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.FirstUS), expectedEvents(fixture.OrderFixture.Cells[:1], fixture.StartDelayUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("first event after zero-time call = %#v, want %#v", got, want)
	}
}

func TestScheduler_RejectsNegativeLogicalTimeBeforeFirstAcceptedCall(t *testing.T) {
	fixture := loadFixture(t)
	scheduler := mustNew(t, fixture)
	if events, err := scheduler.AdvanceTo(-1); !errors.Is(err, spiral.ErrInvalidTime) {
		t.Fatalf("fresh AdvanceTo(-1) error = %v, want ErrInvalidTime", err)
	} else if len(events) != 0 {
		t.Fatalf("fresh AdvanceTo(-1) returned %#v with ErrInvalidTime, want no event", events)
	}
	if events := mustAdvance(t, scheduler, 0); len(events) != 0 {
		t.Errorf("AdvanceTo(0) after rejected fresh negative time emitted %#v, want none", events)
	}
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.FirstUS), expectedEvents(fixture.OrderFixture.Cells[:1], fixture.StartDelayUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("first event after rejected fresh negative time = %#v, want %#v", got, want)
	}
}

func TestScheduler_RejectsDecreasingLogicalTimeWithoutMovingProgress(t *testing.T) {
	assertRejectedRollbackKeepsProgress(t, 0)
}

func TestScheduler_G11K02DMG08TerminalEventIgnoresOrdinaryImmunity(t *testing.T) {
	fixture := loadFixture(t)
	scheduler := mustNew(t, fixture)

	events := mustAdvance(t, scheduler, fixture.ExactEdges.FirstUS)
	if got, want := events, expectedEvents(fixture.OrderFixture.Cells[:1], fixture.StartDelayUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Fatalf("first sudden-death event = %#v, want %#v", got, want)
	}
	if !events[0].Terminal {
		t.Fatal("DMG-08 event is ordinary damage, want terminal elimination independent of ordinary immunity")
	}
}

func TestScheduler_G11K03NewMatchesUseIndependentSchedules(t *testing.T) {
	fixture := loadFixture(t)
	first := mustNew(t, fixture)
	second := mustNew(t, fixture)

	if got := mustAdvance(t, first, fixture.ExactEdges.SkippedFrameUS); len(got) != fixture.ExactEdges.DueThroughSkippedFrame {
		t.Fatalf("first match catch-up count = %d, want %d", len(got), fixture.ExactEdges.DueThroughSkippedFrame)
	}
	if got, want := mustAdvance(t, second, fixture.ExactEdges.FirstUS), expectedEvents(fixture.OrderFixture.Cells[:1], fixture.StartDelayUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("fresh match first event = %#v, want %#v", got, want)
	}
}

func TestScheduler_G11K03MapstateWallOutlivesOldCrateExpiry(t *testing.T) {
	fixture := loadFixture(t)
	arena := loadArena(t, fixture.MapstateOverlap.MapCode)
	state, err := mapstate.New(mapstate.Config{Arena: arena, Seed: 938_463, Participants: 2})
	if err != nil {
		t.Fatalf("mapstate.New(%q): %v", arena.Code, err)
	}
	if err := state.StartCrateDestruction(fixture.MapstateOverlap.Cell, fixture.MapstateOverlap.CrateEffectID); err != nil {
		t.Fatalf("StartCrateDestruction(%+v): %v", fixture.MapstateOverlap.Cell, err)
	}

	scheduler, err := spiral.New(spiral.Config{WidthCells: int64(arena.Width), HeightCells: int64(arena.Height)})
	if err != nil {
		t.Fatalf("spiral.New: %v", err)
	}
	events := mustAdvance(t, scheduler, fixture.MapstateOverlap.DueAtUS)
	var claimed bool
	for _, event := range events {
		if event.Cell == fixture.MapstateOverlap.Cell {
			claimed = true
			if !event.Terminal {
				t.Fatal("crate-overlap event is not terminal")
			}
			if err := state.PlaceDeadlyWall(event.Cell); err != nil {
				t.Fatalf("PlaceDeadlyWall(%+v): %v", event.Cell, err)
			}
		}
	}
	if !claimed {
		t.Fatalf("AdvanceTo(%d) did not emit crate-overlap cell %+v", fixture.MapstateOverlap.DueAtUS, fixture.MapstateOverlap.Cell)
	}
	if applied, err := state.CompleteCrateDestruction(fixture.MapstateOverlap.Cell, fixture.MapstateOverlap.CrateEffectID); err != nil || applied {
		t.Fatalf("old crate expiry = applied %t, error %v; want false, nil after deadly wall", applied, err)
	}
	if got := publicCell(t, state.PublicSnapshot(), fixture.MapstateOverlap.Cell).Kind; got != mapstate.CellDeadlyWall {
		t.Errorf("cell after old crate expiry = %q, want %q", got, mapstate.CellDeadlyWall)
	}
}

func mustNew(t *testing.T, fixture spiralFixture) *spiral.Scheduler {
	t.Helper()
	return mustNewConfig(t, spiral.Config{WidthCells: fixture.OrderFixture.WidthCells, HeightCells: fixture.OrderFixture.HeightCells})
}

func mustNewConfig(t *testing.T, config spiral.Config) *spiral.Scheduler {
	t.Helper()
	scheduler, err := spiral.New(config)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return scheduler
}

func mustAdvance(t *testing.T, scheduler *spiral.Scheduler, atUS int64) []spiral.Event {
	t.Helper()
	events, err := scheduler.AdvanceTo(atUS)
	if err != nil {
		t.Fatalf("AdvanceTo(%d): %v", atUS, err)
	}
	return events
}

func assertRejectedRollbackKeepsProgress(t *testing.T, rejectedAtUS int64) {
	t.Helper()
	fixture := loadFixture(t)
	scheduler := mustNew(t, fixture)
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.FirstUS), expectedEvents(fixture.OrderFixture.Cells[:1], fixture.StartDelayUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Fatalf("first event = %#v, want %#v", got, want)
	}
	if events, err := scheduler.AdvanceTo(rejectedAtUS); !errors.Is(err, spiral.ErrInvalidTime) {
		t.Fatalf("AdvanceTo(%d) error = %v, want ErrInvalidTime", rejectedAtUS, err)
	} else if len(events) != 0 {
		t.Fatalf("AdvanceTo(%d) returned %#v with ErrInvalidTime, want no event", rejectedAtUS, events)
	}
	if got, want := mustAdvance(t, scheduler, fixture.ExactEdges.SecondUS), expectedEvents(fixture.OrderFixture.Cells[1:2], fixture.ExactEdges.SecondUS, fixture.IntervalUS); !reflect.DeepEqual(got, want) {
		t.Errorf("event after rejected AdvanceTo(%d) = %#v, want unchanged cursor %#v", rejectedAtUS, got, want)
	}
}

func expectedEvents(cells []geometry.Cell, firstUS, intervalUS int64) []spiral.Event {
	events := make([]spiral.Event, len(cells))
	for index, cell := range cells {
		events[index] = spiral.Event{Cell: cell, AppearedAtUS: firstUS + int64(index)*intervalUS, Terminal: true}
	}
	return events
}

func loadFixture(t *testing.T) spiralFixture {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "G11", "spiral-v1.json"))
	if err != nil {
		t.Fatalf("read G11 fixture: %v", err)
	}
	var fixture spiralFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode G11 fixture: %v", err)
	}
	return fixture
}

func loadArena(t *testing.T, code string) catalog.Arena {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS(repositoryRoot(t)))
	if err != nil {
		t.Fatalf("load first catalog release: %v", err)
	}
	arena, ok := release.Map(code)
	if !ok {
		t.Fatalf("catalog has no arena %q", code)
	}
	return arena
}

func publicCell(t *testing.T, snapshot mapstate.PublicSnapshot, target geometry.Cell) mapstate.PublicCell {
	t.Helper()
	for _, cell := range snapshot.Cells {
		if cell.Cell == target {
			return cell
		}
	}
	t.Fatalf("public snapshot lacks cell %+v", target)
	return mapstate.PublicCell{}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
}
