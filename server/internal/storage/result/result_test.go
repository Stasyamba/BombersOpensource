package result

import (
	"math"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

func TestSurvivalAwardCarriesOnlyWhenReleaseEnablesIt(t *testing.T) {
	old := catalog.EconomyRules{SurvivalGoldIntervalSeconds: 20}
	current := catalog.EconomyRules{SurvivalGoldIntervalSeconds: 20, SurvivalGoldCarryEnabled: true}
	for _, tc := range []struct {
		name                       string
		rules                      catalog.EconomyRules
		alive, before, gold, after int64
	}{
		{"old-release-19", old, 19_000_000, 0, 0, 0},
		{"carry-19", current, 19_000_000, 0, 0, 19_000_000},
		{"carry-19-plus-1", current, 1_000_000, 19_000_000, 1, 0},
		{"carry-exact-microsecond-boundary", current, 1, 19_999_999, 1, 0},
		{"carry-15-plus-15", current, 15_000_000, 15_000_000, 1, 10_000_000},
		{"carry-19-plus-21", current, 21_000_000, 19_000_000, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gold, after, err := survivalAward(tc.alive, tc.before, tc.rules)
			if err != nil || gold != tc.gold || after != tc.after {
				t.Fatalf("award=%d/%d/%v, want %d/%d", gold, after, err, tc.gold, tc.after)
			}
		})
	}
}

func TestSurvivalAwardRejectsInvalidAndOverflow(t *testing.T) {
	rules := catalog.EconomyRules{SurvivalGoldIntervalSeconds: 20, SurvivalGoldCarryEnabled: true}
	for _, tc := range []struct {
		name          string
		alive, before int64
	}{
		{"negative-time", -1, 0}, {"negative-carry", 0, -1},
		{"carry-at-interval", 0, 20_000_000}, {"overflow", math.MaxInt64, 19_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := survivalAward(tc.alive, tc.before, rules); err == nil {
				t.Fatal("invalid survival award accepted")
			}
		})
	}
}
