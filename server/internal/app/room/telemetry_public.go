package room

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

func (a *Coordinator) AuthorizesTelemetry(identity app.TelemetryIdentity, matchID string) bool {
	current, present := a.rooms.Current(identity.ProfileID)
	if present {
		actor := a.activeActors.get(current.ID)
		if actor != nil && actor.MatchID() == matchID && actor.Authorizes(identity.ProfileID, identity.SessionID) {
			return true
		}
	}
	return false
}
