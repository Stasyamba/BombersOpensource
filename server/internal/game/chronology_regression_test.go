package game_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
)

type chronologyRegressionFixture struct {
	Version  string `json:"version"`
	TimeUnit string `json:"time_unit"`
	Speed    struct {
		ContactAtUS                int64 `json:"contact_at_us"`
		ContactX                   int64 `json:"contact_x"`
		UntilUS                    int64 `json:"until_us"`
		BaseSpeedUnitsPerSecond    int64 `json:"base_speed_units_per_second"`
		BoostedSpeedUnitsPerSecond int64 `json:"boosted_speed_units_per_second"`
		RemainingUS                int64 `json:"remaining_us"`
		RemainingDistance          int64 `json:"remaining_distance"`
		ExpectedX                  int64 `json:"expected_x"`
	} `json:"speed_pickup"`
	Lethal struct {
		ContactAtUS  int64 `json:"contact_at_us"`
		ContactX     int64 `json:"contact_x"`
		UntilUS      int64 `json:"until_us"`
		HealthBefore int   `json:"health_before"`
		Damage       int   `json:"damage"`
	} `json:"lethal_fire"`
	LaterFire struct {
		Cell                  geometry.Cell `json:"cell"`
		ContactX              int64         `json:"contact_x"`
		StaleContactAtUS      int64         `json:"stale_contact_at_us"`
		RecomputedContactAtUS int64         `json:"recomputed_contact_at_us"`
		UntilUS               int64         `json:"until_us"`
		ExpectedX             int64         `json:"expected_x"`
		HealthAfter           int           `json:"health_after"`
		ImmunityUntilUS       int64         `json:"immunity_until_us"`
	} `json:"later_fire_after_speed"`
}

func TestRegressionFixture_G13T9CalibratesExactChronology(t *testing.T) {
	fixture := loadChronologyRegressionFixture(t)
	if fixture.Version != "g13-world-compose/chronology-regressions-v9" || fixture.TimeUnit != "match-relative integer microseconds" {
		t.Fatalf("fixture identity=%q/%q", fixture.Version, fixture.TimeUnit)
	}
	if fixture.Speed.ContactAtUS != 200_000 || fixture.Speed.ContactX != 20_000 || fixture.Speed.UntilUS != 400_000 || fixture.Speed.BaseSpeedUnitsPerSecond != 100_000 || fixture.Speed.BoostedSpeedUnitsPerSecond != 105_000 || fixture.Speed.RemainingUS != 200_000 || fixture.Speed.RemainingDistance != 21_000 || fixture.Speed.ExpectedX != 41_000 {
		t.Fatalf("speed fixture=%#v", fixture.Speed)
	}
	if fixture.Lethal.ContactAtUS != 100_000 || fixture.Lethal.ContactX != 10_000 || fixture.Lethal.UntilUS != 800_000 || fixture.Lethal.HealthBefore != 5 || fixture.Lethal.Damage != 5 {
		t.Fatalf("lethal fixture=%#v", fixture.Lethal)
	}
	if fixture.LaterFire.Cell != (geometry.Cell{Col: 2}) || fixture.LaterFire.ContactX != 50_000 || fixture.LaterFire.StaleContactAtUS != 500_000 || fixture.LaterFire.RecomputedContactAtUS != 485_715 || fixture.LaterFire.UntilUS != 600_000 || fixture.LaterFire.ExpectedX != 62_000 || fixture.LaterFire.HealthAfter != 10 || fixture.LaterFire.ImmunityUntilUS != 3_485_715 {
		t.Fatalf("later-fire fixture=%#v", fixture.LaterFire)
	}
	contactUS, err := geometry.FirstReachedUS(geometry.AxisMotion{SpeedUnitsPerSecond: fixture.Speed.BaseSpeedUnitsPerSecond, ElapsedUS: fixture.Speed.UntilUS}, fixture.Speed.ContactX)
	if err != nil || contactUS != fixture.Speed.ContactAtUS {
		t.Fatalf("speed contact calibration=%d err=%v", contactUS, err)
	}
	remaining := fixture.Speed.BoostedSpeedUnitsPerSecond * fixture.Speed.RemainingUS / 1_000_000
	if remaining != fixture.Speed.RemainingDistance || fixture.Speed.ContactX+remaining != fixture.Speed.ExpectedX {
		t.Fatalf("remaining arithmetic distance=%d final=%d", remaining, fixture.Speed.ContactX+remaining)
	}
	laterRelativeUS, err := geometry.FirstReachedUS(geometry.AxisMotion{SpeedUnitsPerSecond: fixture.Speed.BoostedSpeedUnitsPerSecond, ElapsedUS: fixture.LaterFire.UntilUS - fixture.Speed.ContactAtUS}, fixture.LaterFire.ContactX-fixture.Speed.ContactX)
	if err != nil || fixture.Speed.ContactAtUS+laterRelativeUS != fixture.LaterFire.RecomputedContactAtUS {
		t.Fatalf("later contact calibration relative=%d absolute=%d err=%v", laterRelativeUS, fixture.Speed.ContactAtUS+laterRelativeUS, err)
	}
	lethalUS, err := geometry.FirstReachedUS(geometry.AxisMotion{SpeedUnitsPerSecond: fixture.Speed.BaseSpeedUnitsPerSecond, ElapsedUS: fixture.Lethal.UntilUS}, fixture.Lethal.ContactX)
	if err != nil || lethalUS != fixture.Lethal.ContactAtUS {
		t.Fatalf("lethal contact calibration=%d err=%v", lethalUS, err)
	}
	boostedDistance := fixture.Speed.BoostedSpeedUnitsPerSecond * (fixture.LaterFire.UntilUS - fixture.Speed.ContactAtUS) / 1_000_000
	if fixture.Speed.ContactX+boostedDistance != fixture.LaterFire.ExpectedX {
		t.Fatalf("boosted final arithmetic distance=%d final=%d", boostedDistance, fixture.Speed.ContactX+boostedDistance)
	}
}

func TestStep_G13T9SpeedPickupReplansRemainingPath(t *testing.T) {
	fixture := loadChronologyRegressionFixture(t)
	state := stateWithVisibleBonus(t, mapstate.BonusSpeed, pickup.BonusID("speed-mid-path"), 0)
	got, err := game.Step(game.Request{State: state, UntilUS: fixture.Speed.UntilUS})
	if err != nil {
		t.Fatalf("speed chronology Step: %v", err)
	}
	if got.State.Players[0].Equipment.SpeedMilliCellsPerSecond != 2625 || got.State.Players[0].Movement.Position.X != fixture.Speed.ExpectedX || got.Snapshot.Players[0].Position.X != fixture.Speed.ExpectedX {
		t.Fatalf("speed chronology position=%#v snapshot=%#v speed=%d", got.State.Players[0].Movement.Position, got.Snapshot.Players[0], got.State.Players[0].Equipment.SpeedMilliCellsPerSecond)
	}
}

func TestStep_G13T9LethalFireStopsAtExactContact(t *testing.T) {
	fixture := loadChronologyRegressionFixture(t)
	base := loadRegressionFixture(t)
	state := segmentFireState(t, base, regressionFireRoutes()[0])
	setFixtureHealth(&state, 0, fixture.Lethal.HealthBefore)
	got, err := game.Step(game.Request{State: state, UntilUS: fixture.Lethal.UntilUS})
	if err != nil {
		t.Fatalf("lethal chronology Step: %v", err)
	}
	hero := got.State.Players[0].Equipment.Hero
	if hero.Alive || hero.Health != 0 || got.State.Players[0].Movement.Position.X != fixture.Lethal.ContactX || got.Snapshot.Players[0].Position.X != fixture.Lethal.ContactX || got.State.Damage.AppliedThroughUS != fixture.Lethal.ContactAtUS {
		t.Fatalf("lethal chronology position=%#v hero=%#v damage=%#v", got.State.Players[0].Movement.Position, hero, got.State.Damage)
	}
}

func TestStep_G13T9MatchesSplitAtSpeedContact(t *testing.T) {
	fixture := loadChronologyRegressionFixture(t)
	oneStep, err := game.Step(game.Request{State: chronologySpeedState(t), UntilUS: fixture.Speed.UntilUS})
	if err != nil {
		t.Fatalf("one Step: %v", err)
	}
	first, err := game.Step(game.Request{State: chronologySpeedState(t), UntilUS: fixture.Speed.ContactAtUS})
	if err != nil {
		t.Fatalf("first partition: %v", err)
	}
	split, err := game.Step(game.Request{State: first.State, UntilUS: fixture.Speed.UntilUS})
	if err != nil {
		t.Fatalf("second partition: %v", err)
	}
	assertSpeedChronology(t, split, fixture.Speed.ExpectedX)
	assertSpeedChronology(t, oneStep, fixture.Speed.ExpectedX)
	if !reflect.DeepEqual(oneStep.State.Players[0].Movement, split.State.Players[0].Movement) || !reflect.DeepEqual(oneStep.State.Pickups.Receipts, split.State.Pickups.Receipts) || oneStep.Snapshot.Players[0] != split.Snapshot.Players[0] {
		t.Fatalf("one-step/split chronology diverged: one=%#v split=%#v", oneStep.State.Players[0].Movement, split.State.Players[0].Movement)
	}
}

func TestStep_G13T9DeadTrajectoryProducesNoLaterContactOrPickup(t *testing.T) {
	fixture := loadChronologyRegressionFixture(t)
	state := chronologyDeadTrajectoryState(t, fixture)
	got, err := game.Step(game.Request{State: state, UntilUS: fixture.Lethal.UntilUS})
	if err != nil {
		t.Fatalf("dead trajectory Step: %v", err)
	}
	hero := got.State.Players[0].Equipment.Hero
	if hero.Alive || hero.Health != 0 || got.State.Players[0].Movement.Position.X != fixture.Lethal.ContactX || got.Snapshot.Players[0].Position.X != fixture.Lethal.ContactX {
		t.Errorf("dead trajectory did not stop: position=%#v hero=%#v", got.State.Players[0].Movement.Position, hero)
	}
	if got.State.Damage.AppliedThroughUS != fixture.Lethal.ContactAtUS || len(got.State.Pickups.Receipts) != 0 || len(got.State.Pickups.Bonuses) != 1 || got.State.Players[0].Equipment.SpeedMilliCellsPerSecond != 2500 {
		t.Errorf("dead trajectory emitted later event: damage=%#v receipts=%#v bonuses=%#v speed=%d", got.State.Damage, got.State.Pickups.Receipts, got.State.Pickups.Bonuses, got.State.Players[0].Equipment.SpeedMilliCellsPerSecond)
	}
}

func TestStep_G13T9SpeedPickupRecomputesLaterFireContact(t *testing.T) {
	fixture := loadChronologyRegressionFixture(t)
	state := chronologySpeedThenFireState(t, fixture)
	got, err := game.Step(game.Request{State: state, UntilUS: fixture.LaterFire.UntilUS})
	if err != nil {
		t.Fatalf("speed then fire Step: %v", err)
	}
	hero := got.State.Players[0].Equipment.Hero
	if got.State.Players[0].Movement.Position.X != fixture.LaterFire.ExpectedX || got.Snapshot.Players[0].Position.X != fixture.LaterFire.ExpectedX || got.State.Players[0].Equipment.SpeedMilliCellsPerSecond != 2625 || !got.State.Damage.HasAppliedMoment || got.State.Damage.AppliedThroughUS != fixture.LaterFire.RecomputedContactAtUS || hero.Health != fixture.LaterFire.HealthAfter || hero.InvulnerableUntilUS != fixture.LaterFire.ImmunityUntilUS {
		t.Fatalf("recomputed later contact position=%#v hero=%#v damage=%#v speed=%d, stale=%d", got.State.Players[0].Movement.Position, hero, got.State.Damage, got.State.Players[0].Equipment.SpeedMilliCellsPerSecond, fixture.LaterFire.StaleContactAtUS)
	}
}

func loadChronologyRegressionFixture(t *testing.T) chronologyRegressionFixture {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "G13", "chronology-regressions-v9.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture chronologyRegressionFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func chronologySpeedState(t *testing.T) game.World {
	t.Helper()
	return stateWithVisibleBonus(t, mapstate.BonusSpeed, pickup.BonusID("speed-mid-path"), 0)
}

func chronologySpeedThenFireState(t *testing.T, fixture chronologyRegressionFixture) game.World {
	t.Helper()
	state := chronologySpeedState(t)
	addChronologyFire(t, &state, "speed-later-fire", fixture.LaterFire.Cell, fixture.Lethal.Damage)
	return state
}

func chronologyDeadTrajectoryState(t *testing.T, fixture chronologyRegressionFixture) game.World {
	t.Helper()
	state := chronologySpeedState(t)
	setFixtureHealth(&state, 0, fixture.Lethal.HealthBefore)
	addChronologyFire(t, &state, "lethal-first-fire", geometry.Cell{Col: 1}, fixture.Lethal.Damage)
	addChronologyFire(t, &state, "later-dead-fire", fixture.LaterFire.Cell, fixture.Lethal.Damage)
	return state
}

func addChronologyFire(t *testing.T, state *game.World, sourceID string, cell geometry.Cell, amount int) {
	t.Helper()
	id := "match-1/round-1/0/fire/" + sourceID
	fire := game.ActiveFire{ID: id, SourceID: sourceID, Kind: string(blast.SourceOrdinaryBomb), Damage: amount, Cells: []geometry.Cell{cell}, ExpiresAtUS: blast.OrdinaryFireDurationUS}
	state.Fires = append(state.Fires, fire)
	if err := state.Map.StartEffect(mapstate.Effect{ID: id, Kind: mapstate.EffectFire, Cells: fire.Cells, EndsAtUS: fire.ExpiresAtUS}); err != nil {
		t.Fatal(err)
	}
	validateFireFixture(t, *state)
}

func assertSpeedChronology(t *testing.T, got game.Result, wantX int64) {
	t.Helper()
	if got.State.Players[0].Equipment.SpeedMilliCellsPerSecond != 2625 || got.State.Players[0].Movement.Position.X != wantX || got.Snapshot.Players[0].Position.X != wantX {
		t.Fatalf("speed chronology position=%#v snapshot=%#v speed=%d", got.State.Players[0].Movement.Position, got.Snapshot.Players[0], got.State.Players[0].Equipment.SpeedMilliCellsPerSecond)
	}
}
