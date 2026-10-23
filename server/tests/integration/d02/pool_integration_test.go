//go:build integration

package d02_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/goleak"
)

const databaseURLEnv = "TEST_DATABASE_URL"

type contractFixture struct {
	DefaultMaxConns          int32  `json:"default_max_conns"`
	SmallPoolMaxConns        int32  `json:"small_pool_max_conns"`
	SinglePoolMaxConns       int32  `json:"single_pool_max_conns"`
	AcquireTimeout           string `json:"acquire_timeout"`
	ShortAcquireTimeout      string `json:"short_acquire_timeout"`
	CloseAcquireTimeout      string `json:"close_acquire_timeout"`
	SQLTimeout               string `json:"sql_timeout"`
	K03AcquireTimeout        string `json:"k03_acquire_timeout"`
	K03SQLTimeout            string `json:"k03_sql_timeout"`
	MaxConnIdleTime          string `json:"max_conn_idle_time"`
	MaxConnLifetime          string `json:"max_conn_lifetime"`
	MaxConnLifetimeJitter    string `json:"max_conn_lifetime_jitter"`
	IntegrationSQLSleep      string `json:"integration_sql_sleep"`
	SQLTimeoutSleep          string `json:"sql_timeout_sleep"`
	K03PreReleaseWait        string `json:"k03_pre_release_wait"`
	AcquireWaitHold          string `json:"acquire_wait_hold"`
	CloseObservationHold     string `json:"close_observation_hold"`
	TimeoutObservationBudget string `json:"timeout_observation_budget"`
	HarnessTimeout           string `json:"harness_timeout"`
}

func TestIntegrationPool_CallerCancellationReleasesAnExhaustedAcquire(t *testing.T) {
	verifyNoGoroutines(t)

	fixture := loadContractFixture(t)
	p := openPool(t, fixture, fixture.SmallPoolMaxConns)
	t.Cleanup(p.Close)
	first := acquire(t, p, fixture)
	t.Cleanup(func() {
		if first != nil {
			first.Release()
		}
	})
	second := acquire(t, p, fixture)
	t.Cleanup(func() {
		if second != nil {
			second.Release()
		}
	})

	before := p.Stats()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	errs := make(chan error, 1)
	go func() {
		conn, err := p.Acquire(ctx)
		if conn != nil {
			conn.Release()
		}
		errs <- err
	}()

	requireBlocked(t, errs, fixtureDuration(t, fixture.AcquireWaitHold, "acquire_wait_hold"), "Acquire before caller cancellation")
	cancel()
	requireError(t, errs, fixtureDuration(t, fixture.HarnessTimeout, "harness_timeout"), context.Canceled, "Acquire after caller cancellation")
	if got, want := p.Stats().CanceledAcquireCount, before.CanceledAcquireCount+1; got != want {
		t.Errorf("CanceledAcquireCount = %d, want %d after caller cancellation", got, want)
	}

	first.Release()
	second.Release()
	first = nil
	second = nil
	conn := acquire(t, p, fixture)
	conn.Release()
	if got := p.Stats().AcquiredConns; got != 0 {
		t.Errorf("AcquiredConns after release and recovery = %d, want 0", got)
	}
}

func TestIntegrationPool_ConfiguredAcquireTimeoutBoundsAnExhaustedAcquire(t *testing.T) {
	verifyNoGoroutines(t)

	fixture := loadContractFixture(t)
	shortTimeout := fixture
	shortTimeout.AcquireTimeout = fixture.ShortAcquireTimeout
	p := openPool(t, shortTimeout, fixture.SinglePoolMaxConns)
	t.Cleanup(p.Close)
	borrowed := acquire(t, p, fixture)
	t.Cleanup(func() {
		if borrowed != nil {
			borrowed.Release()
		}
	})

	before := p.Stats()
	operationCtx, cancelOperation := operationContext(t)
	acquireResult := make(chan error, 1)
	go func() {
		conn, err := p.Acquire(operationCtx)
		if conn != nil {
			conn.Release()
		}
		acquireResult <- err
	}()
	err := receiveBeforeObservationBudget(
		t,
		acquireResult,
		fixtureDuration(t, fixture.TimeoutObservationBudget, "timeout_observation_budget"),
		"Acquire bounded by Config.AcquireTimeout",
		cancelOperation,
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire with configured timeout error = %v, want errors.Is(context.DeadlineExceeded)", err)
	}
	if got, want := p.Stats().CanceledAcquireCount, before.CanceledAcquireCount+1; got != want {
		t.Errorf("CanceledAcquireCount = %d, want %d after configured timeout", got, want)
	}

	borrowed.Release()
	borrowed = nil
	conn := acquire(t, p, fixture)
	conn.Release()
}

func TestIntegrationPool_ConnectionFailureAndConcurrentCloseLifecycleDoNotLeak(t *testing.T) {
	verifyNoGoroutines(t)

	fixture := loadContractFixture(t)
	connectCtx, cancel := context.WithTimeout(t.Context(), fixtureDuration(t, fixture.HarnessTimeout, "harness_timeout"))
	t.Cleanup(cancel)
	_, err := pool.Open(connectCtx, configFor("postgres://127.0.0.1:1/bombers", fixture, fixture.SinglePoolMaxConns))
	if err == nil {
		t.Fatal("Open unreachable PostgreSQL endpoint succeeded, want connection error")
	}

	closeFixture := fixture
	closeFixture.AcquireTimeout = fixture.CloseAcquireTimeout
	p := openPool(t, closeFixture, fixture.SinglePoolMaxConns)
	t.Cleanup(p.Close)
	borrowed := acquire(t, p, closeFixture)
	t.Cleanup(func() {
		if borrowed != nil {
			borrowed.Release()
		}
	})

	waiterCtx, cancelWaiter := operationContext(t)
	waiter := make(chan error, 1)
	go func() {
		conn, err := p.Acquire(waiterCtx)
		if conn != nil {
			conn.Release()
		}
		waiter <- err
	}()
	requireBlocked(t, waiter, fixtureDuration(t, fixture.AcquireWaitHold, "acquire_wait_hold"), "waiter before Close")

	closedFirst := make(chan struct{})
	closedSecond := make(chan struct{})
	go func() {
		p.Close()
		close(closedFirst)
	}()
	go func() {
		p.Close()
		close(closedSecond)
	}()

	observationBudget := fixtureDuration(t, fixture.TimeoutObservationBudget, "timeout_observation_budget")
	requireErrorBeforeObservationBudget(t, waiter, observationBudget, pool.ErrClosed, "waiter after Close", cancelWaiter)

	newAcquireCtx, cancelNewAcquire := operationContext(t)
	newAcquire := make(chan error, 1)
	go func() {
		conn, err := p.Acquire(newAcquireCtx)
		if conn != nil {
			conn.Release()
		}
		newAcquire <- err
	}()
	requireErrorBeforeObservationBudget(t, newAcquire, observationBudget, pool.ErrClosed, "new Acquire during blocked Close", cancelNewAcquire)
	if _, err := borrowed.Exec(t.Context(), "SELECT 1"); err != nil {
		t.Fatalf("borrowed connection must remain usable until Release during Close: %v", err)
	}
	requireCloseBlocked(t, closedFirst, fixtureDuration(t, fixture.CloseObservationHold, "close_observation_hold"), "first Close while a connection is borrowed")
	requireCloseBlocked(t, closedSecond, fixtureDuration(t, fixture.CloseObservationHold, "close_observation_hold"), "second Close while a connection is borrowed")

	borrowed.Release()
	borrowed = nil
	requireCloseComplete(t, closedFirst, fixtureDuration(t, fixture.HarnessTimeout, "harness_timeout"), "first Close")
	requireCloseComplete(t, closedSecond, fixtureDuration(t, fixture.HarnessTimeout, "harness_timeout"), "second Close")
	_, err = p.Acquire(t.Context())
	if !errors.Is(err, pool.ErrClosed) {
		t.Fatalf("Acquire after completed Close error = %v, want errors.Is(ErrClosed)", err)
	}
}

func TestIntegrationPool_DefaultLimitAndOwnershipRemainOutsideTheExhaustedProcessPool(t *testing.T) {
	verifyNoGoroutines(t)

	fixture := loadContractFixture(t)
	defaultPool := openPool(t, fixture, 0)
	t.Cleanup(defaultPool.Close)
	if got, want := defaultPool.Stats().MaxConns, fixture.DefaultMaxConns; got != want {
		t.Fatalf("default pool Stats().MaxConns = %d, want %d", got, want)
	}

	p := openPool(t, fixture, fixture.SmallPoolMaxConns)
	t.Cleanup(p.Close)
	first := acquire(t, p, fixture)
	t.Cleanup(func() {
		if first != nil {
			first.Release()
		}
	})
	second := acquire(t, p, fixture)
	t.Cleanup(func() {
		if second != nil {
			second.Release()
		}
	})
	beforeOwnership := p.Stats()
	if got, want := beforeOwnership.AcquiredConns, fixture.SmallPoolMaxConns; got != want {
		t.Fatalf("AcquiredConns before opening ownership = %d, want exhausted pool limit %d", got, want)
	}

	owner, err := p.OpenOwnership(harnessContext(t, fixture))
	if err != nil {
		t.Fatalf("OpenOwnership while ordinary pool is exhausted: %v", err)
	}
	ownerClosed := false
	t.Cleanup(func() {
		if !ownerClosed {
			if err := owner.Close(context.Background()); err != nil {
				t.Errorf("close ownership connection: %v", err)
			}
		}
	})
	if got := p.Stats(); got != beforeOwnership {
		t.Errorf("OpenOwnership changed ordinary pool stats: got %+v, want %+v", got, beforeOwnership)
	}
	firstPID := owner.PgConn().PID()

	first.Release()
	second.Release()
	first = nil
	second = nil
	turnover := acquire(t, p, fixture)
	turnover.Release()
	if _, err := owner.Exec(t.Context(), "SELECT 1"); err != nil {
		t.Fatalf("SELECT on ownership connection after ordinary pool turnover: %v", err)
	}
	if got := owner.PgConn().PID(); got != firstPID {
		t.Errorf("ownership backend PID changed from %d to %d after ordinary pool turnover", firstPID, got)
	}
	if err := owner.Close(t.Context()); err != nil {
		t.Fatalf("close ownership connection: %v", err)
	}
	ownerClosed = true
	if got := p.Stats(); got.AcquiredConns != 0 {
		t.Errorf("ownership connection affected ordinary pool acquired count after Close: %d", got.AcquiredConns)
	}
}

func TestIntegrationPool_AcquireWaitAndSQLLatencyRemainSeparate(t *testing.T) {
	verifyNoGoroutines(t)

	fixture := loadContractFixture(t)
	k03Fixture := fixture
	k03Fixture.AcquireTimeout = fixture.K03AcquireTimeout
	k03Fixture.SQLTimeout = fixture.K03SQLTimeout
	p := openPool(t, k03Fixture, fixture.SinglePoolMaxConns)
	t.Cleanup(p.Close)
	warm := acquire(t, p, k03Fixture)
	warm.Release()
	borrowed := acquire(t, p, k03Fixture)
	t.Cleanup(func() {
		if borrowed != nil {
			borrowed.Release()
		}
	})
	before := p.Stats()
	sleep := fixtureDuration(t, fixture.IntegrationSQLSleep, "integration_sql_sleep")
	execCtx := harnessContext(t, k03Fixture)
	executed := make(chan error, 1)
	go func() {
		_, err := p.Exec(execCtx, "SELECT pg_sleep($1)", sleep.Seconds())
		executed <- err
	}()
	waitHold := fixtureDuration(t, fixture.K03PreReleaseWait, "k03_pre_release_wait")
	requireBlocked(t, executed, waitHold, "Exec before a pooled connection is released")
	releaseAt := time.Now()
	borrowed.Release()
	borrowed = nil
	if err := receiveError(t, executed, fixtureDuration(t, k03Fixture.HarnessTimeout, "harness_timeout"), "Exec after connection release"); err != nil {
		t.Fatalf("Exec after connection release: %v", err)
	}
	resultAt := time.Now()
	after := p.Stats()

	if got, want := after.AcquireCount, before.AcquireCount+1; got != want {
		t.Errorf("AcquireCount = %d, want %d after waiting Exec", got, want)
	}
	if got, want := after.EmptyAcquireCount, before.EmptyAcquireCount+1; got != want {
		t.Errorf("EmptyAcquireCount = %d, want %d after waiting Exec", got, want)
	}
	emptyWaitDelta := after.EmptyAcquireWaitTime - before.EmptyAcquireWaitTime
	if emptyWaitDelta < waitHold/2 {
		t.Errorf("EmptyAcquireWaitTime delta = %s, want at least %s", emptyWaitDelta, waitHold/2)
	}
	acquireDelta := after.AcquireDuration - before.AcquireDuration
	if acquireDelta < emptyWaitDelta {
		t.Errorf("AcquireDuration delta = %s, want at least EmptyAcquireWaitTime delta %s", acquireDelta, emptyWaitDelta)
	}
	if got, want := after.SQLLatency.Count, before.SQLLatency.Count+1; got != want {
		t.Errorf("SQLLatency.Count = %d, want %d after waiting Exec", got, want)
	}
	sqlDelta := after.SQLLatency.Duration - before.SQLLatency.Duration
	if sqlDelta < sleep/2 {
		t.Errorf("SQLLatency duration delta = %s, want at least %s", sqlDelta, sleep/2)
	}
	executionInterval := resultAt.Sub(releaseAt)
	if sqlDelta > executionInterval {
		t.Errorf("SQLLatency duration delta = %s, want no more than post-release interval %s", sqlDelta, executionInterval)
	}

	shortSQL := k03Fixture
	shortSQL.SQLTimeout = fixture.ShortAcquireTimeout
	timeoutPool := openPool(t, shortSQL, fixture.SinglePoolMaxConns)
	t.Cleanup(timeoutPool.Close)
	timeoutSleep := fixtureDuration(t, fixture.SQLTimeoutSleep, "sql_timeout_sleep")
	_, err := timeoutPool.Exec(harnessContext(t, fixture), "SELECT pg_sleep($1)", timeoutSleep.Seconds())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Exec with configured SQLTimeout error = %v, want errors.Is(context.DeadlineExceeded)", err)
	}
}

func acquire(t *testing.T, p *pool.Pool, fixture contractFixture) *pgxpool.Conn {
	t.Helper()
	conn, err := p.Acquire(harnessContext(t, fixture))
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	return conn
}

func openPool(t *testing.T, fixture contractFixture, maxConns int32) *pool.Pool {
	t.Helper()
	dsn := os.Getenv(databaseURLEnv)
	if dsn == "" {
		t.Fatalf("%s is required for real PostgreSQL integration", databaseURLEnv)
	}
	p, err := pool.Open(harnessContext(t, fixture), configFor(dsn, fixture, maxConns))
	if err != nil {
		t.Fatalf("Open PostgreSQL pool: %v", err)
	}
	return p
}

func configFor(connectionString string, fixture contractFixture, maxConns int32) pool.Config {
	return pool.Config{
		ConnectionString:      connectionString,
		MaxConns:              maxConns,
		MaxConnIdleTime:       fixtureDurationValue(fixture.MaxConnIdleTime),
		MaxConnLifetime:       fixtureDurationValue(fixture.MaxConnLifetime),
		MaxConnLifetimeJitter: fixtureDurationValue(fixture.MaxConnLifetimeJitter),
		AcquireTimeout:        fixtureDurationValue(fixture.AcquireTimeout),
		SQLTimeout:            fixtureDurationValue(fixture.SQLTimeout),
	}
}

func verifyNoGoroutines(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { goleak.VerifyNone(t) })
}

func harnessContext(t *testing.T, fixture contractFixture) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), fixtureDuration(t, fixture.HarnessTimeout, "harness_timeout"))
	t.Cleanup(cancel)
	return ctx
}

// operationContext deliberately has no deadline. A test observer, not the
// caller context, owns each timeout budget so Config.AcquireTimeout and Close
// wakeups cannot be mistaken for the caller's deadline.
func operationContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx, cancel
}

func fixtureDuration(t *testing.T, value, name string) time.Duration {
	t.Helper()
	duration, err := time.ParseDuration(value)
	if err != nil {
		t.Fatalf("parse fixture %s %q: %v", name, value, err)
	}
	return duration
}

func fixtureDurationValue(value string) time.Duration {
	duration, err := time.ParseDuration(value)
	if err != nil {
		panic("checked-in D02 duration fixture is invalid: " + err.Error())
	}
	return duration
}

func requireBlocked(t *testing.T, results <-chan error, duration time.Duration, operation string) {
	t.Helper()
	select {
	case err := <-results:
		t.Fatalf("%s returned before its test hold elapsed: %v", operation, err)
	case <-time.After(duration):
	}
}

func requireError(t *testing.T, results <-chan error, duration time.Duration, want error, operation string) {
	t.Helper()
	err := receiveError(t, results, duration, operation)
	if !errors.Is(err, want) {
		t.Fatalf("%s error = %v, want errors.Is(%v)", operation, err, want)
	}
}

func requireErrorBeforeObservationBudget(t *testing.T, results <-chan error, duration time.Duration, want error, operation string, cancel context.CancelFunc) {
	t.Helper()
	err := receiveBeforeObservationBudget(t, results, duration, operation, cancel)
	if !errors.Is(err, want) {
		t.Fatalf("%s error = %v, want errors.Is(%v)", operation, err, want)
	}
}

func receiveBeforeObservationBudget(t *testing.T, results <-chan error, duration time.Duration, operation string, cancel context.CancelFunc) error {
	t.Helper()
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case err := <-results:
		return err
	case <-timer.C:
		cancel()
		t.Fatalf("%s did not return before the external test observation budget %s", operation, duration)
		return nil
	}
}

func receiveError(t *testing.T, results <-chan error, duration time.Duration, operation string) error {
	t.Helper()
	select {
	case err := <-results:
		return err
	case <-time.After(duration):
		t.Fatalf("%s did not return within test harness timeout %s", operation, duration)
		return nil
	}
}

func requireCloseBlocked(t *testing.T, closed <-chan struct{}, duration time.Duration, operation string) {
	t.Helper()
	select {
	case <-closed:
		t.Fatalf("%s returned before the borrowed connection was released", operation)
	case <-time.After(duration):
	}
}

func requireCloseComplete(t *testing.T, closed <-chan struct{}, duration time.Duration, operation string) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(duration):
		t.Fatalf("%s did not return within test harness timeout %s", operation, duration)
	}
}

func loadContractFixture(t *testing.T) contractFixture {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate D02 integration test source")
	}
	path := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "../../../../tests/fixtures/D02/pool-contract.json"))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var fixture contractFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	if fixture.DefaultMaxConns != pool.DefaultMaxConns || fixture.SmallPoolMaxConns < 1 || fixture.SinglePoolMaxConns != 1 {
		t.Fatalf("invalid pool limits in fixture %s", path)
	}
	return fixture
}
