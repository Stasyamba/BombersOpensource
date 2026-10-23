package pool

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestDefaultMaxConns(t *testing.T) {
	if got, want := DefaultMaxConns, int32(32); got != want {
		t.Errorf("DefaultMaxConns = %d, want %d", got, want)
	}
}

func TestOpen_RejectsInvalidConfig(t *testing.T) {
	valid := Config{
		ConnectionString:      "postgres://127.0.0.1:1/bombers",
		MaxConns:              1,
		MaxConnIdleTime:       time.Minute,
		MaxConnLifetime:       time.Hour,
		MaxConnLifetimeJitter: time.Minute,
		AcquireTimeout:        time.Second,
		SQLTimeout:            time.Second,
	}

	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "empty connection string", mutate: func(cfg *Config) { cfg.ConnectionString = "" }},
		{name: "negative max connections", mutate: func(cfg *Config) { cfg.MaxConns = -1 }},
		{name: "zero acquire timeout", mutate: func(cfg *Config) { cfg.AcquireTimeout = 0 }},
		{name: "zero sql timeout", mutate: func(cfg *Config) { cfg.SQLTimeout = 0 }},
		{name: "zero maximum idle time", mutate: func(cfg *Config) { cfg.MaxConnIdleTime = 0 }},
		{name: "zero maximum lifetime", mutate: func(cfg *Config) { cfg.MaxConnLifetime = 0 }},
		{name: "negative lifetime jitter", mutate: func(cfg *Config) { cfg.MaxConnLifetimeJitter = -time.Second }},
		{name: "lifetime jitter reaches maximum lifetime", mutate: func(cfg *Config) { cfg.MaxConnLifetimeJitter = cfg.MaxConnLifetime }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.mutate(&cfg)
			_, err := Open(context.Background(), cfg)
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Open() error = %v, want errors.Is(ErrInvalidConfig)", err)
			}
		})
	}
}
