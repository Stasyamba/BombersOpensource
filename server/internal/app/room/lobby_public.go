package room

import (
	"context"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

var _ app.Lobby = (*Coordinator)(nil)

func (a *Coordinator) ReadyProfile(ctx context.Context, token []byte) error {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.SessionFailure(err)
	}
	current, ok := a.rooms.Membership(login.Profile.ID)
	if !ok {
		return app.ErrRoomRequired
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	defer a.mu.Unlock()
	latest, present := a.rooms.Membership(login.Profile.ID)
	if !present || latest != current {
		return app.ErrRoomRequired
	}
	if _, err := a.sessions.ResumeIdentity(ctx, login.Token); err != nil {
		return app.SessionFailure(err)
	}
	if latest.Kind == "quick" {
		if attempt := a.attempts[latest.RoomID]; attempt != nil {
			if _, ready := attempt.ready[login.Profile.ID]; ready {
				return nil
			}
		}
		return app.ErrRoomKind
	}
	if login.Profile.IsBot {
		return app.ErrRoomKind
	}
	attempt := a.attemptLocked(current.RoomID)
	profile, err := a.readProfile(ctx, login.Profile.ID)
	if err == nil {
		err = a.readyProfileLocked(ctx, attempt, profile)
	}
	return app.ReadyFailure(err)
}

func (a *Coordinator) SelectArena(ctx context.Context, token []byte, code string) (string, error) {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return "", app.SessionFailure(err)
	}
	current, ok := a.rooms.Current(login.Profile.ID)
	if !ok {
		return "", app.ErrRoomRequired
	}
	if login.Profile.IsBot {
		return "", app.ErrRoomKind
	}
	if current.Kind == "quick" {
		return "", app.ErrRoomKind
	}
	arena, ok := a.release.Map(code)
	if !ok || arena.LocationCode != current.LocationCode {
		return "", app.ErrArenaUnavailable
	}
	if !a.LockLobby(ctx) {
		return "", app.ErrBusy
	}
	defer a.mu.Unlock()
	latest, present := a.rooms.Current(login.Profile.ID)
	if !present || latest.ID != current.ID {
		return "", app.ErrRoomRequired
	}
	if arena.LocationCode != latest.LocationCode {
		return "", app.ErrArenaUnavailable
	}
	attempt := a.attemptLocked(current.ID)
	if len(attempt.ready) != 0 || attempt.phase == "playing" {
		return "", app.ErrArenaLocked
	}
	attempt.arenaCode = code
	return code, nil
}
