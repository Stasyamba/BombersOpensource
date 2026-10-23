package g06_test

import (
	"errors"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
)

// TestApplyMomentPublicContract proves that a consumer can use the component
// through only its value contract. G06-C turns this expected RED into behavior.
func TestApplyMomentPublicContract(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 20, MaxHealth: 20, Alive: true}}}
	got, result, err := damage.ApplyMoment(state, damage.Batch{
		AtUS: 1_000_000,
		Contacts: []damage.Contact{
			{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5},
			{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 15},
		},
	})
	if err != nil {
		t.Fatalf("ApplyMoment public contract error = %v", err)
	}
	if len(got.Heroes) != 1 || got.Heroes[0].Health != 5 || !got.Heroes[0].Alive || got.Heroes[0].InvulnerableUntilUS != 4_000_000 {
		t.Fatalf("public state = %+v, want surviving hero at 5 with immunity to 4000000us", got)
	}
	if len(result.Deaths) != 0 {
		t.Fatalf("public deaths = %v, want none", result.Deaths)
	}
}

func TestApplyMomentPublicContractRejectsEarlierMoment(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}, AppliedThroughUS: 2_000_000, HasAppliedMoment: true}
	_, _, err := damage.ApplyMoment(state, damage.Batch{AtUS: 1_999_999})
	if !errors.Is(err, damage.ErrOutOfOrder) {
		t.Fatalf("earlier moment error = %v, want ErrOutOfOrder", err)
	}
}
