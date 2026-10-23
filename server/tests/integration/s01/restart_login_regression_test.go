//go:build integration

package s01_test

import (
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
)

func TestIntegrationS01FreshManagerLoadsExistingProfile(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	pool := openPool(t, ctx, database.url)
	sharedIDs, sharedTokens := &ids{}, &tokens{}
	first := newRestartManager(t, clock, pool, sharedIDs, sharedTokens)
	initial := mustLogin(t, ctx, first, "Перезапуск")

	mustExec(t, ctx, database.conn, `UPDATE sessions
		SET ended_at=$1,end_reason='server_restart'
		WHERE id=$2 AND ended_at IS NULL`, clock.Now(), initial.SessionID)
	if err := first.Close(ctx); err != nil {
		t.Fatalf("close first manager: %v", err)
	}

	second := newRestartManager(t, clock, pool, sharedIDs, sharedTokens)
	resumed, err := second.Login(ctx, validLoginRequest(t, "перезапуск"))
	if err != nil {
		t.Fatalf("fresh manager login with persisted nickname: %v", err)
	}
	if resumed.Profile.ID != initial.Profile.ID {
		t.Fatalf("fresh manager profile id=%q, want persisted %q", resumed.Profile.ID, initial.Profile.ID)
	}
	if resumed.SessionID == initial.SessionID {
		t.Fatal("fresh manager reused the server-restart session id")
	}

	var profiles, activeSessions int
	var premium int64
	if err := database.conn.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM profiles),
		(SELECT count(*) FROM sessions WHERE profile_id=$1 AND ended_at IS NULL),
		(SELECT balance FROM wallets WHERE profile_id=$1 AND currency='premium')`, initial.Profile.ID).Scan(&profiles, &activeSessions, &premium); err != nil {
		t.Fatalf("read persisted restart-login state: %v", err)
	}
	if profiles != 1 || activeSessions != 1 || premium != 100 {
		t.Fatalf("persisted profile/active-session/premium=%d/%d/%d, want 1/1/100", profiles, activeSessions, premium)
	}
}

func newRestartManager(t *testing.T, clock *manualClock, pool *storagepool.Pool, sharedIDs *ids, sharedTokens *tokens) *session.Manager {
	t.Helper()
	manager, err := session.New(session.Config{
		Durable:       sessionstore.New(operation.New(pool), profilestore.New()),
		ProfileReader: newProfileReader(pool), Ownership: validOwnership(clock),
		AdmissionReady: true, Clock: clock, IDs: sharedIDs, Tokens: sharedTokens, Starter: legacyStarter(),
	})
	if err != nil {
		t.Fatalf("construct restart-login manager: %v", err)
	}
	t.Cleanup(func() {
		if err := manager.Close(t.Context()); err != nil {
			t.Errorf("close restart-login manager: %v", err)
		}
	})
	return manager
}
