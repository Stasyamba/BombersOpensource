package room

import (
	"context"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
)

var _ app.MatchGateway = (*Coordinator)(nil)

type matchAdmission struct {
	coordinator *Coordinator
	identity    session.SessionIdentity
	owner       *match.Owner
}

func (a *Coordinator) AuthorizeMatch(ctx context.Context, token []byte) (app.MatchAdmission, error) {
	identity, err := a.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return nil, app.SessionFailure(err)
	}
	current, occupied := a.rooms.Current(identity.ProfileID)
	if !occupied {
		return nil, app.ErrMatchNotParticipant
	}
	owner := a.activeActors.get(current.ID)
	if owner == nil || !owner.Authorizes(identity.ProfileID, identity.SessionID) {
		return nil, app.ErrMatchNotParticipant
	}
	return &matchAdmission{coordinator: a, identity: identity, owner: owner}, nil
}

func (a *matchAdmission) ConnectMatch(ctx context.Context) (app.MatchConnection, error) {
	return a.owner.Connect(ctx, a.coordinator.sessions, a.identity)
}
