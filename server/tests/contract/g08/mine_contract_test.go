package g08_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
)

func TestMineContract_G08ContactProducesOneG06InputAndConsumesMine(t *testing.T) {
	state := mine.State{Active: true, Mines: []mine.Mine{{
		ID:         "mine-1",
		OwnerID:    "owner",
		Cell:       geometry.Cell{Col: 1, Row: 0},
		PlacedAtUS: 0,
	}}}
	event := mine.Event{
		ID:     "external-contact",
		Kind:   mine.EventContact,
		AtUS:   2_000_000,
		MineID: "mine-1",
		Entries: []mine.Entry{{
			HeroID:      "owner",
			Position:    geometry.Point{X: 20_000, Y: 0},
			EnteredAtUS: 2_000_000,
		}},
	}
	beforeState, beforeEvent := cloneState(state), cloneEvent(event)

	result, err := mine.Resolve(state, event)
	if err != nil {
		t.Fatalf("Resolve contact: %v", err)
	}
	wantOutcome := mine.Outcome{Kind: mine.OutcomeTriggered, MineID: "mine-1", HeroID: "owner", AtUS: 2_000_000, RefundedUses: 0, CreatedCrossBlast: false}
	wantContact := damage.Contact{HeroID: "owner", Kind: damage.OrdinaryDamage, Amount: 15}
	if len(result.State.Mines) != 0 || !reflect.DeepEqual(result.Outcomes, []mine.Outcome{wantOutcome}) || !reflect.DeepEqual(result.DamageContacts, []damage.Contact{wantContact}) {
		t.Fatalf("G08 result = %#v, want consumed mine, one outcome, and one G06 contact", result)
	}
	if !reflect.DeepEqual(state, beforeState) || !reflect.DeepEqual(event, beforeEvent) {
		t.Fatalf("Resolve mutated caller input: state=%#v event=%#v", state, event)
	}

	resolved, deaths, err := damage.ApplyMoment(damage.State{Heroes: []damage.Hero{{ID: "owner", Health: 20, MaxHealth: 20, Alive: true}}}, damage.Batch{AtUS: event.AtUS, Contacts: result.DamageContacts})
	if err != nil || resolved.Heroes[0].Health != 5 || len(deaths.Deaths) != 0 {
		t.Fatalf("G06 result = %#v deaths=%#v err=%v, want owner at 5 and alive", resolved, deaths, err)
	}
}

func TestMineContract_G08RejectedEventIsIndependentOfG13BatchOrdering(t *testing.T) {
	state := mine.State{Active: true, Mines: []mine.Mine{{ID: "mine-1", OwnerID: "owner", Cell: geometry.Cell{Col: 1}}}}
	event := mine.Event{ID: "invalid", Kind: mine.EventContact, AtUS: -1, MineID: "mine-1"}
	beforeState, beforeEvent := cloneState(state), cloneEvent(event)
	result, err := mine.Resolve(state, event)
	if !errors.Is(err, mine.ErrInvalidEvent) {
		t.Fatalf("Resolve invalid event error = %v, want ErrInvalidEvent", err)
	}
	if !reflect.DeepEqual(result, mine.Result{}) || !reflect.DeepEqual(state, beforeState) || !reflect.DeepEqual(event, beforeEvent) {
		t.Fatalf("invalid boundary result/input = %#v / %#v / %#v, want empty result and unchanged input", result, state, event)
	}
}

func cloneState(state mine.State) mine.State {
	copy := state
	copy.Mines = append([]mine.Mine{}, state.Mines...)
	return copy
}

func cloneEvent(event mine.Event) mine.Event {
	clone := event
	if event.Entries != nil {
		clone.Entries = make([]mine.Entry, len(event.Entries))
		copy(clone.Entries, event.Entries)
	}
	return clone
}
