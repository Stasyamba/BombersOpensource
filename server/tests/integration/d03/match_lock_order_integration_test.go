//go:build integration

package d03_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestIntegrationD03Effect_ExistingMatchLockOrder(t *testing.T) {
	t.Run("nil_preserves_non_match_effect", func(t *testing.T) {
		f, ctx, db, seed := setupNonWalletReservation(t)
		input := reservationInput(seed, "effect:match-lock:nil")
		if input.ExistingMatchID != nil {
			t.Fatal("reservation input unexpectedly declares an existing match")
		}
		receipt, err := operation.New(openPool(t, ctx, db.url, f, 2)).ExecuteEffect(ctx, input, reservationEffect(seed))
		if err != nil {
			t.Fatalf("nil ExistingMatchID ExecuteEffect: %v", err)
		}
		assertReservationDurable(t, ctx, db.conn, seed, input, receipt)
	})

	t.Run("missing_declared_match_stops_before_effect", func(t *testing.T) {
		f, ctx, db, seed := setupNonWalletReservation(t)
		missingMatchID := uuid(999)
		input := reservationInput(seed, "effect:match-lock:missing")
		input.ExistingMatchID = &missingMatchID
		var calls atomic.Int32
		_, err := operation.New(openPool(t, ctx, db.url, f, 2)).ExecuteEffect(ctx, input, matchLockEffect{
			matchID: missingMatchID,
			inner:   reservationEffect(seed),
			calls:   &calls,
		})
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("missing ExistingMatchID error=%v, want pgx.ErrNoRows", err)
		}
		if got := calls.Load(); got != 0 {
			t.Errorf("effect calls=%d for missing declared match, want 0", got)
		}
		assertNoReservationEffect(t, ctx, db.conn, seed)
	})

	t.Run("match_blocks_before_profile_and_effect", func(t *testing.T) {
		f, ctx, db, seed := setupNonWalletReservation(t)
		peer := openObserver(t, ctx, db.url)
		peerTx, err := peer.Begin(ctx)
		if err != nil {
			t.Fatalf("begin correctly ordered peer: %v", err)
		}
		defer func() { _ = peerTx.Rollback(context.Background()) }()
		var peerBackendPID int32
		mustScanTx(t, ctx, peerTx, "SELECT pg_backend_pid()", &peerBackendPID)
		var lockedMatchID string
		mustScanTx(t, ctx, peerTx, "SELECT id FROM matches WHERE id=$1 FOR UPDATE", &lockedMatchID, seed.matchID)
		if lockedMatchID != seed.matchID {
			t.Fatalf("peer locked match=%s, want %s", lockedMatchID, seed.matchID)
		}

		input := reservationInput(seed, "effect:match-lock:ordered")
		input.ExistingMatchID = &seed.matchID
		backendPIDs := make(chan int32, 3)
		entered := make(chan struct{}, 1)
		proceed := make(chan struct{})
		lockErrors := make(chan error, 3)
		var releaseEffect sync.Once
		release := func() { releaseEffect.Do(func() { close(proceed) }) }
		defer release()
		var attempts, calls atomic.Int32
		faults := operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, _ int64, _ int) error {
			attempts.Add(1)
			var pid int32
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return fmt.Errorf("read kernel backend pid: %w", err)
			}
			backendPIDs <- pid
			return nil
		}}
		type response struct {
			receipt operation.EffectReceipt
			err     error
		}
		result := make(chan response, 1)
		store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults)
		go func() {
			receipt, err := store.ExecuteEffect(ctx, input, matchLockEffect{
				matchID:    seed.matchID,
				inner:      reservationEffect(seed),
				entered:    entered,
				proceed:    proceed,
				lockErrors: lockErrors,
				calls:      &calls,
			})
			result <- response{receipt: receipt, err: err}
		}()

		var backendPID int32
		select {
		case backendPID = <-backendPIDs:
		case <-time.After(duration(t, f.BeginObservation, "begin_observation_timeout")):
			t.Fatal("kernel did not reach generation fence")
		}
		enteredBeforePeerProfile, stateErr := waitForMatchBlockOrEffect(ctx, db.conn, backendPID, entered, duration(t, f.BeginObservation, "begin_observation_timeout"))
		type peerResponse struct {
			version int64
			err     error
		}
		peerResult := make(chan peerResponse, 1)
		go func() {
			var version int64
			err := peerTx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1 FOR UPDATE", seed.profileID).Scan(&version)
			peerResult <- peerResponse{version: version, err: err}
		}()
		var peerWaitErr error
		if enteredBeforePeerProfile {
			peerWaitErr = waitForPostgresBlock(ctx, db.conn, peerBackendPID, duration(t, f.BeginObservation, "begin_observation_timeout"))
			release()
		}
		var peerGot peerResponse
		select {
		case peerGot = <-peerResult:
		case <-time.After(duration(t, f.SQLTimeout, "sql_timeout")):
			t.Fatal("correctly ordered peer did not finish profile lock")
		}
		peerErr, peerProfileVersion := peerGot.err, peerGot.version
		if peerErr == nil {
			peerErr = peerTx.Commit(ctx)
		} else {
			_ = peerTx.Rollback(context.Background())
		}
		release()

		var got response
		select {
		case got = <-result:
		case <-time.After(duration(t, f.SQLTimeout, "sql_timeout")):
			t.Fatal("ExecuteEffect did not finish after peer released match")
		}
		if stateErr != nil {
			t.Errorf("observe kernel match wait or Effect entry: %v", stateErr)
		}
		if peerWaitErr != nil {
			t.Errorf("observe correctly ordered peer waiting for profile: %v", peerWaitErr)
		}
		if enteredBeforePeerProfile {
			t.Error("Effect.Apply ran while the declared match was held by the peer")
		}
		if peerErr != nil {
			var pgErr *pgconn.PgError
			if errors.As(peerErr, &pgErr) && pgErr.Code == "40P01" {
				t.Errorf("correctly ordered peer received avoidable SQLSTATE 40P01")
			} else {
				t.Errorf("correctly ordered peer match-then-profile transaction: %v", peerErr)
			}
		}
		select {
		case lockErr := <-lockErrors:
			var pgErr *pgconn.PgError
			if errors.As(lockErr, &pgErr) && pgErr.Code == "40P01" {
				t.Errorf("kernel effect encountered avoidable SQLSTATE 40P01 after reversing match/profile order")
			} else {
				t.Errorf("kernel effect match lock error: %v", lockErr)
			}
		default:
		}
		if peerErr == nil && peerProfileVersion != seed.contract.Profile.InitialVersion {
			t.Errorf("peer profile version=%d, want %d", peerProfileVersion, seed.contract.Profile.InitialVersion)
		}
		if gotAttempts := attempts.Load(); gotAttempts != 1 {
			t.Errorf("kernel attempts=%d, want 1 without an avoidable deadlock", gotAttempts)
		}
		if gotCalls := calls.Load(); gotCalls != 1 {
			t.Errorf("effect calls=%d, want 1", gotCalls)
		}
		if got.err != nil {
			t.Fatalf("match-aware ExecuteEffect: %v", got.err)
		}
		assertReservationDurable(t, ctx, db.conn, seed, input, got.receipt)
	})
}

type matchLockEffect struct {
	matchID    string
	inner      operation.Effect
	entered    chan<- struct{}
	proceed    <-chan struct{}
	lockErrors chan<- error
	calls      *atomic.Int32
}

func (e matchLockEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	e.calls.Add(1)
	if e.entered != nil {
		select {
		case e.entered <- struct{}{}:
		default:
		}
	}
	if e.proceed != nil {
		<-e.proceed
	}
	var matchID string
	if err := tx.QueryRow(ctx, "SELECT id FROM matches WHERE id=$1 FOR UPDATE", e.matchID).Scan(&matchID); err != nil {
		if e.lockErrors != nil {
			e.lockErrors <- err
		}
		return operation.EffectResult{}, err
	}
	if matchID != e.matchID {
		return operation.EffectResult{}, operation.ErrInvalidEffect
	}
	return e.inner.Apply(ctx, tx, effect)
}

func waitForMatchBlockOrEffect(ctx context.Context, observer *pgx.Conn, backendPID int32, entered <-chan struct{}, timeout time.Duration) (bool, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-entered:
			return true, nil
		default:
		}
		var blocked bool
		if err := observer.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1)) > 0", backendPID).Scan(&blocked); err != nil {
			return false, err
		}
		if blocked {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return false, errors.New("kernel neither waited for the declared match nor entered Effect.Apply")
		case <-ticker.C:
		}
	}
}

func waitForPostgresBlock(ctx context.Context, observer *pgx.Conn, backendPID int32, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := observer.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1)) > 0", backendPID).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("backend did not wait on a PostgreSQL lock")
		case <-ticker.C:
		}
	}
}
