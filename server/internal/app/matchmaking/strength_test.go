package matchmaking

import (
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestEstimateSeparatesObservedSkillFromKit(t *testing.T) {
	manifest := catalog.Manifest{Characters: []catalog.Character{{Code: "joe", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500}}, Items: []catalog.Item{{Code: "mine", PriceGold: 200}}}
	profile := domain.Snapshot{SelectedCharacterCode: "joe", Level: 1}
	unknown := Estimate(profile, Record{}, manifest)
	winner := Estimate(profile, Record{Played: 20, Wins: 18}, manifest)
	loser := Estimate(profile, Record{Played: 20, Wins: 2}, manifest)
	if !(winner.Skill > unknown.Skill && unknown.Skill > loser.Skill && winner.Uncertainty < unknown.Uncertainty) {
		t.Fatalf("observed skill did not change estimate: unknown=%+v winner=%+v loser=%+v", unknown, winner, loser)
	}
	profile.OwnedItems = []domain.OwnedItem{{Code: "mine", OwnedUses: 2}}
	geared := Estimate(profile, Record{}, manifest)
	if geared.Skill != unknown.Skill || geared.Gear <= unknown.Gear {
		t.Fatalf("kit purchase changed skill or no gear: base=%+v geared=%+v", unknown, geared)
	}
}

func TestChooseSuitableUsesEvidenceBeforeFullnessAndFIFO(t *testing.T) {
	entrant := Strength{Skill: .9, Uncertainty: .05, Gear: 8, Level: 2}
	bad := Strength{Skill: .1, Uncertainty: .05, Gear: 8, Level: 2}
	good := Strength{Skill: .85, Uncertainty: .05, Gear: 8, Level: 2}
	rooms := []Candidate{
		{ID: "fuller-bad", ReadyParticipants: 3, Members: 3, Capacity: 4, Waiting: true, Strengths: []Strength{bad}, OpenedAt: time.Unix(1, 0)},
		{ID: "newer-good", ReadyParticipants: 2, Members: 2, Capacity: 4, Waiting: true, Strengths: []Strength{good}, OpenedAt: time.Unix(3, 0)},
		{ID: "older-good", ReadyParticipants: 2, Members: 2, Capacity: 4, Waiting: true, Strengths: []Strength{good}, OpenedAt: time.Unix(2, 0)},
	}
	if got, ok := ChooseSuitable(rooms, entrant); !ok || got != "older-good" {
		t.Fatalf("chosen %q ok=%v", got, ok)
	}
}
