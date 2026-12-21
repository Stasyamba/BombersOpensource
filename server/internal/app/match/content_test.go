package match

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func contentWorld(t *testing.T, arena string, chosen ...string) (catalog.Release, []domainprofile.Snapshot, game.World) {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS("../../../.."))
	if err != nil {
		t.Fatal(err)
	}
	profiles := []domainprofile.Snapshot{{ID: "a", SelectedCharacterCode: "r2-d3"}, {ID: "b", SelectedCharacterCode: "zombie"}}
	selected := "small-medkit"
	if len(chosen) > 0 {
		selected = chosen[0]
	}
	for i := range profiles {
		profiles[i].SelectedItemCode = selected
		for _, code := range []string{"dynamite", "mine", "smoke", "chameleon", "small-medkit", "medium-medkit"} {
			profiles[i].OwnedItems = append(profiles[i].OwnedItems, domainprofile.OwnedItem{Code: code, OwnedUses: 2})
		}
	}
	state, err := NewWorldOnMap(release, "content-match", arena, 1, profiles)
	if err != nil {
		t.Fatal(err)
	}
	return release, profiles, state
}
func contentActor(t *testing.T, chosen ...string) *Owner {
	t.Helper()
	_, _, state := contentWorld(t, "fields-1", chosen...)
	return NewOwner(state, map[string]string{"a": "A", "b": "B"}, ownership.StaticView(ownership.ReadyState{Ready: true, Generation: 1, LastProof: time.Now()}))
}
func usesOf(actor *Owner, code string) int {
	for _, item := range actor.equipmentFor("a").Items {
		if item.Code == code {
			return item.Uses
		}
	}
	return 0
}
func TestContentWorldBothAcceptedArenasAndFrozenHeroes(t *testing.T) {
	for _, tc := range []struct {
		code   string
		crates int
	}{{"fields-1", 66}, {"fields-2", 56}, {"castle-1", 86}, {"castle-2", 48}} {
		t.Run(tc.code, func(t *testing.T) {
			release, profiles, state := contentWorld(t, tc.code)
			arena, _ := release.Map(tc.code)
			crates := 0
			for _, cell := range state.Map.PublicSnapshot().Cells {
				if cell.Kind == mapstate.CellCrate {
					crates++
				}
			}
			if crates != tc.crates {
				t.Fatalf("crates=%d want %d", crates, tc.crates)
			}
			inspection, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 1})
			if err != nil {
				t.Fatal(err)
			}
			for _, cell := range inspection.PublicSnapshot().Cells {
				if cell.Kind != mapstate.CellCrate {
					continue
				}
				if err := inspection.StartDestruction(cell.Cell, "inspect"); err != nil {
					t.Fatal(err)
				}
				if _, err := inspection.CompleteDestruction(cell.Cell, "inspect"); err != nil {
					t.Fatal(err)
				}
			}
			bonusCounts := map[mapstate.BonusKind]int{}
			for _, cell := range inspection.PublicSnapshot().Cells {
				if cell.Kind == mapstate.CellVisibleBonus {
					bonusCounts[cell.Bonus]++
				}
			}
			for kind, want := range map[mapstate.BonusKind]int{mapstate.BonusCapacity: 8, mapstate.BonusPower: 8, mapstate.BonusSpeed: 8, mapstate.BonusHeal: 4, mapstate.BonusGold: 5} {
				if bonusCounts[kind] != want {
					t.Fatalf("%s hidden bonus count=%d want %d", kind, bonusCounts[kind], want)
				}
			}
			starts := map[geometry.Cell]bool{}
			for _, spawn := range arena.Spawns {
				starts[geometry.Cell{Col: int64(spawn.Column), Row: int64(spawn.Row)}] = true
			}
			used := map[geometry.Cell]bool{}
			for _, player := range state.Players {
				cell := geometry.ResolveCell(player.Movement.Position)
				if !starts[cell] || used[cell] {
					t.Fatalf("invalid or reused start %v", cell)
				}
				used[cell] = true
			}
			if state.Players[0].Equipment.Hero.MaxHealth != 15 || state.Players[1].Equipment.Hero.MaxHealth != 20 {
				t.Fatal("hero health does not match accepted catalog")
			}
			for i, item := range profiles[0].OwnedItems {
				if item.Code == "small-medkit" {
					profiles[0].OwnedItems[i].OwnedUses = 5
				}
			}
			if state.Players[0].Equipment.RemainingUses[0].Uses != 2 {
				t.Fatal("frozen equipment aliases durable profile")
			}
			if _, err := game.Step(game.Request{State: state, UntilUS: 25_000}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCastleArenasPlaceTwoThroughFourPlayersOnDistinctStarts(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../../.."))
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"castle-1", "castle-2"} {
		for count := 2; count <= 4; count++ {
			profiles := make([]domainprofile.Snapshot, count)
			for index := range profiles {
				profiles[index] = domainprofile.Snapshot{ID: string(rune('a' + index)), SelectedCharacterCode: "joe"}
			}
			state, err := NewWorldOnMap(release, "castle-start-check", code, 19, profiles)
			if err != nil {
				t.Fatalf("%s %d players: %v", code, count, err)
			}
			starts := map[geometry.Cell]bool{}
			for _, player := range state.Players {
				cell := geometry.ResolveCell(player.Movement.Position)
				if starts[cell] {
					t.Fatalf("%s %d reused start %v", code, count, cell)
				}
				starts[cell] = true
			}
			if len(starts) != count {
				t.Fatalf("%s %d distinct starts=%d", code, count, len(starts))
			}
		}
	}
}
func TestContentRejectedActionDoesNotStopOtherPlayerOrSpendStock(t *testing.T) {
	actor := contentActor(t)
	actor.inputs <- input{profileID: "a", kind: "use_item", item: "small-medkit", cursor: 1}
	actor.inputs <- input{profileID: "b", kind: "move", direction: "left", pressed: true, cursor: 1}
	actor.step()
	if actor.state.NowUS != 25_000 || actor.cursors["b"] != 1 || usesOf(actor, "small-medkit") != 2 {
		t.Fatalf("tick/cursor/uses=%d/%d/%d", actor.state.NowUS, actor.cursors["b"], usesOf(actor, "small-medkit"))
	}
	if actor.actions["a"].Error != "Здоровье полное. Аптечка сохранена." {
		t.Fatalf("rejection=%+v", actor.actions["a"])
	}
}
func TestContentItemReplayPlacementAndNextMatchStock(t *testing.T) {
	for _, code := range []string{"dynamite", "mine", "smoke", "chameleon"} {
		t.Run(code, func(t *testing.T) {
			actor := contentActor(t, code)
			starting := 2
			if code == "mine" {
				starting = 6
			}
			actor.inputs <- input{profileID: "a", kind: "use_item", item: code, cursor: 1}
			actor.step()
			if usesOf(actor, code) != starting-1 {
				t.Fatalf("use %s rejected: %+v", code, actor.actions["a"])
			}
			actor.inputs <- input{profileID: "a", kind: "use_item", item: code, cursor: 1}
			actor.inputs <- input{profileID: "a", kind: "use_item", item: "small-medkit", cursor: 1}
			actor.step()
			if usesOf(actor, code) != starting-1 || usesOf(actor, "small-medkit") != 0 {
				t.Fatal("replayed cursor spent stock")
			}
			if code == "dynamite" || code == "mine" || code == "chameleon" {
				actor.inputs <- input{profileID: "a", kind: "use_item", item: code, cursor: 2}
				actor.step()
				if usesOf(actor, code) != starting-1 || actor.actions["a"].Error == "" {
					t.Fatal("unavailable repeated effect spent stock")
				}
			}
			if code == "mine" && len(actor.state.Mines.Mines) != 1 {
				t.Fatalf("one use placed %d mines", len(actor.state.Mines.Mines))
			}
			if actor.state.Players[0].Equipment.AvailableOrdinaryBombs != 1 {
				t.Fatal("item changed ordinary bomb charge")
			}
			_, _, fresh := contentWorld(t, "fields-1", code)
			for _, item := range fresh.Players[0].Equipment.RemainingUses {
				if item.Uses != starting {
					t.Fatal("match stock did not reset")
				}
			}
		})
	}
}
func TestContentMedkitsHealToCapWithoutChangingImmunity(t *testing.T) {
	for _, tc := range []struct {
		code         string
		health, want int
	}{{"small-medkit", 3, 8}, {"medium-medkit", 3, 13}, {"medium-medkit", 12, 15}} {
		t.Run(tc.code+string(rune('0'+tc.health)), func(t *testing.T) {
			actor := contentActor(t, tc.code)
			actor.state.Players[0].Equipment.Hero.Health = tc.health
			actor.state.Players[0].Equipment.Hero.InvulnerableUntilUS = 1_000_000
			actor.inputs <- input{profileID: "a", kind: "use_item", item: tc.code, cursor: 1}
			actor.step()
			hero := actor.state.Players[0].Equipment.Hero
			if hero.Health != tc.want || hero.InvulnerableUntilUS != 1_000_000 || usesOf(actor, tc.code) != 1 {
				t.Fatalf("heal=%+v uses=%d error=%s", hero, usesOf(actor, tc.code), actor.actions["a"].Error)
			}
		})
	}
}
func TestContentSnapshotKeepsPrivateStockAndOriginalMineVisibility(t *testing.T) {
	// D97 splits the old multi-type scene into fixed-type matches; each original
	// visibility/duration/immunity expectation remains independent of the bag.
	for _, code := range []string{"mine", "smoke", "chameleon"} {
		t.Run(code, func(t *testing.T) {
			actor := contentActor(t, code)
			actor.characters = map[string]string{"a": "r2-d3", "b": "zombie"}
			actor.inputs <- input{profileID: "a", kind: "use_item", item: code, cursor: 1}
			actor.step()
			for actor.state.NowUS < 2_000_000 {
				actor.step()
			}
			a, b := &subscription{out: make(chan app.MatchView, 1)}, &subscription{out: make(chan app.MatchView, 1)}
			actor.subscriptions = map[string]map[*subscription]struct{}{"a": {a: {}}, "b": {b: {}}}
			actor.broadcast()
			own, other := <-a.out, <-b.out
			if code == "mine" && (len(own.Mines) != 1 || !own.Mines[0].Own || !own.Mines[0].Armed || other.Mines[0].Own || !other.Mines[0].Armed) {
				t.Fatalf("mine visibility own=%+v other=%+v", own.Mines, other.Mines)
			}
			if code == "smoke" && (len(own.Smoke) != 1 || own.Smoke[0] != other.Smoke[0] || own.Smoke[0].ExpiresAtUS-own.Smoke[0].StartsAtUS != 130_000_000) {
				t.Fatal("smoke must be the same130second area for both viewers")
			}
			starting := 2
			if code == "mine" {
				starting = 6
			}
			if len(own.Equipment.Items) != 1 || len(other.Equipment.Items) != 1 ||
				own.Equipment.Items[0].Uses != starting-1 || other.Equipment.Items[0].Uses != starting ||
				own.Equipment.Items[0].Total != starting || other.Equipment.Items[0].Total != starting {
				t.Fatal("personal inventory crossed recipients")
			}
			if own.Players[0].Character != "r2-d3" || (code == "chameleon" && !own.Players[0].Camouflage) {
				t.Fatal("frozen character or effect missing")
			}
			if own.Equipment.Selected != code {
				t.Fatal("use implicitly changed frozen selection")
			}
		})
	}
}

func TestContentOldActionReplayRemainsRejectedAfterReceiptWindow(t *testing.T) {
	actor := contentActor(t, "smoke")
	actor.inputs <- input{profileID: "a", kind: "use_item", item: "smoke", cursor: 1}
	actor.step()
	for cursor := uint64(2); cursor <= 140; cursor++ {
		actor.inputs <- input{profileID: "a", kind: "select_item", item: "smoke", cursor: cursor}
		actor.step()
	}
	if len(actor.state.Players[0].Equipment.Actions) > 64 {
		t.Fatal("selection history is unbounded")
	}
	actor.inputs <- input{profileID: "a", kind: "use_item", item: "smoke", cursor: 1}
	actor.step()
	if usesOf(actor, "smoke") != 1 || len(actor.state.Smoke.Areas) != 1 {
		t.Fatal("old replay created another effect after receipts were trimmed")
	}
}

func TestContentHUDWireUsesLogicalSpiralAndRecipientPickupTotals(t *testing.T) {
	actor := contentActor(t)
	actor.levels["a"] = 7
	actor.levels["b"] = 3
	preview := actor.preview()
	if preview.Spiral.StartsAtUS != 90_000_000 || preview.Spiral.Active || preview.Players[0].OrdinaryPowerCells != 1 || preview.Players[0].Level != 7 {
		t.Fatalf("countdown HUD=%#v", preview)
	}
	actor.applyPickupDeltas([]game.PickupDelta{{PlayerID: "a", Capacity: 1, PowerCells: 2, SpeedMilliCellsPerSecond: 125, HealedHealth: 4, Gold: 7, Collected: game.PickupCollections{Capacity: 1, Range: 2, Speed: 1, Health: 1, Gold: 1}}})
	actor.state.NowUS = 90_000_000
	a, b := &subscription{out: make(chan app.MatchView, 2)}, &subscription{out: make(chan app.MatchView, 2)}
	actor.subscriptions = map[string]map[*subscription]struct{}{"a": {a: {}}, "b": {b: {}}}
	actor.broadcast()
	own, other := <-a.out, <-b.out
	want := app.MatchPickupTotalsView{Capacity: 1, PowerCells: 2, SpeedMilliCellsPerSecond: 125, HealedHealth: 4, Gold: 7, Collected: app.MatchPickupCollectionsView{Capacity: 1, Range: 2, Speed: 1, Health: 1, Gold: 1}}
	if !own.Spiral.Active || own.Spiral.StartsAtUS != 90_000_000 || own.PickupTotals != want {
		t.Fatalf("own live HUD=%#v", own)
	}
	if other.PickupTotals != (app.MatchPickupTotalsView{}) || other.Players[0].Level != 7 || other.Players[0].OrdinaryPowerCells != 1 {
		t.Fatalf("other live HUD leaked totals or omitted roster=%#v", other)
	}
	actor.broadcast()
	if repeated := <-a.out; repeated.PickupTotals != want {
		t.Fatalf("snapshot resend duplicated pickup totals=%#v", repeated.PickupTotals)
	}
}

func TestWorldReceivesOnlyTheEquippedTypeAndNoneIsEmpty(t *testing.T) {
	release, _, _ := contentWorld(t, "fields-1")
	profiles := []domainprofile.Snapshot{{ID: "one", SelectedCharacterCode: "joe", SelectedItemCode: "dynamite", OwnedItems: []domainprofile.OwnedItem{{Code: "dynamite", OwnedUses: 3}, {Code: "smoke", OwnedUses: 3}}}, {ID: "none", SelectedCharacterCode: "joe", OwnedItems: []domainprofile.OwnedItem{{Code: "mine", OwnedUses: 5}}}}
	state, err := NewWorldOnMap(release, "single-type", "fields-1", 1, profiles)
	if err != nil {
		t.Fatal(err)
	}
	first, none := state.Players[0].Equipment, state.Players[1].Equipment
	if string(first.SelectedItem) != "dynamite" || len(first.RemainingUses) != 1 || string(first.RemainingUses[0].Item) != "dynamite" || first.RemainingUses[0].Uses != 3 {
		t.Fatalf("frozen=%+v", first)
	}
	if none.SelectedItem != "" || len(none.RemainingUses) != 0 || none.AvailableOrdinaryBombs != 1 {
		t.Fatalf("none=%+v", none)
	}
	if len(profiles[0].OwnedItems) != 2 || profiles[0].OwnedItems[1].OwnedUses != 3 {
		t.Fatal("persistent stock was filtered destructively")
	}
}

func TestFrozenMineTiersExpandToPermanentMatchStock(t *testing.T) {
	release, profiles, _ := contentWorld(t, "fields-1", "mine")
	for index, expected := range []int{3, 6, 9, 12, 15} {
		tiers := int64(index + 1)
		t.Run(strconv.Itoa(index+1), func(t *testing.T) {
			profiles[0].OwnedItems = []domainprofile.OwnedItem{{Code: "mine", OwnedUses: tiers}, {Code: "dynamite", OwnedUses: 5}}
			state, err := NewWorldOnMap(release, "mine-tiers", "fields-1", 1, profiles)
			if err != nil {
				t.Fatal(err)
			}
			stock := state.Players[0].Equipment.RemainingUses
			if len(stock) != 1 || stock[0].Item != "mine" || stock[0].Uses != expected || profiles[0].OwnedItems[0].OwnedUses != tiers {
				t.Fatalf("tier=%d stock=%+v profile=%+v", tiers, stock, profiles[0].OwnedItems)
			}
		})
	}
	profiles[0].OwnedItems = []domainprofile.OwnedItem{{Code: "mine", OwnedUses: 6}}
	if _, err := NewWorldOnMap(release, "invalid-tiers", "fields-1", 1, profiles); err == nil {
		t.Fatal("accepted six frozen mine purchase tiers")
	}
}
