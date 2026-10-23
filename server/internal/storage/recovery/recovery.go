package recovery

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	"github.com/jackc/pgx/v5"
)

// PriorGeneration cancels older active matches through the common result store,
// then retires their sessions. Result.Cancel alone decides reserve release/refund.
// Discovery keeps its lease until retirement, as in the original startup path.
func PriorGeneration(ctx context.Context, pool *storagepool.Pool, results *resultstore.Store, generation int64) error {
	lease, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lease.Release()
	rows, err := lease.Query(ctx, `SELECT id FROM matches WHERE owner_generation<$1 AND state IN ('preparing','running') ORDER BY id`, generation)
	if err != nil {
		return err
	}
	var matchIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		matchIDs = append(matchIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, matchID := range matchIDs {
		participants, err := recoveryParticipants(ctx, lease, matchID)
		if err != nil {
			return err
		}
		if len(participants) > 4 {
			return fmt.Errorf("recovery match %s has %d participants", matchID, len(participants))
		}
		if _, err := results.Cancel(ctx, resultstore.CancelInput{OperationKey: "recovery:cancel:" + matchID, RequestHash: cancelHash(matchID), ExpectedGeneration: generation, MatchID: matchID, CanceledAt: time.Now().UTC(), FinishReason: "server_restart", Participants: participants}); err != nil {
			return err
		}
	}
	_, err = lease.Exec(ctx, `UPDATE sessions SET ended_at=now(),end_reason='server_restart' WHERE owner_generation<$1 AND ended_at IS NULL`, generation)
	return err
}
func recoveryParticipants(ctx context.Context, lease interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, matchID string) ([]resultstore.Participant, error) {
	// D09's left rows preserve the abandoned participation audit, while recovery
	// cancels only the still-current ready/playing/dead composition.
	rows, err := lease.Query(ctx, `SELECT p.id,p.version,mp.ready_revision FROM match_participants mp JOIN profiles p ON p.id=mp.profile_id WHERE mp.match_id=$1 AND mp.state IN ('ready','playing','dead') ORDER BY p.id`, matchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []resultstore.Participant{}
	for rows.Next() {
		var id string
		var version int64
		var revision int
		if err := rows.Scan(&id, &version, &revision); err != nil {
			return nil, err
		}
		out = append(out, resultstore.Participant{ProfileID: id, ExpectedProfileVersion: version, ReadyRevision: revision, Outcome: progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure}})
	}
	return out, rows.Err()
}

// Keep the persisted operation identity compatible with earlier servers.
func cancelHash(matchID string) []byte {
	sum := sha256.Sum256([]byte("recovery\x00" + matchID + "\x00"))
	return sum[:]
}
