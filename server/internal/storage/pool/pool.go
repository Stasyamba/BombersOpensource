// Package pool owns the PostgreSQL process pool and the separate connection
// used to establish runtime ownership.
package pool

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const DefaultMaxConns int32 = 32

var (
	ErrClosed        = errors.New("postgres pool is closed")
	ErrInvalidConfig = errors.New("invalid postgres pool configuration")
)

// Config contains explicit process-pool and operation limits. All durations
// use Go's time.Duration. The values are supplied by the application; this
// contract does not establish production budgets.
type Config struct {
	ConnectionString      string
	MaxConns              int32
	MaxConnIdleTime       time.Duration
	MaxConnLifetime       time.Duration
	MaxConnLifetimeJitter time.Duration
	AcquireTimeout        time.Duration
	SQLTimeout            time.Duration
}

// SQLLatency contains only completed SQL execution time. It never includes
// time spent waiting for a pool connection.
type SQLLatency struct {
	Count    int64
	Duration time.Duration
}

// Stats is a snapshot. Acquire fields use pgxpool's successful/canceled
// acquire definitions; SQLLatency is maintained separately by Pool.Exec.
type Stats struct {
	MaxConns             int32
	AcquiredConns        int32
	AcquireCount         int64
	AcquireDuration      time.Duration
	CanceledAcquireCount int64
	EmptyAcquireCount    int64
	EmptyAcquireWaitTime time.Duration
	SQLLatency           SQLLatency
}

// Pool owns the process-wide pool. It is safe for concurrent use. Storage
// callers must keep it outside a world owner's synchronous update path: both
// acquiring a connection and executing SQL can wait on external I/O.
type Pool struct {
	pool             *pgxpool.Pool
	connectionConfig *pgx.ConnConfig
	acquireTimeout   time.Duration
	sqlTimeout       time.Duration
	closingCtx       context.Context
	cancelClosing    context.CancelFunc
	closed           atomic.Bool
	closeOnce        sync.Once
	sqlLatencyCount  atomic.Int64
	sqlLatencyNanos  atomic.Int64
}

// Open validates its configuration before trying to connect, then verifies
// that the PostgreSQL endpoint is reachable with one ordinary pool lease.
func Open(ctx context.Context, config Config) (*Pool, error) {
	if err := validateConfig(&config); err != nil {
		return nil, err
	}

	pgxConfig, err := pgxpool.ParseConfig(config.ConnectionString)
	if err != nil {
		return nil, fmt.Errorf("%w: parse connection string: %v", ErrInvalidConfig, err)
	}
	pgxConfig.MaxConns = config.MaxConns
	pgxConfig.MaxConnIdleTime = config.MaxConnIdleTime
	pgxConfig.MaxConnLifetime = config.MaxConnLifetime
	pgxConfig.MaxConnLifetimeJitter = config.MaxConnLifetimeJitter

	underlying, err := pgxpool.NewWithConfig(ctx, pgxConfig)
	if err != nil {
		return nil, err
	}
	closingCtx, cancelClosing := context.WithCancel(context.Background())
	p := &Pool{
		pool:             underlying,
		connectionConfig: pgxConfig.ConnConfig.Copy(),
		acquireTimeout:   config.AcquireTimeout,
		sqlTimeout:       config.SQLTimeout,
		closingCtx:       closingCtx,
		cancelClosing:    cancelClosing,
	}

	// pgxpool construction is lazy. Acquire once so Open reports endpoint and
	// authentication failures to its caller instead of deferring them to a
	// later request.
	conn, err := underlying.Acquire(ctx)
	if err != nil {
		underlying.Close()
		return nil, err
	}
	conn.Release()
	return p, nil
}

// Acquire waits no longer than either the caller's context or the configured
// acquire bound. A caller cancellation remains the returned context error.
func (p *Pool) Acquire(ctx context.Context) (*pgxpool.Conn, error) {
	if p.closed.Load() {
		return nil, ErrClosed
	}

	acquireCtx, cancel := context.WithTimeout(ctx, p.acquireTimeout)
	defer cancel()
	stopCloseCancellation := context.AfterFunc(p.closingCtx, cancel)
	defer stopCloseCancellation()
	if p.closed.Load() {
		return nil, ErrClosed
	}
	conn, err := p.pool.Acquire(acquireCtx)
	if err != nil {
		if p.closed.Load() {
			return nil, ErrClosed
		}
		return nil, err
	}
	return conn, nil
}

// OpenOwnership opens the dedicated advisory-lock connection. It is outside
// the ordinary pool and must not be rotated with its idle connections.
func (p *Pool) OpenOwnership(ctx context.Context) (*pgx.Conn, error) {
	if p.closed.Load() {
		return nil, ErrClosed
	}
	return pgx.ConnectConfig(ctx, p.connectionConfig)
}

// Exec obtains a pooled connection and observes SQL time separately from
// acquisition time.
func (p *Pool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	// The SQL bound limits the complete storage operation, including acquiring
	// the lease used for it. SQL latency below deliberately starts only once
	// that lease is available, so acquire wait remains solely in pgxpool stats.
	sqlCtx, cancel := context.WithTimeout(ctx, p.sqlTimeout)
	defer cancel()
	conn, err := p.Acquire(sqlCtx)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	defer conn.Release()

	started := time.Now()
	tag, err := conn.Exec(sqlCtx, sql, args...)
	p.sqlLatencyCount.Add(1)
	p.sqlLatencyNanos.Add(time.Since(started).Nanoseconds())
	return tag, err
}

func (p *Pool) Stats() Stats {
	stat := p.pool.Stat()
	return Stats{
		MaxConns:             stat.MaxConns(),
		AcquiredConns:        stat.AcquiredConns(),
		AcquireCount:         stat.AcquireCount(),
		AcquireDuration:      stat.AcquireDuration(),
		CanceledAcquireCount: stat.CanceledAcquireCount(),
		EmptyAcquireCount:    stat.EmptyAcquireCount(),
		EmptyAcquireWaitTime: stat.EmptyAcquireWaitTime(),
		SQLLatency: SQLLatency{
			Count:    p.sqlLatencyCount.Load(),
			Duration: time.Duration(p.sqlLatencyNanos.Load()),
		},
	}
}

// Close rejects new acquisitions, wakes pending acquisitions, and waits until
// callers release existing leases. The pgxpool close operation has precisely
// those lease semantics, so a borrowed *pgxpool.Conn remains usable until its
// caller calls Release.
func (p *Pool) Close() {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		// pgxpool.Close waits for borrowed resources before it closes its
		// underlying puddle pool. Cancel the separate lifecycle context first,
		// so queued acquires return promptly while those borrowed leases stay
		// usable until their callers release them.
		p.cancelClosing()
		p.pool.Close()
	})
}

func validateConfig(config *Config) error {
	if config.ConnectionString == "" ||
		config.MaxConns < 0 ||
		config.MaxConnIdleTime <= 0 ||
		config.MaxConnLifetime <= 0 ||
		config.AcquireTimeout <= 0 ||
		config.SQLTimeout <= 0 ||
		config.MaxConnLifetimeJitter < 0 ||
		config.MaxConnLifetimeJitter >= config.MaxConnLifetime {
		return ErrInvalidConfig
	}
	if config.MaxConns == 0 {
		config.MaxConns = DefaultMaxConns
	}
	return nil
}
