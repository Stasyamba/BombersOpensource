//go:build integration

package room

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

type distributionLoginAdapter struct{}

func (distributionLoginAdapter) VerifyLogin(_ context.Context, proof string) (app.VerifiedIdentity, error) {
	if proof != "accepted-proof" {
		return app.VerifiedIdentity{}, app.ErrProviderProofRejected
	}
	return app.VerifiedIdentity{Subject: "same-subject", DisplayName: "Common Nickname"}, nil
}

type distributionPaymentAdapter map[string]app.VerifiedPayment

func (adapter distributionPaymentAdapter) VerifyPayment(_ context.Context, proof string) (app.VerifiedPayment, error) {
	received, ok := adapter[proof]
	if !ok {
		return app.VerifiedPayment{}, app.ErrProviderProofRejected
	}
	return received, nil
}

type distributedPlayer struct {
	ProfileID string `json:"profile_id"`
	Nickname  string `json:"nickname"`
	Crystals  int64  `json:"crystals"`
	cookie    *http.Cookie
}

func distributionHandler(t *testing.T, runtime *runtimeFixture, wallet *operation.Store, providers map[string]app.PaymentProvider) http.Handler {
	t.Helper()
	config := app.DistributionProviders{
		Logins:   map[string]app.LoginVerifier{"authority-a": distributionLoginAdapter{}, "authority-b": distributionLoginAdapter{}},
		Payments: providers,
	}
	distribution, err := app.NewDistribution(runtime.profilesOwner, wallet, func() int64 { return runtime.owner.Snapshot().Generation }, config)
	if err != nil {
		t.Fatal(err)
	}
	return transport.NewHandler(transport.Services{Health: runtime.Coordinator, Profiles: runtime.profilesOwner, Distribution: distribution,
		State: runtime.Coordinator, Lobby: runtime.Coordinator, Rooms: runtime.Coordinator, Notifications: runtime.notifications,
		Matches: runtime.Coordinator, Sockets: runtime.transportSockets})
}

func distributionCall(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func expectDistributionStatus(t *testing.T, response *httptest.ResponseRecorder, want int) {
	t.Helper()
	if response.Code != want {
		t.Fatalf("got HTTP %d, want %d: %s", response.Code, want, response.Body)
	}
}

func expectDistributionError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	expectDistributionStatus(t, response, status)
	var result struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Code != code {
		t.Fatalf("got %s, want code %q: %v", response.Body, code, err)
	}
}

func assertDistributionBalance(t *testing.T, response *httptest.ResponseRecorder, profileID string, balance int64) {
	t.Helper()
	expectDistributionStatus(t, response, http.StatusOK)
	var current distributedPlayer
	if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil || current.ProfileID != profileID || current.Crystals != balance {
		t.Fatalf("got profile %s and balance %d, want %s and %d: %v", current.ProfileID, current.Crystals, profileID, balance, err)
	}
}

func assertDistributionJournal(t *testing.T, ctx context.Context, db *gearDatabase, profileID string, grants int, balance int64) {
	t.Helper()
	var operations, entries, notifications int
	var credited int64
	if err := db.conn.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM operations WHERE kind='payment.confirmed'),
		(SELECT count(*) FROM wallet_entries WHERE reason='external_payment_confirmed' AND currency='crystal' AND profile_id=$1),
		(SELECT balance FROM wallets WHERE currency='crystal' AND profile_id=$1),
		(SELECT count(*) FROM outbox_events WHERE type='profile.payment.confirmed' AND profile_id=$1)`, profileID).
		Scan(&operations, &entries, &credited, &notifications); err != nil {
		t.Fatal(err)
	}
	if operations != grants || entries != grants || notifications != grants || credited != balance {
		t.Fatalf("got operations=%d entries=%d balance=%d notifications=%d, want %d grants and balance=%d",
			operations, entries, credited, notifications, grants, balance)
	}
}

func distributionLogin(t *testing.T, handler http.Handler, path, body string, cookie *http.Cookie) distributedPlayer {
	t.Helper()
	response := distributionCall(handler, "POST", path, body, cookie)
	expectDistributionStatus(t, response, 200)
	var player distributedPlayer
	if err := json.Unmarshal(response.Body.Bytes(), &player); err != nil || player.ProfileID == "" {
		t.Fatalf("login did not produce a normal profile: %v", err)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatal("expected one conventional HttpOnly session cookie")
	}
	player.cookie = cookies[0]
	return player
}

func loginProof(provider string) string {
	return fmt.Sprintf(`{"provider":%q,"proof":"accepted-proof"}`, provider)
}

func TestIntegrationDistributionProvidersShareMatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	handler := distributionHandler(t, runtime, runtime.ops, nil)
	guest := distributionLogin(t, handler, "/api/login", `{"nickname":"Common Nickname"}`, nil)
	a := distributionLogin(t, handler, "/api/login/provider", loginProof("authority-a"), nil)
	const tab = "/c/crossplay-provider"
	b := distributionLogin(t, handler, tab+"/api/login/provider", loginProof("authority-b"), nil)
	if b.cookie.Path != tab || a.ProfileID == b.ProfileID || guest.ProfileID == a.ProfileID || guest.ProfileID == b.ProfileID ||
		a.Nickname == b.Nickname || a.Nickname == guest.Nickname || b.Nickname == guest.Nickname {
		t.Fatal("external accounts or a legacy nickname collided")
	}
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/login",
		fmt.Sprintf(`{"nickname":%q}`, a.Nickname), nil), 403)

	runtime.mu.Lock()
	runtime.quickAttempts = quicksearch.New(runtime.pool)
	runtime.mu.Unlock()
	distributionQuickPool(t, handler, a, b, guest, tab)

	created := distributionCall(handler, "POST", "/api/rooms/create", `{"title":"Crossplay room","location_code":"fields","capacity":3}`, a.cookie)
	expectDistributionStatus(t, created, 200)
	var room struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &room); err != nil || room.Room.ID == "" {
		t.Fatalf("create did not return a room: %v", err)
	}
	join := fmt.Sprintf(`{"room_id":%q,"password":""}`, room.Room.ID)
	expectDistributionStatus(t, distributionCall(handler, "POST", tab+"/api/rooms/join", join, b.cookie), 200)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/rooms/join", join, guest.cookie), 200)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/ready", "", a.cookie), 200)
	expectDistributionStatus(t, distributionCall(handler, "POST", tab+"/api/ready", "", b.cookie), 200)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/ready", "", guest.cookie), 200)

	var playing struct {
		Phase   string `json:"phase"`
		MatchID string `json:"match_id"`
	}
	for playing.Phase != "playing" {
		select {
		case <-ctx.Done():
			t.Fatal("shared friend match did not start")
		case <-time.After(50 * time.Millisecond):
		}
		state := distributionCall(handler, "GET", "/api/state", "", a.cookie)
		expectDistributionStatus(t, state, 200)
		if err := json.Unmarshal(state.Body.Bytes(), &playing); err != nil {
			t.Fatal(err)
		}
	}

	server := httptest.NewServer(handler)
	defer server.Close()
	for index, tc := range []struct {
		player   distributedPlayer
		prefix   string
		provider string
	}{{a, "", "authority-a"}, {b, tab, "authority-b"}} {
		connection := dialTransport(t, ctx, "ws"+strings.TrimPrefix(server.URL, "http")+tc.prefix+"/ws",
			transportUser{cookie: tc.player.cookie}, nil)
		defer func() { _ = connection.CloseNow() }()
		_, data, err := connection.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var snapshot struct {
			MatchID string                  `json:"match_id"`
			Players []struct{ Name string } `json:"players"`
		}
		if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.MatchID != playing.MatchID || len(snapshot.Players) != 3 {
			t.Fatalf("provider socket did not see the common match: %v %+v", err, snapshot)
		}
		roster := map[string]bool{}
		for _, player := range snapshot.Players {
			roster[player.Name] = true
		}
		if !roster[a.Nickname] || !roster[b.Nickname] || !roster[guest.Nickname] {
			t.Fatalf("unexpected shared roster: %v", roster)
		}
		resumed := distributionLogin(t, handler, tc.prefix+"/api/login/provider",
			loginProof(tc.provider), tc.player.cookie)
		if resumed.ProfileID != tc.player.ProfileID || resumed.cookie.Value != tc.player.cookie.Value {
			t.Fatal("proof exchange replaced an active match session")
		}
		cursor := uint64(index + 1)
		move := fmt.Sprintf(`{"type":"move","direction":"right","pressed":true,"cursor":%d}`, cursor)
		if err := connection.Write(ctx, websocket.MessageText, []byte(move)); err != nil {
			t.Fatal(err)
		}
		awaitPlayerCursor(t, ctx, connection, cursor)
	}
}

func distributionQuickPool(t *testing.T, handler http.Handler, a, b, guest distributedPlayer, tab string) {
	t.Helper()
	entrants := []struct {
		player     distributedPlayer
		prefix, id string
	}{{a, "", uuid.NewString()}, {b, tab, uuid.NewString()}, {guest, "", uuid.NewString()}}
	roomID := ""
	for _, entry := range entrants {
		body := fmt.Sprintf(`{"location_code":"fields","search_id":%q}`, entry.id)
		expectDistributionStatus(t, distributionCall(handler, "POST", entry.prefix+"/api/rooms/quick", body, entry.player.cookie), 200)
		state := distributionCall(handler, "GET", entry.prefix+"/api/state", "", entry.player.cookie)
		expectDistributionStatus(t, state, 200)
		var search struct {
			Room struct{ ID, Kind string } `json:"room"`
		}
		if err := json.Unmarshal(state.Body.Bytes(), &search); err != nil || search.Room.ID == "" || search.Room.Kind != "quick" {
			t.Fatalf("not in quick match pool: %v %+v", err, search)
		}
		if roomID != "" && roomID != search.Room.ID {
			t.Fatalf("distribution credentials split the quick pool: %q and %q", roomID, search.Room.ID)
		}
		roomID = search.Room.ID
	}
	for i := len(entrants) - 1; i >= 0; i-- {
		entry := entrants[i]
		expectDistributionStatus(t, distributionCall(handler, "POST", entry.prefix+"/api/rooms/quick/cancel",
			fmt.Sprintf(`{"search_id":%q}`, entry.id), entry.player.cookie), 200)
	}
}

func TestIntegrationDistributionVerifiedProfilesAndPayments(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	original, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(original.Close)
	checkExternalLoginLostResponse(t, ctx, original)
	payments, secondPayments := distributionPaymentAdapter{}, distributionPaymentAdapter{}
	var lostResponse atomic.Bool
	faultedWallet := operation.NewForIntegrationTests(original.pool, operation.IntegrationFaults{
		AfterCommit: func(context.Context, int) error {
			if lostResponse.CompareAndSwap(false, true) {
				return operation.ErrCommitResponseLost
			}
			return nil
		},
	})
	merchant := app.PaymentProvider{Merchant: "merchant", Verifier: payments,
		Offers: []app.PaymentOffer{{SKU: "crystals.30", Label: "30 crystals"}}}
	secondMerchant := app.PaymentProvider{Merchant: "second-merchant", Verifier: secondPayments,
		Offers: []app.PaymentOffer{{SKU: "crystals.10", Label: "10 crystals"}}}
	handler := distributionHandler(t, original, faultedWallet, map[string]app.PaymentProvider{
		"merchant": merchant, "second-merchant": secondMerchant,
	})
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/login/provider", loginProof("not-enabled"), nil), 404)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/login/provider",
		`{"provider":"authority-a","proof":"invalid"}`, nil), 401)
	guest := distributionLogin(t, handler, "/api/login", `{"nickname":"Legacy Nickname"}`, nil)
	a := distributionLogin(t, handler, "/api/login/provider", loginProof("authority-a"), nil)
	b := distributionLogin(t, handler, "/api/login/provider", loginProof("authority-b"), nil)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/login/provider", loginProof("authority-b"), a.cookie), 409)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/login/provider", loginProof("authority-a"), guest.cookie), 409)
	expectDistributionStatus(t, distributionCall(handler, "GET", "/api/payments/offers?provider=merchant", "", guest.cookie), 403)
	refA := paymentOfferReference(t, handler, a, "merchant", "crystals.30")
	refB := paymentOfferReference(t, handler, b, "merchant", "crystals.30")
	if refA == refB {
		t.Fatal("different profiles shared one merchant customer reference")
	}
	payments["settled"] = app.VerifiedPayment{Merchant: "merchant", TransactionID: "merchant-transaction", SKU: "crystals.30", CustomerRef: refA}
	payments["conflicting"] = app.VerifiedPayment{Merchant: "merchant", TransactionID: "merchant-transaction", SKU: "crystals.30", CustomerRef: refB}
	payments["unknown-sku"] = app.VerifiedPayment{Merchant: "merchant", TransactionID: "merchant-unadvertised-transaction", SKU: "crystals.99", CustomerRef: refA}
	payments["wrong-merchant"] = app.VerifiedPayment{Merchant: "second-merchant", TransactionID: "merchant-transaction", SKU: "crystals.30", CustomerRef: refA}
	payments["changed-sku"] = app.VerifiedPayment{Merchant: "merchant", TransactionID: "merchant-transaction", SKU: "crystals.10.v2", CustomerRef: refA}
	payments["late-confirmation"] = app.VerifiedPayment{Merchant: "merchant", TransactionID: "bought-before-catalog-change", SKU: "crystals.30", CustomerRef: refA}
	const endpoint = "/api/payments/confirm"
	const paid = `{"provider":"merchant","proof":"settled"}`
	expectDistributionStatus(t, distributionCall(handler, "POST", endpoint, paid, b.cookie), 403)
	expectDistributionStatus(t, distributionCall(handler, "POST", endpoint, paid, guest.cookie), 403)
	expectDistributionError(t, distributionCall(handler, "POST", endpoint, paid, nil), http.StatusUnauthorized, "session_missing")
	expectDistributionError(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"merchant","proof":"unknown-sku"}`, a.cookie), http.StatusUnprocessableEntity, "provider_proof_rejected")
	expectDistributionError(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"merchant","proof":"wrong-merchant"}`, a.cookie), http.StatusUnprocessableEntity, "provider_proof_rejected")
	expectDistributionStatus(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"merchant","proof":"settled","crystals":999}`, a.cookie), 400)

	const confirmations = 6
	responses := make(chan *httptest.ResponseRecorder, confirmations)
	for range confirmations {
		go func() { responses <- distributionCall(handler, "POST", endpoint, paid, a.cookie) }()
	}
	for range confirmations {
		response := <-responses
		expectDistributionStatus(t, response, 200)
		var current distributedPlayer
		if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil || current.ProfileID != a.ProfileID || current.Crystals != a.Crystals+30 {
			t.Fatalf("confirmation returned the wrong wallet: %v %+v", err, current)
		}
	}
	if !lostResponse.Load() {
		t.Fatal("post-COMMIT fault was not exercised")
	}
	expectDistributionStatus(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"merchant","proof":"conflicting"}`, b.cookie), 409)
	credited := a.Crystals + 30
	assertDistributionJournal(t, ctx, db, a.ProfileID, 1, credited)

	original.Close()
	restarted, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	tokenHash := sha256.Sum256([]byte("legacy-insert-fixture"))
	_, err = db.conn.Exec(ctx, `INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at)
		VALUES ($1,$2,$3,$4,now())`, uuid.NewString(), a.ProfileID, tokenHash[:], restarted.owner.Snapshot().Generation)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.ConstraintName != "sessions_profile_login_kind_fk" {
		t.Fatalf("old binary session shape could reach an external profile: %v", err)
	}
	merchant.Offers = []app.PaymentOffer{{SKU: "crystals.10.v2", Label: "10 crystals"}}
	merchant.RetiredSKUs = []string{"crystals.30"}
	providers := map[string]app.PaymentProvider{"renamed-store": merchant, "second-merchant": secondMerchant}
	handler = distributionHandler(t, restarted, restarted.ops, providers)
	expectDistributionStatus(t, distributionCall(handler, "POST", "/api/login", fmt.Sprintf(`{"nickname":%q}`, a.Nickname), nil), 403)
	resumed := distributionLogin(t, handler, "/api/login/provider", loginProof("authority-a"), a.cookie)
	legacy := distributionLogin(t, handler, "/api/login", `{"nickname":"Legacy Nickname"}`, guest.cookie)
	if resumed.ProfileID != a.ProfileID || legacy.ProfileID != guest.ProfileID || resumed.Crystals != credited ||
		resumed.Nickname != a.Nickname || resumed.cookie.Value == a.cookie.Value {
		t.Fatal("provider or legacy persistence was lost after a new server generation")
	}
	if ref := paymentOfferReference(t, handler, resumed, "renamed-store", "crystals.10.v2"); ref != refA {
		t.Fatal("changing the storefront route changed the merchant's customer reference")
	}
	const replayProof = `{"provider":"renamed-store","proof":"settled"}`
	const lateProof = `{"provider":"renamed-store","proof":"late-confirmation"}`
	assertDistributionBalance(t, distributionCall(handler, "POST", endpoint, replayProof, resumed.cookie), a.ProfileID, credited)
	binding, err := restarted.sessions.BindActor(resumed.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	expiryWallet := operation.NewForIntegrationTests(restarted.pool, operation.IntegrationFaults{
		AfterCommit: func(context.Context, int) error {
			// Claim just this session's deadline before Confirm builds its response.
			deadline, active := binding.Deadline.ActiveDeadline()
			if !active {
				return errors.New("purchase session expired before the commit hook")
			}
			if _, claimed := binding.Deadline.ClaimExpired(deadline.Add(time.Nanosecond)); !claimed {
				return errors.New("could not expire the purchase session after commit")
			}
			return nil
		},
	})
	expiryHandler := distributionHandler(t, restarted, expiryWallet, providers)
	expectDistributionError(t, distributionCall(expiryHandler, "POST", endpoint, lateProof, resumed.cookie),
		http.StatusUnauthorized, "session_expired")
	assertDistributionJournal(t, ctx, db, a.ProfileID, 2, credited+30)

	if _, err := restarted.sessions.ExpireForLobby(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.expireRoomMember(session.Expiration{SessionID: binding.SessionID, ProfileID: binding.ProfileID})
	other := distributionLogin(t, handler, "/api/login/provider", loginProof("authority-b"), b.cookie)
	expectDistributionError(t, distributionCall(handler, "POST", endpoint, lateProof, other.cookie),
		http.StatusForbidden, "provider_account_mismatch")
	other = distributionLogin(t, handler, "/api/login/provider", loginProof("authority-b"), other.cookie)
	if other.ProfileID != b.ProfileID || other.Crystals != b.Crystals {
		t.Fatal("foreign receipt changed the other profile's balance")
	}
	expectDistributionError(t, distributionCall(handler, "POST", endpoint, lateProof, resumed.cookie),
		http.StatusUnauthorized, "session_expired")
	renewed := distributionLogin(t, handler, "/api/login/provider", loginProof("authority-a"), resumed.cookie)
	newBinding, err := restarted.sessions.BindActor(renewed.ProfileID)
	if err != nil || newBinding.SessionID == binding.SessionID || renewed.cookie.Value == resumed.cookie.Value ||
		renewed.ProfileID != a.ProfileID || renewed.Crystals != credited+30 {
		t.Fatalf("provider login did not restore the credited profile in a new session: %v", err)
	}
	resumed = renewed
	assertDistributionBalance(t, distributionCall(handler, "POST", endpoint, lateProof, resumed.cookie), a.ProfileID, credited+30)
	assertDistributionJournal(t, ctx, db, a.ProfileID, 2, credited+30)
	expectDistributionError(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"renamed-store","proof":"changed-sku"}`, resumed.cookie), http.StatusConflict, "payment_conflict")

	merchant.Offers, merchant.RetiredSKUs = nil, nil
	handler = distributionHandler(t, restarted, restarted.ops, map[string]app.PaymentProvider{
		"renamed-store": merchant, "second-merchant": secondMerchant,
	})
	if ref := paymentOfferReference(t, handler, resumed, "renamed-store", ""); ref != refA {
		t.Fatal("recovery without active products lost the customer reference")
	}
	assertDistributionBalance(t, distributionCall(handler, "POST", endpoint, lateProof, resumed.cookie), a.ProfileID, credited+30)
	assertDistributionBalance(t, distributionCall(handler, "POST", endpoint, replayProof, resumed.cookie), a.ProfileID, credited+30)
	expectDistributionError(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"renamed-store","proof":"changed-sku"}`, resumed.cookie), http.StatusConflict, "payment_conflict")
	expectDistributionError(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"renamed-store","proof":"wrong-merchant"}`, resumed.cookie), http.StatusUnprocessableEntity, "provider_proof_rejected")
	expectDistributionError(t, distributionCall(handler, "POST", endpoint, replayProof, legacy.cookie), http.StatusForbidden, "provider_account_mismatch")
	expectDistributionError(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"renamed-store","proof":"unknown-sku"}`, resumed.cookie), http.StatusUnprocessableEntity, "provider_proof_rejected")
	assertDistributionJournal(t, ctx, db, a.ProfileID, 2, credited+30)
	secondRef := paymentOfferReference(t, handler, resumed, "second-merchant", "crystals.10")
	if secondRef == refA {
		t.Fatal("two merchants shared a customer reference")
	}
	secondPayments["settled"] = app.VerifiedPayment{Merchant: "second-merchant", TransactionID: "merchant-transaction", SKU: "crystals.10", CustomerRef: secondRef}
	assertDistributionBalance(t, distributionCall(handler, "POST", endpoint,
		`{"provider":"second-merchant","proof":"settled"}`, resumed.cookie), a.ProfileID, credited+40)
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join(gearServerRoot(t), "db", "migrations"), "postgres", "down")
	command.Env = append(os.Environ(), "GOOSE_DBSTRING="+db.url)
	if output, err := command.CombinedOutput(); err == nil || !strings.Contains(string(output), "refusing to make externally authenticated profiles accessible by nickname") {
		t.Fatal("schema downgrade did not fail closed for externally authenticated profiles")
	}
}

func checkExternalLoginLostResponse(t *testing.T, ctx context.Context, runtime *runtimeFixture) {
	t.Helper()
	var lostResponse atomic.Bool
	operations := operation.NewForIntegrationTests(runtime.pool, operation.IntegrationFaults{
		AfterCommit: func(context.Context, int) error {
			if lostResponse.CompareAndSwap(false, true) {
				return operation.ErrCommitResponseLost
			}
			return nil
		},
	})
	manager, err := session.New(session.Config{
		Durable: sessionstore.New(operations, runtime.profiles), ProfileReader: profilestore.NewReader(runtime.pool, runtime.profiles),
		Ownership: runtime.owner, AdmissionReady: true, Clock: appClock{}, IDs: appIDs{}, Tokens: rand.Reader, Starter: runtime.release.Manifest().Starter,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Close(ctx) }()
	account := identity.External{Provider: "authority-a", Subject: "lost-login-response"}
	result, err := manager.LoginExternal(ctx, account, "Lost Reply", nil)
	if err != nil || !lostResponse.Load() {
		t.Fatalf("external login did not resolve the lost COMMIT response: %v", err)
	}
	renewed, err := manager.LoginExternal(ctx, account, "Lost Reply", result.Token)
	if err != nil || renewed.SessionID != result.SessionID || renewed.Profile.ID != result.Profile.ID {
		t.Fatalf("could not recover the same verified session and wallet: %v", err)
	}
}

func paymentOfferReference(t *testing.T, handler http.Handler, player distributedPlayer, provider, sku string) string {
	t.Helper()
	offers := distributionCall(handler, "GET", "/api/payments/offers?provider="+provider, "", player.cookie)
	expectDistributionStatus(t, offers, 200)
	var catalogue struct {
		Reference string              `json:"customer_ref"`
		Offers    []map[string]string `json:"offers"`
	}
	if err := json.Unmarshal(offers.Body.Bytes(), &catalogue); err != nil || len(catalogue.Reference) != 43 ||
		(sku == "" && len(catalogue.Offers) != 0) ||
		(sku != "" && (len(catalogue.Offers) != 1 || len(catalogue.Offers[0]) != 2 || catalogue.Offers[0]["sku"] != sku)) {
		t.Fatalf("invalid public offer metadata: %v %+v", err, catalogue)
	}
	return catalogue.Reference
}
