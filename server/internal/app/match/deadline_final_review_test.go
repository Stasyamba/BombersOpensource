package match

import (
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

func TestFinalReviewCanonicalActor_GroupsEqualSessionDeadlines(t *testing.T) {
	actor := contentActor(t)
	epoch := time.Now()

	deadline := epoch.Add(time.Millisecond)
	actor.bindSessions([]session.ActorBinding{
		{SessionID: "session-a", ProfileID: "a", Deadline: session.NewDeadlineHandle(deadline)},
		{SessionID: "session-b", ProfileID: "b", Deadline: session.NewDeadlineHandle(deadline)},
	}, epoch)

	now := deadline
	actor.stepAt(now, now)
	if actor.state.NowUS != 1_000 {
		t.Fatalf("world at exact deadline = %d, want 1000", actor.state.NowUS)
	}
	if actor.state.Round.Result.Status != round.InProgress {
		t.Fatalf("round at exact deadline = %q, want in progress", actor.state.Round.Result.Status)
	}

	now = deadline.Add(time.Microsecond)
	actor.stepAt(now, now)
	if actor.state.NowUS != 1_001 {
		t.Fatalf("world after deadline = %d, want 1001", actor.state.NowUS)
	}
	if actor.state.Round.Result.Status != round.Finished || actor.state.Round.Result.WinnerID != "" {
		t.Fatalf("result = %+v, want simultaneous final defeat", actor.state.Round.Result)
	}

	var batchID string
	for _, participant := range actor.state.Round.Participants {
		if participant.EliminationCause != round.TechnicalTimeout {
			t.Errorf("%s cause = %q, want technical timeout", participant.ID, participant.EliminationCause)
		}
		if participant.Place != (round.PlaceRange{From: 1, To: 2}) {
			t.Errorf("%s place = %+v, want shared 1-2", participant.ID, participant.Place)
		}
		if participant.EliminationBatchID == "" {
			t.Errorf("%s has empty elimination batch", participant.ID)
		}
		if batchID == "" {
			batchID = participant.EliminationBatchID
		} else if participant.EliminationBatchID != batchID {
			t.Errorf("different batches: %q and %q", batchID, participant.EliminationBatchID)
		}
	}
}

func TestFinalReviewCanonicalActor_OrdersTimeoutAgainstBombPulse(t *testing.T) {
	for _, test := range []struct {
		name          string
		deadlineDelta time.Duration
		wantCause     round.EliminationCause
	}{
		{name: "same logical microsecond", deadlineDelta: 2_400*time.Millisecond - time.Microsecond, wantCause: round.TechnicalTimeout},
		{name: "deadline still active at bomb pulse", deadlineDelta: 2_400 * time.Millisecond, wantCause: round.NormalDeath},
	} {
		t.Run(test.name, func(t *testing.T) {
			actor := contentActor(t)
			epoch := time.Now()

			actor.bindSessions([]session.ActorBinding{
				{SessionID: "session-a", ProfileID: "a", Deadline: session.NewDeadlineHandle(epoch.Add(test.deadlineDelta))},
				{SessionID: "session-b", ProfileID: "b", Deadline: session.NewDeadlineHandle(epoch.Add(time.Hour))},
			}, epoch)

			actor.state.Players[0].Equipment.Hero.Health = 5
			actor.inputs <- input{profileID: "a", kind: "bomb", cursor: 1}

			for tick := 1; tick <= 96; tick++ {
				now := epoch.Add(time.Duration(tick) * 25 * time.Millisecond)
				actor.stepAt(now, now)
			}

			if actor.state.NowUS != 2_400_000 {
				t.Fatalf("world = %d, want bomb pulse at 2400000", actor.state.NowUS)
			}
			if cause := participantCause(actor, "a"); cause != test.wantCause {
				t.Fatalf("cause = %q, want %q", cause, test.wantCause)
			}
			if actor.state.Round.Result.WinnerID != "b" {
				t.Fatalf("winner = %q, want b", actor.state.Round.Result.WinnerID)
			}
		})
	}
}
