package smoke_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
)

type fixture struct {
	Version string `json:"version"`
	Units   struct {
		LogicalTime         string  `json:"logical_time"`
		LifetimeUS          int64   `json:"lifetime_us"`
		GrowthUS            int64   `json:"growth_us"`
		HoldAndSlowGrowthUS int64   `json:"hold_and_slow_growth_us"`
		DissipationUS       int64   `json:"dissipation_us"`
		MaximumVisualWidth  float64 `json:"maximum_visual_width_cells"`
	} `json:"units"`
	NonGoals []string `json:"non_goals"`
	Areas    struct {
		First  fixtureArea `json:"first"`
		Second fixtureArea `json:"second"`
	} `json:"areas"`
}

type fixtureArea struct {
	ID     smoke.EffectID `json:"id"`
	Origin fixtureCell    `json:"origin"`
}

type fixtureCell struct {
	Col int64 `json:"col"`
	Row int64 `json:"row"`
}

func TestFixture_G09DeclaresAcceptedLifetimeAndBoundaries(t *testing.T) {
	data := loadFixture(t)
	if got, want := data.Version, "g09-smoke/v1"; got != want {
		t.Fatalf("fixture version = %q, want %q", got, want)
	}
	if got, want := data.Units.LogicalTime, "microseconds"; got != want {
		t.Errorf("logical time unit = %q, want %q", got, want)
	}
	if got, want := data.Units.LifetimeUS, smoke.LifetimeUS; got != want {
		t.Errorf("lifetime = %d, want %d", got, want)
	}
	if got := data.Units.GrowthUS + data.Units.HoldAndSlowGrowthUS + data.Units.DissipationUS; got != data.Units.LifetimeUS {
		t.Errorf("visual phase total = %d, want %d", got, data.Units.LifetimeUS)
	}
	if got, want := data.Units.MaximumVisualWidth, 5.7; got != want {
		t.Errorf("maximum visual width = %g, want %g cells", got, want)
	}
	if len(data.NonGoals) != 5 {
		t.Errorf("non-goal count = %d, want 5 explicit downstream boundaries", len(data.NonGoals))
	}
}

// G09-K01 / SMOKE-01..06 / ITM-08: the exact 130-second duration is an
// independent logical-time property. The smoke package cannot follow owners
// because movement/death/fire data are deliberately outside its input.
func TestStart_G09K01SmokeRemainsAtAppliedOriginForExactLifetime(t *testing.T) {
	data := loadFixture(t)
	state := smoke.State{MatchActive: true, NowUS: 0}
	request := startRequest(data.Areas.First, 0)
	beforeState, beforeRequest := cloneState(state), cloneRequest(request)

	next, created, err := smoke.Start(state, request)
	if err != nil {
		t.Fatalf("Start() error = %v, want accepted immediate smoke", err)
	}
	want := smoke.Area{
		ID: request.ID, Origin: request.Origin,
		StartsAtUS: request.AtUS, ExpiresAtUS: smoke.LifetimeUS,
	}
	if !reflect.DeepEqual(created, want) {
		t.Errorf("created area = %#v, want %#v", created, want)
	}
	if !reflect.DeepEqual(state, beforeState) || !reflect.DeepEqual(request, beforeRequest) {
		t.Errorf("Start mutated input state or request: state=%#v request=%#v", state, request)
	}

	beforeExpiry, err := smoke.AdvanceTo(next, smoke.LifetimeUS-1)
	if err != nil {
		t.Fatalf("AdvanceTo(before expiry) error = %v", err)
	}
	assertAreas(t, beforeExpiry.Areas, []smoke.Area{want})
	afterExpiry, err := smoke.AdvanceTo(beforeExpiry, smoke.LifetimeUS)
	if err != nil {
		t.Fatalf("AdvanceTo(exact expiry) error = %v", err)
	}
	assertNoAreas(t, afterExpiry.Areas)
}

// G09-K02 / SMOKE-05 / MAP-07 boundary: an overlapping later smoke area must
// survive the first area's exact expiry. Fire composition itself is G13/MAP-07
// downstream and is intentionally not simulated here.
func TestStart_G09K02OverlappingAreasExpireIndependently(t *testing.T) {
	data := loadFixture(t)
	firstRequest := startRequest(data.Areas.First, 0)
	secondRequest := startRequest(data.Areas.Second, 10_000_000)
	state, first, err := smoke.Start(smoke.State{MatchActive: true}, firstRequest)
	if err != nil {
		t.Fatalf("Start(first) error = %v", err)
	}
	state, second, err := smoke.Start(state, secondRequest)
	if err != nil {
		t.Fatalf("Start(second) error = %v", err)
	}

	state, err = smoke.AdvanceTo(state, first.ExpiresAtUS)
	if err != nil {
		t.Fatalf("AdvanceTo(first expiry) error = %v", err)
	}
	assertAreas(t, state.Areas, []smoke.Area{second})
	state, err = smoke.AdvanceTo(state, second.ExpiresAtUS-1)
	if err != nil {
		t.Fatalf("AdvanceTo(second before expiry) error = %v", err)
	}
	assertAreas(t, state.Areas, []smoke.Area{second})
	state, err = smoke.AdvanceTo(state, second.ExpiresAtUS)
	if err != nil {
		t.Fatalf("AdvanceTo(second expiry) error = %v", err)
	}
	assertNoAreas(t, state.Areas)
}

// G09-K03: public state holds absolute expiry and observation time, so a
// restored match can reproduce the exact remaining lifetime without a clock.
func TestPublicState_G09K03RestoresExactRemainingLifetime(t *testing.T) {
	data := loadFixture(t)
	state, created, err := smoke.Start(smoke.State{MatchActive: true}, startRequest(data.Areas.First, 0))
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	state, err = smoke.AdvanceTo(state, 20_000_000)
	if err != nil {
		t.Fatalf("AdvanceTo(snapshot point) error = %v", err)
	}
	public, err := smoke.PublicSnapshot(state)
	if err != nil {
		t.Fatalf("PublicSnapshot() error = %v", err)
	}
	if got, want := public.AtUS, int64(20_000_000); got != want {
		t.Fatalf("public observation time = %d, want %d", got, want)
	}
	if len(public.Areas) != 1 || public.Areas[0].StartsAtUS != created.StartsAtUS || public.Areas[0].ExpiresAtUS != created.ExpiresAtUS {
		t.Fatalf("public areas = %#v, want retained start/expiry %d/%d", public.Areas, created.StartsAtUS, created.ExpiresAtUS)
	}
	if got, want := public.Areas[0].ExpiresAtUS-public.AtUS, int64(110_000_000); got != want {
		t.Fatalf("public remaining lifetime = %d, want %d", got, want)
	}
	restored, err := smoke.Restore(public)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	restored, err = smoke.AdvanceTo(restored, created.ExpiresAtUS-1)
	if err != nil {
		t.Fatalf("AdvanceTo(restored before expiry) error = %v", err)
	}
	assertAreas(t, restored.Areas, []smoke.Area{created})
	restored, err = smoke.AdvanceTo(restored, created.ExpiresAtUS)
	if err != nil {
		t.Fatalf("AdvanceTo(restored exact expiry) error = %v", err)
	}
	assertNoAreas(t, restored.Areas)
}

func TestAdvanceTo_MatchEndRemovesSmokeWithoutOwnerLifecycleInput(t *testing.T) {
	data := loadFixture(t)
	state, _, err := smoke.Start(smoke.State{MatchActive: true}, startRequest(data.Areas.First, 0))
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	state.MatchActive = false // The world owns match completion; owner death is not an input here.
	next, err := smoke.AdvanceTo(state, 1)
	if err != nil {
		t.Fatalf("AdvanceTo(completed match) error = %v", err)
	}
	assertNoAreas(t, next.Areas)
}

func TestStartRejectsInvalidInputAtomically(t *testing.T) {
	data := loadFixture(t)
	valid := startRequest(data.Areas.First, 10)
	cases := []struct {
		name    string
		state   smoke.State
		request smoke.StartRequest
		wantErr error
	}{
		{name: "inactive match", state: smoke.State{MatchActive: false, NowUS: 10, Areas: nil}, request: valid, wantErr: smoke.ErrMatchInactive},
		{name: "negative time", state: smoke.State{MatchActive: true, NowUS: 0, Areas: nil}, request: startRequest(data.Areas.First, -1), wantErr: smoke.ErrInvalidTime},
		{name: "earlier than state", state: smoke.State{MatchActive: true, NowUS: 11, Areas: nil}, request: valid, wantErr: smoke.ErrInvalidTime},
		{name: "missing identifier", state: smoke.State{MatchActive: true, NowUS: 10, Areas: nil}, request: smoke.StartRequest{Origin: valid.Origin, AtUS: 10}, wantErr: smoke.ErrInvalidArea},
		{name: "duplicate identifier", state: smoke.State{MatchActive: true, NowUS: 10, Areas: []smoke.Area{{ID: valid.ID, Origin: valid.Origin, StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}}}, request: valid, wantErr: smoke.ErrInvalidArea},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeState, beforeRequest := cloneState(tc.state), cloneRequest(tc.request)
			next, _, err := smoke.Start(tc.state, tc.request)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Start() error = %v, want %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(next, beforeState) {
				t.Errorf("rejected next state = %#v, want unchanged %#v", next, beforeState)
			}
			if !reflect.DeepEqual(tc.state, beforeState) || !reflect.DeepEqual(tc.request, beforeRequest) {
				t.Errorf("rejected Start mutated state or request: state=%#v request=%#v", tc.state, tc.request)
			}
		})
	}
}

func TestStartAcceptsLastRepresentableExpiryAndRejectsOverflowAtomically(t *testing.T) {
	data := loadFixture(t)
	lastStart := int64(math.MaxInt64 - smoke.LifetimeUS)
	state := smoke.State{MatchActive: true, NowUS: lastStart, Areas: nil}
	accepted, created, err := smoke.Start(state, startRequest(data.Areas.First, lastStart))
	if err != nil {
		t.Fatalf("Start(last representable expiry) error = %v", err)
	}
	if got, want := created.ExpiresAtUS, int64(math.MaxInt64); got != want {
		t.Errorf("last representable expiry = %d, want %d", got, want)
	}
	beforeState := cloneState(accepted)
	overflowRequest := startRequest(data.Areas.Second, lastStart+1)
	beforeRequest := cloneRequest(overflowRequest)
	next, _, err := smoke.Start(accepted, overflowRequest)
	if !errors.Is(err, smoke.ErrInvalidTime) {
		t.Fatalf("Start(unrepresentable expiry) error = %v, want ErrInvalidTime", err)
	}
	if !reflect.DeepEqual(next, beforeState) || !reflect.DeepEqual(accepted, beforeState) || !reflect.DeepEqual(overflowRequest, beforeRequest) {
		t.Errorf("overflow rejection failed atomicity: next=%#v state=%#v request=%#v", next, accepted, overflowRequest)
	}
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	path := filepath.Join(repositoryRoot(t), "tests", "fixtures", "G09", "smoke-contract.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var data fixture
	if err := json.Unmarshal(contents, &data); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	return data
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
}

func startRequest(area fixtureArea, atUS int64) smoke.StartRequest {
	return smoke.StartRequest{ID: area.ID, Origin: toCell(area.Origin), AtUS: atUS}
}

func toCell(cell fixtureCell) geometry.Cell { return geometry.Cell{Col: cell.Col, Row: cell.Row} }

func cloneState(state smoke.State) smoke.State {
	cloned := state
	if state.Areas != nil {
		cloned.Areas = make([]smoke.Area, len(state.Areas))
		copy(cloned.Areas, state.Areas)
	}
	return cloned
}

func cloneRequest(request smoke.StartRequest) smoke.StartRequest {
	return request
}

func assertAreas(t *testing.T, got, want []smoke.Area) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("areas = %#v, want %#v", got, want)
	}
}

func assertNoAreas(t *testing.T, got []smoke.Area) {
	t.Helper()
	if len(got) != 0 {
		t.Errorf("areas = %#v, want no active areas", got)
	}
}
