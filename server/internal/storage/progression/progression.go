// Package progression persists experience and level awards inside the caller
// operation transaction.
package progression

import (
	"context"
	"fmt"
	"math"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/progression"
	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

// Applied describes D08 rows staged by Apply. D03 owns operation metadata,
// profile version writes, outbox records, retry, commit resolution and cleanup.
type Applied struct {
	Calculation domain.Calculation
}

// Store has no transaction, retry, or idempotency loop of its own.
type Store struct {
	energy *storageenergy.Store
}

// New binds the accepted D06 storage consumer. Apply invokes it only through
// the caller-owned D03 transaction and EffectContext.
func New(energy *storageenergy.Store) *Store { return &Store{energy: energy} }

// Apply stages one profile's experience, level_awards, aggregated wallet
// journal, and D06 minimum-energy transition in the supplied D03 transaction.
func (s *Store) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, profileID string, calculation domain.Calculation) (Applied, error) {
	if s == nil || s.energy == nil || tx == nil || profileID == "" || effect.OperationID == "" || effect.Now.IsZero() || !validCalculation(calculation) {
		return Applied{}, domain.ErrInvalidInput
	}
	if _, err := tx.Exec(ctx, "UPDATE profiles SET experience=$1,level=$2 WHERE id=$3", calculation.Experience, calculation.Level, profileID); err != nil {
		return Applied{}, fmt.Errorf("update progression: %w", err)
	}
	if len(calculation.Awards) == 0 {
		return Applied{Calculation: calculation}, nil
	}

	var gold int64
	for _, award := range calculation.Awards {
		if _, err := tx.Exec(ctx, "INSERT INTO level_awards (profile_id,level,operation_id,awarded_at) VALUES ($1,$2,$3,$4)", profileID, award.Level, effect.OperationID, effect.Now); err != nil {
			return Applied{}, fmt.Errorf("insert level award: %w", err)
		}
		gold += award.Gold
	}

	var balance int64
	if err := tx.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold' FOR UPDATE", profileID).Scan(&balance); err != nil {
		return Applied{}, fmt.Errorf("lock gold wallet: %w", err)
	}
	if gold > math.MaxInt64-balance {
		return Applied{}, domain.ErrInvalidInput
	}
	updatedBalance := balance + gold
	if _, err := tx.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency='gold'", updatedBalance, profileID); err != nil {
		return Applied{}, fmt.Errorf("update gold wallet: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries (operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES ($1,$2,'gold',$3,$4,'progression.level_award',$5)", effect.OperationID, profileID, gold, updatedBalance, effect.Now); err != nil {
		return Applied{}, fmt.Errorf("insert gold journal: %w", err)
	}
	if _, err := s.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: storageenergy.LevelMinimumAction, ProfileID: profileID, At: effect.Now}); err != nil {
		return Applied{}, fmt.Errorf("apply level minimum energy: %w", err)
	}
	return Applied{Calculation: calculation}, nil
}

func validCalculation(calculation domain.Calculation) bool {
	if calculation.AwardedXP < 0 || calculation.Experience < 0 || calculation.Level < 1 || calculation.Level > 10 {
		return false
	}
	levels := make(map[int]struct{}, len(calculation.Awards))
	for _, award := range calculation.Awards {
		if award.Level < 2 || award.Level > 10 || award.Level > calculation.Level || award.Gold < 0 || award.MinimumEnergy < 0 {
			return false
		}
		if _, duplicate := levels[award.Level]; duplicate {
			return false
		}
		levels[award.Level] = struct{}{}
	}
	return true
}
