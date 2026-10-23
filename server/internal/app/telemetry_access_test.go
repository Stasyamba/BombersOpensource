package app

import (
	"testing"
	"time"
)

func TestTelemetryParticipationRefreshesAtTerminal(t *testing.T) {
	old := time.Now().Add(-time.Second)
	app := &TelemetryHistory{recent: map[string]map[string]recentTelemetryParticipant{"match": {"profile": {sessionID: "session", expiresAt: old}}}}
	app.Extend("match")
	if got := app.recent["match"]["profile"].expiresAt; !got.After(time.Now()) {
		t.Fatalf("terminal participation expiry=%v", got)
	}
}
