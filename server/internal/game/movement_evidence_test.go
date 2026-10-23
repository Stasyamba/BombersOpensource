package game_test

import (
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

func TestStepExportsAppliedMovementWithAbsoluteWorldTimes(t *testing.T) {
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Players[0].Movement.Held = []geometry.Direction{geometry.Right}
	result, err := game.Step(game.Request{State: state, UntilUS: 25_000})
	if err != nil {
		t.Fatal(err)
	}
	if !result.AppliedMovement.Complete || len(result.AppliedMovement.Segments) == 0 {
		t.Fatalf("evidence=%+v", result.AppliedMovement)
	}
	segment := result.AppliedMovement.Segments[0]
	if segment.PlayerID != "anna" || segment.FromUS != 0 || segment.ToUS != 25_000 || segment.From != (geometry.Point{}) || segment.To.X <= 0 || segment.To.Y != 0 {
		t.Fatalf("segment=%+v", segment)
	}
}
