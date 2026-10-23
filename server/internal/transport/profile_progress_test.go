package transport

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"testing"
)

func TestProgressFor_ZeroBoundaryAndTopCatalogLevel(t *testing.T) {
	levels := []catalog.Level{{Number: 1, RequiredXP: 0}, {Number: 2, RequiredXP: 50, RewardGold: 25, MinimumEnergy: 40}, {Number: 3, RequiredXP: 150, RewardGold: 25, MinimumEnergy: 40}, {Number: 10, RequiredXP: 3000, RewardGold: 25, MinimumEnergy: 40}}
	for _, tc := range []struct {
		name                   string
		experience             int64
		level                  int16
		wantRemaining, wantMax int64
		wantNext               *int
	}{
		{"zero", 0, 1, 50, 10, intPointer(2)},
		{"level_two_boundary", 50, 2, 100, 10, intPointer(3)},
		{"above_catalog_top", 3020, 10, 0, 10, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := progressFor(tc.experience, tc.level, levels)
			if got.ExperienceToNextLevel != tc.wantRemaining || int64(got.MaxListedLevel) != tc.wantMax || !sameIntPointer(got.NextLevel, tc.wantNext) {
				t.Fatalf("progress=%+v", got)
			}
		})
	}
}

func intPointer(value int) *int { return &value }

func sameIntPointer(left, right *int) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}
