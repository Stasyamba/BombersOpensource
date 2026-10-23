package g04_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

func TestActivationContract_G04K03BMB09ForeignFireDoesNotChain(t *testing.T) {
	state := bomb.MatchState{
		Active: true,
		Owners: []bomb.Owner{{ID: "owner", Alive: true, Capacity: 1, AvailableCharges: 0}},
		Bombs:  []bomb.Bomb{{ID: "young", OwnerID: "owner", Cell: geometry.Cell{Col: 1}, PlacedAtUS: 0}},
	}

	next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{
		AtUS:             800_000,
		ForeignFireCells: []geometry.Cell{{Col: 1}},
	})
	if err != nil {
		t.Fatalf("Activate(foreign fire before readiness) error = %v, want accepted global impulse", err)
	}
	if len(explosions) != 0 {
		t.Errorf("foreign fire caused explosions %#v, want none before readiness", explosions)
	}
	if want := state.Bombs; !reflect.DeepEqual(next.Bombs, want) {
		t.Errorf("foreign fire retained bombs = %#v, want %#v", next.Bombs, want)
	}
}

func TestActivationContract_G04K03BMB06UsesPowerAtExplosion(t *testing.T) {
	state := bomb.MatchState{
		Active: true,
		Owners: []bomb.Owner{{ID: "owner", Alive: true, Capacity: 1, AvailableCharges: 0, PowerBoosts: 2}},
		Bombs:  []bomb.Bomb{{ID: "late-power", OwnerID: "owner", PlacedAtUS: 0}},
	}

	_, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: 2_400_000})
	if err != nil {
		t.Fatalf("Activate(late power) error = %v, want selected explosion", err)
	}
	want := []bomb.Explosion{{BombID: "late-power", OwnerID: "owner", Cell: geometry.Cell{}, ExplodedAtUS: 2_400_000, RangeCells: 3}}
	if !reflect.DeepEqual(explosions, want) {
		t.Errorf("Activate(late power) explosions = %#v, want %#v", explosions, want)
	}
}

func TestActivationContract_G04K01RejectsNonPulseWithoutSelectingBomb(t *testing.T) {
	state := bomb.MatchState{
		Active: true,
		Owners: []bomb.Owner{{ID: "owner", Alive: true, Capacity: 1, AvailableCharges: 0}},
		Bombs:  []bomb.Bomb{{ID: "ready-but-not-pulse", OwnerID: "owner", PlacedAtUS: 0}},
	}

	_, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: 2_000_000})
	if !errors.Is(err, bomb.ErrNotAtPulse) {
		t.Fatalf("Activate(2_000_000) error = %v, want ErrNotAtPulse", err)
	}
	if len(explosions) != 0 {
		t.Errorf("non-pulse activation selected %#v, want none", explosions)
	}
}
