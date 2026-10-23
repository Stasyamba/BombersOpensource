// Package quicksearch keeps durable search IDs so reordered HTTP requests and
// owner-generation restarts cannot reuse an old charge or room assignment.
package quicksearch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

func (s *Store) Link(ctx context.Context, profileID, searchID, roomID, matchID string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE quick_search_attempts SET room_id=$3,match_id=$4,updated_at=$5 WHERE profile_id=$1 AND search_id=$2 AND status='active'`, profileID, searchID, roomID, matchID, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("quick search link is unavailable")
	}
	return nil
}

type Record struct {
	SearchID, Status, Failure string
	StartedAt                 time.Time
}
type Store struct{ pool *pool.Pool }

func New(p *pool.Pool) *Store { return &Store{pool: p} }

func (s *Store) Reserve(ctx context.Context, profileID, searchID string, generation int64, now time.Time) (bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var inserted int
	err = conn.QueryRow(ctx, `INSERT INTO quick_search_attempts (profile_id,search_id,owner_generation,status,started_at,updated_at) VALUES ($1,$2,$3,'active',$4,$4) ON CONFLICT DO NOTHING RETURNING 1`, profileID, searchID, generation, now).Scan(&inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Cancel also inserts a tombstone for cancel-before-start. ON CONFLICT never
// reactivates a prior search ID, regardless of request reordering.
func (s *Store) Cancel(ctx context.Context, profileID, searchID string, generation int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO quick_search_attempts (profile_id,search_id,owner_generation,status,started_at,updated_at) VALUES ($1,$2,$3,'cancelled',$4,$4) ON CONFLICT (profile_id,search_id) DO UPDATE SET status=CASE WHEN quick_search_attempts.status IN ('active','failed') THEN 'cancelled' ELSE quick_search_attempts.status END, updated_at=$4`, profileID, searchID, generation, now)
	return err
}

func (s *Store) Finish(ctx context.Context, profileID, searchID, status, failure string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE quick_search_attempts SET status=$3,failure=$4,updated_at=$5 WHERE profile_id=$1 AND search_id=$2 AND status='active'`, profileID, searchID, status, failure, now)
	return err
}

func (s *Store) Recover(ctx context.Context, generation int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE quick_search_attempts SET status='failed',failure='Поиск прерван перезапуском игры.',updated_at=$2 WHERE status='active' AND owner_generation<>$1`, generation, now)
	return err
}

func (s *Store) Latest(ctx context.Context, profileID string) (Record, bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return Record{}, false, err
	}
	defer conn.Release()
	var v Record
	err = conn.QueryRow(ctx, `SELECT search_id,status,failure,started_at FROM quick_search_attempts WHERE profile_id=$1 ORDER BY started_at DESC,updated_at DESC,search_id DESC LIMIT 1`, profileID).Scan(&v.SearchID, &v.Status, &v.Failure, &v.StartedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, false, nil
	}
	return v, err == nil, err
}
