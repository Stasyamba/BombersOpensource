package game_test

import (
	"errors"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
)

func TestResultMomentUS_ExactProducerIdentityAndBounds(t *testing.T) {
	scope := game.Scope{MatchID: "match", RoundID: "round"}
	for _, tc := range []struct {
		name    string
		id      string
		now     int64
		want    int64
		invalid bool
	}{
		{name: "zero is valid", id: "match/round/result/0", now: 0, want: 0},
		{name: "earlier death than trailing step", id: "match/round/result/40000000", now: 70_000_000, want: 40_000_000},
		{name: "other match", id: "other/round/result/40000000", now: 70_000_000, invalid: true},
		{name: "other round", id: "match/other/result/40000000", now: 70_000_000, invalid: true},
		{name: "other event", id: "match/round/pickup/40000000", now: 70_000_000, invalid: true},
		{name: "overflow", id: "match/round/result/9223372036854775808", now: 70_000_000, invalid: true},
		{name: "future", id: "match/round/result/70000001", now: 70_000_000, invalid: true},
		{name: "noncanonical", id: "match/round/result/040000000", now: 70_000_000, invalid: true},
		{name: "empty", id: "", now: 70_000_000, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := game.ResultMomentUS(scope, tc.id, tc.now)
			if tc.invalid {
				if !errors.Is(err, game.ErrInvalidResultMoment) {
					t.Fatalf("moment=%d err=%v", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("moment=%d err=%v, want %d", got, err, tc.want)
			}
		})
	}
}
