// Package progression calculates experience and level awards.
package progression

import (
	"errors"
	"math"
	"sort"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

var (
	ErrInvalidInput = errors.New("progression input is invalid")
)

// Profile is the durable progression portion of one profile. Level is the
// previously earned level and must never be recomputed downward from a later
// catalog release.
type Profile struct {
	Experience int64
	Level      int
}

// OutcomeKind distinguishes result facts already resolved by the world/result
// owner. D08 does not decide which elimination cause wins inside a batch.
type OutcomeKind string

const (
	Ordinary                 OutcomeKind = "ordinary"
	TechnicalDefeat          OutcomeKind = "technical_defeat"
	VoluntaryLeave           OutcomeKind = "voluntary_leave"
	UnrecoverableGameFailure OutcomeKind = "unrecoverable_game_failure"
	SimultaneousFinalDefeat  OutcomeKind = "simultaneous_final_defeat"
)

// MatchOutcome is the closed result fact used only to map a place range to
// the accepted F04 reward table. For ordinary shared places the lowest payout
// in the range is selected.
type MatchOutcome struct {
	Kind OutcomeKind
	From int
	To   int
}

// LevelAward is the one-time durable award for a newly crossed catalog level.
type LevelAward struct {
	Level         int
	Gold          int64
	MinimumEnergy int64
}

// Calculation is D08's pure result. AwardedXP is supplied by the already
// resolved match result; D08 neither owns match lifecycle nor invents XP rules.
type Calculation struct {
	AwardedXP  int64
	Experience int64
	Level      int
	Awards     []LevelAward
}

// XPForOutcome maps an accepted result fact to the immutable catalog reward
// values.
func XPForOutcome(outcome MatchOutcome, rewards catalog.MatchRewards) (int64, error) {
	switch outcome.Kind {
	case TechnicalDefeat, VoluntaryLeave, UnrecoverableGameFailure:
		return 0, nil
	case SimultaneousFinalDefeat:
		return int64(rewards.SimultaneousFinalDefeat), nil
	case Ordinary:
		if outcome.From < 1 || outcome.To < outcome.From || outcome.To > 4 {
			return 0, ErrInvalidInput
		}
		switch outcome.To {
		case 1:
			return int64(rewards.Winner), nil
		case 2:
			return int64(rewards.Second), nil
		case 3:
			return int64(rewards.Third), nil
		case 4:
			return int64(rewards.Fourth), nil
		}
	}
	return 0, ErrInvalidInput
}

// ApplyXP adds caller-owned awarded XP and returns the no-downgrade level plus
// every first-time crossed level award.
func ApplyXP(profile Profile, awardedXP int64, levels []catalog.Level) (Calculation, error) {
	if profile.Experience < 0 || profile.Level < 1 || awardedXP < 0 || awardedXP > math.MaxInt64-profile.Experience {
		return Calculation{}, ErrInvalidInput
	}

	experience := profile.Experience + awardedXP
	ordered := append([]catalog.Level(nil), levels...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Number < ordered[j].Number })

	result := Calculation{AwardedXP: awardedXP, Experience: experience, Level: profile.Level}
	seen := make(map[int]struct{}, len(ordered))
	for _, level := range ordered {
		if level.Number < 1 || level.RequiredXP < 0 || level.RewardGold < 0 || level.MinimumEnergy < 0 {
			return Calculation{}, ErrInvalidInput
		}
		if _, duplicate := seen[level.Number]; duplicate {
			return Calculation{}, ErrInvalidInput
		}
		seen[level.Number] = struct{}{}
		if level.Number > profile.Level && experience >= int64(level.RequiredXP) {
			if level.Number > result.Level {
				result.Level = level.Number
			}
			if level.Number >= 2 {
				result.Awards = append(result.Awards, LevelAward{
					Level:         level.Number,
					Gold:          int64(level.RewardGold),
					MinimumEnergy: int64(level.MinimumEnergy),
				})
			}
		}
	}
	return result, nil
}
