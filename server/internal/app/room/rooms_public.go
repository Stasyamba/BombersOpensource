package room

import (
	"context"
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	lobbyroom "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
)

var _ app.Rooms = (*Coordinator)(nil)

func (a *Coordinator) ListRooms(ctx context.Context, token []byte) ([]app.Room, error) {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return nil, app.SessionFailure(err)
	}
	listed, err := a.rooms.List(ctx, login.Token)
	if err != nil {
		return nil, app.RoomFailure(err)
	}
	if !a.LockLobby(ctx) {
		return nil, app.ErrBusy
	}
	defer a.mu.Unlock()
	out := make([]app.Room, 0, len(listed))
	for _, value := range listed {
		out = append(out, a.roomPublicProjection(value, a.attemptLocked(value.ID).arenaCode))
	}
	return out, nil
}

func (a *Coordinator) CreateRoom(ctx context.Context, token []byte, command app.CreateRoomCommand) (app.Room, error) {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.Room{}, app.SessionFailure(err)
	}
	if command.Capacity == 0 {
		command.Capacity = 4
	}
	if !a.LockLobby(ctx) {
		return app.Room{}, app.ErrBusy
	}
	defer a.mu.Unlock()
	value, err := a.rooms.Create(ctx, login.Token, lobbyroom.CreateRequest{Title: command.Title, LocationCode: command.LocationCode, Private: command.Private, Password: command.Password, Capacity: command.Capacity})
	if err != nil {
		return app.Room{}, app.RoomFailure(err)
	}
	a.membershipChangedLocked(value.ID)
	return a.roomPublicProjection(value, a.attemptLocked(value.ID).arenaCode), nil
}

func (a *Coordinator) PreviewInvitation(token string) (app.RoomInvitationPreview, error) {
	value, err := a.rooms.PreviewInvitation(token)
	if err != nil {
		return app.RoomInvitationPreview{}, app.RoomFailure(err)
	}
	return app.RoomInvitationPreview{Title: value.Title, ShortCode: value.ShortCode, LocationCode: value.LocationCode}, nil
}

func (a *Coordinator) JoinRoom(ctx context.Context, token []byte, command app.JoinRoomCommand) error {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.SessionFailure(err)
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	defer a.mu.Unlock()
	before, alreadyMember := a.rooms.Current(login.Profile.ID)
	var value lobbyroom.RoomView
	if command.InviteToken != "" {
		if command.RoomID != "" || command.Password != "" {
			return app.ErrRoomInvalid
		}
		if quick := a.quickByProfile[login.Profile.ID]; quick != nil && (quick.status != "failed" || quick.terminalPending != "") {
			return app.ErrRoomSessionActive
		}
		value, err = a.rooms.JoinInvitation(ctx, login.Token, command.InviteToken)
	} else {
		value, err = a.rooms.Join(ctx, login.Token, command.RoomID, command.Password)
	}
	if err == nil && (!alreadyMember || before.ID != value.ID || before.Revision != value.Revision) {
		a.membershipChangedLocked(value.ID)
	}
	return app.RoomFailure(err)
}

func (a *Coordinator) LeaveRoom(ctx context.Context, token []byte, forfeit bool) error {
	return a.LeaveRoomExpected(ctx, token, forfeit, "", "")
}

func (a *Coordinator) LeaveRoomExpected(ctx context.Context, token []byte, forfeit bool, expectedRoom, expectedMatch string) error {
	if forfeit {
		handled, err := a.leavePlayingProfileExpected(ctx, token, expectedRoom, expectedMatch)
		if handled {
			return err
		}
	}
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.SessionFailure(err)
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	if _, err := a.sessions.ResumeIdentity(ctx, token); err != nil {
		a.mu.Unlock()
		return app.SessionFailure(err)
	}
	current, ok := a.rooms.Current(login.Profile.ID)
	if !ok {
		a.mu.Unlock()
		return app.ErrRoomNotMember
	}
	attempt := a.attemptLocked(current.ID)
	if expectedRoom != "" && current.ID != expectedRoom || expectedMatch != "" && attempt.matchID != expectedMatch {
		a.mu.Unlock()
		return app.ErrQuickStale
	}
	if attempt.pendingStart != nil {
		a.mu.Unlock()
		return app.ErrBusy
	}
	if current.Kind == "quick" && !login.Profile.IsBot && attempt.phase != "playing" {
		a.mu.Unlock()
		return a.CancelQuick(ctx, token, "")
	}
	if attempt.phase == "playing" {
		a.mu.Unlock()
		return app.ErrForfeitRequired
	}
	actor := attempt.actor
	if actor != nil {
		if err := actor.SubmitForfeit(login.Profile.ID); err != nil {
			a.mu.Unlock()
			return err
		}
	} else if err := a.releaseBeforeLeaveLocked(ctx, current.ID, login.Profile.ID); err != nil {
		a.mu.Unlock()
		return app.ReadyFailure(err)
	}
	if err := a.rooms.Leave(ctx, login.Token, current.ID); err != nil {
		a.mu.Unlock()
		return app.RoomFailure(err)
	}
	if current.Kind == "quick" && attempt.phase == "playing" && !login.Profile.IsBot {
		a.terminalQuickProfileLocked(login.Profile.ID, "cancelled")
	}
	a.membershipChangedLocked(current.ID)
	a.mu.Unlock()
	return nil
}

func (a *Coordinator) leavePlayingProfileExpected(ctx context.Context, token []byte, expectedRoom, expectedMatch string) (bool, error) {
	identity, err := a.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return true, app.SessionFailure(err)
	}
	current, present := a.rooms.Current(identity.ProfileID)
	if !present {
		return false, nil
	}
	if expectedRoom != "" && current.ID != expectedRoom {
		return true, app.ErrQuickStale
	}
	actor := a.activeActors.get(current.ID)
	if actor != nil && expectedMatch != "" && actor.MatchID() != expectedMatch {
		return true, app.ErrQuickStale
	}
	if actor == nil {
		return false, nil
	}
	if !actor.Authorizes(identity.ProfileID, identity.SessionID) {
		return true, app.SessionFailure(session.ErrExpired)
	}
	ack, err := actor.RequestForfeit(ctx, identity.ProfileID, identity.SessionID)
	if err != nil {
		if errors.Is(err, match.ErrControlBusy) {
			return true, app.ErrMatchBusy
		}
		return true, app.SessionFailure(err)
	}
	switch ack {
	case match.ForfeitAccepted, match.ForfeitAlreadyAccepted:
		a.mu.Lock()
		_, sessionErr := a.sessions.ResumeIdentity(ctx, token)
		if latest, stillMember := a.rooms.Current(identity.ProfileID); sessionErr == nil && stillMember && latest.ID == current.ID {
			if attempt := a.attempts[current.ID]; forfeitCleanupMatches(attempt, actor) {
				actor.RevokeParticipation(identity.ProfileID, identity.SessionID)
				a.rooms.LeaveProfile(identity.ProfileID)
				a.terminalQuickProfileLocked(identity.ProfileID, "cancelled")
				a.membershipChangedLocked(current.ID)
			}
		}
		a.mu.Unlock()
		return true, nil
	case match.ForfeitExpired:
		return true, app.SessionFailure(session.ErrExpired)
	default:
		return true, app.ErrMatchBusy
	}
}
