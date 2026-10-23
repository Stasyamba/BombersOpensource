package match

import (
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

func TestDeathWitnessRejectsAliveForeignAndNonordinaryWithoutForfeit(t *testing.T) {
	for _, test := range []struct {
		cause   round.EliminationCause
		session string
		want    bool
	}{
		{"", "original", false}, {round.NormalDeath, "original", true}, {round.TechnicalTimeout, "original", false}, {round.VoluntaryLeave, "original", false}, {round.NormalDeath, "foreign", false},
	} {
		actor := contentActor(t)
		now := time.Now()
		actor.bindSessions([]session.ActorBinding{{SessionID: "original", ProfileID: "a", Deadline: session.NewDeadlineHandle(now.Add(time.Minute))}}, now)
		actor.state.NowUS = 1000
		for i := range actor.state.Round.Participants {
			if actor.state.Round.Participants[i].ID == "a" {
				if test.cause != "" {
					actor.state.Round.Participants[i].Status = round.Defeat
				}
				actor.state.Round.Participants[i].EliminationCause = test.cause
				actor.state.Round.Participants[i].EliminationBatchID = actor.state.Scope.MatchID + "/" + actor.state.Scope.RoundID + "/result/1000"
			}
		}
		ack := make(chan DeathWitness, 1)
		request := &forfeitRequestState{}
		request.value.Store(forfeitQueued)
		actor.handleControlAt(actorControl{profileID: "a", sessionID: test.session, death: ack, state: request}, now)
		value := <-ack
		if value.Ordinary != test.want {
			t.Fatalf("cause=%s/session=%s: %+v", test.cause, test.session, value)
		}
		if len(actor.pendingForfeits) != 0 {
			t.Fatal("witness changed outcome")
		}
	}
}
