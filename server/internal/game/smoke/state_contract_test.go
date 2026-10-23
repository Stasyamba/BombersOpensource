package smoke_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
)

type stateFixture struct {
	Version string `json:"version"`
	ClockUS struct {
		FirstStart            int64 `json:"first_start"`
		SecondStart           int64 `json:"second_start"`
		Snapshot              int64 `json:"snapshot"`
		SpareCapacityInputNow int64 `json:"spare_capacity_input_now"`
		LaterStart            int64 `json:"later_start"`
		FirstExpiryStart      int64 `json:"first_expiry_start"`
	} `json:"clock_us"`
}

func TestLogicalClock_G09AcceptsEqualMomentsAndStartAdvancesReplacement(t *testing.T) {
	data := loadStateFixture(t)
	areas := loadFixture(t).Areas
	initial := smoke.State{MatchActive: true, NowUS: data.ClockUS.FirstStart, Areas: nil}

	afterFirst, first, err := smoke.Start(initial, startRequest(areas.First, data.ClockUS.FirstStart))
	if err != nil {
		t.Fatalf("Start(first) error = %v", err)
	}
	if got, want := afterFirst.NowUS, data.ClockUS.FirstStart; got != want {
		t.Fatalf("first replacement NowUS = %d, want %d", got, want)
	}
	afterSecond, second, err := smoke.Start(afterFirst, startRequest(areas.Second, data.ClockUS.SecondStart))
	if err != nil {
		t.Fatalf("Start(second) error = %v", err)
	}
	if got, want := afterSecond.NowUS, data.ClockUS.SecondStart; got != want {
		t.Fatalf("second replacement NowUS = %d, want %d", got, want)
	}
	if !reflect.DeepEqual(afterSecond.Areas, []smoke.Area{first, second}) {
		t.Fatalf("sequential Start areas = %#v, want %#v", afterSecond.Areas, []smoke.Area{first, second})
	}

	equal, err := smoke.AdvanceTo(afterSecond, data.ClockUS.SecondStart)
	if err != nil {
		t.Fatalf("AdvanceTo(equal NowUS) error = %v", err)
	}
	if !reflect.DeepEqual(equal, afterSecond) {
		t.Errorf("equal-time AdvanceTo result = %#v, want exact replacement %#v", equal, afterSecond)
	}
	laterRequest := smoke.StartRequest{ID: "smoke-later", Origin: second.Origin, AtUS: data.ClockUS.LaterStart}
	later, _, err := smoke.Start(equal, laterRequest)
	if err != nil {
		t.Fatalf("Start(later chronological request) error = %v", err)
	}
	if got, want := later.NowUS, data.ClockUS.LaterStart; got != want {
		t.Errorf("later replacement NowUS = %d, want %d", got, want)
	}
}

func TestReplacementValues_G09DoNotAliasSpareCapacityInputsOrSnapshots(t *testing.T) {
	data := loadStateFixture(t)
	areas := loadFixture(t).Areas
	first := smoke.Area{ID: areas.First.ID, Origin: toCell(areas.First.Origin), StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}
	inputAreas := make([]smoke.Area, 1, 4)
	inputAreas[0] = first
	input := smoke.State{MatchActive: true, NowUS: data.ClockUS.SpareCapacityInputNow, Areas: inputAreas}
	spareView := input.Areas[:cap(input.Areas)]
	beforeInput := cloneState(input)
	request := smoke.StartRequest{ID: areas.Second.ID, Origin: toCell(areas.Second.Origin), AtUS: data.ClockUS.LaterStart}

	next, _, err := smoke.Start(input, request)
	if err != nil {
		t.Fatalf("Start(spare-capacity input) error = %v", err)
	}
	if !reflect.DeepEqual(input, beforeInput) || spareView[1] != (smoke.Area{}) {
		t.Fatalf("Start mutated input or spare capacity: input=%#v spare=%#v", input, spareView)
	}
	nextBeforeMutation := cloneState(next)
	next.Areas[0].ID = "mutated-returned-state"
	if !reflect.DeepEqual(input, beforeInput) || spareView[1] != (smoke.Area{}) {
		t.Errorf("mutating returned State changed prior input: input=%#v spare=%#v", input, spareView)
	}

	beforePublicSnapshotInput := cloneState(nextBeforeMutation)
	public, err := smoke.PublicSnapshot(nextBeforeMutation)
	if err != nil {
		t.Fatalf("PublicSnapshot() error = %v", err)
	}
	publicBeforeMutation := clonePublicState(public)
	if !reflect.DeepEqual(nextBeforeMutation, beforePublicSnapshotInput) {
		t.Fatalf("PublicSnapshot mutated State: got %#v, want %#v", nextBeforeMutation, beforePublicSnapshotInput)
	}
	public.Areas[0].ID = "mutated-public-snapshot"
	if !reflect.DeepEqual(nextBeforeMutation, beforePublicSnapshotInput) {
		t.Fatalf("mutating PublicSnapshot changed State: got %#v, want %#v", nextBeforeMutation, beforePublicSnapshotInput)
	}
	if got, want := nextBeforeMutation.Areas[0].ID, first.ID; got != want {
		t.Errorf("mutating PublicSnapshot changed State ID = %q, want %q", got, want)
	}

	publicForRestore := clonePublicState(publicBeforeMutation)
	restored, err := smoke.Restore(publicForRestore)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	restored.Areas[0].ID = "mutated-restored-state"
	if !reflect.DeepEqual(publicForRestore, publicBeforeMutation) {
		t.Errorf("mutating restored State changed PublicState: got %#v, want %#v", publicForRestore, publicBeforeMutation)
	}
	publicForRestore.Areas[0].ID = "mutated-public-after-restore"
	if got, want := restored.Areas[0].ID, smoke.EffectID("mutated-restored-state"); got != want {
		t.Errorf("mutating PublicState changed restored State ID = %q, want %q", got, want)
	}
}

func TestAdvanceTo_G09CompactionOwnsTwoAreaSpareCapacityState(t *testing.T) {
	data := loadStateFixture(t)
	are := loadFixture(t).Areas
	first := activeArea(are.First, data.ClockUS.FirstStart)
	second := activeArea(are.Second, data.ClockUS.SecondStart)
	areas := make([]smoke.Area, 2, 4)
	areas[0], areas[1] = first, second
	input := smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: areas}
	spareView := input.Areas[:cap(input.Areas)]
	beforeInput := cloneState(input)

	next, err := smoke.AdvanceTo(input, first.ExpiresAtUS)
	if err != nil {
		t.Fatalf("AdvanceTo(first expiry) error = %v", err)
	}
	if !reflect.DeepEqual(input, beforeInput) || spareView[2] != (smoke.Area{}) || spareView[3] != (smoke.Area{}) {
		t.Fatalf("expiry-compacting AdvanceTo changed input or spare capacity: input=%#v spare=%#v", input, spareView)
	}
	if got, want := next.NowUS, first.ExpiresAtUS; got != want {
		t.Fatalf("compacted replacement NowUS = %d, want %d", got, want)
	}
	if !reflect.DeepEqual(next.Areas, []smoke.Area{second}) {
		t.Fatalf("compacted replacement areas = %#v, want %#v", next.Areas, []smoke.Area{second})
	}

	next.Areas[0].ID = "mutated-compacted-output"
	if got, want := input.Areas[1].ID, second.ID; got != want {
		t.Errorf("mutating compacted output changed prior input ID = %q, want %q", got, want)
	}
	input.Areas[1].ID = "mutated-prior-input"
	if got, want := next.Areas[0].ID, smoke.EffectID("mutated-compacted-output"); got != want {
		t.Errorf("mutating prior input changed compacted output ID = %q, want %q", got, want)
	}
}

func TestRejectedCalls_G09PreserveNilAndAllocatedEmptyShapes(t *testing.T) {
	data := loadStateFixture(t)
	are := loadFixture(t).Areas.First
	for _, tc := range []struct {
		name  string
		state smoke.State
	}{
		{name: "nil areas", state: smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: nil}},
		{name: "allocated empty areas", state: smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: make([]smoke.Area, 0)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := cloneState(tc.state)
			next, _, err := smoke.Start(tc.state, smoke.StartRequest{ID: are.ID, Origin: toCell(are.Origin), AtUS: -1})
			if !errors.Is(err, smoke.ErrInvalidTime) {
				t.Fatalf("Start(negative time) error = %v, want ErrInvalidTime", err)
			}
			if !reflect.DeepEqual(next, before) || !reflect.DeepEqual(tc.state, before) {
				t.Errorf("rejected Start changed nil/empty shape: next=%#v input=%#v want=%#v", next, tc.state, before)
			}
		})
	}
}

func TestAdvanceTo_G09RejectsInvalidTimesAtomicallyAndRepeatsEqualTime(t *testing.T) {
	data := loadStateFixture(t)
	area := activeArea(loadFixture(t).Areas.First, 0)
	state := smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: []smoke.Area{area}}
	for _, tc := range []struct {
		name    string
		atUS    int64
		wantErr error
	}{
		{name: "negative", atUS: -1, wantErr: smoke.ErrInvalidTime},
		{name: "backward", atUS: data.ClockUS.Snapshot - 1, wantErr: smoke.ErrInvalidTime},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := cloneState(state)
			next, err := smoke.AdvanceTo(state, tc.atUS)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("AdvanceTo(%d) error = %v, want %v", tc.atUS, err, tc.wantErr)
			}
			if !reflect.DeepEqual(next, before) || !reflect.DeepEqual(state, before) {
				t.Errorf("rejected AdvanceTo changed state: next=%#v input=%#v want=%#v", next, state, before)
			}
		})
	}
	beforeEqual := cloneState(state)
	equal, err := smoke.AdvanceTo(state, state.NowUS)
	if err != nil {
		t.Fatalf("AdvanceTo(equal) error = %v", err)
	}
	if !reflect.DeepEqual(equal, beforeEqual) || !reflect.DeepEqual(state, beforeEqual) {
		t.Errorf("equal AdvanceTo result/input = %#v/%#v, want %#v", equal, state, beforeEqual)
	}
}

func TestMalformedValues_G09RejectEveryAPIAtomically(t *testing.T) {
	data := loadStateFixture(t)
	are := loadFixture(t).Areas
	validRequest := smoke.StartRequest{ID: are.Second.ID, Origin: toCell(are.Second.Origin), AtUS: data.ClockUS.Snapshot}
	validArea := activeArea(are.First, 0)

	t.Run("Start invalid state", func(t *testing.T) {
		state := smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: []smoke.Area{validArea, validArea}}
		before := cloneState(state)
		next, _, err := smoke.Start(state, validRequest)
		if !errors.Is(err, smoke.ErrInvalidState) {
			t.Fatalf("Start(invalid state) error = %v, want ErrInvalidState", err)
		}
		if !reflect.DeepEqual(next, before) || !reflect.DeepEqual(state, before) {
			t.Errorf("Start invalid-state atomicity = next %#v input %#v want %#v", next, state, before)
		}
	})

	t.Run("AdvanceTo invalid state", func(t *testing.T) {
		state := smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: []smoke.Area{{ID: are.First.ID, Origin: toCell(are.First.Origin), StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS - 1}}}
		before := cloneState(state)
		next, err := smoke.AdvanceTo(state, data.ClockUS.Snapshot)
		if !errors.Is(err, smoke.ErrInvalidState) {
			t.Fatalf("AdvanceTo(invalid state) error = %v, want ErrInvalidState", err)
		}
		if !reflect.DeepEqual(next, before) || !reflect.DeepEqual(state, before) {
			t.Errorf("AdvanceTo invalid-state atomicity = next %#v input %#v want %#v", next, state, before)
		}
	})

	t.Run("PublicSnapshot invalid state", func(t *testing.T) {
		state := smoke.State{MatchActive: true, NowUS: data.ClockUS.Snapshot, Areas: []smoke.Area{{Origin: toCell(are.First.Origin), StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}}}
		before := cloneState(state)
		public, err := smoke.PublicSnapshot(state)
		if !errors.Is(err, smoke.ErrInvalidState) {
			t.Fatalf("PublicSnapshot(invalid state) error = %v, want ErrInvalidState", err)
		}
		if !reflect.DeepEqual(public, smoke.PublicState{}) || !reflect.DeepEqual(state, before) {
			t.Errorf("PublicSnapshot invalid-state atomicity = public %#v input %#v want zero/%#v", public, state, before)
		}
	})

	t.Run("Restore invalid public lifetime", func(t *testing.T) {
		public := smoke.PublicState{AtUS: data.ClockUS.Snapshot, MatchActive: true, Areas: []smoke.PublicArea{{ID: are.First.ID, Origin: toCell(are.First.Origin), StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS - 1}}}
		before := clonePublicState(public)
		restored, err := smoke.Restore(public)
		if !errors.Is(err, smoke.ErrInvalidState) {
			t.Fatalf("Restore(invalid public lifetime) error = %v, want ErrInvalidState", err)
		}
		if !reflect.DeepEqual(restored, smoke.State{}) || !reflect.DeepEqual(public, before) {
			t.Errorf("Restore invalid-lifetime atomicity = state %#v input %#v want zero/%#v", restored, public, before)
		}
	})

	t.Run("Restore expired public area", func(t *testing.T) {
		public := smoke.PublicState{AtUS: smoke.LifetimeUS, MatchActive: true, Areas: []smoke.PublicArea{{ID: are.First.ID, Origin: toCell(are.First.Origin), StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}}}
		before := clonePublicState(public)
		restored, err := smoke.Restore(public)
		if !errors.Is(err, smoke.ErrInvalidState) {
			t.Fatalf("Restore(expired public area) error = %v, want ErrInvalidState", err)
		}
		if !reflect.DeepEqual(restored, smoke.State{}) || !reflect.DeepEqual(public, before) {
			t.Errorf("Restore expired-area atomicity = state %#v input %#v want zero/%#v", restored, public, before)
		}
	})

	t.Run("Restore negative public time", func(t *testing.T) {
		public := smoke.PublicState{AtUS: -1, MatchActive: true, Areas: nil}
		before := clonePublicState(public)
		restored, err := smoke.Restore(public)
		if !errors.Is(err, smoke.ErrInvalidTime) {
			t.Fatalf("Restore(negative public time) error = %v, want ErrInvalidTime", err)
		}
		if !reflect.DeepEqual(restored, smoke.State{}) || !reflect.DeepEqual(public, before) {
			t.Errorf("Restore negative-time atomicity = state %#v input %#v want zero/%#v", restored, public, before)
		}
	})
}

func TestRecoveryAndCleanup_G09RoundTripTwoIndependentAreas(t *testing.T) {
	data := loadStateFixture(t)
	are := loadFixture(t).Areas
	state, first, err := smoke.Start(smoke.State{MatchActive: true, NowUS: data.ClockUS.FirstStart}, startRequest(are.First, data.ClockUS.FirstStart))
	if err != nil {
		t.Fatalf("Start(first) error = %v", err)
	}
	state, second, err := smoke.Start(state, startRequest(are.Second, data.ClockUS.SecondStart))
	if err != nil {
		t.Fatalf("Start(second) error = %v", err)
	}
	state, err = smoke.AdvanceTo(state, data.ClockUS.Snapshot)
	if err != nil {
		t.Fatalf("AdvanceTo(snapshot) error = %v", err)
	}
	public, err := smoke.PublicSnapshot(state)
	if err != nil {
		t.Fatalf("PublicSnapshot(two areas) error = %v", err)
	}
	restored, err := smoke.Restore(public)
	if err != nil {
		t.Fatalf("Restore(two areas) error = %v", err)
	}
	if got, want := restored.NowUS, data.ClockUS.Snapshot; got != want {
		t.Errorf("restored NowUS = %d, want %d", got, want)
	}
	if !restored.MatchActive || !reflect.DeepEqual(restored.Areas, []smoke.Area{first, second}) {
		t.Errorf("restored two-area state = %#v, want active %#v", restored, []smoke.Area{first, second})
	}
	matchEndInput := cloneState(restored)
	matchEndInput.MatchActive = false
	completedBoth, err := smoke.AdvanceTo(matchEndInput, data.ClockUS.Snapshot)
	if err != nil {
		t.Fatalf("AdvanceTo(two-area match completion) error = %v", err)
	}
	if completedBoth.MatchActive || completedBoth.NowUS != data.ClockUS.Snapshot || len(completedBoth.Areas) != 0 {
		t.Errorf("two-area match completion = %#v, want inactive empty state at %d", completedBoth, data.ClockUS.Snapshot)
	}

	lateRequest := smoke.StartRequest{ID: "smoke-after-first-expiry", Origin: second.Origin, AtUS: data.ClockUS.FirstExpiryStart}
	lateStart, lateArea, err := smoke.Start(restored, lateRequest)
	if err != nil {
		t.Fatalf("Start(first exact expiry) error = %v", err)
	}
	if got, want := lateStart.NowUS, data.ClockUS.FirstExpiryStart; got != want {
		t.Errorf("late Start NowUS = %d, want %d", got, want)
	}
	if got, want := lateArea.ExpiresAtUS, data.ClockUS.FirstExpiryStart+smoke.LifetimeUS; got != want {
		t.Errorf("late Start expiry = %d, want %d", got, want)
	}
	if !reflect.DeepEqual(lateStart.Areas, []smoke.Area{second, lateArea}) {
		t.Errorf("late Start areas = %#v, want surviving second plus new area %#v", lateStart.Areas, []smoke.Area{second, lateArea})
	}

	afterFirst, err := smoke.AdvanceTo(restored, first.ExpiresAtUS)
	if err != nil {
		t.Fatalf("AdvanceTo(first cleanup) error = %v", err)
	}
	if !reflect.DeepEqual(afterFirst.Areas, []smoke.Area{second}) {
		t.Errorf("first cleanup areas = %#v, want %#v", afterFirst.Areas, []smoke.Area{second})
	}
	afterFirst.MatchActive = false
	completed, err := smoke.AdvanceTo(afterFirst, second.ExpiresAtUS-1)
	if err != nil {
		t.Fatalf("AdvanceTo(match completion) error = %v", err)
	}
	if completed.MatchActive || completed.NowUS != second.ExpiresAtUS-1 || len(completed.Areas) != 0 {
		t.Errorf("completed cleanup state = %#v, want inactive no areas at %d", completed, second.ExpiresAtUS-1)
	}
}

func loadStateFixture(t *testing.T) stateFixture {
	t.Helper()
	path := filepath.Join(repositoryRoot(t), "tests", "fixtures", "G09", "smoke-state-v2.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read state fixture %s: %v", path, err)
	}
	var data stateFixture
	if err := json.Unmarshal(contents, &data); err != nil {
		t.Fatalf("decode state fixture %s: %v", path, err)
	}
	if data.Version != "g09-smoke-state/v2" || data.ClockUS.FirstStart != 0 || data.ClockUS.SecondStart <= data.ClockUS.FirstStart || data.ClockUS.Snapshot <= data.ClockUS.SecondStart || data.ClockUS.LaterStart <= data.ClockUS.SpareCapacityInputNow || data.ClockUS.FirstExpiryStart != smoke.LifetimeUS {
		t.Fatalf("invalid G09 state fixture: %#v", data)
	}
	return data
}

func activeArea(area fixtureArea, startsAtUS int64) smoke.Area {
	return smoke.Area{ID: area.ID, Origin: toCell(area.Origin), StartsAtUS: startsAtUS, ExpiresAtUS: startsAtUS + smoke.LifetimeUS}
}

func clonePublicState(public smoke.PublicState) smoke.PublicState {
	cloned := public
	if public.Areas != nil {
		cloned.Areas = make([]smoke.PublicArea, len(public.Areas))
		copy(cloned.Areas, public.Areas)
	}
	return cloned
}
