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
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrReserveOutcomeUnknown means the INSERT may have committed even though
// the caller received an error.
var ErrReserveOutcomeUnknown = errors.New("quick search reserve outcome is unknown")

type ReserveIntent struct {
	ProfileID, SearchID string
	Generation          int64
	StartedAt           time.Time
}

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

// Used checks an ID without inserting a competing search for a profile that
// already has an active room. Reserve enforces the same key on admission.
func (s *Store) Used(ctx context.Context, profileID, searchID string) (bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var exists bool
	err = conn.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM quick_search_attempts WHERE profile_id=$1 AND search_id=$2
	)`, profileID, searchID).Scan(&exists)
	return exists, err
}

func (s *Store) Reserve(ctx context.Context, profileID, searchID string, generation int64, now time.Time) (bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var inserted int
	// A Reserve that reaches PostgreSQL late must not create active work
	// behind the next owner's recovery pass.
	err = conn.QueryRow(ctx, `WITH owner AS (
		SELECT generation FROM runtime_control WHERE id=1 AND generation=$3 FOR SHARE
	)
	INSERT INTO quick_search_attempts (profile_id,search_id,owner_generation,status,started_at,updated_at)
	SELECT $1,$2,generation,'active',$4,$4 FROM owner
	ON CONFLICT DO NOTHING RETURNING 1`, profileID, searchID, generation, now).Scan(&inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		var rejected *pgconn.PgError
		if pgconn.SafeToRetry(err) || errors.As(err, &rejected) && rejected.SeverityUnlocalized == "ERROR" {
			return false, err
		}
		return false, fmt.Errorf("%w: %w", ErrReserveOutcomeUnknown, err)
	}
	return true, nil
}

// AbortUnlinked closes an abandoned Reserve. Inserting a tombstone also
// fences an INSERT whose response was lost before PostgreSQL made it visible.
func (s *Store) AbortUnlinked(ctx context.Context, intent ReserveIntent, reason string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `WITH owner AS (
		SELECT generation FROM runtime_control WHERE id=1 AND generation=$3 FOR SHARE
	)
	INSERT INTO quick_search_attempts
		(profile_id,search_id,owner_generation,status,started_at,updated_at,failure)
		SELECT $1,$2,generation,'failed',$4,$5,$6 FROM owner
		ON CONFLICT (profile_id,search_id) DO UPDATE SET
			status='failed',updated_at=EXCLUDED.updated_at,failure=EXCLUDED.failure
		WHERE quick_search_attempts.owner_generation=EXCLUDED.owner_generation
			AND quick_search_attempts.started_at=EXCLUDED.started_at
			AND quick_search_attempts.status='active'
			AND quick_search_attempts.room_id IS NULL
			AND quick_search_attempts.match_id IS NULL
			AND quick_search_attempts.playing_at IS NULL`,
		intent.ProfileID, intent.SearchID, intent.Generation, intent.StartedAt, now, reason,
	)
	return err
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
