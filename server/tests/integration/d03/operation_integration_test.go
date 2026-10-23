//go:build integration

package d03_test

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
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	databaseURLEnv = "TEST_DATABASE_URL"
)

type fixture struct {
	RequestHashBytes     int             `json:"request_hash_bytes"`
	RetryAttemptsTotal   int             `json:"retry_attempts_total"`
	TemporaryDatabasePre string          `json:"temporary_database_prefix"`
	Timeout              string          `json:"timeout"`
	BeginObservation     string          `json:"begin_observation_timeout"`
	FenceObservation     string          `json:"fence_observation_timeout"`
	CleanupTimeout       string          `json:"cleanup_timeout"`
	AcquireTimeout       string          `json:"acquire_timeout"`
	SQLTimeout           string          `json:"sql_timeout"`
	MaxConnIdleTime      string          `json:"max_conn_idle_time"`
	MaxConnLifetime      string          `json:"max_conn_lifetime"`
	MaxConnJitter        string          `json:"max_conn_lifetime_jitter"`
	OperationKind        string          `json:"operation_kind"`
	Currency             string          `json:"currency"`
	Delta                int64           `json:"delta"`
	Reason               string          `json:"reason"`
	OutboxType           string          `json:"outbox_type"`
	Outcome              json.RawMessage `json:"outcome"`
	OutboxPayload        json.RawMessage `json:"outbox_payload"`
}

func TestIntegrationD03K01ConcurrentSameKeyReplay(t *testing.T) {
	f, ctx, db, seed := setup(t)
	request := requestFor(f, seed, "k01:concurrent")
	store := operation.New(openPool(t, ctx, db.url, f, 4))
	type reply struct {
		r   operation.Result
		err error
	}
	start, replies := make(chan struct{}), make(chan reply, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for range 2 {
		go func() { ready.Done(); <-start; r, err := store.Execute(ctx, request); replies <- reply{r, err} }()
	}
	ready.Wait()
	close(start)
	first, second := <-replies, <-replies
	if first.err != nil || second.err != nil {
		t.Fatalf("concurrent Execute errors=(%v,%v), want original and replay", first.err, second.err)
	}
	if first.r.Replay == second.r.Replay {
		t.Fatalf("replay flags=(%t,%t), want exactly one replay", first.r.Replay, second.r.Replay)
	}
	assertSameReceipt(t, first.r, second.r)
	assertExact(t, ctx, db.conn, seed, f, request)
	assertResult(t, ctx, db.conn, request.OperationKey, first.r)
}

func TestIntegrationD03K01ChangedHashConflicts(t *testing.T) {
	f, ctx, db, seed := setup(t)
	request := requestFor(f, seed, "k01:conflict")
	store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), stagedHooks(t, db.conn, seed, f, request))
	first, err := store.Execute(ctx, request)
	if err != nil {
		t.Fatalf("first Execute: %v", err)
	}
	changed := request
	changed.RequestHash = append([]byte(nil), request.RequestHash...)
	changed.RequestHash[0] ^= 0xff
	if _, err := store.Execute(ctx, changed); !errors.Is(err, operation.ErrConflict) {
		t.Fatalf("changed request error=%v, want ErrConflict", err)
	}
	assertExact(t, ctx, db.conn, seed, f, request)
	assertResult(t, ctx, db.conn, request.OperationKey, first)
}

func TestIntegrationD03K02RetriesWholeTransactionThenSucceeds(t *testing.T) {
	for _, code := range []string{"40001", "40P01"} {
		t.Run(code, func(t *testing.T) {
			f, ctx, db, seed := setup(t)
			request := requestFor(f, seed, "k02:success:"+code)
			attempts := 0
			faults := stagedHooks(t, db.conn, seed, f, request)
			prior := faults.BeforeCommit
			faults.BeforeCommit = func(ctx context.Context, tx pgx.Tx, attempt int) error {
				if err := prior(ctx, tx, attempt); err != nil {
					return err
				}
				attempts++
				if attempts < f.RetryAttemptsTotal {
					return &pgconn.PgError{Code: code, Message: "controlled retryable fault"}
				}
				return nil
			}
			store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults)
			r, err := store.Execute(ctx, request)
			if err != nil || r.Replay || attempts != f.RetryAttemptsTotal {
				t.Fatalf("success retry=(%+v,%v), attempts=%d; want non-replay/none/%d", r, err, attempts, f.RetryAttemptsTotal)
			}
			assertExact(t, ctx, db.conn, seed, f, request)
			assertResult(t, ctx, db.conn, request.OperationKey, r)
		})
	}
}

func TestIntegrationD03K02RetryCeilingRollsBackThirdAttempt(t *testing.T) {
	for _, code := range []string{"40001", "40P01"} {
		t.Run(code, func(t *testing.T) {
			f, ctx, db, seed := setup(t)
			request := requestFor(f, seed, "k02:ceiling:"+code)
			attempts := 0
			faults := stagedHooks(t, db.conn, seed, f, request)
			prior := faults.BeforeCommit
			faults.BeforeCommit = func(ctx context.Context, tx pgx.Tx, attempt int) error {
				if err := prior(ctx, tx, attempt); err != nil {
					return err
				}
				attempts++
				return &pgconn.PgError{Code: code, Message: "persistent retryable fault"}
			}
			_, err := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults).Execute(ctx, request)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != code || attempts != f.RetryAttemptsTotal {
				t.Fatalf("ceiling error=%v attempts=%d, want final %s after %d", err, attempts, code, f.RetryAttemptsTotal)
			}
			assertNoEffect(t, ctx, db.conn, seed)
		})
	}
}

func TestIntegrationD03K02OrdinaryRefusalDoesNotRetry(t *testing.T) {
	f, ctx, db, seed := setup(t)
	request := requestFor(f, seed, "k02:ordinary")
	ordinary, attempts := errors.New("ordinary refusal"), 0
	faults := stagedHooks(t, db.conn, seed, f, request)
	prior := faults.BeforeCommit
	faults.BeforeCommit = func(ctx context.Context, tx pgx.Tx, attempt int) error {
		if err := prior(ctx, tx, attempt); err != nil {
			return err
		}
		attempts++
		return ordinary
	}
	_, err := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults).Execute(ctx, request)
	if !errors.Is(err, ordinary) || attempts != 1 {
		t.Fatalf("ordinary error=%v attempts=%d, want original/1", err, attempts)
	}
	assertNoEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03K03LostCommitResponseHasRealTransactionWitnesses(t *testing.T) {
	f, ctx, db, seed := setup(t)
	request := requestFor(f, seed, "k03:lost-response")
	faults := stagedHooks(t, db.conn, seed, f, request)
	afterCommit := 0
	faults.AfterCommit = func(ctx context.Context, attempt int) error {
		afterCommit++
		if attempt != 1 {
			t.Fatalf("AfterCommit attempt=%d, want 1", attempt)
		}
		assertExact(t, ctx, db.conn, seed, f, request)
		return operation.ErrCommitResponseLost
	}
	store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults)
	if _, err := store.Execute(ctx, request); !errors.Is(err, operation.ErrOutcomeUnknown) || afterCommit != 1 {
		t.Fatalf("lost response error=%v afterCommit=%d, want unknown/1", err, afterCommit)
	}
	r, err := store.Resolve(ctx, request.OperationKey)
	if err != nil || r.Replay {
		t.Fatalf("Resolve=(%+v,%v), want durable non-replay receipt", r, err)
	}
	assertExact(t, ctx, db.conn, seed, f, request)
	assertResult(t, ctx, db.conn, request.OperationKey, r)
}

func TestIntegrationD03K03CanceledBeginTxCleansUpD02Lease(t *testing.T) {
	f, ctx, db, seed := setup(t)
	p := openPool(t, ctx, db.url, f, 1)
	begun := make(chan struct{})
	store := operation.NewForIntegrationTests(p, operation.IntegrationFaults{AfterBegin: func(ctx context.Context, tx pgx.Tx, attempt int) error {
		assertRealTx(t, ctx, tx, "AfterBegin")
		if attempt != 1 {
			t.Fatalf("AfterBegin attempt=%d, want 1", attempt)
		}
		close(begun)
		<-ctx.Done()
		return ctx.Err()
	}})
	callCtx, cancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() { _, err := store.Execute(callCtx, requestFor(f, seed, "k03:cancel")); result <- err }()
	waitSignal(t, begun, duration(t, f.BeginObservation, "begin_observation_timeout"), "real BeginTx")
	cancel()
	if err := receiveError(t, result, duration(t, f.BeginObservation, "begin_observation_timeout"), "canceled Execute"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Execute error=%v, want context.Canceled", err)
	}
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("D02 Acquire after canceled transaction: %v", err)
	}
	lease.Release()
	assertNoEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03K04GenerationChangeAfterBeginIsFenced(t *testing.T) {
	f, ctx, db, seed := setup(t)
	request := requestFor(f, seed, "k04:changed-before-fence")
	begun, proceed := make(chan struct{}), make(chan struct{})
	store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{AfterBegin: func(ctx context.Context, tx pgx.Tx, _ int) error {
		assertRealTx(t, ctx, tx, "generation begin")
		close(begun)
		<-proceed
		return nil
	}})
	result := make(chan error, 1)
	go func() { _, err := store.Execute(ctx, request); result <- err }()
	waitSignal(t, begun, duration(t, f.BeginObservation, "begin_observation_timeout"), "BeginTx before generation change")
	mustExec(t, ctx, db.conn, "UPDATE runtime_control SET generation=generation+1 WHERE id=1")
	close(proceed)
	if err := receiveError(t, result, duration(t, f.BeginObservation, "begin_observation_timeout"), "stale Execute"); !errors.Is(err, operation.ErrStaleGeneration) {
		t.Fatalf("changed generation error=%v, want ErrStaleGeneration", err)
	}
	assertNoEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03K04RuntimeFenceBlocksTakeoverUntilCommit(t *testing.T) {
	f, ctx, db, seed := setup(t)
	request := requestFor(f, seed, "k04:share-fence")
	fenced, proceed := make(chan struct{}), make(chan struct{})
	store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, generation int64, attempt int) error {
		assertRealTx(t, ctx, tx, "AfterFence")
		if generation != seed.generation || attempt != 1 {
			t.Fatalf("fence generation/attempt=%d/%d, want %d/1", generation, attempt, seed.generation)
		}
		close(fenced)
		<-proceed
		return nil
	}})
	executed := make(chan struct {
		r   operation.Result
		err error
	}, 1)
	go func() {
		r, err := store.Execute(ctx, request)
		executed <- struct {
			r   operation.Result
			err error
		}{r, err}
	}()
	waitSignal(t, fenced, duration(t, f.FenceObservation, "fence_observation_timeout"), "runtime_control FOR SHARE")
	observer := openObserver(t, ctx, db.url)
	takeover := make(chan error, 1)
	go func() {
		_, err := observer.Exec(ctx, "UPDATE runtime_control SET generation=generation+1 WHERE id=1")
		takeover <- err
	}()
	requireBlocked(t, takeover, duration(t, f.FenceObservation, "fence_observation_timeout"), "generation takeover")
	close(proceed)
	got := receiveResponse(t, executed, duration(t, f.BeginObservation, "begin_observation_timeout"), "fenced Execute")
	if got.err != nil {
		t.Fatalf("fenced Execute: %v", got.err)
	}
	if err := receiveError(t, takeover, duration(t, f.BeginObservation, "begin_observation_timeout"), "takeover after commit"); err != nil {
		t.Fatalf("takeover after commit: %v", err)
	}
	assertExact(t, ctx, db.conn, seed, f, request)
	assertResult(t, ctx, db.conn, request.OperationKey, got.r)
}

func stagedHooks(t *testing.T, observer *pgx.Conn, seed seedData, f fixture, request operation.Request) operation.IntegrationFaults {
	t.Helper()
	return operation.IntegrationFaults{BeforeCommit: func(ctx context.Context, tx pgx.Tx, attempt int) error {
		if attempt < 1 {
			t.Fatalf("BeforeCommit attempt=%d", attempt)
		}
		assertRealTx(t, ctx, tx, "BeforeCommit")
		var operationCount, journalCount, outboxCount int
		mustScanTx(t, ctx, tx, "SELECT count(*) FROM operations WHERE operation_key=$1", &operationCount, request.OperationKey)
		mustScanTx(t, ctx, tx, "SELECT count(*) FROM wallet_entries WHERE operation_id=(SELECT id FROM operations WHERE operation_key=$1)", &journalCount, request.OperationKey)
		mustScanTx(t, ctx, tx, "SELECT count(*) FROM outbox_events WHERE operation_id=(SELECT id FROM operations WHERE operation_key=$1)", &outboxCount, request.OperationKey)
		if operationCount != 1 || journalCount != 1 || outboxCount != 1 {
			t.Fatalf("staged operation/journal/outbox=%d/%d/%d, want 1/1/1", operationCount, journalCount, outboxCount)
		}
		var stagedBalance, stagedVersion int
		mustScanTx(t, ctx, tx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", &stagedBalance, seed.profileID, f.Currency)
		mustScanTx(t, ctx, tx, "SELECT version FROM profiles WHERE id=$1", &stagedVersion, seed.profileID)
		if stagedBalance != 100+int(f.Delta) || stagedVersion != 2 {
			t.Fatalf("staged wallet/version=%d/%d, want %d/2", stagedBalance, stagedVersion, 100+int(f.Delta))
		}
		assertVisible(t, ctx, observer, request.OperationKey, 0)
		var baselineBalance, baselineVersion int
		mustScan(t, ctx, observer, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", &baselineBalance, seed.profileID, f.Currency)
		mustScan(t, ctx, observer, "SELECT version FROM profiles WHERE id=$1", &baselineVersion, seed.profileID)
		if baselineBalance != 100 || baselineVersion != 1 {
			t.Fatalf("external baseline wallet/version=%d/%d, want 100/1", baselineBalance, baselineVersion)
		}
		return nil
	}}
}

func assertRealTx(t *testing.T, ctx context.Context, tx pgx.Tx, name string) {
	t.Helper()
	var id int64
	mustScanTx(t, ctx, tx, "SELECT txid_current()", &id)
	if id == 0 {
		t.Fatalf("%s did not receive real transaction", name)
	}
}

func setup(t *testing.T) (fixture, context.Context, *temporaryDatabase, seedData) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), duration(t, f.Timeout, "timeout"))
	t.Cleanup(cancel)
	db := migratedDB(t, ctx, f)
	return f, ctx, db, seed(t, ctx, db.conn, 2)
}

type temporaryDatabase struct {
	admin, conn *pgx.Conn
	name, url   string
}

func migratedDB(t *testing.T, ctx context.Context, f fixture) *temporaryDatabase {
	t.Helper()
	base := os.Getenv(databaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", databaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	name := f.TemporaryDatabasePre + randomSuffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create db: %v", err)
	}
	dsn := dbURL(t, base, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(ctx)
		t.Fatalf("connect private db: %v", err)
	}
	db := &temporaryDatabase{admin, conn, name, dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), duration(t, f.CleanupTimeout, "cleanup_timeout"))
		defer cancel()
		if err := db.conn.Close(cleanup); err != nil {
			t.Errorf("close db: %v", err)
		}
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop db: %v", err)
		}
		if err := db.admin.Close(cleanup); err != nil {
			t.Errorf("close admin: %v", err)
		}
	})
	root := serverRoot(t)
	gooseBinary := os.Getenv("GOOSE_BIN")
	if gooseBinary == "" {
		gooseBinary = "goose"
	}
	cmd := exec.CommandContext(ctx, gooseBinary, "-dir", filepath.Join(root, "db/migrations"), "postgres", "up")
	cmd.Dir, cmd.Env = root, gooseEnv(dsn)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("apply D01 migrations: %v\n%s", err, redact(string(output), dsn))
	}
	return db
}

func openPool(t *testing.T, ctx context.Context, dsn string, f fixture, max int32) *storagepool.Pool {
	t.Helper()
	p, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: max, MaxConnIdleTime: duration(t, f.MaxConnIdleTime, "max_conn_idle_time"), MaxConnLifetime: duration(t, f.MaxConnLifetime, "max_conn_lifetime"), MaxConnLifetimeJitter: duration(t, f.MaxConnJitter, "max_conn_lifetime_jitter"), AcquireTimeout: duration(t, f.AcquireTimeout, "acquire_timeout"), SQLTimeout: duration(t, f.SQLTimeout, "sql_timeout")})
	if err != nil {
		t.Fatalf("open accepted D02 pool: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

func openObserver(t *testing.T, ctx context.Context, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("open observer: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

type seedData struct {
	profileID  string
	generation int64
}

func seed(t *testing.T, ctx context.Context, conn *pgx.Conn, generation int64) seedData {
	t.Helper()
	profile, operationID, instance := uuid(1), uuid(2), uuid(3)
	now := time.Now().UTC()
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'seed:operation','seed',$2,'{}'::jsonb,$3)", operationID, hash(32, 1), now)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,'D03 Test','d03-test','joe',0,1,1,$2,$2)", profile, now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profile, operationID, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mustExec(t, ctx, conn, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,'gold',100)", profile)
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", generation, instance, now)
	return seedData{profile, generation}
}
func requestFor(f fixture, s seedData, key string) operation.Request {
	return operation.Request{OperationKey: key, RequestHash: hash(f.RequestHashBytes, 0x5a), Kind: f.OperationKind, ProfileID: s.profileID, ExpectedGeneration: s.generation, Currency: f.Currency, Delta: f.Delta, Reason: f.Reason, Outcome: append(json.RawMessage(nil), f.Outcome...), OutboxType: f.OutboxType, OutboxPayload: append(json.RawMessage(nil), f.OutboxPayload...)}
}

func assertExact(t *testing.T, ctx context.Context, conn *pgx.Conn, s seedData, f fixture, r operation.Request) {
	t.Helper()
	var id, kind, profile, jop, jprofile, jcurrency, jreason, oop, oprofile, otype string
	var h []byte
	var outcome, payload json.RawMessage
	var balance, version, delta, after, oversion, attempts int
	var delivered *time.Time
	mustScan(t, ctx, conn, "SELECT id,kind,request_profile_id,request_hash,result FROM operations WHERE operation_key=$1", []any{&id, &kind, &profile, &h, &outcome}, r.OperationKey)
	mustScan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", &balance, s.profileID, f.Currency)
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &version, s.profileID)
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,currency,delta,balance_after,reason FROM wallet_entries WHERE operation_id=$1", []any{&jop, &jprofile, &jcurrency, &delta, &after, &jreason}, id)
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,profile_version,type,payload,delivered_at,attempts FROM outbox_events WHERE operation_id=$1", []any{&oop, &oprofile, &oversion, &otype, &payload, &delivered, &attempts}, id)
	if kind != r.Kind || profile != s.profileID || !bytes.Equal(h, r.RequestHash) || balance != 100+int(f.Delta) || version != 2 || jop != id || jprofile != s.profileID || jcurrency != f.Currency || delta != int(f.Delta) || after != balance || jreason != f.Reason || oop != id || oprofile != s.profileID || oversion != version || otype != f.OutboxType || delivered != nil || attempts != 0 {
		t.Fatalf("persisted rows differ from exact contract")
	}
	assertJSON(t, outcome, f.Outcome)
	assertJSON(t, payload, f.OutboxPayload)
}
func assertResult(t *testing.T, ctx context.Context, conn *pgx.Conn, key string, r operation.Result) {
	t.Helper()
	var id string
	var outcome json.RawMessage
	var version int64
	mustScan(t, ctx, conn, "SELECT o.id,o.result,e.profile_version FROM operations o JOIN outbox_events e ON e.operation_id=o.id WHERE o.operation_key=$1", []any{&id, &outcome, &version}, key)
	if r.OperationID != id || r.ProfileVersion != version {
		t.Fatalf("receipt differs from durable row")
	}
	assertJSON(t, r.Outcome, outcome)
}
func assertNoEffect(t *testing.T, ctx context.Context, conn *pgx.Conn, s seedData) {
	t.Helper()
	var b, v, o, j, e int
	mustScan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", &b, s.profileID)
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &v, s.profileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key <> 'seed:operation'", &o)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallet_entries", &j)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events", &e)
	if b != 100 || v != 1 || o != 0 || j != 0 || e != 0 {
		t.Fatalf("unexpected effect %d/%d/%d/%d/%d", b, v, o, j, e)
	}
}
func assertVisible(t *testing.T, ctx context.Context, conn *pgx.Conn, key string, want int) {
	t.Helper()
	var got int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &got, key)
	if got != want {
		t.Fatalf("external visibility=%d want %d", got, want)
	}
}
func assertSameReceipt(t *testing.T, a, b operation.Result) {
	t.Helper()
	if a.OperationID != b.OperationID || a.ProfileVersion != b.ProfileVersion {
		t.Fatal("replay receipt differs")
	}
	assertJSON(t, a.Outcome, b.Outcome)
}
func assertJSON(t *testing.T, a, b json.RawMessage) {
	t.Helper()
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		t.Fatal(err)
	}
	ab, _ := json.Marshal(av)
	bb, _ := json.Marshal(bv)
	if string(ab) != string(bb) {
		t.Fatalf("JSON differs %s %s", ab, bb)
	}
}
func mustExec(t *testing.T, ctx context.Context, c *pgx.Conn, q string, args ...any) {
	t.Helper()
	if _, err := c.Exec(ctx, q, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}
func mustScan(t *testing.T, ctx context.Context, c *pgx.Conn, q string, dst any, args ...any) {
	t.Helper()
	if values, ok := dst.([]any); ok {
		if err := c.QueryRow(ctx, q, args...).Scan(values...); err != nil {
			t.Fatalf("scan: %v", err)
		}
		return
	}
	if err := c.QueryRow(ctx, q, args...).Scan(dst); err != nil {
		t.Fatalf("scan: %v", err)
	}
}
func mustScanTx(t *testing.T, ctx context.Context, tx pgx.Tx, q string, dst any, args ...any) {
	t.Helper()
	if err := tx.QueryRow(ctx, q, args...).Scan(dst); err != nil {
		t.Fatalf("tx scan: %v", err)
	}
}
func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, src, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(src), "../../../../tests/fixtures/D03/operation-contract.json")))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.RequestHashBytes != 32 || f.RetryAttemptsTotal != 3 || f.TemporaryDatabasePre != "bombers_d03_" {
		t.Fatal("bad fixture")
	}
	for _, v := range []string{f.Timeout, f.BeginObservation, f.FenceObservation, f.CleanupTimeout, f.AcquireTimeout, f.SQLTimeout, f.MaxConnIdleTime, f.MaxConnLifetime, f.MaxConnJitter} {
		if _, err := time.ParseDuration(v); err != nil {
			t.Fatal(err)
		}
	}
	return f
}
func duration(t *testing.T, v, n string) time.Duration {
	t.Helper()
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		t.Fatalf("duration %s: %v", n, err)
	}
	return d
}
func serverRoot(t *testing.T) string {
	t.Helper()
	_, src, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(src), "../../.."))
}
func gooseEnv(dsn string) []string {
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GOOSE_DBSTRING=") {
			env = append(env, v)
		}
	}
	return append(env, "GOOSE_DBSTRING="+dsn)
}
func randomSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
func dbURL(t *testing.T, base, name string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	u.Path = "/" + name
	u.RawPath = ""
	return u.String()
}
func redact(v, dsn string) string { return strings.ReplaceAll(v, dsn, "[TEST_DATABASE_URL]") }
func hash(n int, v byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = v
	}
	return b
}
func uuid(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", n) }
func waitSignal(t *testing.T, ch <-chan struct{}, d time.Duration, n string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(d):
		t.Fatalf("%s timeout", n)
	}
}
func receiveError(t *testing.T, ch <-chan error, d time.Duration, n string) error {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(d):
		t.Fatalf("%s timeout", n)
		return nil
	}
}
func receiveResponse(t *testing.T, ch <-chan struct {
	r   operation.Result
	err error
}, d time.Duration, n string) struct {
	r   operation.Result
	err error
} {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(d):
		t.Fatalf("%s timeout", n)
		return struct {
			r   operation.Result
			err error
		}{}
	}
}
func requireBlocked(t *testing.T, ch <-chan error, d time.Duration, n string) {
	t.Helper()
	select {
	case e := <-ch:
		t.Fatalf("%s returned: %v", n, e)
	case <-time.After(d):
	}
}
