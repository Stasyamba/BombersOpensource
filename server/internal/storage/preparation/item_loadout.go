package preparation

import (
	"context"
	"encoding/json"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

// New application loadouts name the exact selection, including explicit null.
// This check runs under the existing D03 match/profile locks, before reserve.
func validateItemLoadout(ctx context.Context, tx pgx.Tx, input ReadyInput) (Loadout, error) {
	if input.Loadout.Format != "playable-v2" {
		return input.Loadout, nil
	} // Generic older storage payloads remain readable; application recovery rejects them.
	var payload map[string]json.RawMessage
	if json.Unmarshal(input.Loadout.Snapshot, &payload) != nil {
		return Loadout{}, operation.ErrInvalidEffect
	}
	raw, found := payload["selected_item_code"]
	if !found {
		return Loadout{}, operation.ErrInvalidEffect
	}
	var requested *string
	if json.Unmarshal(raw, &requested) != nil {
		return Loadout{}, operation.ErrInvalidEffect
	}
	var code *string
	var uses int64
	err := tx.QueryRow(ctx, `SELECT i.item_code,i.owned_uses FROM profiles p
 JOIN profile_items i ON i.profile_id=p.id AND i.item_code=p.selected_item_code AND i.owned_uses>0
 JOIN matches m ON m.id=$2 JOIN content_releases c ON c.id=m.content_release_id
 WHERE p.id=$1 AND EXISTS(SELECT 1 FROM jsonb_array_elements(c.manifest->'items') item
 WHERE item->>'code'=i.item_code AND (item->>'required_level')::integer<=p.level
 AND i.owned_uses<=(item->>'max_uses_per_match')::integer)`, input.ProfileID, input.MatchID).Scan(&code, &uses)
	if err != nil && err != pgx.ErrNoRows {
		return Loadout{}, err
	}
	// Version fencing already rejects a competing selection. Invalid/removed
	// ownership deliberately freezes none, never another type.
	if requested == nil || code == nil || *requested != *code {
		code = nil
		uses = 0
	}
	selected, _ := json.Marshal(code)
	payload["selected_item_code"] = selected
	owned := []struct {
		Code string `json:"code"`
		Uses int64  `json:"uses"`
	}{}
	if code != nil {
		owned = append(owned, struct {
			Code string `json:"code"`
			Uses int64  `json:"uses"`
		}{*code, uses})
	}
	payload["owned_items"], _ = json.Marshal(owned)
	snapshot, err := json.Marshal(payload)
	if err != nil {
		return Loadout{}, err
	}
	out := input.Loadout
	out.Snapshot = snapshot
	return out, nil
}
