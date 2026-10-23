// Package pickup resolves one already-detected contact with one open arena
// bonus. It has no geometry lookup, clock, random source, storage, transport,
// callback, lock, or world scheduling responsibility.
package pickup

import (
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

var (
	ErrInvalidState  = errors.New("pickup: invalid state")
	ErrInvalidEvent  = errors.New("pickup: invalid contact event")
	ErrUnknownBonus  = errors.New("pickup: open bonus does not exist")
	ErrEventConflict = errors.New("pickup: event id was reused with another event")
	ErrOverflow      = errors.New("pickup: numeric result is not representable")
)

type MatchID string
type PlayerID string
type BonusID string
type EventID string

// Bonus is one already-opened map object. GoldAmount is meaningful only for a
// gold bonus and is an exact whole-resource amount.
type Bonus struct {
	ID         BonusID
	Kind       mapstate.BonusKind
	Cell       geometry.Cell
	GoldAmount int
}

// Player is the complete G10-relevant snapshot of a match participant.
// PowerBonusCells is match-local and is added to both ordinary-bomb range and
// the dynamite range addition; it is not a profile or level value.
type Player struct {
	ID              PlayerID
	Equipment       equipment.State
	PowerBonusCells int
}

// State is a complete pure replacement snapshot. Receipts make a resolved
// EventID idempotent without rolling a caller back to an earlier State.
type State struct {
	MatchID  MatchID
	Active   bool
	Players  []Player
	Bonuses  []Bonus
	Receipts []Receipt
}

// CentreEntry is supplied by the world after G01/G13 have established that a
// player's centre entered this bonus cell. AtUS is match-relative logical
// microseconds and does not select a tick rate.
type CentreEntry struct {
	PlayerID PlayerID
	AtUS     int64
}

// Event contains the finite set of centre entries competing for one bonus.
// When the earliest entries are exactly tied, TieWinnerID is the sole winner
// chosen by the caller's random policy from that tied set. Resolve has no RNG.
type Event struct {
	ID          EventID
	BonusID     BonusID
	Entries     []CentreEntry
	TieWinnerID PlayerID
}

type OutcomeKind string

const (
	OutcomeCollected   OutcomeKind = "collected"
	OutcomeUncollected OutcomeKind = "uncollected"
)

// Outcome names the single observable disposition of the addressed bonus.
// Replayed is true only for a retry of an already accepted EventID.
type Outcome struct {
	EventID     EventID
	BonusID     BonusID
	Kind        OutcomeKind
	RecipientID PlayerID
	Replayed    bool
}

// GoldIntent is an idempotency-keyed intent for the durable owner. It is not a
// database acknowledgement, queue item, profile balance, or match result.
type GoldIntent struct {
	EventID     EventID
	RecipientID PlayerID
	Amount      int
}

// Receipt retains the original observable outcome. It does not retain a prior
// State and therefore cannot roll back later resolved contacts on replay.
type Receipt struct {
	Event   Event
	Outcome Outcome
}

// Result returns the full replacement State and at most one pickup outcome and
// one newly emitted gold intent. A replay has an outcome marked Replayed and
// emits no new intent.
type Result struct {
	State       State
	Outcome     Outcome
	GoldIntents []GoldIntent
}

// Resolve applies one finite Event to one State. It returns a replacement value
// and never mutates the caller's slices or their nested equipment slices.
func Resolve(state State, event Event) (Result, error) {
	if err := validateState(state); err != nil {
		return Result{}, err
	}
	if receipt, found := receiptFor(state.Receipts, event.ID); found {
		if !sameEvent(receipt.Event, event) {
			return Result{}, ErrEventConflict
		}
		resolved := cloneState(state)
		outcome := receipt.Outcome
		outcome.Replayed = true
		return Result{State: resolved, Outcome: outcome}, nil
	}
	if err := validateEvent(event); err != nil {
		return Result{}, err
	}

	bonusIndex := bonusIndex(state.Bonuses, event.BonusID)
	if bonusIndex < 0 {
		return Result{}, ErrUnknownBonus
	}

	recipient, err := recipientFor(state, event)
	if err != nil {
		return Result{}, err
	}

	resolved := cloneState(state)
	outcome := Outcome{
		EventID: event.ID,
		BonusID: event.BonusID,
		Kind:    OutcomeUncollected,
	}
	result := Result{State: resolved, Outcome: outcome}
	if recipient == "" {
		appendReceipt(&result.State, event, outcome)
		return result, nil
	}

	playerIndex := playerIndex(resolved.Players, recipient)
	bonus := resolved.Bonuses[bonusIndex]
	if err := applyBonus(&resolved.Players[playerIndex], bonus); err != nil {
		return Result{}, err
	}
	remainingBonuses := make([]Bonus, 0, len(resolved.Bonuses)-1)
	remainingBonuses = append(remainingBonuses, resolved.Bonuses[:bonusIndex]...)
	remainingBonuses = append(remainingBonuses, resolved.Bonuses[bonusIndex+1:]...)
	if len(remainingBonuses) == 0 {
		resolved.Bonuses = nil
	} else {
		resolved.Bonuses = remainingBonuses
	}
	outcome.Kind = OutcomeCollected
	outcome.RecipientID = recipient
	result.State = resolved
	result.Outcome = outcome
	if bonus.Kind == mapstate.BonusGold {
		result.GoldIntents = []GoldIntent{{EventID: event.ID, RecipientID: recipient, Amount: bonus.GoldAmount}}
	}
	appendReceipt(&result.State, event, outcome)
	return result, nil
}

func validateState(state State) error {
	if state.MatchID == "" {
		return ErrInvalidState
	}
	players := make(map[PlayerID]struct{}, len(state.Players))
	for _, player := range state.Players {
		if player.ID == "" || player.Equipment.OwnerID != equipment.OwnerID(player.ID) ||
			player.Equipment.MatchID != equipment.MatchID(state.MatchID) {
			return ErrInvalidState
		}
		if _, exists := players[player.ID]; exists {
			return ErrInvalidState
		}
		players[player.ID] = struct{}{}
	}
	bonuses := make(map[BonusID]struct{}, len(state.Bonuses))
	for _, bonus := range state.Bonuses {
		if bonus.ID == "" || !knownBonusKind(bonus.Kind) || bonus.GoldAmount < 0 {
			return ErrInvalidState
		}
		if _, exists := bonuses[bonus.ID]; exists {
			return ErrInvalidState
		}
		bonuses[bonus.ID] = struct{}{}
	}
	receipts := make(map[EventID]struct{}, len(state.Receipts))
	for _, receipt := range state.Receipts {
		if receipt.Event.ID == "" || receipt.Event.ID != receipt.Outcome.EventID ||
			receipt.Event.BonusID != receipt.Outcome.BonusID {
			return ErrInvalidState
		}
		if _, exists := receipts[receipt.Event.ID]; exists {
			return ErrInvalidState
		}
		receipts[receipt.Event.ID] = struct{}{}
	}
	return nil
}

func validateEvent(event Event) error {
	if event.ID == "" || event.BonusID == "" {
		return ErrInvalidEvent
	}
	for _, entry := range event.Entries {
		if entry.PlayerID == "" || entry.AtUS < 0 {
			return ErrInvalidEvent
		}
	}
	return nil
}

func recipientFor(state State, event Event) (PlayerID, error) {
	if !state.Active {
		return "", nil
	}
	var earliest int64
	eligible := make(map[PlayerID]struct{})
	found := false
	for _, entry := range event.Entries {
		index := playerIndex(state.Players, entry.PlayerID)
		if index < 0 {
			return "", ErrInvalidEvent
		}
		if !state.Players[index].Equipment.Hero.Alive {
			continue
		}
		if !found || entry.AtUS < earliest {
			earliest = entry.AtUS
			eligible = map[PlayerID]struct{}{entry.PlayerID: {}}
			found = true
			continue
		}
		if entry.AtUS == earliest {
			eligible[entry.PlayerID] = struct{}{}
		}
	}
	if !found {
		return "", nil
	}
	if len(eligible) == 1 {
		for playerID := range eligible {
			if event.TieWinnerID != "" && event.TieWinnerID != playerID {
				return "", ErrInvalidEvent
			}
			return playerID, nil
		}
	}
	if _, ok := eligible[event.TieWinnerID]; !ok {
		return "", ErrInvalidEvent
	}
	return event.TieWinnerID, nil
}

func applyBonus(player *Player, bonus Bonus) error {
	switch bonus.Kind {
	case mapstate.BonusCapacity:
		capacity, ok := add(player.Equipment.OrdinaryBombCapacity, 1)
		if !ok {
			return ErrOverflow
		}
		available, ok := add(player.Equipment.AvailableOrdinaryBombs, 1)
		if !ok {
			return ErrOverflow
		}
		player.Equipment.OrdinaryBombCapacity = capacity
		player.Equipment.AvailableOrdinaryBombs = available
	case mapstate.BonusPower:
		power, ok := add(player.PowerBonusCells, 1)
		if !ok {
			return ErrOverflow
		}
		player.PowerBonusCells = power
	case mapstate.BonusSpeed:
		speed, ok := add(player.Equipment.SpeedMilliCellsPerSecond, 125)
		if !ok {
			return ErrOverflow
		}
		player.Equipment.SpeedMilliCellsPerSecond = speed
	case mapstate.BonusHeal:
		if player.Equipment.Hero.Health < player.Equipment.Hero.MaxHealth-5 {
			player.Equipment.Hero.Health += 5
		} else {
			player.Equipment.Hero.Health = player.Equipment.Hero.MaxHealth
		}
	case mapstate.BonusGold:
		// Durable gold ownership is emitted as an intent by Resolve.
	default:
		return ErrInvalidState
	}
	return nil
}

func add(value, delta int) (int, bool) {
	maximum := int(^uint(0) >> 1)
	minimum := -maximum - 1
	if delta > 0 && value > maximum-delta || delta < 0 && value < minimum-delta {
		return 0, false
	}
	return value + delta, true
}

func knownBonusKind(kind mapstate.BonusKind) bool {
	switch kind {
	case mapstate.BonusCapacity, mapstate.BonusPower, mapstate.BonusSpeed, mapstate.BonusHeal, mapstate.BonusGold:
		return true
	default:
		return false
	}
}

func playerIndex(players []Player, id PlayerID) int {
	for index, player := range players {
		if player.ID == id {
			return index
		}
	}
	return -1
}

func bonusIndex(bonuses []Bonus, id BonusID) int {
	for index, bonus := range bonuses {
		if bonus.ID == id {
			return index
		}
	}
	return -1
}

func receiptFor(receipts []Receipt, id EventID) (Receipt, bool) {
	for _, receipt := range receipts {
		if receipt.Event.ID == id {
			return receipt, true
		}
	}
	return Receipt{}, false
}

func sameEvent(left, right Event) bool {
	if left.ID != right.ID || left.BonusID != right.BonusID || left.TieWinnerID != right.TieWinnerID || len(left.Entries) != len(right.Entries) {
		return false
	}
	for index := range left.Entries {
		if left.Entries[index] != right.Entries[index] {
			return false
		}
	}
	return true
}

func appendReceipt(state *State, event Event, outcome Outcome) {
	state.Receipts = append(state.Receipts, Receipt{Event: cloneEvent(event), Outcome: outcome})
}

func cloneState(state State) State {
	clone := state
	if state.Players != nil {
		clone.Players = make([]Player, len(state.Players))
		for index, player := range state.Players {
			clone.Players[index] = player
			clone.Players[index].Equipment = cloneEquipment(player.Equipment)
		}
	}
	if state.Bonuses != nil {
		clone.Bonuses = append([]Bonus(nil), state.Bonuses...)
	}
	if state.Receipts != nil {
		clone.Receipts = make([]Receipt, len(state.Receipts))
		for index, receipt := range state.Receipts {
			clone.Receipts[index] = receipt
			clone.Receipts[index].Event = cloneEvent(receipt.Event)
		}
	}
	return clone
}

func cloneEquipment(state equipment.State) equipment.State {
	clone := state
	if state.RemainingUses != nil {
		clone.RemainingUses = append([]equipment.ItemUses(nil), state.RemainingUses...)
	}
	if state.Effects != nil {
		clone.Effects = append([]equipment.Effect(nil), state.Effects...)
	}
	if state.Actions != nil {
		clone.Actions = append([]equipment.ActionReceipt(nil), state.Actions...)
	}
	return clone
}

func cloneEvent(event Event) Event {
	clone := event
	if event.Entries != nil {
		clone.Entries = append([]CentreEntry(nil), event.Entries...)
	}
	return clone
}
