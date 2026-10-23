package room

import (
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"testing"
)

func TestUnsupportedFrozenItemJSONNeverBecomesAnAllItemLoadout(t *testing.T) {
	for _, tc := range []struct{ name, format, snapshot string }{{"legacy", "playable-v1", `{"format":"playable-v1","owned_items":[{"code":"mine","uses":5}]}`}, {"missing-explicit-selection", "playable-v2", `{"format":"playable-v2","owned_items":[]}`}, {"none-with-extra-stock", "playable-v2", `{"format":"playable-v2","selected_item_code":null,"owned_items":[{"code":"mine","uses":5}]}`}} {
		t.Run(tc.name, func(t *testing.T) {
			var coordinator Coordinator
			if err := coordinator.completeReadyLocked(&roomAttempt{}, domain.Snapshot{ID: "profile"}, preparation.ReadyInput{Loadout: preparation.Loadout{Format: tc.format, Snapshot: []byte(tc.snapshot)}}); err == nil {
				t.Fatal("unsupported snapshot silently admitted")
			}
		})
	}
}
