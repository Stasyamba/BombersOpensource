package telemetry

import (
	"testing"
	"time"
)

func TestLimiterReusesMapCapacityOnlyAfterIdleBucketRefills(t *testing.T) {
	now := time.Date(2026, 9, 17, 12, 0, 0, 0, time.UTC)
	limiter := NewLimiter(LimitConfig{Now: func() time.Time { return now }, ClientBytesSecond: 10, GlobalBytesSecond: 10, BurstBytes: 10, MaxClients: 1})
	if allowed, _ := limiter.Allow("run-a", 10); !allowed {
		t.Fatal("first run refused")
	}
	if allowed, _ := limiter.Allow("run-b", 1); allowed {
		t.Fatal("active exhausted run was evicted")
	}
	now = now.Add(time.Second)
	if allowed, _ := limiter.Allow("run-b", 10); !allowed {
		t.Fatal("fully refilled idle run did not release capacity")
	}
	if allowed, _ := limiter.Allow("run-c", 1); allowed {
		t.Fatal("new active run bypassed bounded capacity")
	}
}
