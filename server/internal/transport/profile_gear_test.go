package transport

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"testing"
)

func TestProfileFromSnapshot_ExposesDurableGear(t *testing.T) {
	got := profileFromSnapshot(domainprofile.Snapshot{SelectedCharacterCode: "r2-d3", Wallets: domainprofile.Wallets{Gold: 12, Crystal: 4}, Energy: domainprofile.Energy{Units: 41}, OwnedCharacters: []string{"joe", "r2-d3"}, OwnedItems: []domainprofile.OwnedItem{{Code: "dynamite", OwnedUses: 2}}}, []catalog.Level{{Number: 1, RequiredXP: 0}, {Number: 2, RequiredXP: 50}})
	if got.CharacterCode != "r2-d3" || got.Crystals != 4 || len(got.OwnedItems) != 1 || got.OwnedItems[0].Uses != 2 {
		t.Fatalf("expanded profile=%+v", got)
	}
}
