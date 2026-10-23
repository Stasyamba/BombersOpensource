package telemetry

import (
	"testing"
	"time"
)

func TestClock_DisabledAndOriginRelativeMilliseconds(t *testing.T) {
	if got := (Clock{}).NowMS(); got != 0 {
		t.Fatalf("disabled clock now=%d, want 0", got)
	}
	origin := time.Date(2026, 9, 21, 21, 0, 0, 0, time.UTC)
	clock := Clock{Origin: origin, Epoch: "epoch"}
	if got := clock.AtMS(origin); got != 0 {
		t.Fatalf("origin milliseconds=%d, want 0", got)
	}
	if got := clock.AtMS(origin.Add(1234*time.Millisecond + 999*time.Microsecond)); got != 1234 {
		t.Fatalf("elapsed milliseconds=%d, want 1234", got)
	}
}
