package botpool

import (
	"errors"
	"slices"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

var appearanceColors = [...]string{"default", "scarlet", "azure", "violet"}
var appearanceColorOrder = [...]int{0, 1, 2, 3, 1, 2, 3, 0}

// Appearance assigns both starter heroes and all four colors within each bot
// type. Adjacent types are offset so the first bots picked from tied candidates
// already look different, including the six Castle starter slots.
func (e Entry) Appearance() (character, color string) {
	index := (e.Slot - 1) % len(appearanceColorOrder)
	character = "joe"
	if index%2 != 0 {
		character = "r2-d3"
	}
	// Each hero sees every color once in eight slots. A bot type occurs
	// every third slot, so that type goes through the full cycle too.
	color = appearanceColors[appearanceColorOrder[index]]
	return character, color
}

// ValidateAppearanceCatalog keeps both world and matchmaking inputs identical
// when a bot is assigned a different hero. It also checks the ordinary bot
// models' 15 HP baseline and that every configured appearance is available.
func ValidateAppearanceCatalog(manifest catalog.Manifest) error {
	joe, hasJoe := combatStats(manifest, "joe")
	robot, hasRobot := combatStats(manifest, "r2-d3")
	if !hasJoe || !hasRobot || joe[0] != 15 || joe != robot {
		return errors.New("bot appearance requires equivalent 15 HP Joe and R2-D3")
	}
	for _, code := range []string{"joe", "r2-d3"} {
		if !slices.Contains(manifest.Starter.OwnedCharacterCodes, code) {
			return errors.New("bot appearance requires both starter heroes")
		}
	}
	for _, code := range appearanceColors {
		if !slices.ContainsFunc(manifest.Colors, func(color catalog.Color) bool { return color.Code == code }) {
			return errors.New("bot appearance color is missing from the catalog")
		}
	}
	return nil
}

func combatStats(manifest catalog.Manifest, code string) ([4]int, bool) {
	for _, hero := range manifest.Characters {
		if hero.Code == code {
			return [4]int{hero.MaxHealth, hero.BaseBombCapacity, hero.BaseBombRangeCells, hero.SpeedMilliCellsPerSecond}, true
		}
	}
	return [4]int{}, false
}
