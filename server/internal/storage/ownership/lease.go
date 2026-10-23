// Package ownership owns the PostgreSQL process lease: its dedicated
// connection, advisory lock and runtime generation fence.
package ownership

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

const AdvisoryLockKey = int64(614784903)

var (
	ErrNotOwner     = errors.New("ownership: advisory lock is held by another owner")
	ErrInvalidInput = errors.New("storage ownership: invalid input")
)

// Store has no application-state dependency. A successful Acquire keeps one
// dedicated PostgreSQL session alive across advisory-lock ownership and the
// generation transaction, then returns it as a Lease.
type Store struct {
	pool  *storagepool.Pool
	hooks acquireHooks
}

func New(pool *storagepool.Pool) *Store { return &Store{pool: pool, hooks: noAcquireHooks{}} }

type acquireHooks interface {
	ownerConnectionOpen(context.Context, int32) error
	advisoryLockAcquired(context.Context, int32) error
	beforeGenerationAdvance(context.Context, int32) error
}

type Lease struct {
	conn      *pgx.Conn
	closeOnce sync.Once
	closeErr  error
}

func (s *Store) Acquire(ctx context.Context, instanceID string) (*Lease, int64, error) {
	if s == nil || s.pool == nil || instanceID == "" {
		return nil, 0, ErrInvalidInput
	}
	conn, err := s.pool.OpenOwnership(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("open dedicated owner connection: %w", err)
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = conn.Close(context.Background())
		}
	}()

	pid := int32(conn.PgConn().PID())
	if err := s.hooks.ownerConnectionOpen(ctx, pid); err != nil {
		return nil, 0, err
	}
	var held bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", AdvisoryLockKey).Scan(&held); err != nil {
		return nil, 0, fmt.Errorf("acquire owner advisory lock: %w", err)
	}
	if !held {
		return nil, 0, ErrNotOwner
	}
	if err := s.hooks.advisoryLockAcquired(ctx, pid); err != nil {
		return nil, 0, err
	}
	if err := s.hooks.beforeGenerationAdvance(ctx, pid); err != nil {
		return nil, 0, err
	}
	generation, err := advanceGeneration(ctx, conn, instanceID)
	if err != nil {
		return nil, 0, err
	}
	closeOnError = false
	return &Lease{conn: conn}, generation, nil
}

func advanceGeneration(ctx context.Context, conn *pgx.Conn, instanceID string) (int64, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin owner generation transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.Background())
		}
	}()

	var prior int64
	err = tx.QueryRow(ctx, "SELECT generation FROM runtime_control WHERE id=1 FOR UPDATE").Scan(&prior)
	if errors.Is(err, pgx.ErrNoRows) {
		prior = 0
	} else if err != nil {
		return 0, fmt.Errorf("fence prior owner generation: %w", err)
	}
	generation := prior + 1
	now := time.Now().UTC()
	if prior == 0 {
		_, err = tx.Exec(ctx, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'recovering')", generation, instanceID, now)
	} else {
		_, err = tx.Exec(ctx, "UPDATE runtime_control SET generation=$1,instance_id=$2,started_at=$3,state='recovering' WHERE id=1", generation, instanceID, now)
	}
	if err != nil {
		return 0, fmt.Errorf("advance owner generation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		// A commit whose result is unknown never becomes a Ready lease; closing
		// this session releases its advisory lock before any later owner probes.
		return 0, fmt.Errorf("commit owner generation: %w", err)
	}
	committed = true
	return generation, nil
}

func (l *Lease) Probe(ctx context.Context, _ time.Duration) error {
	if l == nil || l.conn == nil {
		return ErrInvalidInput
	}
	return l.conn.Ping(ctx)
}

func (l *Lease) Close(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.closeOnce.Do(func() {
		if l.conn != nil {
			l.closeErr = l.conn.Close(ctx)
		}
	})
	return l.closeErr
}

type noAcquireHooks struct{}

func (noAcquireHooks) ownerConnectionOpen(context.Context, int32) error  { return nil }
func (noAcquireHooks) advisoryLockAcquired(context.Context, int32) error { return nil }
func (noAcquireHooks) beforeGenerationAdvance(context.Context, int32) error {
	return nil
}
