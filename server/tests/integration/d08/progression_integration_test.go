//go:build integration

package d08_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/progression"
	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	storageprogression "github.com/Stasyamba/BombersOpensource/server/internal/storage/progression"
	"github.com/jackc/pgx/v5"
)

const d08DatabaseURLEnv = "TEST_DATABASE_URL"

var errAfterCommit = errors.New("d08 test after-commit response loss")

func TestD08ReceiptSemanticEqualityPreservesMetadataAndIntegerPrecision(t *testing.T) {
	const beyondFloatExact = "9007199254740993"
	want := operation.EffectReceipt{
		Format: "operation-effect-v1", OperationID: "operation-1",
		Outcome: json.RawMessage(`{"calculation":{"experience":9007199254740993,"awards":[{"level":2,"gold":25}]},"profile_id":"p1"}`),
		Profiles: []operation.ProfileReceipt{
			{ProfileID: "p1", Version: 2, Outboxes: []operation.OutboxReceipt{
				{ID: "outbox-a", Type: "progression.applied", Payload: json.RawMessage(`{"calculation":{"experience":9007199254740993,"awards":[{"gold":25,"level":2}]},"profile_id":"p1"}`)},
				{ID: "outbox-b", Type: "progression.notice", Payload: json.RawMessage(`{"n":9007199254740993,"nested":{"a":1,"b":2}}`)},
			}},
			{ProfileID: "p2", Version: 4, Outboxes: []operation.OutboxReceipt{{ID: "outbox-c", Type: "progression.applied", Payload: json.RawMessage(`{"n":2}`)}}},
		},
	}
	got := want
	got.Outcome = json.RawMessage(`{"profile_id":"p1","calculation":{"awards":[{"gold":25,"level":2}],"experience":9007199254740993}}`)
	got.Profiles = append([]operation.ProfileReceipt(nil), want.Profiles...)
	got.Profiles[0].Outboxes = append([]operation.OutboxReceipt(nil), want.Profiles[0].Outboxes...)
	got.Profiles[0].Outboxes[0].Payload = json.RawMessage(`{"profile_id":"p1","calculation":{"experience":9007199254740993,"awards":[{"level":2,"gold":25}]}}`)
	got.Profiles[0].Outboxes[1].Payload = json.RawMessage(`{"nested":{"b":2,"a":1},"n":9007199254740993}`)
	if !effectReceiptsSemanticallyEqual(got, want) {
		t.Fatalf("semantically reordered JSONB receipt rejected; integer=%s", beyondFloatExact)
	}

	changedPayload := got
	changedPayload.Profiles = append([]operation.ProfileReceipt(nil), got.Profiles...)
	changedPayload.Profiles[0].Outboxes = append([]operation.OutboxReceipt(nil), got.Profiles[0].Outboxes...)
	changedPayload.Profiles[0].Outboxes[1].Payload = json.RawMessage(`{"nested":{"b":2,"a":1},"n":9007199254740994}`)
	if effectReceiptsSemanticallyEqual(changedPayload, want) {
		t.Fatal("changed nested 2^53+1 payload accepted")
	}

	changedID := got
	changedID.Profiles = append([]operation.ProfileReceipt(nil), got.Profiles...)
	changedID.Profiles[0].Outboxes = append([]operation.OutboxReceipt(nil), got.Profiles[0].Outboxes...)
	changedID.Profiles[0].Outboxes[0].ID = "other"
	if effectReceiptsSemanticallyEqual(changedID, want) {
		t.Fatal("changed outbox ID accepted")
	}
	changedVersion := got
	changedVersion.Profiles = append([]operation.ProfileReceipt(nil), got.Profiles...)
	changedVersion.Profiles[0].Version = 3
	if effectReceiptsSemanticallyEqual(changedVersion, want) {
		t.Fatal("changed profile version accepted")
	}
	changedOrder := got
	changedOrder.Profiles = []operation.ProfileReceipt{got.Profiles[1], got.Profiles[0]}
	if effectReceiptsSemanticallyEqual(changedOrder, want) {
		t.Fatal("changed profile order accepted")
	}
}

func TestIntegrationD08K01ActualStoreMultiAwardReplayAndLaterState(t *testing.T) {
	ctx, db, seed := d08Setup(t)
	mustD08Exec(t, ctx, db.conn, "UPDATE profile_energy SET units=55,reserved_units=3,regen_anchor_at=NULL WHERE profile_id=$1", seed.profileID)
	pool := d08Pool(t, ctx, db.url)
	calculation := d08Calculation(40, 1, 1260, 1300, 7, 2, 3, 4, 5, 6, 7)
	input := d08Input(seed, "d08:actual:multi")
	first, err := operation.New(pool).ExecuteEffect(ctx, input, d08Effect{profileID: seed.profileID, store: storageprogression.New(storageenergy.New(operation.New(pool))), calculation: calculation})
	requireD08Store(t, err)
	assertD08Durable(t, ctx, db.conn, seed, first, calculation, false, 55, 3, calculation.Experience)
	mustD08Exec(t, ctx, db.conn, "UPDATE profiles SET experience=1333 WHERE id=$1", seed.profileID)
	replayed, err := operation.New(pool).ExecuteEffect(ctx, input, d08Effect{profileID: seed.profileID, store: storageprogression.New(storageenergy.New(operation.New(pool))), calculation: calculation})
	if err != nil {
		t.Fatal(err)
	}
	if replayed.OperationID != first.OperationID {
		t.Fatalf("replay operation=%s, want %s", replayed.OperationID, first.OperationID)
	}
	assertD08Durable(t, ctx, db.conn, seed, replayed, calculation, true, 55, 3, 1333)
	var laterXP int64
	mustD08Scan(t, ctx, db.conn, "SELECT experience FROM profiles WHERE id=$1", &laterXP, seed.profileID)
	if laterXP != 1333 {
		t.Fatalf("replay overwrote later XP=%d", laterXP)
	}
}

func TestIntegrationD08K01DistinctAndConcurrentAwardAttemptsHaveOneCommit(t *testing.T) {
	ctx, db, seed := d08Setup(t)
	mustD08Exec(t, ctx, db.conn, "UPDATE profiles SET experience=45 WHERE id=$1", seed.profileID)
	mustD08Exec(t, ctx, db.conn, "UPDATE profile_energy SET units=55,reserved_units=3,regen_anchor_at=NULL WHERE profile_id=$1", seed.profileID)
	pool := d08Pool(t, ctx, db.url)
	calculation := d08Calculation(45, 1, 5, 50, 2, 2)
	first, err := operation.New(pool).ExecuteEffect(ctx, d08Input(seed, "d08:actual:distinct:first"), d08Effect{seed.profileID, storageprogression.New(storageenergy.New(operation.New(pool))), calculation})
	requireD08Store(t, err)
	assertD08Durable(t, ctx, db.conn, seed, first, calculation, false, 55, 3, calculation.Experience)
	secondInput := d08InputVersion(seed, "d08:actual:distinct:second", 2)
	_, err = operation.New(pool).ExecuteEffect(ctx, secondInput, d08Effect{seed.profileID, storageprogression.New(storageenergy.New(operation.New(pool))), calculation})
	if err == nil {
		t.Fatal("distinct key repeated level award succeeded")
	}
	assertNoD08Operation(t, ctx, db.conn, secondInput.OperationKey, seed.profileID, 2)
	assertD08Durable(t, ctx, db.conn, seed, first, calculation, false, 55, 3, calculation.Experience)

	ctx, db, seed = d08Setup(t)
	mustD08Exec(t, ctx, db.conn, "UPDATE profiles SET experience=45 WHERE id=$1", seed.profileID)
	mustD08Exec(t, ctx, db.conn, "UPDATE profile_energy SET units=55,reserved_units=3,regen_anchor_at=NULL WHERE profile_id=$1", seed.profileID)
	pool = d08Pool(t, ctx, db.url)
	type reply struct {
		key     string
		receipt operation.EffectReceipt
		err     error
	}
	start, replies := make(chan struct{}), make(chan reply, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for _, key := range []string{"d08:actual:race:a", "d08:actual:race:b"} {
		go func(key string) {
			ready.Done()
			<-start
			in := d08InputVersion(seed, key, 0)
			r, err := operation.New(pool).ExecuteEffect(ctx, in, d08Effect{seed.profileID, storageprogression.New(storageenergy.New(operation.New(pool))), calculation})
			replies <- reply{key, r, err}
		}(key)
	}
	ready.Wait()
	close(start)
	a, b := <-replies, <-replies
	var committed reply
	errorsSeen := 0
	for _, got := range []reply{a, b} {
		if got.err == nil {
			if committed.err == nil && committed.key != "" {
				t.Fatal("two concurrent commits")
			}
			committed = got
		} else {
			errorsSeen++
		}
	}
	if committed.key == "" || errorsSeen != 1 {
		t.Fatalf("concurrent replies=%+v/%+v", a, b)
	}
	loser := a
	if loser.key == committed.key {
		loser = b
	}
	assertNoD08Operation(t, ctx, db.conn, loser.key, seed.profileID, 2)
	assertD08Durable(t, ctx, db.conn, seed, committed.receipt, calculation, false, 55, 3, calculation.Experience)
}

func TestIntegrationD08K02ActualStoreLevelTenAndZeroXPAreAwardless(t *testing.T) {
	for _, tc := range []struct {
		name            string
		awarded, wantXP int64
	}{
		{"3000 plus 20", 20, 3020},
		{"technical zero XP", 0, 3000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db, seed := d08Setup(t)
			mustD08Exec(t, ctx, db.conn, "UPDATE profiles SET experience=3000,level=10 WHERE id=$1", seed.profileID)
			mustD08Exec(t, ctx, db.conn, "UPDATE profile_energy SET units=55,reserved_units=3,regen_anchor_at=NULL WHERE profile_id=$1", seed.profileID)
			pool := d08Pool(t, ctx, db.url)
			calculation := d08Calculation(3000, 10, tc.awarded, tc.wantXP, 10)
			receipt, err := operation.New(pool).ExecuteEffect(ctx, d08Input(seed, "d08:actual:level-ten:"+tc.name), d08Effect{seed.profileID, storageprogression.New(storageenergy.New(operation.New(pool))), calculation})
			requireD08Store(t, err)
			assertD08AwardlessDurable(t, ctx, db.conn, seed, receipt, calculation, 55, 3)
		})
	}
}

func TestIntegrationD08K01PostStagingRollbackAndAfterCommitResolution(t *testing.T) {
	ctx, db, seed := d08Setup(t)
	mustD08Exec(t, ctx, db.conn, "UPDATE profiles SET experience=45 WHERE id=$1", seed.profileID)
	mustD08Exec(t, ctx, db.conn, "UPDATE profile_energy SET units=55,reserved_units=3,regen_anchor_at=NULL WHERE profile_id=$1", seed.profileID)
	pool := d08Pool(t, ctx, db.url)
	calculation := d08Calculation(45, 1, 5, 50, 2, 2)
	input := d08Input(seed, "d08:actual:rollback")
	staged := false
	rollback := operation.NewForIntegrationTests(pool, operation.IntegrationFaults{BeforeCommit: func(ctx context.Context, tx pgx.Tx, _ int) error {
		staged = true
		assertD08Staged(t, ctx, tx, seed, calculation)
		return errors.New("d08 rollback")
	}})
	_, err := rollback.ExecuteEffect(ctx, input, d08Effect{seed.profileID, storageprogression.New(storageenergy.New(operation.New(pool))), calculation})
	if err == nil || !staged {
		t.Fatalf("rollback err=%v staged=%t", err, staged)
	}
	assertD08Baseline(t, ctx, db.conn, seed, 45, 1)

	unknown := operation.NewForIntegrationTests(pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error { return errAfterCommit }})
	input = d08Input(seed, "d08:actual:unknown")
	_, err = unknown.ExecuteEffect(ctx, input, d08Effect{seed.profileID, storageprogression.New(storageenergy.New(operation.New(pool))), calculation})
	if !errors.Is(err, operation.ErrOutcomeUnknown) {
		t.Fatalf("unknown err=%v", err)
	}
	resolved, err := operation.New(pool).ResolveEffect(ctx, input.OperationKey)
	if err != nil {
		t.Fatal(err)
	}
	assertD08Durable(t, ctx, db.conn, seed, resolved, calculation, false, 55, 3, calculation.Experience)
}

// This green control calibrates only the D03/D06 test harness. The D08 tests
// above call storage/progression.Store directly and remain the implementation
// oracle; this control cannot satisfy any D08 criterion by itself.
func TestIntegrationD08HarnessD03D06Control(t *testing.T) {
	ctx, db, seed := d08Setup(t)
	pool := d08Pool(t, ctx, db.url)
	receipt, err := operation.New(pool).ExecuteEffect(ctx, d08Input(seed, "d08:harness:d06"), d08HarnessControlEffect{profileID: seed.profileID, energy: storageenergy.New(operation.New(pool))})
	if err != nil {
		t.Fatal(err)
	}
	var units int64
	var version int64
	var entries int
	mustD08Scan(t, ctx, db.conn, "SELECT units FROM profile_energy WHERE profile_id=$1", &units, seed.profileID)
	mustD08Scan(t, ctx, db.conn, "SELECT version FROM profiles WHERE id=$1", &version, seed.profileID)
	mustD08Scan(t, ctx, db.conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1", &entries, receipt.OperationID)
	if receipt.Format != operation.EffectReceiptFormat || len(receipt.Profiles) != 1 || units != 40 || version != 2 || entries != 1 {
		t.Fatalf("control receipt=%+v units/version/entries=%d/%d/%d", receipt, units, version, entries)
	}
}

type d08Effect struct {
	profileID   string
	store       *storageprogression.Store
	calculation domain.Calculation
}

type d08HarnessControlEffect struct {
	profileID string
	energy    *storageenergy.Store
}

func (e d08HarnessControlEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if _, err := e.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: storageenergy.LevelMinimumAction, ProfileID: e.profileID, At: effect.Now}); err != nil {
		return operation.EffectResult{}, err
	}
	payload := json.RawMessage(`{"control":"d06"}`)
	return operation.EffectResult{Outcome: payload, VersionWrites: []operation.VersionWrite{{ProfileID: e.profileID, ExpectedVersion: 1, Version: 2}}, Outbox: []operation.OutboxDescriptor{{ProfileID: e.profileID, ProfileVersion: 2, Type: "progression.harness", Payload: payload}}}, nil
}

func (e d08Effect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	var version int64
	if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", e.profileID).Scan(&version); err != nil {
		return operation.EffectResult{}, err
	}
	applied, err := e.store.Apply(ctx, tx, effect, e.profileID, e.calculation)
	if err != nil {
		return operation.EffectResult{}, err
	}
	if !reflect.DeepEqual(applied.Calculation, e.calculation) {
		return operation.EffectResult{}, operation.ErrInvalidEffect
	}
	payload, err := json.Marshal(struct {
		ProfileID   string             `json:"profile_id"`
		Calculation domain.Calculation `json:"calculation"`
	}{e.profileID, applied.Calculation})
	if err != nil {
		return operation.EffectResult{}, err
	}
	return operation.EffectResult{Outcome: payload, VersionWrites: []operation.VersionWrite{{ProfileID: e.profileID, ExpectedVersion: version, Version: version + 1}}, Outbox: []operation.OutboxDescriptor{{ProfileID: e.profileID, ProfileVersion: version + 1, Type: "progression.applied", Payload: payload}}}, nil
}

type d08Seed struct{ profileID string }
type d08DB struct {
	admin, conn *pgx.Conn
	name, url   string
}

func d08Setup(t *testing.T) (context.Context, *d08DB, d08Seed) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(cancel)
	base := os.Getenv(d08DatabaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", d08DatabaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	name := "bombers_d08_" + d08Suffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated database: %v", err)
	}
	dsn := d08URL(t, base, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := &d08DB{admin: admin, conn: conn, name: name, url: dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = db.conn.Close(cleanup)
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop isolated database: %v", err)
		}
		_ = db.admin.Close(cleanup)
	})
	root := d08ServerRoot(t)
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	cmd := exec.CommandContext(ctx, goose, "-dir", filepath.Join(root, "db/migrations"), "postgres", "up")
	cmd.Dir = root
	cmd.Env = d08GooseEnv(dsn)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("apply D01 migrations: %v: %s", err, strings.ReplaceAll(string(output), dsn, "[TEST_DATABASE_URL]"))
	}
	now := time.Now().UTC().Add(-time.Minute)
	p, op := d08UUID(801), d08UUID(802)
	mustD08Exec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustD08Exec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'seed:d08','seed',$2,'{}'::jsonb,$3)", op, d08Bytes(1), now)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,'D08 Test','d08-test','joe',40,1,1,$2,$2)", p, now); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", p, op, now); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mustD08Exec(t, ctx, conn, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,'gold',0),($1,'crystal',0),($1,'premium',100)", p)
	mustD08Exec(t, ctx, conn, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,25,0,$2)", p, now)
	mustD08Exec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,2,$1,$2,'serving')", d08UUID(803), now)
	return ctx, db, d08Seed{profileID: p}
}

func d08Input(seed d08Seed, key string) operation.EffectInput {
	p := seed.profileID
	return operation.EffectInput{OperationKey: key, RequestHash: d08Bytes(9), Kind: "d08.progression", ExpectedGeneration: 2, RequestProfileID: &p, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: p, ExpectedVersion: 1}}}
}
func d08Pool(t *testing.T, ctx context.Context, dsn string) *storagepool.Pool {
	t.Helper()
	p, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 4, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Minute, MaxConnLifetimeJitter: time.Second, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}
func assertD08Baseline(t *testing.T, ctx context.Context, conn *pgx.Conn, seed d08Seed, wantXP int64, wantLevel int) {
	t.Helper()
	var xp int64
	var level int
	var version int64
	var operations, awards, walletEntries, energyEntries, outboxes int
	mustD08Scan(t, ctx, conn, "SELECT experience,level,version FROM profiles WHERE id=$1", []any{&xp, &level, &version}, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key LIKE 'd08:%'", &operations)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM level_awards WHERE profile_id=$1", &awards, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", &walletEntries, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &energyEntries, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE profile_id=$1", &outboxes, seed.profileID)
	if xp != wantXP || level != wantLevel || version != 1 || operations != 0 || awards != 0 || walletEntries != 0 || energyEntries != 0 || outboxes != 0 {
		t.Fatalf("rollback baseline profile=%d/%d/%d rows=%d/%d/%d/%d/%d", xp, level, version, operations, awards, walletEntries, energyEntries, outboxes)
	}
}
func assertD08Durable(t *testing.T, ctx context.Context, conn *pgx.Conn, seed d08Seed, receipt operation.EffectReceipt, calculation domain.Calculation, replay bool, units int64, reserved int, currentXP int64) {
	t.Helper()
	var xp int64
	var level int
	var version int64
	var gold int64
	var energy int64
	var awards, walletEntries, energyEntries, outboxes int
	mustD08Scan(t, ctx, conn, "SELECT experience,level,version FROM profiles WHERE id=$1", []any{&xp, &level, &version}, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", &gold, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT units FROM profile_energy WHERE profile_id=$1", &energy, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM level_awards WHERE profile_id=$1", &awards, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM wallet_entries WHERE operation_id=$1 AND profile_id=$2 AND currency='gold'", &walletEntries, receipt.OperationID, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", &energyEntries, receipt.OperationID, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, receipt.OperationID)
	payload, err := json.Marshal(struct {
		ProfileID   string             `json:"profile_id"`
		Calculation domain.Calculation `json:"calculation"`
	}{seed.profileID, calculation})
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	var outboxPayload []byte
	mustD08Scan(t, ctx, conn, "SELECT result FROM operations WHERE id=$1", &stored, receipt.OperationID)
	mustD08Scan(t, ctx, conn, "SELECT payload FROM outbox_events WHERE id=$1", &outboxPayload, receipt.Profiles[0].Outboxes[0].ID)
	wantGold := int64(0)
	for _, award := range calculation.Awards {
		wantGold += award.Gold
	}
	if receipt.Format != operation.EffectReceiptFormat || receipt.Replay != replay || len(receipt.Profiles) != 1 || receipt.Profiles[0].ProfileID != seed.profileID || receipt.Profiles[0].Version != 2 || len(receipt.Profiles[0].Outboxes) != 1 || !jsonEqualD08(receipt.Outcome, payload) || !jsonEqualD08(outboxPayload, payload) || xp != currentXP || level != calculation.Level || version != 2 || gold != wantGold || energy != units || awards != len(calculation.Awards) || walletEntries != 1 || energyEntries != 1 || outboxes != 1 {
		t.Fatalf("D08 durable receipt=%+v profile=%d/%d/%d gold/energy=%d/%d rows=%d/%d/%d/%d", receipt, xp, level, version, gold, energy, awards, walletEntries, energyEntries, outboxes)
	}
	var envelope operation.EffectReceipt
	if err := json.Unmarshal(stored, &envelope); err != nil || !effectReceiptsSemanticallyEqual(envelope, receipt) {
		t.Fatalf("stored envelope=%s err=%v", stored, err)
	}
	var journalDelta, journalAfter int64
	mustD08Scan(t, ctx, conn, "SELECT delta,balance_after FROM wallet_entries WHERE operation_id=$1 AND profile_id=$2 AND currency='gold'", []any{&journalDelta, &journalAfter}, receipt.OperationID, seed.profileID)
	if journalDelta != wantGold || journalAfter != wantGold {
		t.Fatalf("aggregate journal=%d/%d want %d", journalDelta, journalAfter, wantGold)
	}
	for _, award := range calculation.Awards {
		var operationID string
		mustD08Scan(t, ctx, conn, "SELECT operation_id FROM level_awards WHERE profile_id=$1 AND level=$2", &operationID, seed.profileID, award.Level)
		if operationID != receipt.OperationID {
			t.Fatalf("level %d operation=%s want %s", award.Level, operationID, receipt.OperationID)
		}
	}
	var energyAfter int64
	var reservedAfter int
	var energyReason string
	mustD08Scan(t, ctx, conn, "SELECT units_after,reserved_after,reason FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", []any{&energyAfter, &reservedAfter, &energyReason}, receipt.OperationID, seed.profileID)
	if energyAfter != units || reservedAfter != reserved || energyReason != "energy.level_minimum" {
		t.Fatalf("D06 entry=%d/%d/%s", energyAfter, reservedAfter, energyReason)
	}
	var gotReserved int
	mustD08Scan(t, ctx, conn, "SELECT reserved_units FROM profile_energy WHERE profile_id=$1", &gotReserved, seed.profileID)
	if gotReserved != reserved {
		t.Fatalf("reserved=%d want %d", gotReserved, reserved)
	}
}

func assertD08AwardlessDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, seed d08Seed, receipt operation.EffectReceipt, calculation domain.Calculation, units int64, reserved int) {
	t.Helper()
	var xp int64
	var level int
	var version int64
	var gold, gotUnits int64
	var gotReserved int
	var awards, wallets, energyEntries, outboxes int
	mustD08Scan(t, ctx, conn, "SELECT experience,level,version FROM profiles WHERE id=$1", []any{&xp, &level, &version}, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", &gold, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&gotUnits, &gotReserved}, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM level_awards WHERE profile_id=$1", &awards, seed.profileID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM wallet_entries WHERE operation_id=$1", &wallets, receipt.OperationID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1", &energyEntries, receipt.OperationID)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, receipt.OperationID)
	payload, err := json.Marshal(struct {
		ProfileID   string             `json:"profile_id"`
		Calculation domain.Calculation `json:"calculation"`
	}{seed.profileID, calculation})
	if err != nil {
		t.Fatal(err)
	}
	var stored, outboxPayload []byte
	mustD08Scan(t, ctx, conn, "SELECT result FROM operations WHERE id=$1", &stored, receipt.OperationID)
	mustD08Scan(t, ctx, conn, "SELECT payload FROM outbox_events WHERE id=$1", &outboxPayload, receipt.Profiles[0].Outboxes[0].ID)
	if len(calculation.Awards) != 0 || receipt.Format != operation.EffectReceiptFormat || len(receipt.Profiles) != 1 || receipt.Profiles[0].Version != 2 || xp != calculation.Experience || level != 10 || version != 2 || gold != 0 || gotUnits != units || gotReserved != reserved || awards != 0 || wallets != 0 || energyEntries != 0 || outboxes != 1 || !jsonEqualD08(receipt.Outcome, payload) || !jsonEqualD08(outboxPayload, payload) {
		t.Fatalf("awardless durable receipt=%+v profile=%d/%d/%d gold/energy=%d/%d/%d rows=%d/%d/%d/%d", receipt, xp, level, version, gold, gotUnits, gotReserved, awards, wallets, energyEntries, outboxes)
	}
	var envelope operation.EffectReceipt
	if err := json.Unmarshal(stored, &envelope); err != nil || !effectReceiptsSemanticallyEqual(envelope, receipt) {
		t.Fatalf("awardless stored=%s err=%v", stored, err)
	}
}

func assertNoD08Operation(t *testing.T, ctx context.Context, conn *pgx.Conn, key, profileID string, wantVersion int64) {
	t.Helper()
	var operations, wallets, energy, outboxes int
	var version int64
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &operations, key)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM wallet_entries WHERE operation_id IN (SELECT id FROM operations WHERE operation_key=$1)", &wallets, key)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id IN (SELECT id FROM operations WHERE operation_key=$1)", &energy, key)
	mustD08Scan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id IN (SELECT id FROM operations WHERE operation_key=$1)", &outboxes, key)
	mustD08Scan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &version, profileID)
	if operations != 0 || wallets != 0 || energy != 0 || outboxes != 0 || version != wantVersion {
		t.Fatalf("loser key=%s rows=%d/%d/%d/%d version=%d want=%d", key, operations, wallets, energy, outboxes, version, wantVersion)
	}
}

func assertD08Staged(t *testing.T, ctx context.Context, tx pgx.Tx, seed d08Seed, calculation domain.Calculation) {
	t.Helper()
	var awards, wallet, energy, outbox int
	mustD08ScanTx(t, ctx, tx, "SELECT count(*) FROM level_awards WHERE profile_id=$1", &awards, seed.profileID)
	mustD08ScanTx(t, ctx, tx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND currency='gold'", &wallet, seed.profileID)
	mustD08ScanTx(t, ctx, tx, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &energy, seed.profileID)
	mustD08ScanTx(t, ctx, tx, "SELECT count(*) FROM outbox_events WHERE profile_id=$1", &outbox, seed.profileID)
	if awards != len(calculation.Awards) || wallet != 1 || energy != 1 || outbox != 1 {
		t.Fatalf("staged rows=%d/%d/%d/%d", awards, wallet, energy, outbox)
	}
}

func d08Calculation(beforeXP int64, beforeLevel int, awarded, experience int64, level int, awards ...int) domain.Calculation {
	result := domain.Calculation{AwardedXP: awarded, Experience: experience, Level: level}
	for _, number := range awards {
		result.Awards = append(result.Awards, domain.LevelAward{Level: number, Gold: 25, MinimumEnergy: 40})
	}
	return result
}
func d08InputVersion(seed d08Seed, key string, version int64) operation.EffectInput {
	in := d08Input(seed, key)
	in.ExistingProfiles[0].ExpectedVersion = version
	return in
}
func requireD08Store(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func jsonEqualD08(a, b []byte) bool {
	if !json.Valid(a) || !json.Valid(b) {
		return false
	}
	var av, bv any
	decode := func(data []byte, target *any) error {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		return decoder.Decode(target)
	}
	return decode(a, &av) == nil && decode(b, &bv) == nil && reflect.DeepEqual(av, bv)
}

func effectReceiptsSemanticallyEqual(got, want operation.EffectReceipt) bool {
	if got.Format != want.Format || got.OperationID != want.OperationID || !jsonEqualD08(got.Outcome, want.Outcome) || len(got.Profiles) != len(want.Profiles) {
		return false
	}
	for profileIndex := range want.Profiles {
		gotProfile, wantProfile := got.Profiles[profileIndex], want.Profiles[profileIndex]
		if gotProfile.ProfileID != wantProfile.ProfileID || gotProfile.Version != wantProfile.Version || len(gotProfile.Outboxes) != len(wantProfile.Outboxes) {
			return false
		}
		for outboxIndex := range wantProfile.Outboxes {
			gotOutbox, wantOutbox := gotProfile.Outboxes[outboxIndex], wantProfile.Outboxes[outboxIndex]
			if gotOutbox.ID != wantOutbox.ID || gotOutbox.Type != wantOutbox.Type || !jsonEqualD08(gotOutbox.Payload, wantOutbox.Payload) {
				return false
			}
		}
	}
	return true
}
func mustD08Exec(t *testing.T, ctx context.Context, c *pgx.Conn, q string, args ...any) {
	t.Helper()
	if _, err := c.Exec(ctx, q, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}
func mustD08Scan(t *testing.T, ctx context.Context, c *pgx.Conn, q string, dst any, args ...any) {
	t.Helper()
	if a, ok := dst.([]any); ok {
		if err := c.QueryRow(ctx, q, args...).Scan(a...); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := c.QueryRow(ctx, q, args...).Scan(dst); err != nil {
		t.Fatal(err)
	}
}
func mustD08ScanTx(t *testing.T, ctx context.Context, tx pgx.Tx, q string, dst any, args ...any) {
	t.Helper()
	if err := tx.QueryRow(ctx, q, args...).Scan(dst); err != nil {
		t.Fatal(err)
	}
}
func d08Suffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
func d08URL(t *testing.T, base, name string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	u.Path, u.RawPath = "/"+name, ""
	return u.String()
}
func d08ServerRoot(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate server root")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(source), "../../.."))
}
func d08GooseEnv(dsn string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GOOSE_DBSTRING=") {
			env = append(env, v)
		}
	}
	return append(env, "GOOSE_DBSTRING="+dsn)
}
func d08UUID(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", n) }
func d08Bytes(b byte) []byte {
	return []byte{b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b}
}
