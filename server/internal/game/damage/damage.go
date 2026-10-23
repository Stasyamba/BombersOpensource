// Package damage resolves one finite, already-collected group of ordinary
// damage and healing contacts at an explicit logical microsecond.
package damage

import "errors"

var (
	ErrInvalidBatch = errors.New("damage: invalid batch")
	ErrOutOfOrder   = errors.New("damage: logical moment is not after prior moment")
)

// ContactKind identifies an ordinary effect already determined by the game.
// Technical defeat and deadly-wall resolution deliberately belong elsewhere.
type ContactKind string

const (
	OrdinaryDamage ContactKind = "ordinary_damage"
	Healing        ContactKind = "healing"
)

// Hero is the complete damage-relevant state of one participant. Health and
// MaxHealth are whole game units. Immunity covers [damage time,
// InvulnerableUntilUS), so it ends at that exact logical microsecond.
type Hero struct {
	ID                  string
	Health              int
	MaxHealth           int
	Alive               bool
	InvulnerableUntilUS int64
}

// State is a value input and output. AppliedThroughUS and HasAppliedMoment make
// application of distinct moments explicit, including a valid first moment at
// logical zero. Callers group all contacts with one time in one Batch. Resolve
// must not mutate the input slice or its elements.
type State struct {
	Heroes           []Hero
	AppliedThroughUS int64
	HasAppliedMoment bool
}

// Contact is one finite effect known to have occurred at its Batch time.
// Geometry, world ordering, transport, clocks, and callbacks are outside this
// component.
type Contact struct {
	HeroID string
	Kind   ContactKind
	Amount int
}

// Batch contains every ordinary damage and healing contact at one exact world
// moment. AtUS is measured in logical microseconds and is supplied by the
// caller; it does not select a simulation tick.
type Batch struct {
	AtUS     int64
	Contacts []Contact
}

// Result exposes deaths produced by this one group. Match-place assignment is
// deliberately owned by G12.
type Result struct {
	Deaths []string
}

// ApplyMoment resolves exactly one Batch. It applies the greatest ordinary
// damage per living hero before healing, then starts immunity only for a
// surviving damaged hero. It returns a replacement State and never mutates
// either input.
func ApplyMoment(state State, batch Batch) (State, Result, error) {
	if batch.AtUS < 0 {
		return State{}, Result{}, ErrInvalidBatch
	}
	if state.HasAppliedMoment && batch.AtUS <= state.AppliedThroughUS {
		return State{}, Result{}, ErrOutOfOrder
	}

	indices := make(map[string]int, len(state.Heroes))
	for index, hero := range state.Heroes {
		indices[hero.ID] = index
	}
	for _, contact := range batch.Contacts {
		if _, ok := indices[contact.HeroID]; !ok {
			return State{}, Result{}, ErrInvalidBatch
		}
	}

	resolved := state
	if state.Heroes != nil {
		resolved.Heroes = make([]Hero, len(state.Heroes))
		copy(resolved.Heroes, state.Heroes)
	}

	maxDamage := make([]int, len(resolved.Heroes))
	healing := make([]int, len(resolved.Heroes))
	for _, contact := range batch.Contacts {
		index := indices[contact.HeroID]
		switch contact.Kind {
		case OrdinaryDamage:
			if contact.Amount > maxDamage[index] {
				maxDamage[index] = contact.Amount
			}
		case Healing:
			healing[index] += contact.Amount
		}
	}

	result := Result{}
	for index := range resolved.Heroes {
		hero := &resolved.Heroes[index]
		if !hero.Alive {
			continue
		}

		if damage := maxDamage[index]; damage > 0 && batch.AtUS >= hero.InvulnerableUntilUS {
			hero.Health -= damage
			if hero.Health <= 0 {
				hero.Health = 0
				hero.Alive = false
				hero.InvulnerableUntilUS = 0
				result.Deaths = append(result.Deaths, hero.ID)
				continue
			}
			hero.InvulnerableUntilUS = batch.AtUS + 3_000_000
		}

		if amount := healing[index]; amount > 0 {
			hero.Health += amount
			if hero.Health > hero.MaxHealth {
				hero.Health = hero.MaxHealth
			}
		}
	}

	resolved.HasAppliedMoment = true
	resolved.AppliedThroughUS = batch.AtUS
	return resolved, result, nil
}
