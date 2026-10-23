package purchase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

var ErrSelectionLocked = errors.New("item selection requires an unfrozen participation")

type SelectItemInput struct {
	Operation       operation.EffectInput
	ProfileID, Code string
	RequiredLevel   int
}

func (s *Store) SelectItem(ctx context.Context, input SelectItemInput) (Receipt, error) {
	if s == nil || s.operations == nil || !validOperation(input.Operation, input.ProfileID) {
		return Receipt{}, ErrInvalidInput
	}
	return s.execute(ctx, input.Operation, itemSelectionEffect{input})
}

type itemSelectionEffect struct{ input SelectItemInput }

func (e itemSelectionEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM match_participants mp JOIN matches m ON m.id=mp.match_id WHERE mp.profile_id=$1 AND m.state IN ('preparing','running') AND mp.state IN ('ready','playing','dead') AND mp.requeue_released_at IS NULL)`, e.input.ProfileID).Scan(&locked); err != nil {
		return operation.EffectResult{}, err
	}
	if locked {
		return operation.EffectResult{}, ErrSelectionLocked
	}
	if e.input.Code != "" {
		if err := requireLevel(ctx, tx, e.input.ProfileID, e.input.RequiredLevel); err != nil {
			return operation.EffectResult{}, err
		}
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profile_items i JOIN catalog_entities c ON c.code=i.item_code AND c.kind='item' WHERE i.profile_id=$1 AND i.item_code=$2 AND i.owned_uses>0)`, e.input.ProfileID, e.input.Code).Scan(&owned); err != nil {
			return operation.EffectResult{}, err
		}
		if !owned {
			return operation.EffectResult{}, ErrNotOwned
		}
	}
	var version int64
	if err := tx.QueryRow(ctx, `UPDATE profiles SET selected_item_code=NULLIF($2,''),updated_at=$3 WHERE id=$1 RETURNING version`, e.input.ProfileID, e.input.Code, effect.Now).Scan(&version); err != nil {
		return operation.EffectResult{}, fmt.Errorf("select additional item: %w", err)
	}
	code := e.input.Code
	if code == "" {
		code = "none"
	}
	out, err := json.Marshal(outcome{Kind: "item_selection", Code: code})
	if err != nil {
		return operation.EffectResult{}, err
	}
	return operation.EffectResult{Outcome: out, VersionWrites: []operation.VersionWrite{{ProfileID: e.input.ProfileID, ExpectedVersion: version, Version: version + 1}}}, nil
}
