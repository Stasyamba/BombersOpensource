package app

import (
	"context"
	"crypto/subtle"
	"sync"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
)

const (
	recentTelemetryParticipationTTL = 120 * time.Second
	maxRecentTelemetryMatches       = 2048
)

type recentTelemetryParticipant struct {
	sessionID string
	expiresAt time.Time
}

// TelemetryHistory retains bounded authorization for traces arriving after a
// match ends. It contains no socket, archive or mutable world state.
type TelemetryHistory struct {
	mu     sync.RWMutex
	recent map[string]map[string]recentTelemetryParticipant
}

func NewTelemetryHistory() *TelemetryHistory {
	return &TelemetryHistory{recent: map[string]map[string]recentTelemetryParticipant{}}
}

func (a *TelemetryHistory) Remember(matchID string, bindings []session.ActorBinding) {
	if matchID == "" {
		return
	}
	expiresAt := time.Now().Add(recentTelemetryParticipationTTL)
	a.mu.Lock()
	for id, members := range a.recent {
		active := false
		for _, member := range members {
			if !time.Now().After(member.expiresAt) {
				active = true
				break
			}
		}
		if !active {
			delete(a.recent, id)
		}
	}
	if _, known := a.recent[matchID]; !known && len(a.recent) >= maxRecentTelemetryMatches {
		var oldestID string
		var oldest time.Time
		for id, members := range a.recent {
			for _, member := range members {
				if oldestID == "" || member.expiresAt.Before(oldest) {
					oldestID, oldest = id, member.expiresAt
				}
			}
		}
		delete(a.recent, oldestID)
	}
	participants := a.recent[matchID]
	if participants == nil {
		participants = map[string]recentTelemetryParticipant{}
		a.recent[matchID] = participants
	}
	for _, binding := range bindings {
		participants[binding.ProfileID] = recentTelemetryParticipant{sessionID: binding.SessionID, expiresAt: expiresAt}
	}
	a.mu.Unlock()
}

func (a *TelemetryHistory) Extend(matchID string) {
	expiresAt := time.Now().Add(recentTelemetryParticipationTTL)
	a.mu.Lock()
	for profileID, participant := range a.recent[matchID] {
		participant.expiresAt = expiresAt
		a.recent[matchID][profileID] = participant
	}
	a.mu.Unlock()
}

func (h *TelemetryHistory) allows(identity TelemetryIdentity, matchID string) bool {
	h.mu.RLock()
	participant, found := h.recent[matchID][identity.ProfileID]
	h.mu.RUnlock()
	return found && participant.sessionID == identity.SessionID && !time.Now().After(participant.expiresAt)
}

// TelemetryMatches reads current membership without owning the match.
type TelemetryMatches interface {
	AuthorizesTelemetry(TelemetryIdentity, string) bool
}

// TelemetryAccess checks session and participation facts. Transport supplies the
// parsed credentials, while bootstrap configures the diagnostics credential.
type TelemetryAccess struct {
	sessions         *session.Manager
	matches          TelemetryMatches
	history          *TelemetryHistory
	diagnosticsToken string
}

func NewTelemetryAccess(sessions *session.Manager, matches TelemetryMatches, history *TelemetryHistory, diagnosticsToken string) *TelemetryAccess {
	return &TelemetryAccess{sessions: sessions, matches: matches, history: history, diagnosticsToken: diagnosticsToken}
}

func (a *TelemetryAccess) TelemetryIdentity(ctx context.Context, token []byte) (TelemetryIdentity, error) {
	identity, err := a.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return TelemetryIdentity{}, err
	}
	return TelemetryIdentity{ProfileID: identity.ProfileID, SessionID: identity.SessionID}, nil
}

func (a *TelemetryAccess) AuthorizeTelemetry(identity TelemetryIdentity, matchID string) error {
	if matchID == "" || a.matches.AuthorizesTelemetry(identity, matchID) || a.history.allows(identity, matchID) {
		return nil
	}
	return session.ErrExpired
}

func (a *TelemetryAccess) AuthorizeDiagnostics(token string) error {
	if a.diagnosticsToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(a.diagnosticsToken)) != 1 {
		return session.ErrExpired
	}
	return nil
}
