// Package mine resolves the finite lifecycle events of placed contact mines.
//
// It is a prepared-data boundary: the caller supplies match-relative logical
// time, centre-entry observations, a ray reach, or match completion. It does
// not own movement, scheduling, randomness, damage batching, or inventory.
package mine

import (
	"errors"
	"sort"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

const ArmDelayUS int64 = 2_000_000

const DamageAmount = 15

var (
	ErrInvalidState = errors.New("mine: invalid state")
	ErrInvalidEvent = errors.New("mine: invalid event")
)

// Mine is one already-placed, still-active contact mine. Placement and item
// inventory consumption are outside this component.
type Mine struct {
	ID         string
	OwnerID    string
	Cell       geometry.Cell
	PlacedAtUS int64
}

// State is complete local mine state for one active match. Resolve returns a
// replacement value and never mutates Mines.
type State struct {
	Active bool
	Mines  []Mine
}

// EventKind selects one finite world fact to apply. Contact candidates and ray
// reach are supplied by G01/G05/G13; this package does not create them.
type EventKind string

const (
	EventContact    EventKind = "contact"
	EventRayReach   EventKind = "ray_reach"
	EventOwnerDeath EventKind = "owner_death"
	EventMatchEnd   EventKind = "match_end"
)

// Entry is an observed hero-centre entry. Position must resolve to the mine
// cell to be a contender; entering only a fire quarter-band is insufficient.
type Entry struct {
	HeroID      string
	Position    geometry.Point
	EnteredAtUS int64
}

// Event contains a complete finite set of candidate entries observed through
// AtUS for one mine. EnteredAtUS, rather than the later observation boundary,
// determines an entry's arming eligibility. TieDraw is caller-owned finite
// random data: tied real contenders are sorted by ID and selected at TieDraw
// modulo their count.
type Event struct {
	ID      string
	Kind    EventKind
	AtUS    int64
	MineID  string
	OwnerID string
	Entries []Entry
	TieDraw uint64
}

// OutcomeKind describes the single observable mine lifecycle event.
type OutcomeKind string

const (
	OutcomeTriggered      OutcomeKind = "triggered"
	OutcomeDestroyedByRay OutcomeKind = "destroyed_by_ray"
	OutcomeMatchCleaned   OutcomeKind = "match_cleaned"
)

// Outcome records a consumption without inventing a blast or inventory refund.
// RemovedMineIDs is used only by match cleanup and is sorted by mine ID.
type Outcome struct {
	Kind              OutcomeKind
	MineID            string
	HeroID            string
	AtUS              int64
	RefundedUses      int
	CreatedCrossBlast bool
	RemovedMineIDs    []string
}

// Result contains a replacement state, observable lifecycle outcomes, and
// prepared ordinary contacts for G13 to put into an appropriate G06 batch.
// A trigger outcome's AtUS is its selected Entry time; ray and cleanup outcomes
// keep their supplied Event time. Resolve does not apply damage or choose a
// batch/order policy.
type Result struct {
	State          State
	Outcomes       []Outcome
	DamageContacts []damage.Contact
}

// Resolve applies exactly one supplied event. It returns independent output
// slices and never mutates either input.
func Resolve(state State, event Event) (Result, error) {
	if !validState(state) {
		return Result{}, ErrInvalidState
	}
	if !validEvent(event) {
		return Result{}, ErrInvalidEvent
	}

	result := Result{State: cloneState(state)}
	switch event.Kind {
	case EventContact:
		return resolveContact(result, event)
	case EventRayReach:
		return resolveRay(result, event)
	case EventOwnerDeath:
		return result, nil
	case EventMatchEnd:
		return resolveMatchEnd(result, event), nil
	default:
		return Result{}, ErrInvalidEvent
	}
}

func resolveContact(result Result, event Event) (Result, error) {
	target, found := mineByID(result.State.Mines, event.MineID)
	if !found {
		return result, nil
	}

	contenders := contactContenders(target, event.Entries)
	if len(contenders) == 0 {
		return result, nil
	}

	earliest := contenders[0].EnteredAtUS
	for _, contender := range contenders[1:] {
		if contender.EnteredAtUS < earliest {
			earliest = contender.EnteredAtUS
		}
	}

	tied := make([]Entry, 0, len(contenders))
	for _, contender := range contenders {
		if contender.EnteredAtUS == earliest {
			tied = append(tied, contender)
		}
	}
	sort.Slice(tied, func(left, right int) bool {
		return tied[left].HeroID < tied[right].HeroID
	})
	chosen := tied[event.TieDraw%uint64(len(tied))]

	result.State.Mines = withoutMine(result.State.Mines, target.ID)
	result.Outcomes = []Outcome{{
		Kind:              OutcomeTriggered,
		MineID:            target.ID,
		HeroID:            chosen.HeroID,
		AtUS:              chosen.EnteredAtUS,
		RefundedUses:      0,
		CreatedCrossBlast: false,
	}}
	result.DamageContacts = []damage.Contact{{
		HeroID: chosen.HeroID,
		Kind:   damage.OrdinaryDamage,
		Amount: DamageAmount,
	}}
	return result, nil
}

func resolveRay(result Result, event Event) (Result, error) {
	target, found := mineByID(result.State.Mines, event.MineID)
	if !found || !isArmed(target.PlacedAtUS, event.AtUS) {
		return result, nil
	}

	result.State.Mines = withoutMine(result.State.Mines, target.ID)
	result.Outcomes = []Outcome{{
		Kind:              OutcomeDestroyedByRay,
		MineID:            target.ID,
		AtUS:              event.AtUS,
		RefundedUses:      0,
		CreatedCrossBlast: false,
	}}
	return result, nil
}

func resolveMatchEnd(result Result, event Event) Result {
	if !result.State.Active {
		return result
	}

	removed := make([]string, len(result.State.Mines))
	for index, placed := range result.State.Mines {
		removed[index] = placed.ID
	}
	sort.Strings(removed)
	result.State.Active = false
	result.State.Mines = []Mine{}
	result.Outcomes = []Outcome{{
		Kind:              OutcomeMatchCleaned,
		AtUS:              event.AtUS,
		RefundedUses:      0,
		CreatedCrossBlast: false,
		RemovedMineIDs:    removed,
	}}
	return result
}

func contactContenders(target Mine, entries []Entry) []Entry {
	contenders := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if geometry.ResolveCell(entry.Position) != target.Cell || !isArmed(target.PlacedAtUS, entry.EnteredAtUS) {
			continue
		}
		contenders = append(contenders, entry)
	}
	return contenders
}

func isArmed(placedAtUS, atUS int64) bool {
	return atUS >= placedAtUS && atUS-placedAtUS >= ArmDelayUS
}

func mineByID(mines []Mine, id string) (Mine, bool) {
	for _, placed := range mines {
		if placed.ID == id {
			return placed, true
		}
	}
	return Mine{}, false
}

func withoutMine(mines []Mine, id string) []Mine {
	remaining := make([]Mine, 0, len(mines)-1)
	for _, placed := range mines {
		if placed.ID != id {
			remaining = append(remaining, placed)
		}
	}
	return remaining
}

func cloneState(state State) State {
	clone := state
	if state.Mines != nil {
		clone.Mines = make([]Mine, len(state.Mines))
		copy(clone.Mines, state.Mines)
	}
	return clone
}

func validState(state State) bool {
	if !state.Active && len(state.Mines) != 0 {
		return false
	}

	ids := make(map[string]struct{}, len(state.Mines))
	for _, placed := range state.Mines {
		if placed.ID == "" || placed.OwnerID == "" || placed.PlacedAtUS < 0 {
			return false
		}
		if _, exists := ids[placed.ID]; exists {
			return false
		}
		ids[placed.ID] = struct{}{}
	}
	return true
}

func validEvent(event Event) bool {
	if event.ID == "" || event.AtUS < 0 {
		return false
	}

	switch event.Kind {
	case EventContact:
		if event.MineID == "" {
			return false
		}
		return validEntries(event.Entries, event.AtUS)
	case EventRayReach:
		return event.MineID != "" && len(event.Entries) == 0
	case EventOwnerDeath:
		return event.OwnerID != "" && event.MineID == "" && len(event.Entries) == 0
	case EventMatchEnd:
		return event.MineID == "" && event.OwnerID == "" && len(event.Entries) == 0
	default:
		return false
	}
}

func validEntries(entries []Entry, atUS int64) bool {
	heroes := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.HeroID == "" || entry.EnteredAtUS < 0 || entry.EnteredAtUS > atUS {
			return false
		}
		if _, exists := heroes[entry.HeroID]; exists {
			return false
		}
		heroes[entry.HeroID] = struct{}{}
	}
	return true
}
