package session

import (
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"testing"
	"time"
)

func TestControlsIntroMergeIsIndependentOfEconomicVersion(t *testing.T) {
	at := time.Now()
	for _, version := range []int64{9, 10, 11} {
		state := &sessionState{profile: domain.Snapshot{ID: "profile", Version: 10, ControlsIntroAck: &at}}
		manager := &Manager{}
		manager.mergeResumedProfileLocked(state, domain.Snapshot{ID: "profile", Version: version})
		if state.profile.ControlsIntroAck == nil {
			t.Fatalf("ack lost at version %d", version)
		}
	}
	state := &sessionState{profile: domain.Snapshot{ID: "profile", Version: 10}}
	(&Manager{}).mergeResumedProfileLocked(state, domain.Snapshot{ID: "profile", Version: 9, ControlsIntroAck: &at})
	if state.profile.Version != 10 || state.profile.ControlsIntroAck == nil {
		t.Fatalf("metadata merge changed economic snapshot: %+v", state.profile)
	}
}
