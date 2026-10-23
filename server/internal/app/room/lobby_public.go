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
	current, ok := a.rooms.Current(login.Profile.ID)
	if !ok {
		return app.ErrRoomRequired
	}
	if login.Profile.IsBot && current.Kind != "quick" {
		return app.ErrRoomKind
	}
	if current.Kind == "quick" {
		if !a.LockLobby(ctx) {
			return app.ErrBusy
		}
		_, ready := a.attemptLocked(current.ID).ready[login.Profile.ID]
		a.mu.Unlock()
		if ready {
			return nil
		}
		return app.ErrRoomKind
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	attempt := a.attemptLocked(current.ID)
	profile, err := a.readProfile(ctx, login.Profile.ID)
	if err == nil {
		err = a.readyProfileLocked(ctx, attempt, profile)
	}
	a.mu.Unlock()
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
