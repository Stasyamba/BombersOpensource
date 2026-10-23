package g11_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

func TestSpiralContract_G11K01ReturnsCompleteRouteForSkippedFrames(t *testing.T) {
	scheduler := mustNew(t, spiral.Config{WidthCells: 2, HeightCells: 3})
	events := mustAdvance(t, scheduler, spiral.StartDelayUS+5*spiral.IntervalUS)
	want := []spiral.Event{
		{Cell: geometry.Cell{Col: 0, Row: 0}, AppearedAtUS: 90_000_000, Terminal: true},
		{Cell: geometry.Cell{Col: 1, Row: 0}, AppearedAtUS: 91_250_000, Terminal: true},
		{Cell: geometry.Cell{Col: 1, Row: 1}, AppearedAtUS: 92_500_000, Terminal: true},
		{Cell: geometry.Cell{Col: 1, Row: 2}, AppearedAtUS: 93_750_000, Terminal: true},
		{Cell: geometry.Cell{Col: 0, Row: 2}, AppearedAtUS: 95_000_000, Terminal: true},
		{Cell: geometry.Cell{Col: 0, Row: 1}, AppearedAtUS: 96_250_000, Terminal: true},
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("catch-up route = %#v, want %#v", events, want)
	}
	if repeated := mustAdvance(t, scheduler, 97_500_000); len(repeated) != 0 {
		t.Errorf("finished 2x3 match emitted repeated events %#v", repeated)
	}
}

func TestSpiralContract_G11K02DMG08IsTerminalNotOrdinaryDamage(t *testing.T) {
	scheduler := mustNew(t, spiral.Config{WidthCells: 2, HeightCells: 2})
	events := mustAdvance(t, scheduler, spiral.StartDelayUS)
	if got, want := events, []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: spiral.StartDelayUS, Terminal: true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("DMG-08 event = %#v, want %#v", got, want)
	}
}

func TestSpiralContract_G11K03SchedulesDoNotLeakBetweenMatches(t *testing.T) {
	first := mustNew(t, spiral.Config{WidthCells: 2, HeightCells: 3})
	second := mustNew(t, spiral.Config{WidthCells: 2, HeightCells: 3})
	if got := mustAdvance(t, first, spiral.StartDelayUS+5*spiral.IntervalUS); len(got) != 6 {
		t.Fatalf("first match emitted %d events, want all 6", len(got))
	}
	if got, want := mustAdvance(t, second, spiral.StartDelayUS), []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: spiral.StartDelayUS, Terminal: true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("new match first event = %#v, want %#v", got, want)
	}
}

func TestSpiralContract_RefusesNonPositiveGeometry(t *testing.T) {
	for _, config := range []spiral.Config{
		{WidthCells: 0, HeightCells: 2},
		{WidthCells: -1, HeightCells: 2},
		{WidthCells: 2, HeightCells: 0},
		{WidthCells: 2, HeightCells: -1},
	} {
		scheduler, err := spiral.New(config)
		if !errors.Is(err, spiral.ErrInvalidGeometry) {
			t.Fatalf("New(%+v) error = %v, want ErrInvalidGeometry", config, err)
		}
		if scheduler != nil {
			t.Fatalf("New(%+v) scheduler = %p, want nil", config, scheduler)
		}
	}
}

func TestSpiralContract_AcceptsDegeneratePositiveRoutes(t *testing.T) {
	for _, test := range []struct {
		name   string
		config spiral.Config
		events []spiral.Event
	}{
		{name: "one-by-one", config: spiral.Config{WidthCells: 1, HeightCells: 1}, events: []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: 90_000_000, Terminal: true}}},
		{name: "one-by-three", config: spiral.Config{WidthCells: 1, HeightCells: 3}, events: []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: 90_000_000, Terminal: true}, {Cell: geometry.Cell{Row: 1}, AppearedAtUS: 91_250_000, Terminal: true}, {Cell: geometry.Cell{Row: 2}, AppearedAtUS: 92_500_000, Terminal: true}}},
		{name: "three-by-one", config: spiral.Config{WidthCells: 3, HeightCells: 1}, events: []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: 90_000_000, Terminal: true}, {Cell: geometry.Cell{Col: 1}, AppearedAtUS: 91_250_000, Terminal: true}, {Cell: geometry.Cell{Col: 2}, AppearedAtUS: 92_500_000, Terminal: true}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			scheduler := mustNew(t, test.config)
			lastDueUS := test.events[len(test.events)-1].AppearedAtUS
			if got := mustAdvance(t, scheduler, lastDueUS); !reflect.DeepEqual(got, test.events) {
				t.Errorf("degenerate positive route = %#v, want %#v", got, test.events)
			}
			if repeated := mustAdvance(t, scheduler, lastDueUS+spiral.IntervalUS); len(repeated) != 0 {
				t.Errorf("complete degenerate route repeated %#v", repeated)
			}
		})
	}
}

func TestSpiralContract_RejectsFreshNegativeTime(t *testing.T) {
	scheduler := mustNew(t, spiral.Config{WidthCells: 2, HeightCells: 2})
	if events, err := scheduler.AdvanceTo(-1); !errors.Is(err, spiral.ErrInvalidTime) {
		t.Fatalf("fresh AdvanceTo(-1) error = %v, want ErrInvalidTime", err)
	} else if len(events) != 0 {
		t.Fatalf("fresh AdvanceTo(-1) returned %#v with ErrInvalidTime, want no event", events)
	}
	if events := mustAdvance(t, scheduler, 0); len(events) != 0 {
		t.Errorf("AdvanceTo(0) after fresh negative rejection emitted %#v, want none", events)
	}
	if got, want := mustAdvance(t, scheduler, spiral.StartDelayUS), []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: spiral.StartDelayUS, Terminal: true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("first event after fresh negative rejection = %#v, want %#v", got, want)
	}
}

func TestSpiralContract_RejectsDecreasingTimeWithoutMovingSchedule(t *testing.T) {
	scheduler := mustNew(t, spiral.Config{WidthCells: 2, HeightCells: 2})
	if got, want := mustAdvance(t, scheduler, spiral.StartDelayUS), []spiral.Event{{Cell: geometry.Cell{}, AppearedAtUS: spiral.StartDelayUS, Terminal: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first event = %#v, want %#v", got, want)
	}
	if events, err := scheduler.AdvanceTo(0); !errors.Is(err, spiral.ErrInvalidTime) {
		t.Fatalf("decreasing AdvanceTo(0) error = %v, want ErrInvalidTime", err)
	} else if len(events) != 0 {
		t.Fatalf("decreasing AdvanceTo(0) returned %#v with ErrInvalidTime, want no event", events)
	}
	if got, want := mustAdvance(t, scheduler, spiral.StartDelayUS+spiral.IntervalUS), []spiral.Event{{Cell: geometry.Cell{Col: 1}, AppearedAtUS: spiral.StartDelayUS + spiral.IntervalUS, Terminal: true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("event after rejected decreasing time = %#v, want unchanged cursor %#v", got, want)
	}
}

func mustNew(t *testing.T, config spiral.Config) *spiral.Scheduler {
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
