// Package bomb selects ordinary-bomb placements and scheduled activations.
//
// It is a pure world-calculation boundary: callers provide immutable logical
// time and state, and receive the next state and selected explosions. It does
// not own a runtime tick, transport, damage, or blast-ray traversal.
package bomb

import (
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

const (
	// FuseDelayUS is the minimum elapsed logical time before a placed bomb is
	// ready for a world impulse.
	FuseDelayUS int64 = 2_000_000
	// PulseIntervalUS is the global match-time interval between bomb impulses.
	PulseIntervalUS int64 = 800_000
	// BaseRangeCells is the ordinary-bomb range before current owner power.
	BaseRangeCells = 1
)

var (
	ErrMatchInactive = errors.New("bomb: match inactive")
	ErrOwnerDead     = errors.New("bomb: owner is dead")
	ErrNoCharges     = errors.New("bomb: no available charges")
	ErrInvalidCell   = errors.New("bomb: invalid placement cell")
	ErrOccupiedCell  = errors.New("bomb: placement cell occupied")
	ErrNotAtPulse    = errors.New("bomb: time is not a global pulse")
)

type OwnerID string
type BombID string

// Owner is the current state relevant to ordinary-bomb placement and
// activation. Capacity and AvailableCharges are whole ordinary-bomb charges;
// PowerBoosts is the current number of range bonuses at activation time.
type Owner struct {
	ID               OwnerID
	Alive            bool
	Capacity         int
	AvailableCharges int
	PowerBoosts      int
}

// Bomb is one placed ordinary bomb. PlacedAtUS is match-relative logical time
// in microseconds. It has no cached owner range so later BMB-06 power applies.
type Bomb struct {
	ID         BombID
	OwnerID    OwnerID
	Cell       geometry.Cell
	PlacedAtUS int64
}

// MatchState is the complete in-memory input required by this component. No
// callback, clock, database, transport, lock, or wall-clock value is read.
type MatchState struct {
	Active bool
	Owners []Owner
	Bombs  []Bomb
}

// PlaceRequest describes a single already-authorized placement attempt. The
// caller supplies the owner's current cell and the prepared cell facts; this
// component does not look up a map or movement state.
type PlaceRequest struct {
	BombID         BombID
	OwnerID        OwnerID
	OwnerCell      geometry.Cell
	TargetCell     geometry.Cell
	TargetPassable bool
	TargetHasItem  bool
	PlacedAtUS     int64
}

// PlaceReceipt records a successful placement's exact readiness boundary.
type PlaceReceipt struct {
	BombID     BombID
	PlacedAtUS int64
	ReadyAtUS  int64
}

// ActivationRequest applies one explicit global match-time impulse. Foreign
// fire is observational input only: ordinary bombs never chain-detonate from
// it before their own readiness and selected pulse.
type ActivationRequest struct {
	AtUS             int64
	ForeignFireCells []geometry.Cell
}

// Explosion selects a ready bomb for later G05 ray and damage resolution.
// RangeCells uses the owner's power at this activation, not at placement.
type Explosion struct {
	BombID       BombID
	OwnerID      OwnerID
	Cell         geometry.Cell
	ExplodedAtUS int64
	RangeCells   int
}

// Place applies one ordinary-bomb placement and returns a fresh state and
// receipt, or a rejection without changing the charge.
func Place(state MatchState, request PlaceRequest) (MatchState, PlaceReceipt, error) {
	next := cloneState(state)
	if !state.Active {
		return next, PlaceReceipt{}, ErrMatchInactive
	}

	ownerIndex := findOwner(state.Owners, request.OwnerID)
	if ownerIndex < 0 || !state.Owners[ownerIndex].Alive {
		return next, PlaceReceipt{}, ErrOwnerDead
	}
	if state.Owners[ownerIndex].AvailableCharges <= 0 {
		return next, PlaceReceipt{}, ErrNoCharges
	}
	if request.OwnerCell != request.TargetCell || !request.TargetPassable {
		return next, PlaceReceipt{}, ErrInvalidCell
	}
	if request.TargetHasItem {
		return next, PlaceReceipt{}, ErrOccupiedCell
	}

	next.Owners[ownerIndex].AvailableCharges--
	next.Bombs = append(next.Bombs, Bomb{
		ID:         request.BombID,
		OwnerID:    request.OwnerID,
		Cell:       request.TargetCell,
		PlacedAtUS: request.PlacedAtUS,
	})

	return next, PlaceReceipt{
		BombID:     request.BombID,
		PlacedAtUS: request.PlacedAtUS,
		ReadyAtUS:  request.PlacedAtUS + FuseDelayUS,
	}, nil
}

// Activate applies one explicit global impulse. It must select only bombs
// ready at or before request.AtUS, return each selected bomb's charge once to
// a live owner, retain a dead owner's placed bomb through its own schedule,
// and leave an inactive match unchanged.
func Activate(state MatchState, request ActivationRequest) (MatchState, []Explosion, error) {
	next := cloneState(state)
	if !state.Active {
		return next, nil, nil
	}
	if request.AtUS%PulseIntervalUS != 0 {
		return next, nil, ErrNotAtPulse
	}

	explosions := make([]Explosion, 0, len(state.Bombs))
	next.Bombs = nil
	for _, placed := range state.Bombs {
		if !isReady(placed.PlacedAtUS, request.AtUS) {
			next.Bombs = append(next.Bombs, placed)
			continue
		}

		ownerIndex := findOwner(next.Owners, placed.OwnerID)
		rangeCells := BaseRangeCells
		if ownerIndex >= 0 {
			rangeCells += next.Owners[ownerIndex].PowerBoosts
			if next.Owners[ownerIndex].Alive {
				next.Owners[ownerIndex].AvailableCharges++
			}
		}
		explosions = append(explosions, Explosion{
			BombID:       placed.ID,
			OwnerID:      placed.OwnerID,
			Cell:         placed.Cell,
			ExplodedAtUS: request.AtUS,
			RangeCells:   rangeCells,
		})
	}

	return next, explosions, nil
}

func cloneState(state MatchState) MatchState {
	next := state
	if state.Owners != nil {
		next.Owners = make([]Owner, len(state.Owners))
		copy(next.Owners, state.Owners)
	}
	if state.Bombs != nil {
		next.Bombs = make([]Bomb, len(state.Bombs))
		copy(next.Bombs, state.Bombs)
	}
	return next
}

func findOwner(owners []Owner, id OwnerID) int {
	for index, owner := range owners {
		if owner.ID == id {
			return index
		}
	}
	return -1
}

func isReady(placedAtUS, atUS int64) bool {
	return placedAtUS+FuseDelayUS <= atUS
}
