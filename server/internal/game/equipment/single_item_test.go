package equipment_test

import (
	"errors"
	"fmt"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"reflect"
	"testing"
)

func TestFrozenTypeRejectsOtherOwnedSelectAndUseWithoutSpending(t *testing.T) {
	fixture := loadFixture(t)
	for _, selected := range []equipment.ItemCode{equipment.Dynamite, equipment.Mine, equipment.Smoke, equipment.Chameleon, equipment.SmallMedkit, equipment.MediumMedkit} {
		t.Run(string(selected), func(t *testing.T) {
			owned := []equipment.ItemUses{}
			for _, item := range fixture.Items {
				owned = append(owned, equipment.ItemUses{Item: equipment.ItemCode(item.Code), Uses: item.MaxUsesPerMatch})
			}
			profile := profileFor(fixture, "joe", owned, selected)
			state := mustStart(t, matchOne, profile)
			state.Hero.Health = 1
			other := equipment.Dynamite
			if selected == other {
				other = equipment.Smoke
			}
			before := cloneState(state)
			after, _, err := equipment.Select(state, equipment.SelectRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "forbidden-select", Item: other})
			if !errors.Is(err, equipment.ErrNotEquipped) || !reflect.DeepEqual(after, before) {
				t.Fatal("other owned type could be selected or mutated state")
			}
			after, _, err = equipment.Use(state, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "forbidden-use", Item: other, AtUS: 1})
			if !errors.Is(err, equipment.ErrNotEquipped) || !reflect.DeepEqual(after, before) {
				t.Fatal("direct use bypassed frozen type")
			}
			request := equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "ordinary-use", Item: selected, AtUS: 1}
			used, _ := mustUse(t, state, request)
			if usesOf(used, selected) != usesOf(before, selected)-1 || used.AvailableOrdinaryBombs != before.AvailableOrdinaryBombs {
				t.Fatal("selected use changed wrong allowance")
			}
			replayed, _ := mustUse(t, used, request)
			if !reflect.DeepEqual(used, replayed) {
				t.Fatal("retry spent twice")
			}
			fresh := mustStart(t, "next", profile)
			if usesOf(fresh, selected) != usesOf(before, selected) {
				t.Fatal("next match did not restore bought capacity")
			}
		})
	}
	none := mustStart(t, matchOne, profileFor(fixture, "joe", nil, ""))
	_, _, err := equipment.Use(none, equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: "none", Item: equipment.Dynamite, AtUS: 1})
	if !errors.Is(err, equipment.ErrNotEquipped) {
		t.Fatal("none permitted an item")
	}
}

func TestFrozenCapacityThreeAndFiveExhaustRetryAndNewMatch(t *testing.T) {
	fixture := loadFixture(t)
	for _, tc := range []struct {
		item equipment.ItemCode
		uses int
	}{{equipment.Dynamite, 5}, {equipment.Smoke, 3}} {
		t.Run(string(tc.item), func(t *testing.T) {
			p := profileFor(fixture, "joe", []equipment.ItemUses{{Item: tc.item, Uses: tc.uses}}, tc.item)
			state := mustStart(t, matchOne, p)
			var last equipment.UseRequest
			for n := 0; n < tc.uses; n++ {
				last = equipment.UseRequest{MatchID: matchOne, OwnerID: joeOwner, ActionID: equipment.ActionID(fmt.Sprint("use-", n)), Item: tc.item, AtUS: int64(n + 1)}
				state, _ = mustUse(t, state, last)
			}
			if usesOf(state, tc.item) != 0 {
				t.Fatal("capacity was not exhausted")
			}
			before := cloneState(state)
			state, _ = mustUse(t, state, last)
			if !reflect.DeepEqual(state, before) {
				t.Fatal("exhausted retry spent or reset capacity")
			}
			next := last
			next.ActionID = "past-capacity"
			next.AtUS++
			rejected, _, err := equipment.Use(state, next)
			if !errors.Is(err, equipment.ErrNoUses) || !reflect.DeepEqual(rejected, before) {
				t.Fatal("exhaustion was bypassed", err)
			}
			fresh := mustStart(t, "new-match", p)
			if usesOf(fresh, tc.item) != tc.uses {
				t.Fatal("new match did not restore permanent capacity")
			}
		})
	}
}
