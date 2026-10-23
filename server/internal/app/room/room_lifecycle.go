package room

import (
	"context"
	"time"
)

func (a *Coordinator) expireLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-a.done:
			return
		case <-ticker.C:
		}
		expired, err := a.sessions.Expire(context.Background())
		for _, event := range expired {
			a.expireRoomMember(event.ProfileID)
		}
		if err != nil {
			continue
		}
		a.retryExpiredLobbyMembers()
	}
}

func (a *Coordinator) retryExpiredLobbyMembers() {
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	pending := make([]string, 0, len(a.pendingExpiry))
	for profileID := range a.pendingExpiry {
		pending = append(pending, profileID)
	}
	a.mu.Unlock()
	for _, profileID := range pending {
		a.expireRoomMember(profileID)
	}
}
func (a *Coordinator) expireRoomMember(profileID string) {
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	current, occupied := a.rooms.Current(profileID)
	if !occupied {
		a.terminalQuickProfileLocked(profileID, "cancelled")
		delete(a.pendingExpiry, profileID)
		a.mu.Unlock()
		return
	}
	attempt := a.attempts[current.ID]
	if attempt != nil && attempt.actor != nil {
		a.rooms.LeaveProfile(profileID)
		a.terminalQuickProfileLocked(profileID, "cancelled")
		delete(a.pendingExpiry, profileID)
		a.membershipChangedLocked(current.ID)
		a.mu.Unlock()
		return
	}
	if err := a.releaseBeforeLeaveLocked(context.Background(), current.ID, profileID); err != nil {
		a.pendingExpiry[profileID] = struct{}{}
		a.mu.Unlock()
		return
	}
	a.rooms.LeaveProfile(profileID)
	a.terminalQuickProfileLocked(profileID, "cancelled")
	delete(a.pendingExpiry, profileID)
	a.membershipChangedLocked(current.ID)
	a.mu.Unlock()
}
