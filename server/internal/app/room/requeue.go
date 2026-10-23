package room

import (
	"context"
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/requeue"
)

func (a *Coordinator) ReleaseQuick(ctx context.Context, token []byte, command app.ReleaseQuickCommand) error {
	identity, err := a.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return app.SessionFailure(err)
	}
	if a.requeue == nil {
		return app.ErrRoomUnavailable
	}
	in := requeue.Input{ProfileID: identity.ProfileID, SessionID: identity.SessionID, RoomID: command.RoomID, MatchID: command.MatchID, ReleaseID: command.ReleaseID, Generation: a.owner.Snapshot().Generation}
	resolved, err := a.requeue.Resolved(ctx, in)
	if errors.Is(err, requeue.ErrTerminal) {
		err = a.requeue.Release(ctx, in, a.clock.Now())
		resolved = err == nil
	}
	if errors.Is(err, requeue.ErrRejected) {
		return app.ErrQuickStale
	}
	if err != nil {
		return app.ErrRoomUnavailable
	}
	if !resolved {
		if !a.LockLobby(ctx) {
			return app.ErrBusy
		}
		current, present := a.rooms.Current(identity.ProfileID)
		attempt := a.attempts[command.RoomID]
		if !present || current.ID != command.RoomID || current.Kind != "quick" || attempt == nil || attempt.matchID != command.MatchID || attempt.actor == nil {
			a.mu.Unlock()
			return app.ErrQuickStale
		}
		actor := attempt.actor
		ready, ok := attempt.ready[identity.ProfileID]
		a.mu.Unlock()
		if !ok {
			return app.ErrQuickStale
		}
		witness, witnessErr := actor.OrdinaryDeath(ctx, identity.ProfileID, identity.SessionID)
		if witnessErr != nil {
			// The old actor may have completed between admission and the mailbox.
			_, terminalErr := a.requeue.Resolved(ctx, in)
			if !errors.Is(terminalErr, requeue.ErrTerminal) {
				return app.ErrMatchBusy
			}
			if err = a.requeue.Release(ctx, in, a.clock.Now()); err != nil {
				return app.ErrRoomUnavailable
			}
		} else {
			if !witness.Ordinary || witness.MatchID != command.MatchID {
				return app.ErrQuickStale
			}
			in.ReadyRevision = ready.revision
			in.EliminatedAtMS = witness.EliminatedAtMS
			if err = a.requeue.Release(ctx, in, a.clock.Now()); err != nil {
				return app.ErrRoomUnavailable
			}
		}
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	defer a.mu.Unlock()
	current, present := a.rooms.Current(identity.ProfileID)
	if !present || current.ID != command.RoomID {
		return nil
	} // Never detach a newer participation.
	attempt := a.attempts[command.RoomID]
	if attempt == nil || attempt.matchID != command.MatchID {
		return nil
	}
	// Atomically revoke the old owner's Attach/register admission before
	// observing its controller. The new participation is not yet published.
	if attempt.actor != nil {
		attempt.actor.RevokeParticipation(identity.ProfileID, identity.SessionID)
	}
	epoch := a.sessions.ControllerEpoch(identity.SessionID)
	if q := a.quickByProfile[identity.ProfileID]; q != nil {
		if q.roomID != command.RoomID && q.terminalPending == "" {
			return app.ErrQuickStale
		}
		a.terminalQuickProfileLocked(identity.ProfileID, "cancelled")
		if a.quickByProfile[identity.ProfileID] != nil {
			return app.ErrRoomUnavailable
		}
	}
	if epoch != 0 {
		if err = a.sessions.Detach(ctx, session.Connection{SessionID: identity.SessionID, Epoch: epoch}); err != nil && a.sessions.ControllerEpoch(identity.SessionID) != 0 {
			return app.SessionFailure(err)
		}
	}
	a.rooms.LeaveProfile(identity.ProfileID)
	a.membershipChangedLocked(command.RoomID)
	return nil
}
