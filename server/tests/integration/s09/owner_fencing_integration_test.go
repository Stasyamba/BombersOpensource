//go:build integration

package s09_test

import (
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
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storageowner "github.com/Stasyamba/BombersOpensource/server/internal/storage/ownership"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

const databaseURLEnv = "TEST_DATABASE_URL"

func TestIntegrationS09K01SecondDedicatedConnectionCannotOwn(t *testing.T) {
	f, ctx, db := setup(t)
	pf := loadPoolFixture(t)
	p := openPool(t, ctx, db.url, f, pf.SmallPoolMaxConns)
	firstOrdinary := acquireOrdinary(t, p, ctx)
	secondOrdinary := acquireOrdinary(t, p, ctx)
	t.Cleanup(func() {
		if firstOrdinary != nil {
			firstOrdinary.Release()
		}
		if secondOrdinary != nil {
			secondOrdinary.Release()
		}
	})
	ordinaryPIDs := []int32{ordinaryBackendPID(t, firstOrdinary), ordinaryBackendPID(t, secondOrdinary)}
	beforeOwnership := p.Stats()
	if beforeOwnership.AcquiredConns != pf.SmallPoolMaxConns {
		t.Fatalf("ordinary pool acquired=%d, want all %d slots exhausted", beforeOwnership.AcquiredConns, pf.SmallPoolMaxConns)
	}

	opened, locked := make(chan int32, 1), make(chan int32, 1)
	first := newIntegrationManager(t, p, identity(1), ownership.IntegrationHooks{
		AfterOwnerConnectionOpen: func(_ context.Context, pid int32) error { opened <- pid; return nil },
		AfterAdvisoryLock:        func(_ context.Context, pid int32) error { locked <- pid; return nil },
	})
	t.Cleanup(func() { stop(t, first) })

	owned := acquire(t, first, ctx)
	ownerPID := waitPID(t, opened, f.harnessTimeout(t), "dedicated owner connection")
	if lockPID := waitPID(t, locked, f.harnessTimeout(t), "dedicated advisory lock"); lockPID != ownerPID {
		t.Fatalf("advisory lock pid=%d, want dedicated owner pid=%d", lockPID, ownerPID)
	}
	if containsPID(ordinaryPIDs, ownerPID) {
		t.Fatalf("owner backend pid=%d is an ordinary exhausted-pool connection %v", ownerPID, ordinaryPIDs)
	}
	if after := p.Stats(); after != beforeOwnership {
		t.Fatalf("ownership changed ordinary D02 pool stats: before=%+v after=%+v", beforeOwnership, after)
	}
	if owned.Generation != f.FirstGeneration || owned.InstanceID != identity(1) || !owned.Ready || owned.Lost {
		t.Fatalf("first empty-runtime ownership=%+v, want ready generation %d identity %s", owned, f.FirstGeneration, identity(1))
	}
	assertRuntime(t, ctx, db.conn, f.FirstGeneration, identity(1), f.InitialRuntimeState)

	firstOrdinary.Release()
	secondOrdinary.Release()
	firstOrdinary, secondOrdinary = nil, nil
	turnover := acquireOrdinary(t, p, ctx)
	turnoverPID := ordinaryBackendPID(t, turnover)
	turnover.Release()
	if containsPID([]int32{ownerPID}, turnoverPID) {
		t.Fatalf("ordinary pool turnover reused dedicated owner pid=%d", ownerPID)
	}
	assertAdvisoryHeld(t, ctx, db.conn)

	secondOpened := make(chan int32, 1)
	second := newIntegrationManager(t, p, identity(2), ownership.IntegrationHooks{AfterOwnerConnectionOpen: func(_ context.Context, pid int32) error { secondOpened <- pid; return nil }})
	t.Cleanup(func() { stop(t, second) })
	if _, err := second.Acquire(ctx); !errors.Is(err, ownership.ErrNotOwner) {
		t.Fatalf("second dedicated owner connection Acquire error=%v, want ErrNotOwner", err)
	}
	if secondPID := waitPID(t, secondOpened, f.harnessTimeout(t), "second dedicated owner connection"); secondPID == ownerPID || containsPID(ordinaryPIDs, secondPID) {
		t.Fatalf("second owner connection pid=%d is not independent from owner=%d ordinary=%v", secondPID, ownerPID, ordinaryPIDs)
	}
	assertAdvisoryHeld(t, ctx, db.conn)
	assertRuntime(t, ctx, db.conn, f.FirstGeneration, identity(1), f.InitialRuntimeState)
}

func TestIntegrationS09K02TakeoverWaitsForD03FenceThenRejectsDelayedOldGenerationWrite(t *testing.T) {
	f, ctx, db := setup(t)
	seedRuntime(t, ctx, db.conn, f.ExistingGeneration, identity(90), "serving")
	seed := seedProfile(t, ctx, db.conn)
	p := openPool(t, ctx, db.url, f, 4)
	old := newManager(t, p, identity(1))
	oldState := acquire(t, old, ctx)
	t.Cleanup(func() { stop(t, old) })
	if oldState.Generation != f.ExistingGeneration+1 {
		t.Fatalf("old owner generation=%d, want %d", oldState.Generation, f.ExistingGeneration+1)
	}

	fenced, allowCommit := make(chan struct{}), make(chan struct{})
	store := operation.NewForIntegrationTests(p, operation.IntegrationFaults{AfterFence: func(_ context.Context, _ pgx.Tx, generation int64, attempt int) error {
		if generation != oldState.Generation || attempt != 1 {
			t.Fatalf("D03 fence generation/attempt=%d/%d, want %d/1", generation, attempt, oldState.Generation)
		}
		close(fenced)
		<-allowCommit
		return nil
	}})
	firstInput := effectInput(seed, oldState.Generation, "s09:before-takeover")
	firstResult := make(chan error, 1)
	go func() {
		_, err := store.ExecuteEffect(ctx, firstInput, incrementProfileEffect(seed))
		firstResult <- err
	}()
	waitSignal(t, fenced, f.harnessTimeout(t), "real D03 runtime_control FOR SHARE fence")

	if err := old.Stop(ctx); err != nil {
		t.Fatalf("release old dedicated owner connection: %v", err)
	}
	advanced, permitAdvance := make(chan int32, 1), make(chan struct{})
	newer, err := ownership.NewForIntegrationTests(p, ownership.Config{InstanceID: identity(2)}, ownership.IntegrationHooks{BeforeGenerationAdvance: func(_ context.Context, pid int32) error {
		advanced <- pid
		<-permitAdvance
		return nil
	}})
	if err != nil {
		t.Fatalf("construct replacement owner: %v", err)
	}
	t.Cleanup(func() { stop(t, newer) })
	takeover := make(chan ownerResponse, 1)
	go func() { state, err := newer.Acquire(ctx); takeover <- ownerResponse{state: state, err: err} }()
	pid := waitPID(t, advanced, f.harnessTimeout(t), "replacement owner advisory lock")
	close(permitAdvance)
	waitForPostgresBlock(t, ctx, db.conn, pid, f.harnessTimeout(t))

	close(allowCommit)
	if err := receiveError(t, firstResult, f.harnessTimeout(t), "pre-takeover D03 write"); err != nil {
		t.Fatalf("D03 write already inside FOR SHARE fence: %v", err)
	}
	replaced := receiveOwner(t, takeover, f.harnessTimeout(t), "replacement generation advance")
	if replaced.err != nil {
		t.Fatalf("replacement owner acquire: %v", replaced.err)
	}
	if replaced.state.Generation != oldState.Generation+1 || replaced.state.InstanceID != identity(2) || !replaced.state.Ready || replaced.state.Lost {
		t.Fatalf("replacement state=%+v, want new ready generation/identity", replaced.state)
	}
	assertRuntime(t, ctx, db.conn, oldState.Generation+1, identity(2), f.InitialRuntimeState)
	assertProfileVersion(t, ctx, db.conn, seed.profileID, 2)

	late := effectInput(seed, oldState.Generation, "s09:late-old-generation")
	if _, err := store.ExecuteEffect(ctx, late, incrementProfileEffect(seed)); !errors.Is(err, operation.ErrStaleGeneration) {
		t.Fatalf("delayed old-generation D03 write error=%v, want ErrStaleGeneration", err)
	}
	assertProfileVersion(t, ctx, db.conn, seed.profileID, 2)
	assertOperationKeys(t, ctx, db.conn, "s09:before-takeover", "s09:seed")
}

func TestIntegrationS09K03ReleaseAllowsStrictlyNewGenerationAndIdentity(t *testing.T) {
	f, ctx, db := setup(t)
	p := openPool(t, ctx, db.url, f, 4)
	first := newManager(t, p, identity(1))
	firstState := acquire(t, first, ctx)
	if err := first.Stop(ctx); err != nil {
		t.Fatalf("release first owner: %v", err)
	}

	second := newManager(t, p, identity(2))
	t.Cleanup(func() { stop(t, second) })
	secondState := acquire(t, second, ctx)
	if secondState.Generation <= firstState.Generation || secondState.InstanceID == firstState.InstanceID || secondState.InstanceID != identity(2) {
		t.Fatalf("release did not produce strictly newer independent identity: first=%+v second=%+v", firstState, secondState)
	}
	assertRuntime(t, ctx, db.conn, secondState.Generation, identity(2), f.InitialRuntimeState)
}

func TestIntegrationS09K03HealthyStopRetiresGenerationAndRejectsManagerReuse(t *testing.T) {
	f, ctx, db := setup(t)
	p := openPool(t, ctx, db.url, f, 4)
	old := newManager(t, p, identity(1))
	oldStopped := false
	t.Cleanup(func() {
		if !oldStopped {
			stop(t, old)
		}
	})
	first := acquire(t, old, ctx)
	if err := old.Stop(ctx); err != nil && !errors.Is(err, ownership.ErrLost) {
		t.Fatalf("healthy Stop=%v", err)
	}
	oldStopped = true
	freshAt := first.LastProof.Add(time.Microsecond)
	if stopped := old.Snapshot(); stopped.Ready || stopped.ValidAt(freshAt) {
		t.Errorf("healthy Stop left released generation valid: first=%+v stopped=%+v", first, stopped)
	}

	_ = old.Stop(ctx)
	if repeated := old.Snapshot(); repeated.Ready || repeated.ValidAt(freshAt) {
		t.Errorf("repeated Stop revived released generation: %+v", repeated)
	}
	reused, err := old.Acquire(ctx)
	if err == nil || reused.Ready || reused.ValidAt(freshAt) {
		t.Errorf("retired Manager reuse state=%+v error=%v, want non-ready error", reused, err)
	}

	replacement := newManager(t, p, identity(2))
	t.Cleanup(func() { stop(t, replacement) })
	second := acquire(t, replacement, ctx)
	if second.Generation <= first.Generation || second.InstanceID != identity(2) || !second.Ready || second.Lost {
		t.Fatalf("new owner after healthy Stop=%+v, prior=%+v", second, first)
	}
	assertRuntime(t, ctx, db.conn, second.Generation, identity(2), f.InitialRuntimeState)
	if retired := old.Snapshot(); retired.Ready || retired.ValidAt(freshAt) {
		t.Errorf("old Manager became valid after replacement ownership: %+v", retired)
	}
}

func TestIntegrationS09K03TerminatedDedicatedBackendRevokesGenerationAndPermitsNewOwner(t *testing.T) {
	f, ctx, db := setup(t)
	p := openPool(t, ctx, db.url, f, 4)
	opened := make(chan int32, 1)
	processed := make(chan ownerProbeProcessed, 1)
	owner := newIntegrationManager(t, p, identity(1), ownership.IntegrationHooks{
		AfterOwnerConnectionOpen: func(_ context.Context, pid int32) error { opened <- pid; return nil },
		AfterProbeProcessed: func(_ context.Context, state ownership.ReadyState, err error) error {
			processed <- ownerProbeProcessed{state: state, err: err}
			return nil
		},
	})
	t.Cleanup(func() { stop(t, owner) })
	first := acquire(t, owner, ctx)
	ownerPID := waitPID(t, opened, f.harnessTimeout(t), "owner backend before termination")
	var terminated bool
	if err := db.conn.QueryRow(ctx, "SELECT pg_terminate_backend($1)", ownerPID).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("terminate dedicated owner backend pid=%d result=%t err=%v", ownerPID, terminated, err)
	}
	observed := waitOwnerProbeProcessed(t, processed, f.harnessTimeout(t))
	if observed.err == nil || observed.state.Ready || !observed.state.Lost || observed.state.ValidAt(time.Now().UTC()) {
		t.Fatalf("terminated dedicated backend did not terminally revoke state: %+v", observed)
	}
	if state := owner.Snapshot(); state.Ready || !state.Lost {
		t.Fatalf("owner snapshot revived after backend termination: %+v", state)
	}

	replacement := newManager(t, p, identity(2))
	t.Cleanup(func() { stop(t, replacement) })
	second := acquire(t, replacement, ctx)
	if second.Generation <= first.Generation || second.InstanceID == first.InstanceID || !second.Ready || second.Lost {
		t.Fatalf("new owner after dedicated backend loss=%+v, prior=%+v", second, first)
	}
	assertRuntime(t, ctx, db.conn, second.Generation, identity(2), f.InitialRuntimeState)
}

type fixture struct {
	TemporaryDatabasePrefix string `json:"temporary_database_prefix"`
	HarnessTimeout          string `json:"harness_timeout"`
	CleanupTimeout          string `json:"cleanup_timeout"`
	FirstGeneration         int64  `json:"first_generation"`
	ExistingGeneration      int64  `json:"existing_generation"`
	InitialRuntimeState     string `json:"initial_runtime_state"`
}

type poolFixture struct {
	SmallPoolMaxConns     int32  `json:"small_pool_max_conns"`
	MaxConnIdleTime       string `json:"max_conn_idle_time"`
	MaxConnLifetime       string `json:"max_conn_lifetime"`
	MaxConnLifetimeJitter string `json:"max_conn_lifetime_jitter"`
	AcquireTimeout        string `json:"acquire_timeout"`
	SQLTimeout            string `json:"sql_timeout"`
}

type temporaryDatabase struct {
	admin, conn *pgx.Conn
	name, url   string
}

type seededProfile struct{ profileID string }

type ownerResponse struct {
	state ownership.ReadyState
	err   error
}

type ownerProbeProcessed struct {
	state ownership.ReadyState
	err   error
}

func setup(t *testing.T) (fixture, context.Context, *temporaryDatabase) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), f.harnessTimeout(t))
	t.Cleanup(cancel)
	return f, ctx, migratedDatabase(t, ctx, f)
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, src, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(src), "../../../../tests/fixtures/S09/owner-fencing-contract.json")))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.TemporaryDatabasePrefix != "bombers_s09_" || f.FirstGeneration != 1 || f.ExistingGeneration < f.FirstGeneration || f.InitialRuntimeState != "recovering" {
		t.Fatalf("bad S09 fixture: %+v", f)
	}
	return f
}

func (f fixture) harnessTimeout(t *testing.T) time.Duration {
	t.Helper()
	return parseDuration(t, f.HarnessTimeout, "harness_timeout")
}

func (f fixture) cleanupTimeout(t *testing.T) time.Duration {
	t.Helper()
	return parseDuration(t, f.CleanupTimeout, "cleanup_timeout")
}

func migratedDatabase(t *testing.T, ctx context.Context, f fixture) *temporaryDatabase {
	t.Helper()
	base := os.Getenv(databaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", databaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	name := f.TemporaryDatabasePrefix + randomSuffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated S09 database: %v", err)
	}
	dsn := databaseURL(t, base, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(ctx)
		t.Fatalf("connect isolated S09 database: %v", err)
	}
	db := &temporaryDatabase{admin: admin, conn: conn, name: name, url: dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), f.cleanupTimeout(t))
		defer cancel()
		if err := db.conn.Close(cleanup); err != nil {
			t.Errorf("close S09 database: %v", err)
		}
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop S09 database %q: %v", db.name, err)
		}
		if err := db.admin.Close(cleanup); err != nil {
			t.Errorf("close S09 admin: %v", err)
		}
	})
	root := serverRoot(t)
	cmd := exec.CommandContext(ctx, gooseCommand(), "-dir", filepath.Join(root, "db/migrations"), "postgres", "up")
	cmd.Dir, cmd.Env = root, gooseEnv(dsn)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("apply accepted D01 migrations: %v\n%s", err, redact(string(output), dsn))
	}
	return db
}

func openPool(t *testing.T, ctx context.Context, dsn string, f fixture, maxConns int32) *storagepool.Pool {
	t.Helper()
	pf := loadPoolFixture(t)
	p, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: maxConns, MaxConnIdleTime: parseDuration(t, pf.MaxConnIdleTime, "D02 max_conn_idle_time"), MaxConnLifetime: parseDuration(t, pf.MaxConnLifetime, "D02 max_conn_lifetime"), MaxConnLifetimeJitter: parseDuration(t, pf.MaxConnLifetimeJitter, "D02 max_conn_lifetime_jitter"), AcquireTimeout: parseDuration(t, pf.AcquireTimeout, "D02 acquire_timeout"), SQLTimeout: parseDuration(t, pf.SQLTimeout, "D02 sql_timeout")})
	if err != nil {
		t.Fatalf("open accepted D02 pool: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

func loadPoolFixture(t *testing.T) poolFixture {
	t.Helper()
	_, src, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(src), "../../../../tests/fixtures/D02/pool-contract.json")))
	if err != nil {
		t.Fatal(err)
	}
	var f poolFixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func newManager(t *testing.T, pool *storagepool.Pool, instanceID string) *ownership.Manager {
	t.Helper()
	m, err := ownership.New(storageowner.New(pool), ownership.Config{InstanceID: instanceID})
	if err != nil {
		t.Fatalf("construct owner manager: %v", err)
	}
	return m
}

func newIntegrationManager(t *testing.T, pool *storagepool.Pool, instanceID string, hooks ownership.IntegrationHooks) *ownership.Manager {
	t.Helper()
	m, err := ownership.NewForIntegrationTests(pool, ownership.Config{InstanceID: instanceID}, hooks)
	if err != nil {
		t.Fatalf("construct test owner manager: %v", err)
	}
	return m
}

func acquire(t *testing.T, m *ownership.Manager, ctx context.Context) ownership.ReadyState {
	t.Helper()
	state, err := m.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire dedicated owner connection: %v", err)
	}
	return state
}

func stop(t *testing.T, m *ownership.Manager) {
	t.Helper()
	if m == nil {
		return
	}
	if err := m.Stop(context.Background()); err != nil && !errors.Is(err, ownership.ErrLost) {
		t.Errorf("stop owner manager: %v", err)
	}
}

func seedRuntime(t *testing.T, ctx context.Context, conn *pgx.Conn, generation int64, instanceID, state string) {
	t.Helper()
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,$4)", generation, instanceID, time.Now().UTC(), state)
}

func seedProfile(t *testing.T, ctx context.Context, conn *pgx.Conn) seededProfile {
	t.Helper()
	now := time.Now().UTC()
	profileID, operationID := identity(10), identity(11)
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'s09:seed','seed',$2,'{}'::jsonb,$3)", operationID, hash(32, 0x11), now)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,'S09 Test','s09-test','joe',0,1,1,$2,$2)", profileID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profileID, operationID, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return seededProfile{profileID: profileID}
}

type incrementProfileEffect struct{ profileID string }

func (e incrementProfileEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	return operation.EffectResult{Outcome: json.RawMessage(`{"status":"s09"}`), VersionWrites: []operation.VersionWrite{{ProfileID: e.profileID, ExpectedVersion: 1, Version: 2}}}, nil
}

func effectInput(seed seededProfile, generation int64, key string) operation.EffectInput {
	return operation.EffectInput{OperationKey: key, RequestHash: hash(32, byte(len(key))), Kind: "s09.owner.fence", ExpectedGeneration: generation, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: seed.profileID, ExpectedVersion: 1}}}
}

func assertRuntime(t *testing.T, ctx context.Context, conn *pgx.Conn, generation int64, instanceID, state string) {
	t.Helper()
	var gotGeneration int64
	var gotInstance, gotState string
	if err := conn.QueryRow(ctx, "SELECT generation,instance_id,state FROM runtime_control WHERE id=1").Scan(&gotGeneration, &gotInstance, &gotState); err != nil {
		t.Fatalf("read runtime_control: %v", err)
	}
	if gotGeneration != generation || gotInstance != instanceID || gotState != state {
		t.Fatalf("runtime_control=%d/%s/%s, want %d/%s/%s", gotGeneration, gotInstance, gotState, generation, instanceID, state)
	}
}

func assertProfileVersion(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string, want int64) {
	t.Helper()
	var got int64
	if err := conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID).Scan(&got); err != nil {
		t.Fatalf("read profile version: %v", err)
	}
	if got != want {
		t.Fatalf("profile version=%d, want %d", got, want)
	}
}

func assertOperationKeys(t *testing.T, ctx context.Context, conn *pgx.Conn, want ...string) {
	t.Helper()
	rows, err := conn.Query(ctx, "SELECT operation_key FROM operations WHERE operation_key LIKE 's09:%' ORDER BY operation_key")
	if err != nil {
		t.Fatalf("query S09 operation keys: %v", err)
	}
	defer rows.Close()
	got := make([]string, 0, len(want))
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatalf("scan S09 operation key: %v", err)
		}
		got = append(got, key)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate S09 operation keys: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("S09 operation keys=%v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("S09 operation keys=%v, want %v", got, want)
		}
	}
}

func acquireOrdinary(t *testing.T, pool *storagepool.Pool, ctx context.Context) interface{ Release() } {
	t.Helper()
	lease, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire ordinary D02 pool lease: %v", err)
	}
	return lease
}

func ordinaryBackendPID(t *testing.T, lease interface{ Release() }) int32 {
	t.Helper()
	connection, ok := lease.(interface{ Conn() *pgx.Conn })
	if !ok {
		t.Fatal("ordinary D02 lease does not expose accepted pgx connection identity")
	}
	return int32(connection.Conn().PgConn().PID())
}

func containsPID(pids []int32, want int32) bool {
	for _, pid := range pids {
		if pid == want {
			return true
		}
	}
	return false
}

func assertAdvisoryHeld(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", ownership.AdvisoryLockKey).Scan(&acquired); err != nil {
		t.Fatalf("check advisory lock: %v", err)
	}
	if acquired {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", ownership.AdvisoryLockKey)
		t.Fatal("ordinary pool turnover released the dedicated owner advisory lock")
	}
}

func waitPID(t *testing.T, ch <-chan int32, timeout time.Duration, name string) int32 {
	t.Helper()
	select {
	case pid := <-ch:
		return pid
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
		return 0
	}
}

func waitForPostgresBlock(t *testing.T, ctx context.Context, observer *pgx.Conn, pid int32, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := observer.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1)) > 0", pid).Scan(&blocked); err != nil {
			t.Fatalf("observe replacement PostgreSQL blocker: %v", err)
		}
		if blocked {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("replacement generation transaction did not wait for the real D03 FOR SHARE fence")
		case <-ticker.C:
		}
	}
}

func waitSignal(t *testing.T, ch <-chan struct{}, timeout time.Duration, name string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
	}
}

func receiveError(t *testing.T, ch <-chan error, timeout time.Duration, name string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
		return nil
	}
}

func receiveOwner(t *testing.T, ch <-chan ownerResponse, timeout time.Duration, name string) ownerResponse {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
		return ownerResponse{}
	}
}

func waitOwnerProbeProcessed(t *testing.T, ch <-chan ownerProbeProcessed, timeout time.Duration) ownerProbeProcessed {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(timeout):
		t.Fatal("manager did not process terminated dedicated backend")
		return ownerProbeProcessed{}
	}
}

func parseDuration(t *testing.T, encoded, name string) time.Duration {
	t.Helper()
	value, err := time.ParseDuration(encoded)
	if err != nil || value <= 0 {
		t.Fatalf("parse %s duration %q: %v", name, encoded, err)
	}
	return value
}

func serverRoot(t *testing.T) string {
	t.Helper()
	_, src, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(src), "../../.."))
}

func gooseEnv(dsn string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GOOSE_DBSTRING=") {
			env = append(env, value)
		}
	}
	return append(env, "GOOSE_DBSTRING="+dsn)
}

func gooseCommand() string {
	if command := os.Getenv("GOOSE_BIN"); command != "" {
		return command
	}
	return "goose"
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(bytes)
}

func databaseURL(t *testing.T, base, name string) string {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	parsed.Path, parsed.RawPath = "/"+name, ""
	return parsed.String()
}

func redact(value, dsn string) string { return strings.ReplaceAll(value, dsn, "[TEST_DATABASE_URL]") }

func identity(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", n) }

func hash(length int, value byte) []byte {
	result := make([]byte, length)
	for index := range result {
		result[index] = value
	}
	return result
}

func mustExec(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}
