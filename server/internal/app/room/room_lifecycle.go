package room

import (
	"context"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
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
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		expired, _ := a.sessions.ExpireForLobby(ctx)
		cancel()
		for _, event := range expired {
			a.expireRoomMember(event)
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
	pending := make([]session.Expiration, 0, len(a.pendingExpiry))
	for _, event := range a.pendingExpiry {
		pending = append(pending, event)
	}
	a.mu.Unlock()
	for _, event := range pending {
		a.expireRoomMember(event)
	}
}
func (a *Coordinator) expireRoomMember(event session.Expiration) {
	profileID := event.ProfileID
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	current, occupied := a.rooms.Current(profileID)
	if !occupied {
		a.terminalQuickProfileLocked(profileID, "cancelled")
		delete(a.pendingExpiry, profileID)
		a.sessions.AcknowledgeLobbyExpiry(event)
		a.mu.Unlock()
		return
	}
	attempt := a.attempts[current.ID]
	if attempt != nil && attempt.actor != nil {
		a.rooms.LeaveProfile(profileID)
		a.terminalQuickProfileLocked(profileID, "cancelled")
		delete(a.pendingExpiry, profileID)
		a.membershipChangedLocked(current.ID)
		a.sessions.AcknowledgeLobbyExpiry(event)
		a.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	err := a.releaseBeforeLeaveLocked(ctx, current.ID, profileID)
	cancel()
	if err != nil {
		a.pendingExpiry[profileID] = event
		a.mu.Unlock()
		return
	}
	a.rooms.LeaveProfile(profileID)
	a.terminalQuickProfileLocked(profileID, "cancelled")
	delete(a.pendingExpiry, profileID)
	a.membershipChangedLocked(current.ID)
	a.sessions.AcknowledgeLobbyExpiry(event)
	a.mu.Unlock()
}
