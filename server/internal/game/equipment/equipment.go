// Package equipment owns the value-level personal-equipment part of one match.
//
// It deliberately receives a profile snapshot and caller-supplied logical time.
// Map geometry, bomb pulses, mine and smoke behavior, world ordering, storage,
// transport, clocks, locks, callbacks, and round results are outside this API.
package equipment

import (
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
)

var (
	ErrInvalidProfile = errors.New("equipment: invalid persistent profile")
	ErrInvalidMatch   = errors.New("equipment: request belongs to another match")
	ErrInvalidOwner   = errors.New("equipment: request belongs to another owner")
	ErrInvalidAction  = errors.New("equipment: invalid action")
	ErrUnknownItem    = errors.New("equipment: unknown item")
	ErrMatchInactive  = errors.New("equipment: match is not active")
	ErrOwnerDead      = errors.New("equipment: owner is dead")
	ErrNotEquipped    = errors.New("equipment: item is not equipped for this match")
	ErrNoUses         = errors.New("equipment: no remaining uses")
	ErrEffectActive   = errors.New("equipment: effect is already active")
	ErrHealthFull     = errors.New("equipment: health is already full")
	ErrActionConflict = errors.New("equipment: action id was reused with another request")
)

type MatchID string
type OwnerID string
type ActionID string
type ItemCode string

const (
	Dynamite     ItemCode = "dynamite"
	Mine         ItemCode = "mine"
	Smoke        ItemCode = "smoke"
	Chameleon    ItemCode = "chameleon"
	SmallMedkit  ItemCode = "small-medkit"
	MediumMedkit ItemCode = "medium-medkit"
)

// CharacterStats are the selected character's immutable combat values copied
// from the accepted F04 release at readiness. Speed is milli-cells per second.
type CharacterStats struct {
	Code                     string
	MaxHealth                int
	BaseBombCapacity         int
	BaseBombRangeCells       int
	SpeedMilliCellsPerSecond int
}

// ItemUses is a profile-owned amount before StartMatch and a remaining amount
// after it. Entries are explicit rather than a shared mutable inventory map.
type ItemUses struct {
	Item ItemCode
	Uses int
}

// Profile is the persistent selection copied into a newly started match. It
// contains no current health, effect, ordinary-bomb availability, or action
// history from a prior round.
type Profile struct {
	OwnerID      OwnerID
	Character    CharacterStats
	OwnedUses    []ItemUses
	SelectedItem ItemCode
}

// Hero is the match-local character state relevant to equipment. Existing
// immunity is carried in logical microseconds; healing must not change it.
type Hero struct {
	Health              int
	MaxHealth           int
	Alive               bool
	InvulnerableUntilUS int64
}

// Effect records a personal, match-local effect. It is active in the half-open
// interval [StartedAtUS, ExpiresAtUS).
type Effect struct {
	Item        ItemCode
	StartedAtUS int64
	ExpiresAtUS int64
}

// ResultKind names the prepared output of one successful equipment action.
// Mine and smoke remain opaque prepared results for G08 and G09 respectively.
type ResultKind string

const (
	SelectedItem     ResultKind = "selected_item"
	PreparedDynamite ResultKind = "prepared_dynamite"
	PreparedMine     ResultKind = "prepared_mine"
	PreparedSmoke    ResultKind = "prepared_smoke"
	AppliedChameleon ResultKind = "applied_chameleon"
	AppliedHealing   ResultKind = "applied_healing"
)

// DynamiteResult is only the accepted weapon data; placement geometry and its
// later scheduling are intentionally supplied by G04/G05/G13.
type DynamiteResult struct {
	Damage         int
	BaseRangeCells int
	FuseUS         int64
	FireDurationUS int64
}

// Result is retained by ActionID so an exact retry can return its original
// observable result without debiting inventory a second time.
type Result struct {
	ActionID ActionID
	Item     ItemCode
	Kind     ResultKind
	Dynamite DynamiteResult
	Healing  int
	Effect   Effect
}

// ActionReceipt records the original request identity and result. The full
// match state is never rolled back when a retry arrives after later actions.
type ActionReceipt struct {
	ActionID ActionID
	Item     ItemCode
	AtUS     int64
	Select   bool
	Result   Result
}

// State is a complete pure input/output snapshot for one participant in one
// running match. It is deliberately not concurrency-safe; the world owner
// supplies ordering and holds the returned value.
type State struct {
	MatchID                  MatchID
	OwnerID                  OwnerID
	Active                   bool
	Hero                     Hero
	OrdinaryBombCapacity     int
	AvailableOrdinaryBombs   int
	BaseBombRangeCells       int
	SpeedMilliCellsPerSecond int
	SelectedItem             ItemCode
	RemainingUses            []ItemUses
	Effects                  []Effect
	Actions                  []ActionReceipt
}

type SelectRequest struct {
	MatchID  MatchID
	OwnerID  OwnerID
	ActionID ActionID
	Item     ItemCode
}

type UseRequest struct {
	MatchID  MatchID
	OwnerID  OwnerID
	ActionID ActionID
	Item     ItemCode
	AtUS     int64
}

type AdvanceRequest struct {
	MatchID MatchID
	AtUS    int64
}

const (
	dynamiteDamage         = 15
	dynamiteFuseUS         = 2_000_000
	dynamiteFireDurationUS = 1_500_000
	chameleonDurationUS    = 15_000_000
	smallMedkitHealing     = 5
	mediumMedkitHealing    = 10
	maxLogicalUS           = int64(^uint64(0) >> 1)
)

// StartMatch copies one persistent profile into a fresh match snapshot.
func StartMatch(matchID MatchID, profile Profile) (State, error) {
	if matchID == "" || !validProfile(profile) {
		return State{}, ErrInvalidProfile
	}

	return State{
		MatchID: matchID,
		OwnerID: profile.OwnerID,
		Active:  true,
		Hero: Hero{
			Health:    profile.Character.MaxHealth,
			MaxHealth: profile.Character.MaxHealth,
			Alive:     true,
		},
		OrdinaryBombCapacity:     profile.Character.BaseBombCapacity,
		AvailableOrdinaryBombs:   profile.Character.BaseBombCapacity,
		BaseBombRangeCells:       profile.Character.BaseBombRangeCells,
		SpeedMilliCellsPerSecond: profile.Character.SpeedMilliCellsPerSecond,
		SelectedItem:             profile.SelectedItem,
		RemainingUses:            cloneUses(profile.OwnedUses),
	}, nil
}

// Select only confirms the immutable equipped type and is action-idempotent.
func Select(state State, request SelectRequest) (State, Result, error) {
	cloned := cloneState(state)
	if err := validateRequest(state, request.MatchID, request.OwnerID, request.ActionID); err != nil {
		return cloned, Result{}, err
	}
	if receipt, found := findAction(state.Actions, request.ActionID); found {
		if receipt.Select && receipt.Item == request.Item && receipt.AtUS == 0 {
			return cloned, receipt.Result, nil
		}
		return cloned, Result{}, ErrActionConflict
	}
	if !knownItem(request.Item) {
		return cloned, Result{}, ErrUnknownItem
	}
	if request.Item != state.SelectedItem {
		return cloned, Result{}, ErrNotEquipped
	}
	if !state.Active {
		return cloned, Result{}, ErrMatchInactive
	}
	if !state.Hero.Alive {
		return cloned, Result{}, ErrOwnerDead
	}

	result := Result{ActionID: request.ActionID, Item: request.Item, Kind: SelectedItem}
	cloned.SelectedItem = request.Item
	cloned.Actions = append(cloned.Actions, ActionReceipt{
		ActionID: request.ActionID,
		Item:     request.Item,
		Select:   true,
		Result:   result,
	})
	return cloned, result, nil
}

// Use consumes one additional-item use only after all item-specific conditions
// succeed. It never consumes or restores an ordinary-bomb charge.
func Use(state State, request UseRequest) (State, Result, error) {
	cloned := cloneState(state)
	if err := validateRequest(state, request.MatchID, request.OwnerID, request.ActionID); err != nil {
		return cloned, Result{}, err
	}
	if receipt, found := findAction(state.Actions, request.ActionID); found {
		if !receipt.Select && receipt.Item == request.Item && receipt.AtUS == request.AtUS {
			return cloned, receipt.Result, nil
		}
		return cloned, Result{}, ErrActionConflict
	}
	if !knownItem(request.Item) {
		return cloned, Result{}, ErrUnknownItem
	}
	if request.Item != state.SelectedItem {
		return cloned, Result{}, ErrNotEquipped
	}
	if !state.Active {
		return cloned, Result{}, ErrMatchInactive
	}
	if !state.Hero.Alive {
		return cloned, Result{}, ErrOwnerDead
	}

	usesIndex := remainingUsesIndex(state.RemainingUses, request.Item)
	if usesIndex < 0 || state.RemainingUses[usesIndex].Uses <= 0 {
		return cloned, Result{}, ErrNoUses
	}

	result, err := useItem(&cloned, request)
	if err != nil {
		return cloneState(state), Result{}, err
	}
	cloned.RemainingUses[usesIndex].Uses--
	cloned.Actions = append(cloned.Actions, ActionReceipt{
		ActionID: request.ActionID,
		Item:     request.Item,
		AtUS:     request.AtUS,
		Result:   result,
	})
	return cloned, result, nil
}

// Advance expires personal effects at the supplied logical time. It owns no
// timer or waiting; callers may use it at any ordered world moment.
func Advance(state State, request AdvanceRequest) (State, error) {
	cloned := cloneState(state)
	if request.MatchID != state.MatchID {
		return cloned, ErrInvalidMatch
	}

	cloned.Effects = cloned.Effects[:0]
	for _, effect := range state.Effects {
		if request.AtUS < effect.ExpiresAtUS {
			cloned.Effects = append(cloned.Effects, effect)
		}
	}
	return cloned, nil
}

func validProfile(profile Profile) bool {
	if profile.OwnerID == "" || profile.Character.Code == "" ||
		profile.Character.MaxHealth <= 0 || profile.Character.BaseBombCapacity <= 0 ||
		profile.Character.BaseBombRangeCells <= 0 || profile.Character.SpeedMilliCellsPerSecond <= 0 ||
		(profile.SelectedItem != "" && !knownItem(profile.SelectedItem)) {
		return false
	}

	seen := make(map[ItemCode]struct{}, len(profile.OwnedUses))
	for _, owned := range profile.OwnedUses {
		if !knownItem(owned.Item) || owned.Uses < 0 {
			return false
		}
		if _, exists := seen[owned.Item]; exists {
			return false
		}
		seen[owned.Item] = struct{}{}
	}
	return true
}

func validateRequest(state State, matchID MatchID, ownerID OwnerID, actionID ActionID) error {
	if matchID != state.MatchID {
		return ErrInvalidMatch
	}
	if ownerID != state.OwnerID {
		return ErrInvalidOwner
	}
	if actionID == "" {
		return ErrInvalidAction
	}
	return nil
}

func knownItem(item ItemCode) bool {
	switch item {
	case Dynamite, Mine, Smoke, Chameleon, SmallMedkit, MediumMedkit:
		return true
	default:
		return false
	}
}

func findAction(actions []ActionReceipt, actionID ActionID) (ActionReceipt, bool) {
	for _, receipt := range actions {
		if receipt.ActionID == actionID {
			return receipt, true
		}
	}
	return ActionReceipt{}, false
}

func remainingUsesIndex(uses []ItemUses, item ItemCode) int {
	for index, remaining := range uses {
		if remaining.Item == item {
			return index
		}
	}
	return -1
}

func useItem(state *State, request UseRequest) (Result, error) {
	result := Result{ActionID: request.ActionID, Item: request.Item}
	switch request.Item {
	case Dynamite:
		result.Kind = PreparedDynamite
		result.Dynamite = DynamiteResult{
			Damage:         dynamiteDamage,
			BaseRangeCells: blast.DynamiteRangeCells,
			FuseUS:         dynamiteFuseUS,
			FireDurationUS: dynamiteFireDurationUS,
		}
	case Mine:
		result.Kind = PreparedMine
	case Smoke:
		result.Kind = PreparedSmoke
	case Chameleon:
		if chameleonActive(state.Effects, request.AtUS) {
			return Result{}, ErrEffectActive
		}
		if request.AtUS > maxLogicalUS-chameleonDurationUS {
			return Result{}, ErrInvalidAction
		}
		result.Kind = AppliedChameleon
		result.Effect = Effect{
			Item:        Chameleon,
			StartedAtUS: request.AtUS,
			ExpiresAtUS: request.AtUS + chameleonDurationUS,
		}
		state.Effects = append(state.Effects, result.Effect)
	case SmallMedkit:
		result.Kind = AppliedHealing
		result.Healing = smallMedkitHealing
		if err := applyHealing(state, request.AtUS, result.Healing); err != nil {
			return Result{}, err
		}
	case MediumMedkit:
		result.Kind = AppliedHealing
		result.Healing = mediumMedkitHealing
		if err := applyHealing(state, request.AtUS, result.Healing); err != nil {
			return Result{}, err
		}
	}
	return result, nil
}

func chameleonActive(effects []Effect, atUS int64) bool {
	for _, effect := range effects {
		if effect.Item == Chameleon && effect.StartedAtUS <= atUS && atUS < effect.ExpiresAtUS {
			return true
		}
	}
	return false
}

func applyHealing(state *State, atUS int64, amount int) error {
	if state.Hero.Health >= state.Hero.MaxHealth {
		return ErrHealthFull
	}
	resolved, _, err := damage.ApplyMoment(damage.State{
		Heroes: []damage.Hero{{
			ID:                  string(state.OwnerID),
			Health:              state.Hero.Health,
			MaxHealth:           state.Hero.MaxHealth,
			Alive:               state.Hero.Alive,
			InvulnerableUntilUS: state.Hero.InvulnerableUntilUS,
		}},
	}, damage.Batch{
		AtUS: atUS,
		Contacts: []damage.Contact{{
			HeroID: string(state.OwnerID),
			Kind:   damage.Healing,
			Amount: amount,
		}},
	})
	if err != nil {
		return err
	}
	hero := resolved.Heroes[0]
	state.Hero.Health = hero.Health
	state.Hero.MaxHealth = hero.MaxHealth
	state.Hero.Alive = hero.Alive
	state.Hero.InvulnerableUntilUS = hero.InvulnerableUntilUS
	return nil
}

func cloneState(state State) State {
	clone := state
	clone.RemainingUses = cloneUses(state.RemainingUses)
	clone.Effects = cloneEffects(state.Effects)
	clone.Actions = cloneActions(state.Actions)
	return clone
}

func cloneUses(uses []ItemUses) []ItemUses {
	if uses == nil {
		return nil
	}
	clone := make([]ItemUses, len(uses))
	copy(clone, uses)
	return clone
}

func cloneEffects(effects []Effect) []Effect {
	if effects == nil {
		return nil
	}
	clone := make([]Effect, len(effects))
	copy(clone, effects)
	return clone
}

func cloneActions(actions []ActionReceipt) []ActionReceipt {
	if actions == nil {
		return nil
	}
	clone := make([]ActionReceipt, len(actions))
	copy(clone, actions)
	return clone
}
