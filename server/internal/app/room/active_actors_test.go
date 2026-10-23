package room

import (
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
)

func TestActiveActorIndexRemovesOnlyThePublishedActor(t *testing.T) {
	index := newActiveActorIndex()
	first, second := &match.Owner{}, &match.Owner{}
	index.publish("room", first)
	index.remove("room", second)
	if got := index.get("room"); got != first {
		t.Fatalf("conditional removal lost published actor: %p", got)
	}
	index.remove("room", first)
	if got := index.get("room"); got != nil {
		t.Fatalf("removed actor=%p, want nil", got)
	}
}
