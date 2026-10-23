// Package matchmaking holds the pure quick-play room and timer policy. It has
// no transport, persistence, or bot-client dependency.
package matchmaking

import (
	"sort"
	"time"
)

type Config struct {
	FirstBotDelay   time.Duration
	NextBotInterval time.Duration
	FallbackWait    time.Duration
	MaximumLevelGap int
}

func DefaultConfig() Config {
	return Config{FirstBotDelay: 5 * time.Second, NextBotInterval: 5 * time.Second, FallbackWait: 20 * time.Second, MaximumLevelGap: 3}
}

type Candidate struct {
	ID                string
	ReadyParticipants int
	Members           int
	Capacity          int
	LowestLevel       int
	HighestLevel      int
	Waiting           bool
	OpenedAt          time.Time
	Strengths         []Strength
}

// Choose returns the fullest eligible room. Stable ID ordering breaks ties;
// the registry uses immutable random IDs, so an explicit creation order can
// be substituted when the caller has it.
func Choose(candidates []Candidate, level int, maxGap int) (string, bool) {
	eligible := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if !c.Waiting || c.Members == 0 || c.Members >= c.Capacity || c.Capacity > 4 || c.Capacity < 2 {
			continue
		}
		low, high := c.LowestLevel, c.HighestLevel
		if level < low {
			low = level
		}
		if level > high {
			high = level
		}
		if high-low > maxGap {
			continue
		}
		eligible = append(eligible, c)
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

// DueBots is at most one even after a delayed tick. The caller advances
// nextDue from the actual assignment time, so a stalled loop cannot catch up
// by placing multiple bots in a burst.
func DueBots(now, nextDue time.Time, assigned, participants int) int {
	if participants >= 4 || assigned >= 3 || nextDue.IsZero() {
		return 0
	}
	if now.Before(nextDue) {
		return 0
	}
	return 1
}

func MayStart(now, openedAt time.Time, participants int, cfg Config) bool {
	return participants == 4 || participants >= 2 && !now.Before(openedAt.Add(cfg.FallbackWait))
}
