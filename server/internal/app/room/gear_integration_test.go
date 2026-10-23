//go:build integration

package room

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestIntegrationGear_ReadySnapshotDoesNotChangeAfterPurchaseOrSelection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatalf("new accepted app: %v", err)
	}
	t.Cleanup(app.Close)
	handler := app.Handler()
	login := httptest.NewRecorder()
	handler.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Gear Test"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("login=%d: %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	created := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/rooms/create", strings.NewReader(`{"location_code":"fields","capacity":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	handler.ServeHTTP(created, request)
	if created.Code != http.StatusOK {
		t.Fatalf("create room=%d: %s", created.Code, created.Body.String())
	}
	var roomResult struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &roomResult); err != nil || roomResult.Room.ID == "" {
		t.Fatalf("decode room=%s: %v", created.Body.String(), err)
	}
	ready := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/ready", nil)
	request.AddCookie(cookie)
	handler.ServeHTTP(ready, request)
	if ready.Code != http.StatusOK {
		t.Fatalf("ready=%d: %s", ready.Code, ready.Body.String())
	}
	var profileID string
	app.mu.Lock()
	attempt := app.attempts[roomResult.Room.ID]
	for id, captured := range attempt.ready {
		profileID = id
		if captured.profile.SelectedCharacterCode != "joe" || captured.profile.Wallets.Crystal != 0 {
			t.Fatalf("unexpected captured profile: %+v", captured.profile)
		}
	}
	if profileID == "" {
		app.mu.Unlock()
		t.Fatal("ready profile missing")
	}
	app.mu.Unlock()
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=1 WHERE profile_id=$1 AND currency='crystal'", profileID); err != nil {
		t.Fatal(err)
	}
	purchase := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(`{"operation_id":"8e6d8196-7e0e-43f6-8554-4dcae12b73e8","kind":"offer","code":"small-gold","expected_price_crystal":1}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	handler.ServeHTTP(purchase, request)
	if purchase.Code != http.StatusOK {
		t.Fatalf("purchase=%d: %s", purchase.Code, purchase.Body.String())
	}
	selectHero := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/character", strings.NewReader(`{"operation_id":"5ac96fe7-cd59-4b0f-8236-c37476475829","character_code":"r2-d3"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	handler.ServeHTTP(selectHero, request)
	if selectHero.Code != http.StatusOK {
		t.Fatalf("select=%d: %s", selectHero.Code, selectHero.Body.String())
	}
	app.mu.Lock()
	captured := app.attempts[roomResult.Room.ID].ready[profileID].profile
	app.mu.Unlock()
	if captured.SelectedCharacterCode != "joe" || captured.Wallets.Crystal != 0 || captured.Wallets.Gold != 0 {
		t.Fatalf("ready snapshot changed by next-participation mutation: %+v", captured)
	}
	updated, err := app.readProfile(ctx, profileID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.SelectedCharacterCode != "r2-d3" || updated.Wallets.Crystal != 0 || updated.Wallets.Gold != 100 {
		t.Fatalf("durable next profile=%+v", updated)
	}
	// Starting the actual actor after these mutations must use current durable
	// versions for the debit and the earlier ready loadout for combat.
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/c/second/api/login", strings.NewReader(`{"nickname":"Gear Other"}`)))
	if second.Code != http.StatusOK {
		t.Fatal(second.Body.String())
	}
	join := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/c/second/api/rooms/join", strings.NewReader(`{"room_id":"`+roomResult.Room.ID+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(second.Result().Cookies()[0])
	handler.ServeHTTP(join, request)
	if join.Code != http.StatusOK {
		t.Fatal(join.Body.String())
	}
	secondReady := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/c/second/api/ready", nil)
	request.AddCookie(second.Result().Cookies()[0])
	handler.ServeHTTP(secondReady, request)
	if secondReady.Code != http.StatusOK {
		t.Fatal(secondReady.Body.String())
	}
	app.mu.Lock()
	attempt = app.attempts[roomResult.Room.ID]
	gatherRevision := attempt.revision
	app.mu.Unlock()
	app.beginCountdown(roomResult.Room.ID, gatherRevision)
	app.mu.Lock()
	attempt = app.attempts[roomResult.Room.ID]
	countdownRevision := attempt.revision
	worldState, startErr := match.NewWorldOnMap(app.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, sortedReady(attempt.ready))
	profiles := sortedReady(attempt.ready)
	matchID := attempt.matchID
	app.mu.Unlock()
	if startErr != nil {
		t.Fatal(startErr)
	}
	app.commitStart(roomResult.Room.ID, countdownRevision, worldState, profiles)
	app.mu.Lock()
	actor := app.attempts[roomResult.Room.ID].actor
	app.mu.Unlock()
	if actor == nil {
		t.Fatal("start after purchase/selection did not create actor")
	}
	actor.Stop()
	if actor.IntegrationCharacter(profileID) != "joe" {
		t.Fatalf("actor used later character: %s", actor.IntegrationCharacter(profileID))
	}
	var state, mapCode string
	if err = db.conn.QueryRow(ctx, `SELECT state,map_code FROM matches WHERE id=$1`, matchID).Scan(&state, &mapCode); err != nil {
		t.Fatal(err)
	}
	if state != "running" || mapCode != "fields-1" {
		t.Fatalf("durable start=%s/%s", state, mapCode)
	}

}

func TestIntegrationGear_CurrentColorPurchaseIsDurableSilentNoOp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	handler := app.Handler()
	login := httptest.NewRecorder()
	handler.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Color Noop"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("login=%d: %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	var profileID string
	var beforeVersion, afterVersion int64
	if err := db.conn.QueryRow(ctx, "SELECT id,version FROM profiles WHERE nickname_display='Color Noop'").Scan(&profileID, &beforeVersion); err != nil {
		t.Fatal(err)
	}
	const operationID = "b4a8f14b-39a9-4a77-8e4a-6bbdd235b3d7"
	body := `{"operation_id":"` + operationID + `","kind":"color","code":"joe","color_code":"default","expected_price_crystal":1}`
	for attempt := 0; attempt < 2; attempt++ {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(cookie)
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("no-op attempt %d=%d: %s", attempt, response.Code, response.Body.String())
		}
	}
	if err := db.conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID).Scan(&afterVersion); err != nil {
		t.Fatal(err)
	}
	var purchaseEvents, operations int
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE profile_id=$1 AND type='profile.purchase.applied'", profileID).Scan(&purchaseEvents); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM operations WHERE operation_key=$1 AND result->'outcome'->>'noop'='true'", "playable:purchase:"+profileID+":"+operationID).Scan(&operations); err != nil {
		t.Fatal(err)
	}
	if beforeVersion != afterVersion || purchaseEvents != 0 || operations != 1 {
		t.Fatalf("version/events/operations=%d->%d/%d/%d", beforeVersion, afterVersion, purchaseEvents, operations)
	}
	for _, event := range notificationPage(t, app, cookie, 20).Notifications {
		if event.Type == "purchase" {
			t.Fatalf("no-op produced purchase notification=%+v", event)
		}
	}
}

func TestIntegrationEarlyProgressFirstAndLaterQuotesKeepReplayAndCaps(t *testing.T) {
	ctx, db, app := resultsApp(t)
	profile := resultsLogin(t, app, "Intro Quote")
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=3,experience=60,version=version+1 WHERE id=$1", profile.id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=1000000 WHERE profile_id=$1 AND currency='gold'", profile.id); err != nil {
		t.Fatal(err)
	}
	call := func(id, kind, code string, price int64) int {
		t.Helper()
		body := fmt.Sprintf(`{"operation_id":%q,"kind":%q,"code":%q,"expected_price_gold":%d}`, id, kind, code, price)
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(profile.cookie)
		app.Handler().ServeHTTP(response, request)
		return response.Code
	}
	if got := call(uuid.NewString(), "item", "small-medkit", 80); got != http.StatusConflict {
		t.Fatalf("fresh old first quote=%d", got)
	}
	firstID := uuid.NewString()
	if got := call(firstID, "item", "small-medkit", 10); got != http.StatusOK {
		t.Fatalf("intro first quote=%d", got)
	}
	if got := call(firstID, "item", "small-medkit", 10); got != http.StatusOK {
		t.Fatalf("same-key same-intent replay=%d", got)
	}
	if got := call(firstID, "item", "small-medkit", 400); got != http.StatusConflict {
		t.Fatalf("same-key changed quote=%d", got)
	}
	if got := call(uuid.NewString(), "item", "small-medkit", 50); got != http.StatusConflict {
		t.Fatalf("linear or rebased second quote=%d", got)
	}
	for _, price := range []int64{400, 2000, 10000, 50000} {
		if got := call(uuid.NewString(), "item", "small-medkit", price); got != http.StatusOK {
			t.Fatalf("later quote %d status=%d", price, got)
		}
	}
	if got := call(uuid.NewString(), "item", "small-medkit", 250000); got != http.StatusConflict {
		t.Fatalf("above cap=%d", got)
	}
	if got := call(uuid.NewString(), "character", "zombie", 300); got != http.StatusConflict {
		t.Fatalf("stale Zombie quote=%d", got)
	}
	if got := call(uuid.NewString(), "character", "zombie", 120); got != http.StatusOK {
		t.Fatalf("new Zombie quote=%d", got)
	}
	var owned int
	var gold, entries int64
	if err := db.conn.QueryRow(ctx, "SELECT owned_uses FROM profile_items WHERE profile_id=$1 AND item_code='small-medkit'", profile.id).Scan(&owned); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", profile.id).Scan(&gold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND currency='gold'", profile.id).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if owned != 5 || gold != 937470 || entries != 6 {
		t.Fatalf("owned/gold/entries=%d/%d/%d", owned, gold, entries)
	}
}

type gearDatabase struct {
	admin, conn *pgx.Conn
	name, url   string
}

func newGearDatabase(t *testing.T, ctx context.Context) *gearDatabase {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "bombers_gear_" + gearSuffix(t)
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	parsed.RawPath = ""
	dsn := parsed.String()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := &gearDatabase{admin, conn, name, dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = conn.Close(cleanup)
		_, _ = admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(cleanup)
	})
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join(gearServerRoot(t), "db", "migrations"), "postgres", "up")
	command.Env = append(os.Environ(), "GOOSE_DBSTRING="+dsn)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("migrate: %v: %s", err, strings.ReplaceAll(string(output), dsn, "[TEST_DATABASE_URL]"))
	}
	return db
}
func gearSuffix(t *testing.T) string {
	t.Helper()
	value := make([]byte, 6)
	if _, err := rand.Read(value); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(value)
}
func gearServerRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "../../.."))
}
