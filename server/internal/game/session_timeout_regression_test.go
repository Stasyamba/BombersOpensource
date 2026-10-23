package game_test

import (
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

func TestSessionTimeoutActuallyEliminatesPlayers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ids    []string
		winner string
	}{
		{"single", []string{"anna"}, "boris"},
		{"simultaneous", []string{"anna", "boris"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			facts := game.ExternalFacts{}
			for _, id := range tc.ids {
				facts.SessionTimeouts = append(facts.SessionTimeouts, game.SessionTimeout{PlayerID: id, AtUS: 10_000})
			}
			got, err := game.Step(game.Request{State: state, UntilUS: 25_000, External: facts})
			if err != nil {
				t.Fatal(err)
			}
			if got.State.Round.Result.Status != round.Finished || got.State.Round.Result.WinnerID != tc.winner {
				t.Fatalf("timeout result = %+v", got.State.Round.Result)
			}
			for _, p := range got.State.Round.Participants {
				if p.ID == tc.winner {
					continue
				}
				if p.AwardedXP != 0 || p.EliminationCause != round.TechnicalTimeout {
					t.Fatalf("technical defeat = %+v", p)
				}
			}
			if len(got.Intents) != 1 || got.Intents[0].Kind != game.IntentRoundResult {
				t.Fatalf("terminal persistence intent = %+v", got.Intents)
			}
		})
	}
}

func TestVoluntaryLeaveIsNotReportedAsTechnicalDefeat(t *testing.T) {
	state := canonicalState(t)
	got, err := game.Step(game.Request{State: state, UntilUS: 25_000, External: game.ExternalFacts{
		VoluntaryLeaves: []game.VoluntaryLeave{{PlayerID: "anna", AtUS: 10_000}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, participant := range got.State.Round.Participants {
		if participant.ID != "anna" {
			continue
		}
		if participant.EliminationCause != round.VoluntaryLeave || participant.Status != round.Defeat || participant.AwardedXP != 0 {
			t.Fatalf("voluntary leave=%+v, want ordinary defeat cause and zero XP", participant)
		}
		return
	}
	t.Fatal("voluntary leaver missing from result")
}
