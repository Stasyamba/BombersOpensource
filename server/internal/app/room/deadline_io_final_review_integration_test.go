//go:build integration

package room

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/jackc/pgx/v5"
)

func TestFinalReviewIntegration_ActorTimeoutDoesNotWaitForDurableSessionWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)

	// Keep the strict 30-second boundary close to the owner's real proof time.
	base := time.Now().Add(-session.InactivityTimeout)
	clock := &httpActivityClock{now: base}
	app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	manager, err := session.New(session.Config{
		Durable:        sessionstore.New(app.ops, app.profiles),
		ProfileReader:  app.profileReader,
		Ownership:      app.owner,
		AdmissionReady: true,
		Clock:          clock,
		IDs:            appIDs{},
		Tokens:         rand.Reader,
		Starter:        app.release.Manifest().Starter,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(manager.Close)

	first, err := manager.Login(ctx, session.LoginRequest{Nickname: "Expiry Gate A"})
	if err != nil {
		t.Fatal(err)
	}
	clock.Set(base.Add(10 * time.Second))
	second, err := manager.Login(ctx, session.LoginRequest{Nickname: "Expiry Gate B"})
	if err != nil {
		t.Fatal(err)
	}
	bindings, epoch, err := manager.BindMatch([]string{first.Profile.ID, second.Profile.ID})
	if err != nil {
		t.Fatal(err)
	}
	state, err := match.NewWorldOnMap(app.release, "expiry-write-gate", "fields-1", 1, []domainprofile.Snapshot{first.Profile, second.Profile})
	if err != nil {
		t.Fatal(err)
	}
	actor := match.NewOwner(state, map[string]string{first.Profile.ID: "A", second.Profile.ID: "B"}, app.owner.ReadOnlyView())

	actor.BindSessions(bindings, epoch)

	lock, err := db.conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			_ = lock.Rollback(context.Background())
		}
	}()
	if _, err := lock.Exec(ctx, `LOCK TABLE sessions IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	monitor, err := pgx.Connect(ctx, db.url)
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(monitor.Close)

	clock.Set(base.Add(session.InactivityTimeout + time.Microsecond))
	type expiryResult struct {
		events []session.Expiration
		err    error
	}
	expired := make(chan expiryResult, 1)
	go func() {
		events, expireErr := manager.Expire(ctx)
		expired <- expiryResult{events: events, err: expireErr}
	}()
	waitForSessionUpdateLock(t, ctx, monitor)

	for steps := 0; steps < 1000 && actor.IntegrationWorldNowUS() < 20_000_001; steps++ {
		sampledNow := clock.Now()
		actor.IntegrationStepAt(sampledNow)
	}
	if actor.IntegrationWorldNowUS() != 20_000_001 {
		t.Fatalf("world advanced to %d, want 20000001", actor.IntegrationWorldNowUS())
	}
	if cause := actor.IntegrationCause(first.Profile.ID); cause != round.TechnicalTimeout {
		t.Fatalf("cause while SQL is blocked = %q, want technical timeout", cause)
	}
	select {
	case result := <-expired:
		t.Fatalf("durable expiry returned before row lock release: events=%+v err=%v", result.events, result.err)
	default:
	}

	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	locked = false
	select {
	case result := <-expired:
		if result.err != nil || len(result.events) != 1 || result.events[0].SessionID != first.SessionID {
			t.Fatalf("durable expiry after release: events=%+v err=%v", result.events, result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("durable expiry did not complete after row lock release")
	}
}

func waitForSessionUpdateLock(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		err := conn.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database()
			  AND wait_event_type='Lock'
			  AND query ILIKE '%sessions%'
		)`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session expiry never reached the blocked UPDATE sessions statement")
}
