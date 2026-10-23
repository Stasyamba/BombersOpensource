package telemetry

import (
	"testing"
	"time"
)

func TestLimiterAppliesClientAndGlobalBudgets(t *testing.T) {
	now := time.Date(2026, 9, 17, 12, 0, 0, 0, time.UTC)
	limiter := NewLimiter(LimitConfig{Now: func() time.Time { return now }, ClientBytesSecond: 10, GlobalBytesSecond: 10, BurstBytes: 10, MaxClients: 2})
	if allowed, _ := limiter.Allow("run-a", 8); !allowed {
		t.Fatal("first client allowance refused")
	}
	if allowed, retry := limiter.Allow("run-a", 3); allowed || retry <= 0 {
		t.Fatalf("client limit allowed=%t retry=%s", allowed, retry)
	}
	if allowed, retry := limiter.Allow("run-b", 3); allowed || retry <= 0 {
		t.Fatalf("global limit allowed=%t retry=%s", allowed, retry)
	}
	now = now.Add(time.Second)
	if allowed, _ := limiter.Allow("run-b", 3); !allowed {
		t.Fatal("refilled global allowance refused")
	}
}

func TestLimiterBoundsClientMap(t *testing.T) {
	limiter := NewLimiter(LimitConfig{ClientBytesSecond: 10, GlobalBytesSecond: 10, BurstBytes: 10, MaxClients: 1})
	if allowed, _ := limiter.Allow("run-a", 1); !allowed {
		t.Fatal("first client refused")
	}
	if allowed, _ := limiter.Allow("run-b", 1); allowed {
		t.Fatal("unbounded new client admitted")
	}
}
