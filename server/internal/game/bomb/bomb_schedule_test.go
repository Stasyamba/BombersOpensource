package bomb_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

type scheduleFixture struct {
	Version           string           `json:"version"`
	Units             units            `json:"units"`
	PulseExamples     []pulseExample   `json:"pulse_examples"`
	ReadinessEquality equalityCase     `json:"readiness_equality"`
	Capacity          capacityCase     `json:"capacity"`
	LatePower         powerCase        `json:"late_power"`
	Simultaneous      simultaneousCase `json:"simultaneous_impulse"`
}

type units struct {
	Time            string `json:"time"`
	FuseDelayUS     int64  `json:"fuse_delay_us"`
	PulseIntervalUS int64  `json:"pulse_interval_us"`
	BaseRangeCells  int    `json:"base_range_cells"`
}

type pulseExample struct {
	ID            string  `json:"id"`
	InstalledAtUS int64   `json:"installed_at_us"`
	ReadyAtUS     int64   `json:"ready_at_us"`
	PulsesUS      []int64 `json:"pulses_us"`
	ExplodesAtUS  int64   `json:"explodes_at_us"`
	ElapsedUS     int64   `json:"elapsed_us"`
}

type equalityCase struct {
	ID            string `json:"id"`
	InstalledAtUS int64  `json:"installed_at_us"`
	ReadyAtUS     int64  `json:"ready_at_us"`
	PulseUS       int64  `json:"pulse_us"`
}

type capacityCase struct {
	BaseCapacity                     int `json:"base_capacity"`
	InitialAvailableCharges          int `json:"initial_available_charges"`
	AvailableAfterPlace              int `json:"available_after_place"`
	AvailableAfterOneReturn          int `json:"available_after_one_return"`
	AvailableAfterReplayedActivation int `json:"available_after_replayed_activation"`
}

type powerCase struct {
	PowerBoosts int `json:"power_boosts"`
	RangeCells  int `json:"range_cells"`
}

type simultaneousCase struct {
	AtUS                     int64           `json:"at_us"`
	ReadyBombs               []scheduledBomb `json:"ready_bombs"`
	RetainedYoungBomb        scheduledBomb   `json:"retained_young_bomb"`
	ChargesAfterFirstImpulse []ownerCharge   `json:"charges_after_first_impulse"`
	YoungExplodesAtUS        int64           `json:"young_explodes_at_us"`
	ChargesAfterYoung        []ownerCharge   `json:"charges_after_young"`
}

type scheduledBomb struct {
	BombID     bomb.BombID  `json:"bomb_id"`
	OwnerID    bomb.OwnerID `json:"owner_id"`
	Cell       fixtureCell  `json:"cell"`
	PlacedAtUS int64        `json:"placed_at_us"`
	RangeCells int          `json:"range_cells"`
}

type fixtureCell struct {
	Col int64 `json:"col"`
	Row int64 `json:"row"`
}

type ownerCharge struct {
	OwnerID          bomb.OwnerID `json:"owner_id"`
	AvailableCharges int          `json:"available_charges"`
}

func TestScheduleConstants_G04K01UseFixtureUnits(t *testing.T) {
	fixture := loadFixture(t)
	if got, want := bomb.FuseDelayUS, fixture.Units.FuseDelayUS; got != want {
		t.Errorf("FuseDelayUS = %d, want %d", got, want)
	}
	if got, want := bomb.PulseIntervalUS, fixture.Units.PulseIntervalUS; got != want {
		t.Errorf("PulseIntervalUS = %d, want %d", got, want)
	}
	if got, want := bomb.BaseRangeCells, fixture.Units.BaseRangeCells; got != want {
		t.Errorf("BaseRangeCells = %d, want %d", got, want)
	}
}

func TestPlace_G04K01BMB01DebitsOneChargeAndRejectsCapacity(t *testing.T) {
	fixture := loadFixture(t)
	state := activeState(owner("joe", true, fixture.Capacity.BaseCapacity, fixture.Capacity.InitialAvailableCharges, 0))
	request := validPlace("b-1", "joe", 0)
	beforePlace := cloneState(state)

	placed, receipt, err := bomb.Place(state, request)
	if err != nil {
		t.Fatalf("Place(first) error = %v, want accepted placement", err)
	}
	wantReceipt := bomb.PlaceReceipt{BombID: request.BombID, PlacedAtUS: request.PlacedAtUS, ReadyAtUS: request.PlacedAtUS + fixture.Units.FuseDelayUS}
	if receipt != wantReceipt {
		t.Errorf("Place(first) receipt = %#v, want %#v", receipt, wantReceipt)
	}
	wantBomb := bomb.Bomb{ID: request.BombID, OwnerID: request.OwnerID, Cell: request.TargetCell, PlacedAtUS: request.PlacedAtUS}
	if !reflect.DeepEqual(placed.Bombs, []bomb.Bomb{wantBomb}) {
		t.Errorf("Place(first) bombs = %#v, want %#v", placed.Bombs, []bomb.Bomb{wantBomb})
	}
	if !reflect.DeepEqual(state, beforePlace) {
		t.Errorf("Place(first) mutated caller state: got %#v, want %#v", state, beforePlace)
	}
	if got := ownerByID(t, placed, "joe").AvailableCharges; got != fixture.Capacity.AvailableAfterPlace {
		t.Errorf("available charges after first placement = %d, want %d", got, fixture.Capacity.AvailableAfterPlace)
	}

	beforeSecond := cloneState(placed)
	rejected, _, err := bomb.Place(placed, validPlace("b-2", "joe", 10))
	if !errors.Is(err, bomb.ErrNoCharges) {
		t.Fatalf("Place(second at capacity) error = %v, want ErrNoCharges", err)
	}
	if !reflect.DeepEqual(rejected, beforeSecond) {
		t.Errorf("second rejected placement result = %#v, want %#v", rejected, beforeSecond)
	}
	if !reflect.DeepEqual(placed, beforeSecond) {
		t.Errorf("second rejected placement mutated caller state: got %#v, want %#v", placed, beforeSecond)
	}
}

func TestPlace_G04K01BMB03RejectsWithoutCharging(t *testing.T) {
	fixture := loadFixture(t)
	cases := []struct {
		name    string
		state   bomb.MatchState
		request bomb.PlaceRequest
		wantErr error
	}{
		{
			name:    "match-not-running",
			state:   inactiveState(owner("joe", true, 1, 1, 0)),
			request: validPlace("b-inactive", "joe", 0),
			wantErr: bomb.ErrMatchInactive,
		},
		{
			name:    "dead-owner",
			state:   activeState(owner("joe", false, 1, 1, 0)),
			request: validPlace("b-dead", "joe", 0),
			wantErr: bomb.ErrOwnerDead,
		},
		{
			name:  "target-is-not-owners-current-cell",
			state: activeState(owner("joe", true, fixture.Capacity.BaseCapacity, fixture.Capacity.InitialAvailableCharges, 0)),
			request: bomb.PlaceRequest{
				BombID: "b-remote", OwnerID: "joe", OwnerCell: geometry.Cell{Col: 0, Row: 0}, TargetCell: geometry.Cell{Col: 1, Row: 0}, TargetPassable: true,
			},
			wantErr: bomb.ErrInvalidCell,
		},
		{
			name:  "target-is-not-passable",
			state: activeState(owner("joe", true, 1, 1, 0)),
			request: bomb.PlaceRequest{
				BombID: "b-wall", OwnerID: "joe", TargetPassable: false,
			},
			wantErr: bomb.ErrInvalidCell,
		},
		{
			name:  "target-already-has-placed-item",
			state: activeState(owner("joe", true, 1, 1, 0)),
			request: bomb.PlaceRequest{
				BombID: "b-item", OwnerID: "joe", TargetPassable: true, TargetHasItem: true,
			},
			wantErr: bomb.ErrOccupiedCell,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := cloneState(tc.state)
			got, _, err := bomb.Place(tc.state, tc.request)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Place() error = %v, want %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(got, before) {
				t.Errorf("rejected placement state = %#v, want %#v", got, before)
			}
			if !reflect.DeepEqual(tc.state, before) {
				t.Errorf("rejected placement mutated caller state = %#v, want %#v", tc.state, before)
			}
			if charges := ownerByID(t, got, "joe").AvailableCharges; charges != ownerByID(t, before, "joe").AvailableCharges {
				t.Errorf("rejected placement charges = %d, want unchanged %d", charges, ownerByID(t, before, "joe").AvailableCharges)
			}
		})
	}
}

func TestActivate_G04K01BMB03BMB04UsesGlobalPulseSchedule(t *testing.T) {
	fixture := loadFixture(t)
	for _, tc := range fixture.PulseExamples {
		t.Run(tc.ID, func(t *testing.T) {
			state := activeState(owner("joe", true, 1, 0, 0))
			state.Bombs = []bomb.Bomb{{ID: "b-" + bomb.BombID(tc.ID), OwnerID: "joe", Cell: geometry.Cell{}, PlacedAtUS: tc.InstalledAtUS}}

			for _, atUS := range tc.PulsesUS {
				input := cloneState(state)
				next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: atUS})
				if err != nil {
					t.Fatalf("Activate(%d) error = %v, want accepted global impulse", atUS, err)
				}
				if atUS == tc.ExplodesAtUS {
					want := bomb.Explosion{BombID: input.Bombs[0].ID, OwnerID: input.Bombs[0].OwnerID, Cell: input.Bombs[0].Cell, ExplodedAtUS: tc.ExplodesAtUS, RangeCells: fixture.Units.BaseRangeCells}
					assertExplosionSet(t, explosions, []bomb.Explosion{want})
					if got := explosions[0].ExplodedAtUS - tc.InstalledAtUS; got != tc.ElapsedUS {
						t.Errorf("explosion elapsed time = %d, want %d", got, tc.ElapsedUS)
					}
				} else if len(explosions) != 0 {
					t.Fatalf("Activate(%d) explosions = %#v, want none outside %d", atUS, explosions, tc.ExplodesAtUS)
				}
				if !reflect.DeepEqual(state, input) {
					t.Errorf("Activate(%d) mutated caller state: got %#v, want %#v", atUS, state, input)
				}
				state = next
			}
		})
	}
}

func TestActivate_G04K01ReadinessEqualityAndNonPulseBoundary(t *testing.T) {
	fixture := loadFixture(t)
	state := activeState(owner("joe", true, 1, 0, 0))
	state.Bombs = []bomb.Bomb{{ID: "b-equality", OwnerID: "joe", PlacedAtUS: fixture.ReadinessEquality.InstalledAtUS}}

	nonPulseState := cloneState(state)
	got, _, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: fixture.Units.FuseDelayUS})
	if !errors.Is(err, bomb.ErrNotAtPulse) {
		t.Fatalf("Activate(non-pulse %d) error = %v, want ErrNotAtPulse", fixture.Units.FuseDelayUS, err)
	}
	if !reflect.DeepEqual(got, nonPulseState) {
		t.Errorf("non-pulse activation state = %#v, want %#v", got, nonPulseState)
	}
	if !reflect.DeepEqual(state, nonPulseState) {
		t.Errorf("non-pulse activation mutated caller state = %#v, want %#v", state, nonPulseState)
	}

	next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: fixture.ReadinessEquality.PulseUS})
	if err != nil {
		t.Fatalf("Activate(readiness equality) error = %v, want accepted global impulse", err)
	}
	assertExplosionSet(t, explosions, []bomb.Explosion{{BombID: "b-equality", OwnerID: "joe", ExplodedAtUS: fixture.ReadinessEquality.ReadyAtUS, RangeCells: fixture.Units.BaseRangeCells}})
	if len(next.Bombs) != 0 {
		t.Errorf("ready bomb remains after its selected impulse: %#v", next.Bombs)
	}
}

func TestActivate_G04K02BMB02ReturnsOneChargeExactlyOnce(t *testing.T) {
	fixture := loadFixture(t)
	state := activeState(owner("joe", true, fixture.Capacity.BaseCapacity, fixture.Capacity.AvailableAfterPlace, 0))
	state.Bombs = []bomb.Bomb{{ID: "b-once", OwnerID: "joe", PlacedAtUS: 0}}

	next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: 2_400_000})
	if err != nil {
		t.Fatalf("Activate(first) error = %v, want selected explosion", err)
	}
	assertExplosionSet(t, explosions, []bomb.Explosion{{BombID: "b-once", OwnerID: "joe", ExplodedAtUS: 2_400_000, RangeCells: fixture.Units.BaseRangeCells}})
	if got := ownerByID(t, next, "joe").AvailableCharges; got != fixture.Capacity.AvailableAfterOneReturn {
		t.Errorf("available charges after one explosion = %d, want %d", got, fixture.Capacity.AvailableAfterOneReturn)
	}

	replayed, replayedExplosions, err := bomb.Activate(next, bomb.ActivationRequest{AtUS: 3_200_000})
	if err != nil {
		t.Fatalf("Activate(replayed state) error = %v, want accepted global impulse", err)
	}
	if len(replayedExplosions) != 0 {
		t.Errorf("Activate(replayed state) explosions = %#v, want none", replayedExplosions)
	}
	if got := ownerByID(t, replayed, "joe").AvailableCharges; got != fixture.Capacity.AvailableAfterReplayedActivation {
		t.Errorf("available charges after replayed activation = %d, want %d", got, fixture.Capacity.AvailableAfterReplayedActivation)
	}
}

func TestActivate_G04K02BMB12DeadOwnerBombPersistsAndCompletedMatchIsInert(t *testing.T) {
	state := activeState(owner("joe", false, 1, 0, 0), owner("r2", true, 1, 1, 0), owner("zombie", true, 1, 1, 0))
	state.Bombs = []bomb.Bomb{{ID: "b-dead-owner", OwnerID: "joe", PlacedAtUS: 0}}

	next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: 2_400_000})
	if err != nil {
		t.Fatalf("Activate(dead owner bomb) error = %v, want scheduled explosion", err)
	}
	assertExplosionSet(t, explosions, []bomb.Explosion{{BombID: "b-dead-owner", OwnerID: "joe", ExplodedAtUS: 2_400_000, RangeCells: bomb.BaseRangeCells}})
	if got := ownerByID(t, next, "joe").AvailableCharges; got != 0 {
		t.Errorf("dead owner charge return = %d, want 0", got)
	}

	inactive := inactiveState(owner("joe", false, 1, 0, 0))
	inactive.Bombs = []bomb.Bomb{{ID: "b-finished", OwnerID: "joe", PlacedAtUS: 0}}
	inactiveBefore := cloneState(inactive)
	unchanged, afterFinish, err := bomb.Activate(inactive, bomb.ActivationRequest{AtUS: 2_400_000})
	if err != nil {
		t.Fatalf("Activate(completed match) error = %v, want inert completion", err)
	}
	if len(afterFinish) != 0 || !reflect.DeepEqual(unchanged, inactiveBefore) {
		t.Errorf("completed match activation = (%#v, %#v), want unchanged state and no explosions", unchanged, afterFinish)
	}
	if !reflect.DeepEqual(inactive, inactiveBefore) {
		t.Errorf("completed match activation mutated caller state = %#v, want %#v", inactive, inactiveBefore)
	}
}

func TestActivate_G04K02FUSE02SelectsAllReadyAndRetainsYoungBomb(t *testing.T) {
	fixture := loadFixture(t)
	state := activeState(
		owner("joe", true, 1, 0, 0),
		owner("r2", true, 1, 0, 1),
		owner("zombie", true, 1, 0, 0),
	)
	state.Bombs = []bomb.Bomb{
		toBomb(fixture.Simultaneous.ReadyBombs[0]),
		toBomb(fixture.Simultaneous.ReadyBombs[1]),
		toBomb(fixture.Simultaneous.RetainedYoungBomb),
	}
	before := cloneState(state)

	next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: fixture.Simultaneous.AtUS})
	if err != nil {
		t.Fatalf("Activate(simultaneous ready bombs) error = %v, want accepted global impulse", err)
	}
	wantExplosions := []bomb.Explosion{
		toExplosion(fixture.Simultaneous.ReadyBombs[0], fixture.Simultaneous.AtUS),
		toExplosion(fixture.Simultaneous.ReadyBombs[1], fixture.Simultaneous.AtUS),
	}
	assertExplosionSet(t, explosions, wantExplosions)
	if !reflect.DeepEqual(next.Bombs, []bomb.Bomb{toBomb(fixture.Simultaneous.RetainedYoungBomb)}) {
		t.Errorf("simultaneous activation retained bombs = %#v, want %#v", next.Bombs, []bomb.Bomb{toBomb(fixture.Simultaneous.RetainedYoungBomb)})
	}
	assertOwnerCharges(t, next, fixture.Simultaneous.ChargesAfterFirstImpulse)
	if !reflect.DeepEqual(state, before) {
		t.Errorf("simultaneous activation mutated caller state = %#v, want %#v", state, before)
	}

	afterYoung, youngExplosions, err := bomb.Activate(next, bomb.ActivationRequest{AtUS: fixture.Simultaneous.YoungExplodesAtUS})
	if err != nil {
		t.Fatalf("Activate(retained young bomb) error = %v, want selected young bomb", err)
	}
	assertExplosionSet(t, youngExplosions, []bomb.Explosion{toExplosion(fixture.Simultaneous.RetainedYoungBomb, fixture.Simultaneous.YoungExplodesAtUS)})
	assertOwnerCharges(t, afterYoung, fixture.Simultaneous.ChargesAfterYoung)
	if len(afterYoung.Bombs) != 0 {
		t.Errorf("young-bomb activation retained bombs = %#v, want none", afterYoung.Bombs)
	}

	replayed, replayedExplosions, err := bomb.Activate(afterYoung, bomb.ActivationRequest{AtUS: 4_000_000})
	if err != nil {
		t.Fatalf("Activate(replay after all selections) error = %v, want accepted global impulse", err)
	}
	if len(replayedExplosions) != 0 {
		t.Errorf("replayed simultaneous activation explosions = %#v, want none", replayedExplosions)
	}
	assertOwnerCharges(t, replayed, fixture.Simultaneous.ChargesAfterYoung)
}

func loadFixture(t *testing.T) scheduleFixture {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "G04", "bomb-schedule.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read G04 fixture %q: %v", path, err)
	}
	var fixture scheduleFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode G04 fixture: %v", err)
	}
	if fixture.Version != "g04-bomb-schedule-v1" || fixture.Units.Time != "microseconds" {
		t.Fatalf("unexpected G04 fixture identity: %#v", fixture)
	}
	return fixture
}

func activeState(owners ...bomb.Owner) bomb.MatchState {
	return bomb.MatchState{Active: true, Owners: owners}
}

func inactiveState(owners ...bomb.Owner) bomb.MatchState {
	return bomb.MatchState{Active: false, Owners: owners}
}

func owner(id bomb.OwnerID, alive bool, capacity, charges, power int) bomb.Owner {
	return bomb.Owner{ID: id, Alive: alive, Capacity: capacity, AvailableCharges: charges, PowerBoosts: power}
}

func validPlace(id bomb.BombID, ownerID bomb.OwnerID, atUS int64) bomb.PlaceRequest {
	cell := geometry.Cell{Col: 0, Row: 0}
	return bomb.PlaceRequest{BombID: id, OwnerID: ownerID, OwnerCell: cell, TargetCell: cell, TargetPassable: true, PlacedAtUS: atUS}
}

func ownerByID(t *testing.T, state bomb.MatchState, id bomb.OwnerID) bomb.Owner {
	t.Helper()
	for _, candidate := range state.Owners {
		if candidate.ID == id {
			return candidate
		}
	}
	t.Fatalf("owner %q missing from state %#v", id, state)
	return bomb.Owner{}
}

func cloneState(state bomb.MatchState) bomb.MatchState {
	copy := state
	copy.Owners = append([]bomb.Owner(nil), state.Owners...)
	copy.Bombs = append([]bomb.Bomb(nil), state.Bombs...)
	return copy
}

func toBomb(value scheduledBomb) bomb.Bomb {
	return bomb.Bomb{ID: value.BombID, OwnerID: value.OwnerID, Cell: geometry.Cell{Col: value.Cell.Col, Row: value.Cell.Row}, PlacedAtUS: value.PlacedAtUS}
}

func toExplosion(value scheduledBomb, atUS int64) bomb.Explosion {
	return bomb.Explosion{BombID: value.BombID, OwnerID: value.OwnerID, Cell: geometry.Cell{Col: value.Cell.Col, Row: value.Cell.Row}, ExplodedAtUS: atUS, RangeCells: value.RangeCells}
}

func assertOwnerCharges(t *testing.T, state bomb.MatchState, want []ownerCharge) {
	t.Helper()
	for _, expected := range want {
		if got := ownerByID(t, state, expected.OwnerID).AvailableCharges; got != expected.AvailableCharges {
			t.Errorf("owner %q available charges = %d, want %d", expected.OwnerID, got, expected.AvailableCharges)
		}
	}
}

func assertExplosionSet(t *testing.T, got, want []bomb.Explosion) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("explosion count = %d, want %d; got %#v", len(got), len(want), got)
	}
	matched := make([]bool, len(got))
	for _, expected := range want {
		found := false
		for index, actual := range got {
			if !matched[index] && reflect.DeepEqual(actual, expected) {
				matched[index] = true
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing explosion %#v in %#v", expected, got)
		}
	}
}
