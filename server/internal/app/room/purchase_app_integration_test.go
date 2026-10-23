//go:build integration

package room

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
)

// failingPurchaseReads is an injected typed profile reader. It fails only
// after the durable purchase commit to verify lost-response replay.
type failingPurchaseReads struct {
	url              string
	passesBeforeFail atomic.Int32
}

func (reads *failingPurchaseReads) check() error {
	if remaining := reads.passesBeforeFail.Load(); remaining >= 0 && reads.passesBeforeFail.Add(-1) < 0 {
		return errors.New("forced profile refresh failure")
	}
	return nil
}

func (reads *failingPurchaseReads) Read(ctx context.Context, profileID string) (domainprofile.Snapshot, error) {
	if err := reads.check(); err != nil {
		return domainprofile.Snapshot{}, err
	}
	return integrationReadProfile(ctx, reads.url, profileID)
}

func (reads *failingPurchaseReads) ResolveNickname(ctx context.Context, nicknameKey string) (profilestore.NicknameResolution, error) {
	if err := reads.check(); err != nil {
		return profilestore.NicknameResolution{}, err
	}
	return integrationResolveNickname(ctx, reads.url, nicknameKey)
}

func (reads *failingPurchaseReads) Version(ctx context.Context, profileID string) (int64, error) {
	return integrationProfileVersion(ctx, reads.url, profileID)
}

func TestIntegrationPurchase_ProfileReadFailureAfterCommitReplaysWithoutSecondDebit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	reads := &failingPurchaseReads{url: db.url}
	reads.passesBeforeFail.Store(-1)
	app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", appClock{}, reads)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	login := httptest.NewRecorder()
	app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Purchase Read Failure"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("login=%d: %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	var profileID string
	if err := db.conn.QueryRow(ctx, "SELECT id FROM profiles WHERE nickname_display=$1", "Purchase Read Failure").Scan(&profileID); err != nil {
		t.Fatal(err)
	}

	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=1 WHERE profile_id=$1 AND currency='crystal'", profileID); err != nil {
		t.Fatal(err)
	}
	// ResumeActivity consumes one injected read; the following PurchaseService
	// refresh fails after its durable operation has already committed.
	reads.passesBeforeFail.Store(1)
	first := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(`{"operation_id":"7b4ca1cd-9b76-4be3-b0fd-5d2df2ca03b7","kind":"offer","code":"small-gold","expected_price_crystal":1}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(first, request)
	if first.Code != http.StatusServiceUnavailable || !strings.Contains(first.Body.String(), "Не удалось обновить профиль.") {
		t.Fatalf("post-commit read failure=%d: %s", first.Code, first.Body.String())
	}

	var crystal, gold int64
	var entriesBeforeRetry int
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'", profileID).Scan(&crystal); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", profileID).Scan(&gold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", profileID).Scan(&entriesBeforeRetry); err != nil {
		t.Fatal(err)
	}
	if crystal != 0 || gold != 100 || entriesBeforeRetry == 0 {
		t.Fatalf("commit missing crystal=%d gold=%d entries=%d", crystal, gold, entriesBeforeRetry)
	}

	reads.passesBeforeFail.Store(-1)
	replay := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(`{"operation_id":"7b4ca1cd-9b76-4be3-b0fd-5d2df2ca03b7","kind":"offer","code":"small-gold","expected_price_crystal":1}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(replay, request)
	if replay.Code != http.StatusOK {
		t.Fatalf("replay=%d: %s", replay.Code, replay.Body.String())
	}
	var entriesAfterRetry int
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", profileID).Scan(&entriesAfterRetry); err != nil {
		t.Fatal(err)
	}
	if entriesAfterRetry != entriesBeforeRetry {
		t.Fatalf("replay wrote extra wallet entries: %d -> %d", entriesBeforeRetry, entriesAfterRetry)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'", profileID).Scan(&crystal); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", profileID).Scan(&gold); err != nil {
		t.Fatal(err)
	}
	if crystal != 0 || gold != 100 {
		t.Fatalf("replay changed durable balances crystal=%d gold=%d", crystal, gold)
	}
}

func TestIntegrationEarlyProgressFirstUseUnknownResponseReplaysAtAcceptedQuote(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	reads := &failingPurchaseReads{url: db.url}
	reads.passesBeforeFail.Store(-1)
	app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", appClock{}, reads)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	login := httptest.NewRecorder()
	app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Intro Unknown"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("login=%d: %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	var profileID string
	if err := db.conn.QueryRow(ctx, "SELECT id FROM profiles WHERE nickname_display='Intro Unknown'").Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=10 WHERE profile_id=$1 AND currency='gold'", profileID); err != nil {
		t.Fatal(err)
	}
	body := `{"operation_id":"4e94870d-95d9-40ae-b35e-cd6e2aa74ce6","kind":"item","code":"small-medkit","expected_price_gold":10}`
	call := func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(cookie)
		app.Handler().ServeHTTP(response, request)
		return response
	}
	reads.passesBeforeFail.Store(1)
	if first := call(); first.Code != http.StatusServiceUnavailable || !strings.Contains(first.Body.String(), "Не удалось обновить профиль.") {
		t.Fatalf("lost post-commit response=%d: %s", first.Code, first.Body.String())
	}
	var gold int64
	var uses, entries int
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", profileID).Scan(&gold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT owned_uses FROM profile_items WHERE profile_id=$1 AND item_code='small-medkit'", profileID).Scan(&uses); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='catalog_item_purchase'", profileID).Scan(&entries); err != nil || gold != 0 || uses != 1 || entries != 1 {
		t.Fatalf("first commit gold/uses/entries=%d/%d/%d/%v", gold, uses, entries, err)
	}
	reads.passesBeforeFail.Store(-1)
	if replay := call(); replay.Code != http.StatusOK {
		t.Fatalf("same-key replay=%d: %s", replay.Code, replay.Body.String())
	}
	var afterEntries int
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='catalog_item_purchase'", profileID).Scan(&afterEntries); err != nil || afterEntries != entries {
		t.Fatalf("replay entries=%d/%v, want %d", afterEntries, err, entries)
	}
}
