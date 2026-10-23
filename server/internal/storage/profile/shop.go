package profile

import (
	"context"
	"fmt"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/jackc/pgx/v5"
)

type shopEligibility struct {
	version  int64
	eligible bool
}

// A negative observation is reusable only at that economic version: every
// durable Finish advances it. A positive fact is monotonic. This caches no
// mutable match counter and never holds a lock while querying PostgreSQL.
func (s *Reader) readShopEligibility(ctx context.Context, tx pgx.Tx, p *domain.Snapshot) error {
	if p.IsBot || p.ShopIntroState != domain.ShopUnseen {
		return nil
	}
	s.eligibilityMu.Lock()
	cached, found := s.eligibility[p.ID]
	s.eligibilityMu.Unlock()
	if found && (cached.eligible || cached.version == p.Version) {
		p.ShopIntroEligible = cached.eligible
		return nil
	}
	var eligible bool
	err := tx.QueryRow(ctx, `SELECT COUNT(*)=5 FROM (
 SELECT mp.match_id FROM match_participants mp JOIN matches m ON m.id=mp.match_id
 WHERE mp.profile_id=$1 AND mp.state='done' AND mp.outcome IN ('ordinary','simultaneous_final_defeat')
 AND m.state='finished' AND m.room_kind IN ('quick','friend') LIMIT 5
 ) completed`, p.ID).Scan(&eligible)
	if err != nil {
		return fmt.Errorf("read shop introduction eligibility: %w", err)
	}
	p.ShopIntroEligible = eligible
	s.eligibilityMu.Lock()
	defer s.eligibilityMu.Unlock()
	if s.eligibility == nil || len(s.eligibility) >= 1024 {
		s.eligibility = make(map[string]shopEligibility)
	}
	old := s.eligibility[p.ID]
	if !old.eligible && (old.version <= p.Version) {
		s.eligibility[p.ID] = shopEligibility{p.Version, eligible}
	}
	return nil
}

// AdvanceShop records actual display/dismissal, not a purchase or a reward.
// GREATEST makes retries and delayed delivery monotonic without version writes.
func (r *Reader) AdvanceShop(ctx context.Context, profileID, phase string, stage domain.ShopStage) (domain.ShopStage, error) {
	if (phase != "intro" && phase != "offer") || (stage != domain.ShopShown && stage != domain.ShopDismissed) {
		return 0, fmt.Errorf("invalid shop acknowledgement")
	}
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer lease.Release()
	query := `UPDATE profiles SET shop_intro_state=GREATEST(shop_intro_state,$2) WHERE id=$1 AND NOT is_bot RETURNING shop_intro_state`
	if phase == "offer" {
		query = `UPDATE profiles SET shop_offer_state=GREATEST(shop_offer_state,$2) WHERE id=$1 AND NOT is_bot RETURNING shop_offer_state`
	}
	var saved domain.ShopStage
	err = lease.QueryRow(ctx, query, profileID, stage).Scan(&saved)
	return saved, err
}
