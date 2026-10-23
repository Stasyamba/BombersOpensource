// Package smoke owns the pure lifetime of a smoke area after a world has
// accepted an item use. The caller supplies all logical time and origin; this
// package neither samples a clock nor changes map, damage, movement, fire, or
// owner state.
package smoke

import (
	"errors"
	"math"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

// LifetimeUS is the accepted 130-second smoke lifetime in logical
// microseconds. It includes the 10-second growth, 110-second hold/slow-growth,
// and 10-second dissipation phases, whose rendering belongs downstream.
const LifetimeUS int64 = 130_000_000

var (
	ErrInvalidTime   = errors.New("smoke: invalid logical time")
	ErrInvalidState  = errors.New("smoke: invalid state")
	ErrInvalidArea   = errors.New("smoke: invalid area")
	ErrMatchInactive = errors.New("smoke: match inactive")
)

type EffectID string

// Area is one independently expiring world effect. It records only its applied
// origin and time: the qualitative visual extent belongs to animation/UI
// downstream and is not collision geometry. Owner data is deliberately not an
// input or retained state, so movement or death cannot relocate or shorten the
// area.
type Area struct {
	ID          EffectID
	Origin      geometry.Cell
	StartsAtUS  int64
	ExpiresAtUS int64
}

// State is a complete immutable-by-contract input and replacement output.
// NowUS is the last accepted logical instant. Start and AdvanceTo accept an
// equal instant; a successful Start advances replacement NowUS to request.AtUS.
// A caller ending a match sets MatchActive false; AdvanceTo then removes all
// remaining smoke areas. No owner life, position, fire, damage, speed,
// protection, wall, or passability data exists in this component.
type State struct {
	MatchActive bool
	NowUS       int64
	Areas       []Area
}

// StartRequest is one already-authorized immediate use. AtUS uses the same
// match-relative logical microsecond timeline as State.NowUS.
type StartRequest struct {
	ID     EffectID
	Origin geometry.Cell
	AtUS   int64
}

// PublicArea is the immutable public recovery representation for one visible
// smoke area. ExpiresAtUS lets a restored owner compute remaining lifetime as
// ExpiresAtUS - PublicState.AtUS without an arbitrary time cap.
type PublicArea struct {
	ID          EffectID
	Origin      geometry.Cell
	StartsAtUS  int64
	ExpiresAtUS int64
}

// PublicState contains the supplied logical observation instant and the
// visible smoke areas. It intentionally excludes all hidden or unrelated
// match state.
type PublicState struct {
	AtUS        int64
	MatchActive bool
	Areas       []PublicArea
}

// Start creates one replacement state and an area with exact expiry
// AtUS+LifetimeUS. It accepts request.AtUS >= State.NowUS and sets replacement
// NowUS to request.AtUS after removing areas due at that instant. It must
// reject malformed input atomically and must reject an unrepresentable expiry
// instead of imposing an arbitrary latest time.
func Start(state State, request StartRequest) (State, Area, error) {
	if err := validateState(state); err != nil {
		return state, Area{}, err
	}
	if !state.MatchActive {
		return state, Area{}, ErrMatchInactive
	}
	if request.AtUS < 0 || request.AtUS < state.NowUS || request.AtUS > math.MaxInt64-LifetimeUS {
		return state, Area{}, ErrInvalidTime
	}
	if blankID(request.ID) {
		return state, Area{}, ErrInvalidArea
	}

	areas := activeAreasAt(state.Areas, request.AtUS)
	for _, area := range areas {
		if area.ID == request.ID {
			return state, Area{}, ErrInvalidArea
		}
	}

	created := Area{
		ID:          request.ID,
		Origin:      request.Origin,
		StartsAtUS:  request.AtUS,
		ExpiresAtUS: request.AtUS + LifetimeUS,
	}
	areas = append(areas, created)
	return State{MatchActive: true, NowUS: request.AtUS, Areas: areas}, created, nil
}

// AdvanceTo returns a replacement state at an explicit nondecreasing logical
// time, including an equal-time repeat. Areas are active on
// [StartsAtUS, ExpiresAtUS); each expires separately. A completed match removes
// all remaining areas at the supplied instant.
func AdvanceTo(state State, atUS int64) (State, error) {
	if err := validateState(state); err != nil {
		return state, err
	}
	if atUS < 0 || atUS < state.NowUS {
		return state, ErrInvalidTime
	}
	if !state.MatchActive {
		return State{MatchActive: false, NowUS: atUS, Areas: emptyAreasLike(state.Areas)}, nil
	}
	return State{MatchActive: true, NowUS: atUS, Areas: activeAreasAt(state.Areas, atUS)}, nil
}

// PublicSnapshot makes an immutable public recovery value from State. It
// neither reads a clock nor mutates State.
func PublicSnapshot(state State) (PublicState, error) {
	if err := validateState(state); err != nil {
		return PublicState{}, err
	}
	areas := makePublicAreas(state.Areas)
	return PublicState{AtUS: state.NowUS, MatchActive: state.MatchActive, Areas: areas}, nil
}

// Restore rebuilds State from a PublicState captured at its explicit AtUS.
// It validates the same finite areas and preserves their exact expiry values.
func Restore(public PublicState) (State, error) {
	if public.AtUS < 0 {
		return State{}, ErrInvalidTime
	}
	if err := validatePublicState(public); err != nil {
		return State{}, err
	}
	return State{
		MatchActive: public.MatchActive,
		NowUS:       public.AtUS,
		Areas:       restoreAreas(public.Areas),
	}, nil
}

func validateState(state State) error {
	if state.NowUS < 0 {
		return ErrInvalidState
	}
	if err := validateAreas(state.Areas); err != nil {
		return err
	}
	if state.MatchActive {
		for _, area := range state.Areas {
			if area.StartsAtUS > state.NowUS || state.NowUS >= area.ExpiresAtUS {
				return ErrInvalidState
			}
		}
	}
	return nil
}

func validatePublicState(public PublicState) error {
	seen := make(map[EffectID]struct{}, len(public.Areas))
	for _, area := range public.Areas {
		if blankID(area.ID) || area.StartsAtUS < 0 || area.StartsAtUS > math.MaxInt64-LifetimeUS || area.ExpiresAtUS != area.StartsAtUS+LifetimeUS {
			return ErrInvalidState
		}
		if area.StartsAtUS > public.AtUS || public.AtUS >= area.ExpiresAtUS {
			return ErrInvalidState
		}
		if _, duplicate := seen[area.ID]; duplicate {
			return ErrInvalidState
		}
		seen[area.ID] = struct{}{}
	}
	return nil
}

func validateAreas(areas []Area) error {
	seen := make(map[EffectID]struct{}, len(areas))
	for _, area := range areas {
		if blankID(area.ID) || area.StartsAtUS < 0 || area.StartsAtUS > math.MaxInt64-LifetimeUS || area.ExpiresAtUS != area.StartsAtUS+LifetimeUS {
			return ErrInvalidState
		}
		if _, duplicate := seen[area.ID]; duplicate {
			return ErrInvalidState
		}
		seen[area.ID] = struct{}{}
	}
	return nil
}

func blankID(id EffectID) bool { return strings.TrimSpace(string(id)) == "" }

func activeAreasAt(areas []Area, atUS int64) []Area {
	count := 0
	for _, area := range areas {
		if area.ExpiresAtUS > atUS {
			count++
		}
	}
	if count == 0 {
		return emptyAreasLike(areas)
	}
	next := make([]Area, 0, count)
	for _, area := range areas {
		if area.ExpiresAtUS > atUS {
			next = append(next, area)
		}
	}
	return next
}

func emptyAreasLike(areas []Area) []Area {
	if areas == nil {
		return nil
	}
	return make([]Area, 0)
}

func makePublicAreas(areas []Area) []PublicArea {
	if areas == nil {
		return nil
	}
	public := make([]PublicArea, len(areas))
	for index, area := range areas {
		public[index] = PublicArea(area)
	}
	return public
}

func restoreAreas(areas []PublicArea) []Area {
	if areas == nil {
		return nil
	}
	restored := make([]Area, len(areas))
	for index, area := range areas {
		restored[index] = Area(area)
	}
	return restored
}
