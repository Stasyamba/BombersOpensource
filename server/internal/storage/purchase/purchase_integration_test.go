//go:build integration

package purchase_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
	"github.com/jackc/pgx/v5"
)

func TestIntegrationPurchase_CatalogPricesLimitsAndReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	seedProfile(t, ctx, db.conn, profileID(1), 3, 200000, 100)
	store := newStore(t, ctx, db.url)
	for index, price := range []int64{100, 500, 2500, 12500, 62500} {
		input := itemInput(profileID(1), fmt.Sprintf("item-%d", index), byte(index+1), price)
		if _, err := store.BuyItem(ctx, input); err != nil {
			t.Fatalf("dynamite %d: %v", index+1, err)
		}
	}
	if got := itemCount(t, ctx, db.conn, profileID(1), "dynamite"); got != 5 {
		t.Fatalf("dynamite uses=%d, want 5", got)
	}
	if got := wallet(t, ctx, db.conn, profileID(1), "gold"); got != 121900 {
		t.Fatalf("gold after escalating prices=%d, want 121900", got)
	}
	if _, err := store.BuyItem(ctx, itemInput(profileID(1), "item-max", 8, 312500)); !errors.Is(err, purchase.ErrLimitReached) {
		t.Fatalf("over max error=%v", err)
	}
	if got := wallet(t, ctx, db.conn, profileID(1), "gold"); got != 121900 {
		t.Fatalf("limit changed gold=%d", got)
	}

	first := itemInput(profileID(1), "item-replay", 9, 80)
	if _, err := store.BuyItem(ctx, first); err != nil {
		t.Fatalf("medkit buy: %v", err)
	}
	before := wallet(t, ctx, db.conn, profileID(1), "gold")
	replay, err := store.BuyItem(ctx, first)
	if err != nil || !replay.Operation.Replay {
		t.Fatalf("same operation=(%+v,%v), want replay", replay, err)
	}
	if got := wallet(t, ctx, db.conn, profileID(1), "gold"); got != before {
		t.Fatalf("replay gold=%d, want %d", got, before)
	}
	changed := first
	changed.ExpectedPriceGold = 120
	changed.Operation.RequestHash = hash(10)
	if _, err := store.BuyItem(ctx, changed); !errors.Is(err, operation.ErrConflict) {
		t.Fatalf("reused id changed request=%v, want conflict", err)
	}

	if _, err := store.BuyOffer(ctx, offerInput(profileID(1), "offer", 11, "gold", 1, 100)); err != nil {
		t.Fatalf("small gold offer: %v", err)
	}
	if got := wallet(t, ctx, db.conn, profileID(1), "crystal"); got != 99 {
		t.Fatalf("crystal=%d, want 99", got)
	}
	if got := wallet(t, ctx, db.conn, profileID(1), "gold"); got != before+100 {
		t.Fatalf("offer gold=%d, want %d", got, before+100)
	}
	if _, err := store.BuyCharacter(ctx, characterInput(profileID(1), "zombie", 12, 300)); err != nil {
		t.Fatalf("zombie: %v", err)
	}
	if _, err := store.BuyCharacter(ctx, characterInput(profileID(1), "zombie-again", 13, 300)); !errors.Is(err, purchase.ErrAlreadyOwned) {
		t.Fatalf("zombie repeat=%v", err)
	}
}

func TestIntegrationPurchase_EnergyOfferMaterializesRecoveryAndReplays(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	id := profileID(6)
	seedProfile(t, ctx, db.conn, id, 1, 0, 1)
	if _, err := db.conn.Exec(ctx, `UPDATE profile_energy
		SET units=37,reserved_units=3,regen_anchor_at=now()-interval '9 minutes 15 seconds'
		WHERE profile_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	store := newStore(t, ctx, db.url)
	input := offerInput(id, "energy-offer", 44, "energy", 1, 10)
	input.Code = "small-energy"
	first, err := store.BuyOffer(ctx, input)
	if err != nil || first.Operation.Replay {
		t.Fatalf("first energy exchange = %+v, %v", first, err)
	}
	replay, err := store.BuyOffer(ctx, input)
	if err != nil || !replay.Operation.Replay || replay.Operation.OperationID != first.Operation.OperationID {
		t.Fatalf("replayed energy exchange = %+v, %v", replay, err)
	}

	var units int64
	var reserved int
	var anchor *time.Time
	if err := db.conn.QueryRow(ctx, `SELECT units,reserved_units,regen_anchor_at
		FROM profile_energy WHERE profile_id=$1`, id).Scan(&units, &reserved, &anchor); err != nil {
		t.Fatal(err)
	}
	if units != 50 || reserved != 3 || anchor != nil {
		t.Fatalf("energy = %d, reserved = %d, anchor = %v; want 50, 3, nil", units, reserved, anchor)
	}
	if crystals := wallet(t, ctx, db.conn, id, "crystal"); crystals != 0 {
		t.Fatalf("crystals = %d, want 0", crystals)
	}
	var entries, delta, reservedDelta, after, reservedAfter int
	if err := db.conn.QueryRow(ctx, `SELECT count(*),sum(units_delta),sum(reserved_delta),
		max(units_after),max(reserved_after)
		FROM energy_entries WHERE profile_id=$1 AND reason='catalog_offer_grant'`, id).
		Scan(&entries, &delta, &reservedDelta, &after, &reservedAfter); err != nil {
		t.Fatal(err)
	}
	if entries != 1 || delta != 13 || reservedDelta != 0 || after != 50 || reservedAfter != 3 {
		t.Fatalf("energy journal count/delta/reserved delta/after/reserved after = %d/%d/%d/%d/%d",
			entries, delta, reservedDelta, after, reservedAfter)
	}
	if err := db.conn.QueryRow(ctx, `SELECT count(*),sum(delta) FROM wallet_entries
		WHERE profile_id=$1 AND reason='catalog_offer_purchase' AND currency='crystal'`, id).
		Scan(&entries, &delta); err != nil {
		t.Fatal(err)
	}
	if entries != 1 || delta != -1 {
		t.Fatalf("crystal journal count/delta = %d/%d", entries, delta)
	}
}

func TestIntegrationPurchase_RefusalsAndSelectionPersistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	seedProfile(t, ctx, db.conn, profileID(2), 1, 0, 1)
	store := newStore(t, ctx, db.url)
	if _, err := store.BuyItem(ctx, itemInput(profileID(2), "poor", 21, 100)); !errors.Is(err, purchase.ErrInsufficientFunds) {
		t.Fatalf("poor item=%v", err)
	}
	if got := itemCount(t, ctx, db.conn, profileID(2), "dynamite"); got != 0 {
		t.Fatalf("failed item uses=%d", got)
	}
	if _, err := store.BuyCharacter(ctx, characterInput(profileID(2), "zombie-level", 22, 300)); !errors.Is(err, purchase.ErrLevelRequired) {
		t.Fatalf("zombie level=%v", err)
	}
	if _, err := store.SelectCharacter(ctx, selectInput(profileID(2), "unowned", 23, "zombie")); !errors.Is(err, purchase.ErrNotOwned) {
		t.Fatalf("unowned selection=%v", err)
	}
	if got := selected(t, ctx, db.conn, profileID(2)); got != "joe" {
		t.Fatalf("failed selection=%q", got)
	}
	selection := selectInput(profileID(2), "select", 24, "r2-d3")
	if _, err := store.SelectCharacter(ctx, selection); err != nil {
		t.Fatalf("select r2-d3: %v", err)
	}
	if got := selected(t, ctx, db.conn, profileID(2)); got != "r2-d3" {
		t.Fatalf("selected=%q", got)
	}
	if replay, err := store.SelectCharacter(ctx, selection); err != nil || !replay.Operation.Replay {
		t.Fatalf("selection replay=(%+v,%v)", replay, err)
	}
}

func TestIntegrationPurchase_ColorReplayAndConcurrentWallet(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	seedProfile(t, ctx, db.conn, profileID(3), 1, 0, 1)
	store := newStore(t, ctx, db.url)
	first := colorInput(profileID(3), "color-first", 31, "joe", "scarlet")
	if _, err := store.BuyColor(ctx, first); err != nil {
		t.Fatal(err)
	}
	if replay, err := store.BuyColor(ctx, first); err != nil || !replay.Operation.Replay {
		t.Fatalf("color replay=%+v/%v", replay, err)
	}
	if got := wallet(t, ctx, db.conn, profileID(3), "crystal"); got != 0 {
		t.Fatalf("crystals after replay=%d", got)
	}
	if _, err := store.BuyColor(ctx, colorInput(profileID(3), "color-poor", 32, "joe", "azure")); !errors.Is(err, purchase.ErrInsufficientFunds) {
		t.Fatalf("insufficient color=%v", err)
	}
	if _, err := store.BuyColor(ctx, colorInput(profileID(3), "color-unowned", 33, "zombie", "azure")); !errors.Is(err, purchase.ErrNotOwned) {
		t.Fatalf("unowned color=%v", err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=1 WHERE profile_id=$1 AND currency='crystal'", profileID(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BuyColor(ctx, colorInput(profileID(3), "color-default", 34, "joe", "default")); err != nil {
		t.Fatal(err)
	}
	if got := wallet(t, ctx, db.conn, profileID(3), "crystal"); got != 0 {
		t.Fatalf("return to default crystals=%d", got)
	}
	var beforeVersion, afterVersion, beforeOutbox, afterOutbox int64
	if err := db.conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID(3)).Scan(&beforeVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE profile_id=$1", profileID(3)).Scan(&beforeOutbox); err != nil {
		t.Fatal(err)
	}
	noOp := colorInput(profileID(3), "color-noop", 35, "joe", "default")
	unchanged, err := store.BuyColor(ctx, noOp)
	if err != nil || !unchanged.NoOp || len(unchanged.Operation.Profiles) != 0 {
		t.Fatalf("unchanged color=%+v/%v", unchanged, err)
	}
	replayUnchanged, err := store.BuyColor(ctx, noOp)
	if err != nil || !replayUnchanged.NoOp || !replayUnchanged.Operation.Replay || replayUnchanged.Operation.OperationID != unchanged.Operation.OperationID {
		t.Fatalf("unchanged replay=%+v/%v", replayUnchanged, err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID(3)).Scan(&afterVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE profile_id=$1", profileID(3)).Scan(&afterOutbox); err != nil {
		t.Fatal(err)
	}
	if beforeVersion != afterVersion || beforeOutbox != afterOutbox {
		t.Fatalf("noop version/outbox=%d/%d -> %d/%d", beforeVersion, beforeOutbox, afterVersion, afterOutbox)
	}
	if got := wallet(t, ctx, db.conn, profileID(3), "crystal"); got != 0 {
		t.Fatalf("same color changed crystals=%d", got)
	}
}

func TestIntegrationPurchase_GeometricQuoteAndConcurrentBuy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	seedProfile(t, ctx, db.conn, profileID(4), 1, 2000, 0)
	store := newStore(t, ctx, db.url)
	first := itemInput(profileID(4), "concurrent-first", 41, 100)
	second := itemInput(profileID(4), "concurrent-second", 42, 100)
	type answer struct{ err error }
	results := make(chan answer, 2)
	go func() { _, err := store.BuyItem(ctx, first); results <- answer{err} }()
	go func() { _, err := store.BuyItem(ctx, second); results <- answer{err} }()
	a, b := <-results, <-results
	if (a.err == nil) == (b.err == nil) {
		t.Fatalf("concurrent buys=%v/%v", a.err, b.err)
	}
	if a.err != nil && !errors.Is(a.err, purchase.ErrPriceChanged) || b.err != nil && !errors.Is(b.err, purchase.ErrPriceChanged) {
		t.Fatalf("concurrent errors=%v/%v", a.err, b.err)
	}
	if got := itemCount(t, ctx, db.conn, profileID(4), "dynamite"); got != 1 {
		t.Fatalf("uses=%d", got)
	}
	if got := wallet(t, ctx, db.conn, profileID(4), "gold"); got != 1900 {
		t.Fatalf("gold=%d", got)
	}
	third := itemInput(profileID(4), "second-quote", 43, 500)
	if _, err := store.BuyItem(ctx, third); err != nil {
		t.Fatal(err)
	}
	if got := wallet(t, ctx, db.conn, profileID(4), "gold"); got != 1400 {
		t.Fatalf("gold after 500 quote=%d", got)
	}
}

func TestIntegrationPurchase_ColorUnknownCommitReplaysOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	seedProfile(t, ctx, db.conn, profileID(5), 1, 0, 1)
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: db.url, MaxConns: 4, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Hour, MaxConnLifetimeJitter: time.Minute, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	first := colorInput(profileID(5), "color-unknown", 51, "joe", "azure")
	lost := purchase.New(operation.NewForIntegrationTests(pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error { return operation.ErrCommitResponseLost }}))
	if _, err := lost.BuyColor(ctx, first); !errors.Is(err, operation.ErrOutcomeUnknown) {
		t.Fatalf("lost response=%v", err)
	}
	replay, err := purchase.New(operation.New(pool)).BuyColor(ctx, first)
	if err != nil || !replay.Operation.Replay {
		t.Fatalf("color replay=%+v/%v", replay, err)
	}
	if got := wallet(t, ctx, db.conn, profileID(5), "crystal"); got != 0 {
		t.Fatalf("crystal after unknown replay=%d", got)
	}
	var entries int64
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='catalog_color_purchase'", profileID(5)).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 1 {
		t.Fatalf("color debit entries=%d", entries)
	}
}

type database struct {
	admin, conn *pgx.Conn
	name, url   string
}

func newDatabase(t *testing.T, ctx context.Context) *database {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	name := "bombers_d07_" + suffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("create isolated database: %v", err)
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
	db := &database{admin: admin, conn: conn, name: name, url: dsn}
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
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join(serverRoot(t), "db", "migrations"), "postgres", "up")
	command.Env = append(os.Environ(), "GOOSE_DBSTRING="+dsn)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("migrate isolated database: %v: %s", err, strings.ReplaceAll(string(output), dsn, "[TEST_DATABASE_URL]"))
	}
	return db
}
func newStore(t *testing.T, ctx context.Context, dsn string) *purchase.Store {
	t.Helper()
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 4, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Hour, MaxConnLifetimeJitter: time.Minute, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return purchase.New(operation.New(pool))
}
func seedProfile(t *testing.T, ctx context.Context, conn *pgx.Conn, id string, level int, gold, crystal int64) {
	t.Helper()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func(rollback func(context.Context) error, ctx context.Context) { _ = rollback(ctx) }(tx.Rollback, ctx)
	for _, row := range [][2]string{{"joe", "character"}, {"r2-d3", "character"}, {"zombie", "character"}, {"dynamite", "item"}, {"small-medkit", "item"}, {"small-gold", "offer"}} {
		mustExec(t, ctx, tx, "INSERT INTO catalog_entities(code,kind) VALUES($1,$2)", row[0], row[1])
	}
	mustExec(t, ctx, tx, "INSERT INTO runtime_control(id,generation,instance_id,started_at,state) VALUES(1,1,$1,now(),'serving')", "00000000-0000-0000-0000-000000000001")
	mustExec(t, ctx, tx, "INSERT INTO profiles(id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES($1,$2,$2,'joe',0,$3,1,now(),now())", id, "profile-"+id[len(id)-4:], level)
	mustExec(t, ctx, tx, "INSERT INTO operations(id,operation_key,kind,request_profile_id,request_hash,result,created_at) VALUES($1,$2,'seed',$3,$4,'{}',now())", "10000000-0000-0000-0000-000000000001", "seed:"+id, id, hash(77))
	for _, character := range []string{"joe", "r2-d3"} {
		mustExec(t, ctx, tx, "INSERT INTO profile_characters(profile_id,character_code,acquired_operation_id,acquired_at) VALUES($1,$2,$3,now())", id, character, "10000000-0000-0000-0000-000000000001")
	}
	for _, entry := range []struct {
		currency string
		balance  int64
	}{{"gold", gold}, {"crystal", crystal}} {
		mustExec(t, ctx, tx, "INSERT INTO wallets(profile_id,currency,balance) VALUES($1,$2,$3)", id, entry.currency, entry.balance)
	}
	mustExec(t, ctx, tx, "INSERT INTO profile_energy(profile_id,units,reserved_units,regen_anchor_at) VALUES($1,40,0,NULL)", id)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}
func itemInput(profile, key string, byteValue byte, price int64) purchase.ItemInput {
	input := effectInput(profile, key, byteValue, "catalog.purchase.item")
	return purchase.ItemInput{Operation: input, ProfileID: profile, Code: map[bool]string{true: "small-medkit", false: "dynamite"}[strings.Contains(key, "replay")], PriceGold: map[bool]int{true: 80, false: 100}[strings.Contains(key, "replay")], PriceMultiplier: 5, MaxUsesPerMatch: 5, RequiredLevel: 1, ExpectedPriceGold: price}
}
func characterInput(profile, key string, byteValue byte, price int64) purchase.CharacterInput {
	return purchase.CharacterInput{Operation: effectInput(profile, key, byteValue, "catalog.purchase.character"), ProfileID: profile, Code: "zombie", PriceGold: 300, RequiredLevel: 3, ExpectedPriceGold: price}
}
func offerInput(profile, key string, byteValue byte, currency string, price, amount int64) purchase.OfferInput {
	return purchase.OfferInput{Operation: effectInput(profile, key, byteValue, "catalog.purchase.offer"), ProfileID: profile, Code: "small-gold", CrystalPrice: int(price), GrantedCurrency: currency, GrantedAmount: int(amount), ExpectedCrystalPrice: price}
}
func colorInput(profile, key string, byteValue byte, character, color string) purchase.ColorInput {
	return purchase.ColorInput{Operation: effectInput(profile, key, byteValue, "catalog.purchase.color"), ProfileID: profile, CharacterCode: character, ColorCode: color, ExpectedPriceCrystal: 1}
}
func selectInput(profile, key string, byteValue byte, code string) purchase.SelectCharacterInput {
	return purchase.SelectCharacterInput{Operation: effectInput(profile, key, byteValue, "profile.character.select"), ProfileID: profile, Code: code}
}
func effectInput(profile, key string, byteValue byte, kind string) operation.EffectInput {
	return operation.EffectInput{OperationKey: "d07:" + profile + ":" + key, RequestHash: hash(byteValue), Kind: kind, ExpectedGeneration: 1, RequestProfileID: &profile, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: profile}}}
}
func wallet(t *testing.T, ctx context.Context, conn *pgx.Conn, profile, currency string) int64 {
	t.Helper()
	var got int64
	if err := conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", profile, currency).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}
func itemCount(t *testing.T, ctx context.Context, conn *pgx.Conn, profile, code string) int64 {
	t.Helper()
	var got int64
	if err := conn.QueryRow(ctx, "SELECT COALESCE((SELECT owned_uses FROM profile_items WHERE profile_id=$1 AND item_code=$2),0)", profile, code).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}
func selected(t *testing.T, ctx context.Context, conn *pgx.Conn, profile string) string {
	t.Helper()
	var got string
	if err := conn.QueryRow(ctx, "SELECT selected_character_code FROM profiles WHERE id=$1", profile).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}
func mustExec(t *testing.T, ctx context.Context, tx pgx.Tx, query string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}
func profileID(number int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", 700+number) }
func hash(value byte) []byte      { return bytes.Repeat([]byte{value}, 32) }
func suffix(t *testing.T) string {
	t.Helper()
	value := make([]byte, 6)
	if _, err := rand.Read(value); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(value)
}
func serverRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "../../.."))
}
