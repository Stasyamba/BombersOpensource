package energy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

type energyFixture struct {
	FreeCap              int64  `json:"free_cap"`
	EntryCost            int    `json:"entry_cost"`
	RegenIntervalSeconds int64  `json:"regen_interval_seconds"`
	Anchor               string `json:"anchor"`
	MaterializeCases     []struct {
		ID                 string `json:"id"`
		Seconds            int64  `json:"seconds"`
		BeforeUnits        int64  `json:"before_units"`
		AfterUnits         int64  `json:"after_units"`
		AfterAnchorSeconds *int64 `json:"after_anchor_seconds"`
	} `json:"materialize_cases"`
}

func TestMaterialize_RetainsRecoveryRemainderAndSoftCap(t *testing.T) {
	f := loadEnergyFixture(t)
	anchor := fixtureAnchor(t, f)
	for _, tc := range f.MaterializeCases {
		t.Run(tc.ID, func(t *testing.T) {
			got, err := Materialize(State{Units: tc.BeforeUnits, RegenAnchorAt: &anchor}, anchor.Add(time.Duration(tc.Seconds)*time.Second))
			if err != nil {
				t.Fatalf("Materialize: %v", err)
			}
			if got.Units != tc.AfterUnits || got.ReservedUnits != 0 {
				t.Fatalf("state=%+v, want units/reserved=%d/0", got, tc.AfterUnits)
			}
			assertAnchorOffset(t, anchor, got.RegenAnchorAt, tc.AfterAnchorSeconds)
		})
	}
}

func TestReserveAndRelease_UseTotalEnergyAndAreOneTime(t *testing.T) {
	at := fixtureAnchor(t, loadEnergyFixture(t))
	reserved, err := Reserve(State{Units: FreeCap}, at)
	if err != nil {
		t.Fatalf("Reserve full energy: %v", err)
	}
	if reserved.Units != FreeCap || reserved.ReservedUnits != EntryCost || reserved.RegenAnchorAt != nil {
		t.Fatalf("reserve=%+v, want 40 total/3 reserved/no anchor", reserved)
	}
	if _, err := Materialize(reserved, at.Add(2*RegenInterval)); err != nil {
		t.Fatalf("Materialize total 40 reservation: %v", err)
	} else if got, _ := Materialize(reserved, at.Add(2*RegenInterval)); got != reserved {
		t.Fatalf("reservation at total 40 regenerated: got=%+v want=%+v", got, reserved)
	}
	if _, err := Reserve(reserved, at); !errors.Is(err, ErrReservationExists) {
		t.Fatalf("duplicate reserve error=%v, want ErrReservationExists", err)
	}
	released, err := ReleaseReservation(reserved, at)
	if err != nil {
		t.Fatalf("ReleaseReservation: %v", err)
	}
	if released.Units != FreeCap || released.ReservedUnits != 0 || released.RegenAnchorAt != nil {
		t.Fatalf("release=%+v, want 40/0/no anchor", released)
	}
	if _, err := ReleaseReservation(released, at); !errors.Is(err, ErrNoReservation) {
		t.Fatalf("duplicate release error=%v, want ErrNoReservation", err)
	}
}

func TestCommitAndRefund_StartRecoveryAndMayExceedFreeCap(t *testing.T) {
	at := fixtureAnchor(t, loadEnergyFixture(t))
	committed, err := CommitReservation(State{Units: 40, ReservedUnits: EntryCost}, at)
	if err != nil {
		t.Fatalf("CommitReservation: %v", err)
	}
	if committed.Units != 37 || committed.ReservedUnits != 0 || committed.RegenAnchorAt == nil || !committed.RegenAnchorAt.Equal(at) {
		t.Fatalf("commit=%+v, want 37/0/anchor at commit", committed)
	}
	recovered, err := Materialize(committed, at.Add(RegenInterval))
	if err != nil {
		t.Fatalf("Materialize after start: %v", err)
	}
	refunded, err := RefundEntry(recovered, at.Add(RegenInterval))
	if err != nil {
		t.Fatalf("RefundEntry: %v", err)
	}
	if refunded.Units != 41 || refunded.ReservedUnits != 0 || refunded.RegenAnchorAt != nil {
		t.Fatalf("refund=%+v, want 41/0/no anchor", refunded)
	}
}

func TestApplyLevelMinimum_PreservesExcess(t *testing.T) {
	at := fixtureAnchor(t, loadEnergyFixture(t))
	for _, tc := range []struct {
		name         string
		before, want int64
	}{{"below cap", 25, 40}, {"above cap", 45, 45}} {
		t.Run(tc.name, func(t *testing.T) {
			anchor := at
			got, err := ApplyLevelMinimum(State{Units: tc.before, RegenAnchorAt: &anchor}, at)
			if err != nil {
				t.Fatalf("ApplyLevelMinimum: %v", err)
			}
			if got.Units != tc.want || got.ReservedUnits != 0 || got.RegenAnchorAt != nil {
				t.Fatalf("level state=%+v, want %d/0/no anchor", got, tc.want)
			}
		})
	}
}

func TestMutations_MaterializeFirstAndRejectInvalidStates(t *testing.T) {
	at := fixtureAnchor(t, loadEnergyFixture(t))
	anchor := at
	for _, tc := range []struct {
		name string
		call func(State, time.Time) (State, error)
		in   State
		want State
	}{
		{"reserve", Reserve, State{Units: 37, RegenAnchorAt: &anchor}, State{Units: 38, ReservedUnits: EntryCost, RegenAnchorAt: timePtr(at.Add(RegenInterval))}},
		{"commit", CommitReservation, State{Units: 37, ReservedUnits: EntryCost, RegenAnchorAt: &anchor}, State{Units: 35, RegenAnchorAt: timePtr(at.Add(RegenInterval))}},
		{"release", ReleaseReservation, State{Units: 37, ReservedUnits: EntryCost, RegenAnchorAt: &anchor}, State{Units: 38, RegenAnchorAt: timePtr(at.Add(RegenInterval))}},
		{"refund", RefundEntry, State{Units: 37, RegenAnchorAt: &anchor}, State{Units: 41}},
		{"level", ApplyLevelMinimum, State{Units: 25, RegenAnchorAt: &anchor}, State{Units: 40}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.call(tc.in, at.Add(RegenInterval+50*time.Second))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if got.Units != tc.want.Units || got.ReservedUnits != tc.want.ReservedUnits {
				t.Fatalf("%s state=%+v, want=%+v", tc.name, got, tc.want)
			}
			if tc.want.RegenAnchorAt == nil {
				if got.RegenAnchorAt != nil {
					t.Fatalf("%s anchor=%v, want nil", tc.name, got.RegenAnchorAt)
				}
			} else if got.RegenAnchorAt == nil || !got.RegenAnchorAt.Equal(*tc.want.RegenAnchorAt) {
				t.Fatalf("%s anchor=%v, want=%v", tc.name, got.RegenAnchorAt, tc.want.RegenAnchorAt)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		state State
		want  error
	}{
		{"negative units", State{Units: -1}, ErrInvalidState},
		{"missing sub-cap anchor", State{Units: 37}, ErrInvalidState},
		{"full state with anchor", State{Units: 40, RegenAnchorAt: &anchor}, ErrInvalidState},
		{"insufficient available", State{Units: 2, RegenAnchorAt: &anchor}, ErrInsufficientAvailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Reserve(tc.state, at)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Reserve error=%v, want %v", err, tc.want)
			}
		})
	}
}

func timePtr(value time.Time) *time.Time { return &value }

func assertAnchorOffset(t *testing.T, origin time.Time, got *time.Time, seconds *int64) {
	t.Helper()
	if seconds == nil {
		if got != nil {
			t.Fatalf("anchor=%v, want nil", got)
		}
		return
	}
	if got == nil || !got.Equal(origin.Add(time.Duration(*seconds)*time.Second)) {
		t.Fatalf("anchor=%v, want %v", got, origin.Add(time.Duration(*seconds)*time.Second))
	}
}

func loadEnergyFixture(t *testing.T) energyFixture {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate energy fixture")
	}
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(source), "../../../tests/fixtures/D06/energy-contract-180.json")))
	if err != nil {
		t.Fatal(err)
	}
	var f energyFixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.FreeCap != FreeCap || f.EntryCost != EntryCost || f.RegenIntervalSeconds != int64(RegenInterval/time.Second) || len(f.MaterializeCases) < 6 {
		t.Fatalf("invalid fixture: %+v", f)
	}
	return f
}

func fixtureAnchor(t *testing.T, f energyFixture) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, f.Anchor)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestCreditMaterializesRecoveryBeforeGrant(t *testing.T) {
	anchor := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	now := anchor.Add(3*RegenInterval + time.Second)
	for _, tc := range []struct {
		name      string
		before    int64
		want      int64
		wantRegen bool
	}{
		{name: "below cap retains the unfinished interval", before: 8, want: 21, wantRegen: true},
		{name: "completed recovery then exceeds free cap", before: 37, want: 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Credit(State{Units: tc.before, ReservedUnits: EntryCost, RegenAnchorAt: &anchor}, now, 10)
			if err != nil || got.Units != tc.want || got.ReservedUnits != EntryCost {
				t.Fatalf("credit = %+v, %v", got, err)
			}
			if tc.wantRegen {
				if want := anchor.Add(3 * RegenInterval); got.RegenAnchorAt == nil || !got.RegenAnchorAt.Equal(want) {
					t.Fatalf("recovery anchor = %v, want %v", got.RegenAnchorAt, want)
				}
			} else if got.RegenAnchorAt != nil {
				t.Fatalf("above-cap recovery anchor = %v, want nil", got.RegenAnchorAt)
			}
		})
	}
}
