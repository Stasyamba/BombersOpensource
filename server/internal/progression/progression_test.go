package progression_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
)

type fixture struct {
	Levels  []catalog.Level      `json:"levels"`
	Rewards catalog.MatchRewards `json:"rewards"`
}

func TestD08K01EachCrossedLevelAwardsExactlyOnce(t *testing.T) {
	f := loadFixture(t)
	got, err := progression.ApplyXP(progression.Profile{Experience: 40, Level: 1}, 1260, f.Levels)
	requireD08Implementation(t, err)
	want := progression.Calculation{AwardedXP: 1260, Experience: 1300, Level: 7, Awards: []progression.LevelAward{
		{Level: 2, Gold: 25, MinimumEnergy: 40}, {Level: 3, Gold: 25, MinimumEnergy: 40},
		{Level: 4, Gold: 25, MinimumEnergy: 40}, {Level: 5, Gold: 25, MinimumEnergy: 40},
		{Level: 6, Gold: 25, MinimumEnergy: 40}, {Level: 7, Gold: 25, MinimumEnergy: 40},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calculation = %#v, want %#v", got, want)
	}
}

func TestD08K01AcceptedLevelTwoBoundaryAndNoRepeatedAward(t *testing.T) {
	f := loadFixture(t)
	for _, tc := range []struct {
		name string
		in   progression.Profile
		xp   int64
		want progression.Calculation
	}{
		{"45 plus 5 reaches level 2", progression.Profile{Experience: 45, Level: 1}, 5, progression.Calculation{AwardedXP: 5, Experience: 50, Level: 2, Awards: []progression.LevelAward{{Level: 2, Gold: 25, MinimumEnergy: 40}}}},
		{"repeated application after level 2 has no award", progression.Profile{Experience: 50, Level: 2}, 5, progression.Calculation{AwardedXP: 5, Experience: 55, Level: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := progression.ApplyXP(tc.in, tc.xp, f.Levels)
			requireD08Implementation(t, err)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("calculation=%#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestD08K02StoredLevelNeverDecreasesAndXPContinuesAfterTen(t *testing.T) {
	f := loadFixture(t)
	t.Run("catalog threshold changes cannot lower stored level", func(t *testing.T) {
		changed := append([]catalog.Level(nil), f.Levels...)
		changed[7].RequiredXP = 5000
		got, err := progression.ApplyXP(progression.Profile{Experience: 1700, Level: 8}, 20, changed)
		requireD08Implementation(t, err)
		want := progression.Calculation{AwardedXP: 20, Experience: 1720, Level: 8}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("calculation = %#v, want %#v", got, want)
		}
	})
	t.Run("after level ten XP grows without another catalog level", func(t *testing.T) {
		got, err := progression.ApplyXP(progression.Profile{Experience: 3000, Level: 10}, 20, f.Levels)
		requireD08Implementation(t, err)
		want := progression.Calculation{AwardedXP: 20, Experience: 3020, Level: 10}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("calculation = %#v, want %#v", got, want)
		}
	})
}

func TestD08K03ClosedResultRulesGiveNoInventedXP(t *testing.T) {
	f := loadFixture(t)
	for _, tc := range []struct {
		name    string
		outcome progression.MatchOutcome
		want    int64
	}{
		{"technical defeat", progression.MatchOutcome{Kind: progression.TechnicalDefeat, From: 2, To: 2}, 0},
		{"voluntary leave", progression.MatchOutcome{Kind: progression.VoluntaryLeave, From: 2, To: 2}, 0},
		{"simultaneous final defeat", progression.MatchOutcome{Kind: progression.SimultaneousFinalDefeat, From: 1, To: 2}, 0},
		{"unrecoverable game failure", progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure}, 0},
		{"closed D23 group 3 through 4 uses fourth payout", progression.MatchOutcome{Kind: progression.Ordinary, From: 3, To: 4}, 0},
		{"closed D23 group 2 through 3 uses third payout", progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 3}, 5},
		{"ordinary winner", progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1}, 20},
		{"ordinary second", progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2}, 10},
		{"ordinary third", progression.MatchOutcome{Kind: progression.Ordinary, From: 3, To: 3}, 5},
		{"ordinary fourth", progression.MatchOutcome{Kind: progression.Ordinary, From: 4, To: 4}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := progression.XPForOutcome(tc.outcome, f.Rewards)
			requireD08Implementation(t, err)
			if got != tc.want {
				t.Fatalf("XP = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestContent04XPForFourthAndOrdinarySimultaneous(t *testing.T) {
	rewards := catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, Fourth: 2, SimultaneousFinalDefeat: 2}
	for _, tc := range []struct {
		name    string
		outcome progression.MatchOutcome
		want    int64
	}{
		{"fourth", progression.MatchOutcome{Kind: progression.Ordinary, From: 4, To: 4}, 2},
		{"shared-third-fourth", progression.MatchOutcome{Kind: progression.Ordinary, From: 3, To: 4}, 2},
		{"ordinary-simultaneous", progression.MatchOutcome{Kind: progression.SimultaneousFinalDefeat, From: 1, To: 2}, 2},
		{"technical", progression.MatchOutcome{Kind: progression.TechnicalDefeat, From: 1, To: 2}, 0},
		{"voluntary", progression.MatchOutcome{Kind: progression.VoluntaryLeave, From: 1, To: 2}, 0},
		{"canceled", progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := progression.XPForOutcome(tc.outcome, rewards)
			if err != nil || got != tc.want {
				t.Fatalf("XP=%d/%v, want %d", got, err, tc.want)
			}
		})
	}
}

func TestD08PublicInvalidInputAndInt64Boundaries(t *testing.T) {
	f := loadFixture(t)
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"negative awarded XP", func() error {
			_, err := progression.ApplyXP(progression.Profile{Experience: 0, Level: 1}, -1, f.Levels)
			return err
		}},
		{"negative stored XP", func() error {
			_, err := progression.ApplyXP(progression.Profile{Experience: -1, Level: 1}, 1, f.Levels)
			return err
		}},
		{"zero stored level", func() error {
			_, err := progression.ApplyXP(progression.Profile{Experience: 0, Level: 0}, 1, f.Levels)
			return err
		}},
		{"checked MaxInt64 addition", func() error {
			_, err := progression.ApplyXP(progression.Profile{Experience: math.MaxInt64, Level: 10}, 1, f.Levels)
			return err
		}},
		{"unknown outcome kind", func() error {
			_, err := progression.XPForOutcome(progression.MatchOutcome{Kind: "unknown", From: 1, To: 1}, f.Rewards)
			return err
		}},
		{"invalid ordinary rank range", func() error {
			_, err := progression.XPForOutcome(progression.MatchOutcome{Kind: progression.Ordinary, From: 3, To: 2}, f.Rewards)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { requireD08InvalidInput(t, tc.call()) })
	}
}

func requireD08Implementation(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected D08 error: %v", err)
	}
}

func requireD08InvalidInput(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, progression.ErrInvalidInput) {
		t.Fatalf("error=%v, want ErrInvalidInput", err)
	}
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	path := filepath.Join("..", "..", "..", "tests", "fixtures", "D08", "progression-contract.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value fixture
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if len(value.Levels) != 10 || value.Rewards.Winner != 20 || value.Rewards.Third != 5 {
		t.Fatalf("fixture is not the accepted D-19 table: %#v", value)
	}
	return value
}
