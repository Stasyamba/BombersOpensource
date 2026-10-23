package match

import (
	"context"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

// DeathWitness is an immutable actor-owned fact, never a browser alive flag.
// The coordinator separately fences room kind, match identity and revision.
type DeathWitness struct {
	MatchID        string
	EliminatedAtMS int64
	Ordinary       bool
}

func (a *Owner) OrdinaryDeath(ctx context.Context, profileID, sessionID string) (DeathWitness, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ack := make(chan DeathWitness, 1)
	state := &forfeitRequestState{}
	state.value.Store(forfeitQueued)
	control := actorControl{profileID: profileID, sessionID: sessionID, death: ack, state: state}
	select {
	case a.controls <- control:
	case <-a.finished:
		return DeathWitness{}, session.ErrExpired
	case <-ctx.Done():
		return DeathWitness{}, ctx.Err()
	default:
		return DeathWitness{}, ErrControlBusy
	}
	select {
	case result := <-ack:
		return result, nil
	case <-ctx.Done():
		state.value.CompareAndSwap(forfeitQueued, forfeitCanceled)
		return DeathWitness{}, ctx.Err()
	case <-a.finished:
		return DeathWitness{}, session.ErrExpired
	}
}

func (a *Owner) ordinaryDeathAt(control actorControl, now time.Time) {
	result := DeathWitness{MatchID: a.matchID}
	if !a.closed && a.authorizes(control.profileID, control.sessionID) && a.guard(now) {
		for _, participant := range a.state.Round.Participants {
			if participant.ID != control.profileID || participant.EliminationCause != round.NormalDeath || participant.Status == round.Alive {
				continue
			}
			at, err := game.ResultMomentUS(a.state.Scope, participant.EliminationBatchID, a.state.NowUS)
			if err == nil {
				result.Ordinary = true
				result.EliminatedAtMS = at / 1000
			}
			break
		}
	}
	control.state.value.Store(forfeitCommitted)
	select {
	case control.death <- result:
	default:
	}
}
