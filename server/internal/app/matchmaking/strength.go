package matchmaking

import (
	"math"
	"sort"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

type Record struct{ Played, Wins int }
type Strength struct {
	Skill, Uncertainty float64
	Gear               int
	Level              int
}

// Estimate uses observed ordinary PvP results with a symmetric prior. Kit is
// a coarse catalog-derived comparison, not a claim that profile level or a
// purchased item measures player skill.
func Estimate(p domain.Snapshot, record Record, manifest catalog.Manifest) Strength {
	played, wins := max(0, record.Played), max(0, record.Wins)
	if wins > played {
		wins = played
	}
	alpha, beta := float64(wins+2), float64(played-wins+2)
	total := alpha + beta
	skill := alpha / total
	uncertainty := math.Sqrt(alpha * beta / (total * total * (total + 1)))
	gear := 0
	for _, c := range manifest.Characters {
		if c.Code == p.SelectedCharacterCode {
			gear = c.MaxHealth/5 + c.BaseBombCapacity*2 + c.BaseBombRangeCells*2 + c.SpeedMilliCellsPerSecond/1000
			break
		}
	}
	for _, item := range p.OwnedItems {
		if item.OwnedUses <= 0 {
			continue
		}
		for _, catalogItem := range manifest.Items {
			if catalogItem.Code == item.Code {
				gear += min(int(item.OwnedUses), 2) * max(1, catalogItem.PriceGold/100)
				break
			}
		}
	}
	return Strength{Skill: skill, Uncertainty: uncertainty, Gear: gear, Level: int(p.Level)}
}

func Compatible(left, right Strength) bool {
	if abs(left.Gear-right.Gear) > 6+int(8*(left.Uncertainty+right.Uncertainty)) {
		return false
	}
	return math.Abs(left.Skill-right.Skill) <= 0.18+2*(left.Uncertainty+right.Uncertainty)
}

func Distance(left, right Strength) float64 {
	return 4*math.Abs(left.Skill-right.Skill) + float64(abs(left.Gear-right.Gear))/8 + float64(abs(left.Level-right.Level))/10
}
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ChooseSuitable checks outcome evidence and kit before fullness/FIFO.
func ChooseSuitable(candidates []Candidate, entrant Strength) (string, bool) {
	eligible := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if !c.Waiting || c.Members == 0 || c.Members >= c.Capacity || c.Capacity > 4 || c.Capacity < 2 {
			continue
		}
		fits := true
		for _, other := range c.Strengths {
			if !Compatible(entrant, other) {
				fits = false
				break
			}
		}
		if fits {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 {
		return "", false
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].ReadyParticipants != eligible[j].ReadyParticipants {
			return eligible[i].ReadyParticipants > eligible[j].ReadyParticipants
		}
		if !eligible[i].OpenedAt.Equal(eligible[j].OpenedAt) {
			return eligible[i].OpenedAt.Before(eligible[j].OpenedAt)
		}
		return eligible[i].ID < eligible[j].ID
	})
	return eligible[0].ID, true
}
