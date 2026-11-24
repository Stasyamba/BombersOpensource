package match

import (
	"os"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestNewWorld_UsesAcceptedG13Aggregate(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../../.."))
	if err != nil {
		t.Fatal(err)
	}
	profiles := []domainprofile.Snapshot{{ID: "a", SelectedCharacterCode: "joe", Version: 1}, {ID: "b", SelectedCharacterCode: "joe", Version: 1}}
	state, err := newWorld(release, "match-1", profiles)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := game.Step(game.Request{State: state, UntilUS: 25_000}); err != nil {
		t.Fatalf("G13 step: %v", err)
	}
}

func TestCanonicalActorOwnershipGuardIsIrreversible(t *testing.T) {
	now := time.Now().UTC()
	state := ownership.ReadyState{Generation: 1, Ready: true, LastProof: now}
	actor := &Owner{owner: ownership.StaticView(state), subscriptions: map[string]map[*subscription]struct{}{}, lost: make(chan struct{}, 1)}
	if !actor.guard(now) {
		t.Fatal("fresh ownership must advance")
	}
	state.LastProof = now.Add(-ownership.MaximumProofAge - time.Nanosecond)
	actor.owner = ownership.StaticView(state)
	if actor.guard(now) {
		t.Fatal("stale ownership must stop")
	}
	select {
	case <-actor.lost:
	default:
		t.Fatal("stale ownership must publish lifecycle event")
	}
	state.LastProof = now
	actor.owner = ownership.StaticView(state)
	if actor.guard(now) {
		t.Fatal("stopped actor must not resume")
	}
}

func TestActorInputIDsSortNumericallyAcrossDigitBoundary(t *testing.T) {
	if fmtID(9) >= fmtID(10) {
		t.Fatalf("IDs must preserve input order: %q %q", fmtID(9), fmtID(10))
	}
}

func TestEquipmentMineReceiptIsPrivateToVictim(t *testing.T) {
	actor := contentActor(t)
	actor.state.Players[0].MineTriggers = 3
	if actor.equipmentFor("a").MineTriggers != 3 || actor.equipmentFor("b").MineTriggers != 0 {
		t.Fatal("mine trigger receipt must only reach the affected player")
	}
}

func TestFireSpritesUseRetainedOriginAndRayCaps(t *testing.T) {
	items := fireFacts([]game.ActiveFire{{Origin: geometry.Cell{Col: 1, Row: 1}, Cells: []geometry.Cell{{Col: 1, Row: 1}, {Col: 1, Row: 0}, {Col: 1, Row: 2}, {Col: 1, Row: 3}, {Col: 0, Row: 1}, {Col: 2, Row: 1}, {Col: 3, Row: 1}}}})
	wantContinues := map[[2]int]bool{{1, 1}: false, {1, 0}: false, {1, 2}: true, {1, 3}: false, {0, 1}: false, {2, 1}: true, {3, 1}: false}
	if len(items) != len(wantContinues) {
		t.Fatalf("facts=%d want=%d", len(items), len(wantContinues))
	}
	seen := make(map[[2]int]bool, len(items))
	for _, item := range items {
		key := [2]int{item.X, item.Y}
		want, found := wantContinues[key]
		if !found || seen[key] || item.OriginX != 1 || item.OriginY != 1 || item.Continues != want {
			t.Fatalf("fire fact=%+v", item)
		}
		seen[key] = true
	}
}

func TestCanonicalActor_StaleScheduledTickCannotBypassCurrentOwnershipProof(t *testing.T) {
	actor := contentActor(t)
	scheduled := time.Now().Add(-ownership.MaximumProofAge - time.Millisecond)
	// At the stale scheduler timestamp this proof would still be valid. The
	// runtime entrypoint must instead sample wall time when it actually runs.
	actor.owner = ownership.StaticView(ownership.ReadyState{Generation: 1, Ready: true, LastProof: scheduled})
	before := actor.state.NowUS
	actor.stepScheduled(scheduled)
	if actor.state.NowUS != before || !actor.closed {
		t.Fatalf("stale scheduled tick advanced=%d->%d closed=%t", before, actor.state.NowUS, actor.closed)
	}
	select {
	case <-actor.lost:
	default:
		t.Fatal("current expired proof did not revoke the actor")
	}
}
