// Package energy defines the durable energy arithmetic contract.
package energy

import (
	"errors"
	"time"
)

const (
	FreeCap       int64 = 40
	EntryCost           = 3
	RegenInterval       = 3 * time.Minute
)

var (
	ErrInvalidState          = errors.New("energy state is invalid")
	ErrInsufficientAvailable = errors.New("insufficient available energy")
	ErrReservationExists     = errors.New("energy is already reserved")
	ErrNoReservation         = errors.New("energy reservation is absent")
)

// State is the persisted profile_energy row. Units includes ReservedUnits.
// RegenAnchorAt is nil exactly while Units is at least FreeCap.
type State struct {
	Units         int64
	ReservedUnits int
	RegenAnchorAt *time.Time
}

// AvailableUnits is the balance excluding energy already reserved for a match.
func (state State) AvailableUnits() int64 {
	return state.Units - int64(state.ReservedUnits)
}

// Materialize applies every completed three-minute interval at at and retains the
// unused part of the current interval. It never regenerates beyond FreeCap.
func Materialize(state State, at time.Time) (State, error) {
	state, err := validState(state, at)
	if err != nil {
		return State{}, err
	}
	if state.RegenAnchorAt == nil {
		return state, nil
	}

	elapsed := at.Sub(*state.RegenAnchorAt)
	intervals := int64(elapsed / RegenInterval)
	if intervals == 0 {
		return state, nil
	}
	remaining := FreeCap - state.Units
	if intervals >= remaining {
		state.Units = FreeCap
		state.RegenAnchorAt = nil
		return state, nil
	}

	state.Units += intervals
	anchor := state.RegenAnchorAt.Add(time.Duration(intervals) * RegenInterval)
	state.RegenAnchorAt = &anchor
	return state, nil
}

// Reserve makes units unavailable for a pre-start match without reducing the
// total Units. This first PvP contract reserves exactly EntryCost units.
func Reserve(state State, at time.Time) (State, error) {
	state, err := Materialize(state, at)
	if err != nil {
		return State{}, err
	}
	if state.ReservedUnits != 0 {
		return State{}, ErrReservationExists
	}
	if state.AvailableUnits() < EntryCost {
		return State{}, ErrInsufficientAvailable
	}
	state.ReservedUnits = EntryCost
	return state, nil
}

// CommitReservation makes a reservation an actual entry cost.
func CommitReservation(state State, at time.Time) (State, error) {
	state, err := Materialize(state, at)
	if err != nil {
		return State{}, err
	}
	if state.ReservedUnits == 0 {
		return State{}, ErrNoReservation
	}
	if state.ReservedUnits != EntryCost || state.Units < EntryCost {
		return State{}, ErrInvalidState
	}
	state.Units -= EntryCost
	state.ReservedUnits = 0
	if state.Units < FreeCap && state.RegenAnchorAt == nil {
		anchor := at
		state.RegenAnchorAt = &anchor
	}
	return state, nil
}

// ReleaseReservation returns a pre-start reservation once.
func ReleaseReservation(state State, at time.Time) (State, error) {
	state, err := Materialize(state, at)
	if err != nil {
		return State{}, err
	}
	if state.ReservedUnits == 0 {
		return State{}, ErrNoReservation
	}
	if state.ReservedUnits != EntryCost {
		return State{}, ErrInvalidState
	}
	state.ReservedUnits = 0
	return state, nil
}

// RefundEntry restores one already-committed entry cost. It is not clipped by
// the free regeneration cap.
func RefundEntry(state State, at time.Time) (State, error) {
	return Credit(state, at, EntryCost)
}

// Credit preserves completed recovery intervals before adding energy. Paid
// grants and refunds may increase the balance beyond the free recovery cap.
func Credit(state State, at time.Time, units int64) (State, error) {
	state, err := Materialize(state, at)
	if err != nil {
		return State{}, err
	}
	if units <= 0 || state.Units > maxInt64-units {
		return State{}, ErrInvalidState
	}
	state.Units += units
	if state.Units >= FreeCap {
		state.RegenAnchorAt = nil
	}
	return state, nil
}

// ApplyLevelMinimum brings the balance to FreeCap when lower and preserves an
// already higher balance.
func ApplyLevelMinimum(state State, at time.Time) (State, error) {
	// A level award is also the durable normalization point for balances that
	// already exceed the free cap: excess is retained and its stale recovery
	// anchor is cleared.
	if state.Units >= FreeCap && state.RegenAnchorAt != nil {
		state.RegenAnchorAt = nil
	}
	state, err := Materialize(state, at)
	if err != nil {
		return State{}, err
	}
	if state.Units < FreeCap {
		state.Units = FreeCap
		state.RegenAnchorAt = nil
	}
	return state, nil
}

const maxInt64 = int64(^uint64(0) >> 1)

func validState(state State, at time.Time) (State, error) {
	if state.Units < 0 || state.ReservedUnits < 0 || state.ReservedUnits > EntryCost || (state.ReservedUnits != 0 && state.ReservedUnits != EntryCost) || int64(state.ReservedUnits) > state.Units {
		return State{}, ErrInvalidState
	}
	if state.Units >= FreeCap {
		if state.RegenAnchorAt != nil {
			return State{}, ErrInvalidState
		}
		return State{Units: state.Units, ReservedUnits: state.ReservedUnits}, nil
	}
	if state.RegenAnchorAt == nil || state.RegenAnchorAt.After(at) {
		return State{}, ErrInvalidState
	}
	anchor := *state.RegenAnchorAt
	return State{Units: state.Units, ReservedUnits: state.ReservedUnits, RegenAnchorAt: &anchor}, nil
}
