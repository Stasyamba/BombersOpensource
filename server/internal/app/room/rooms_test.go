package room

import (
	"errors"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

type terminalVersionReaderFunc func(string) (int64, error)

func (read terminalVersionReaderFunc) profileVersion(id string) (int64, error) { return read(id) }

func TestTerminalParticipants_ExactDeathAndWinnerMoments(t *testing.T) {
	state := game.World{Scope: game.Scope{MatchID: "match", RoundID: "round"}, NowUS: 80_000_000, Round: round.State{Result: round.Result{Status: round.Finished, WinnerID: "winner"}, Participants: []round.Participant{
		{ID: "first", Status: round.Defeat, Place: round.PlaceRange{From: 3, To: 3}, EliminationCause: round.NormalDeath, EliminationBatchID: "match/round/result/40000000"},
		{ID: "second", Status: round.Defeat, Place: round.PlaceRange{From: 2, To: 2}, EliminationCause: round.NormalDeath, EliminationBatchID: "match/round/result/70000000"},
		{ID: "winner", Status: round.Winner, Place: round.PlaceRange{From: 1, To: 1}},
	}}}
	read := terminalVersionReaderFunc(func(string) (int64, error) { return 1, nil })
	got, err := terminalParticipants(read, state, map[string]int{"first": 1, "second": 1, "winner": 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].AliveCombatUS != 40_000_000 || got[1].AliveCombatUS != 70_000_000 || got[2].AliveCombatUS != 70_000_000 {
		t.Fatalf("alive moments=%+v", got)
	}

	state.Round.Participants[0].EliminationBatchID = "other/round/result/40000000"
	if _, err := terminalParticipants(read, state, nil); !errors.Is(err, game.ErrInvalidResultMoment) {
		t.Fatalf("foreign batch error=%v", err)
	}
	state.Round.Participants[0].EliminationBatchID = "match/round/result/40000000"
	readFailure := errors.New("temporary version read")
	if _, err := terminalParticipants(terminalVersionReaderFunc(func(string) (int64, error) { return 0, readFailure }), state, nil); !errors.Is(err, readFailure) || errors.Is(err, game.ErrInvalidResultMoment) {
		t.Fatalf("version error=%v", err)
	}
}
