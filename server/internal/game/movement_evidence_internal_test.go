package game

import (
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
)

func TestAppendMovementEvidenceCapsExactAppliedSegments(t *testing.T) {
	evidence := MovementEvidence{Complete: true}
	observations := make([]movementObservation, MaxMovementEvidenceSegments+1)
	for index := range observations {
		observations[index] = movementObservation{PlayerID: "anna", Segment: movement.Segment{FromUS: int64(index), ToUS: int64(index + 1), From: geometry.Point{X: int64(index)}, To: geometry.Point{X: int64(index + 1)}}}
	}
	appendMovementEvidence(&evidence, 10, observations)
	if evidence.Complete || len(evidence.Segments) != MaxMovementEvidenceSegments {
		t.Fatalf("evidence=%+v", evidence)
	}
	if first, last := evidence.Segments[0], evidence.Segments[len(evidence.Segments)-1]; first.FromUS != 10 || last.ToUS != int64(MaxMovementEvidenceSegments)+10 {
		t.Fatalf("bounds first=%+v last=%+v", first, last)
	}
}
