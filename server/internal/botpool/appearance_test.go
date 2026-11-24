package botpool

import (
	"os"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

func TestAppearanceReserveDistribution(t *testing.T) {
	entries, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	type appearance struct{ hero, color string }
	fields := map[string]map[appearance]int{}
	castle := map[string]appearance{}
	castleAll := map[appearance]bool{}
	castleColors := map[string]bool{}
	firstColors := map[string]bool{}
	for _, entry := range entries {
		hero, color := entry.Appearance()
		look := appearance{hero, color}
		if entry.Slot <= 3 {
			firstColors[color] = true
		}
		if entry.Level >= 4 {
			if other, ok := castle[entry.Type]; ok && (look.hero == other.hero || look.color == other.color) {
				t.Fatalf("Castle tier %s has a repeated hero or color", entry.Type)
			}
			castle[entry.Type] = look
			castleAll[look], castleColors[color] = true, true
			continue
		}
		if fields[entry.Type] == nil {
			fields[entry.Type] = map[appearance]int{}
		}
		fields[entry.Type][look]++
	}
	if len(firstColors) != 3 || len(castleAll) != 6 || len(castleColors) != 4 || len(castle) != 3 {
		t.Fatal("first ordinary picks or Castle reserve lack diversity")
	}
	for _, tier := range []string{"Basic", "A", "B"} {
		for _, hero := range []string{"joe", "r2-d3"} {
			for _, color := range appearanceColors {
				num := fields[tier][appearance{hero, color}]
				if num < 12 || num > 13 {
					t.Fatalf("%s %s %s has %d slots", tier, hero, color, num)
				}
			}
		}
	}
}

func TestAppearanceCatalogRejectsCombatDifferences(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateAppearanceCatalog(release.Manifest()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*catalog.Character)
	}{
		{"health", func(hero *catalog.Character) { hero.MaxHealth++ }},
		{"capacity", func(hero *catalog.Character) { hero.BaseBombCapacity++ }},
		{"range", func(hero *catalog.Character) { hero.BaseBombRangeCells++ }},
		{"speed", func(hero *catalog.Character) { hero.SpeedMilliCellsPerSecond++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := release.Manifest()
			for i := range manifest.Characters {
				if manifest.Characters[i].Code == "r2-d3" {
					tc.change(&manifest.Characters[i])
				}
			}
			if err := ValidateAppearanceCatalog(manifest); err == nil {
				t.Fatal("different combat stats accepted")
			}
		})
	}
}
