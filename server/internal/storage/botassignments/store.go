// Package botassignments records the game's decisions and external admission
// separately from durable match results. Tickets are never stored here.
package botassignments

import (
	"context"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
)

type Store struct{ pool *pool.Pool }

func New(p *pool.Pool) *Store { return &Store{pool: p} }

func (s *Store) Issue(ctx context.Context, a botcontrol.Assignment, matchID string, now time.Time) error {
	var match any
	if matchID != "" {
		match = matchID
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO bot_assignments (id,owner_generation,profile_id,room_id,search_id,match_id,behavior,policy_version,reason,status,not_before,admission_deadline,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,'quick-v1',$8,'issued',$9,$10,$11,$11) ON CONFLICT (id) DO NOTHING`, a.ID, a.Generation, a.ProfileID, a.RoomID, a.SearchID, match, a.Behavior, a.Reason, a.NotBefore, a.Deadline, now)
	return err
}

func (s *Store) Status(ctx context.Context, id, status string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE bot_assignments SET status=$2,updated_at=$3 WHERE id=$1 AND status NOT IN ('finished','failed','cancelled','timed_out') AND ($2<>'accepted' OR status='issued') AND ($2<>'admitted' OR status IN ('issued','accepted')) AND ($2<>'playing' OR status IN ('issued','accepted','admitted'))`, id, status, now)
	return err
}

func (s *Store) Recover(ctx context.Context, generation int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE bot_assignments SET status='failed',updated_at=$2 WHERE owner_generation<>$1 AND status NOT IN ('finished','failed','cancelled','timed_out')`, generation, now)
	return err
}
