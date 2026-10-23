// Package requeue persists only the release of a witnessed dead quick participant.
// It never changes paid energy, profile versions, loadouts or terminal rewards.
package requeue

import (
	"context"
	"errors"
	"fmt"
	"time"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

var ErrRejected = errors.New("requeue participation is not eligible")
var ErrTerminal = errors.New("requeue owned match is terminal")

type Input struct {
	ProfileID, SessionID, RoomID, MatchID, ReleaseID string
	Generation                                       int64
	ReadyRevision                                    int
	EliminatedAtMS                                   int64
}
type Store struct{ pool *storagepool.Pool }

func New(pool *storagepool.Pool) *Store { return &Store{pool: pool} }

// Resolved admits only an exact durable receipt or an already terminal owned
// quick match. Absence is not permission to skip the owner witness.
func (s *Store) Resolved(ctx context.Context, in Input) (bool, error) {
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer lease.Release()
	var receiptMatch string
	err = lease.QueryRow(ctx, `SELECT match_id::text FROM match_participants WHERE profile_id=$1 AND requeue_release_id=$2`, in.ProfileID, in.ReleaseID).Scan(&receiptMatch)
	if err == nil && receiptMatch != in.MatchID {
		return false, ErrRejected
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	var key *string
	var state string
	err = lease.QueryRow(ctx, `SELECT mp.requeue_release_id::text,m.state FROM matches m JOIN match_participants mp ON mp.match_id=m.id WHERE m.id=$1 AND m.room_id=$2 AND m.room_kind='quick' AND mp.profile_id=$3`, in.MatchID, in.RoomID, in.ProfileID).Scan(&key, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrRejected
	}
	if err != nil {
		return false, err
	}
	if key != nil {
		if *key != in.ReleaseID {
			return false, ErrRejected
		}
		return true, nil
	}
	if state == "finished" || state == "canceled" {
		return false, ErrTerminal
	}
	return false, nil
}

// Release uses the same generation→match→profile lock order as economic effects.
// A lost COMMIT is resolved by retrying this exact release identity.
func (s *Store) Release(ctx context.Context, in Input, at time.Time) error {
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lease.Release()
	tx, err := lease.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var generation int64
	if err = tx.QueryRow(ctx, `SELECT generation FROM runtime_control WHERE id=1 FOR SHARE`).Scan(&generation); err != nil {
		return err
	}
	if generation != in.Generation {
		return ErrRejected
	}
	var state string
	var matchGeneration int64
	if err = tx.QueryRow(ctx, `SELECT state,owner_generation FROM matches WHERE id=$1 AND room_id=$2 AND room_kind='quick' FOR UPDATE`, in.MatchID, in.RoomID).Scan(&state, &matchGeneration); err != nil {
		return fmt.Errorf("lock requeue match: %w", err)
	}
	var version int64
	if err = tx.QueryRow(ctx, `SELECT version FROM profiles WHERE id=$1 FOR UPDATE`, in.ProfileID).Scan(&version); err != nil {
		return err
	}
	var key *string
	var participantState string
	var revision int
	if err = tx.QueryRow(ctx, `SELECT requeue_release_id::text,state,ready_revision FROM match_participants WHERE match_id=$1 AND profile_id=$2 FOR UPDATE`, in.MatchID, in.ProfileID).Scan(&key, &participantState, &revision); err != nil {
		return err
	}
	if key != nil && *key != in.ReleaseID {
		return ErrRejected
	}
	if key == nil && state != "finished" && state != "canceled" {
		if matchGeneration != in.Generation || state != "running" || (participantState != "playing" && participantState != "dead") || revision != in.ReadyRevision || in.EliminatedAtMS < 0 {
			return ErrRejected
		}
		var paid, active bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM energy_reservations WHERE match_id=$1 AND profile_id=$2 AND ready_revision=$3 AND state='committed'),EXISTS(SELECT 1 FROM sessions WHERE id=$4 AND profile_id=$2 AND ended_at IS NULL AND owner_generation=$5)`, in.MatchID, in.ProfileID, revision, in.SessionID, in.Generation).Scan(&paid, &active); err != nil {
			return err
		}
		if !paid || !active {
			return ErrRejected
		}
		_, err = tx.Exec(ctx, `UPDATE match_participants SET state='dead',death_reason='normal_death',eliminated_at_ms=$3,requeue_released_at=$4,requeue_release_id=$5,requeue_session_id=$6 WHERE match_id=$1 AND profile_id=$2`, in.MatchID, in.ProfileID, in.EliminatedAtMS, at.UTC(), in.ReleaseID, in.SessionID)
		if err != nil {
			return fmt.Errorf("persist quick release: %w", err)
		}
	} else if key == nil {
		// A terminal no-op still binds the release key to this exact old match.
		// It changes no outcome, energy or economic version.
		if _, err = tx.Exec(ctx, `UPDATE match_participants SET requeue_released_at=$3,requeue_release_id=$4,requeue_session_id=$5 WHERE match_id=$1 AND profile_id=$2`, in.MatchID, in.ProfileID, at.UTC(), in.ReleaseID, in.SessionID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
