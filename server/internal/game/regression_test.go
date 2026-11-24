package game_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
)

type regressionFixture struct {
	Version  string `json:"version"`
	TimeUnit string `json:"time_unit"`
	Segment  struct {
		SpeedUnitsPerSecond int64 `json:"speed_units_per_second"`
		ElapsedUS           int64 `json:"elapsed_us"`
		PartitionUS         int64 `json:"partition_us"`
		FireContactAtUS     int64 `json:"fire_contact_at_us"`
		CentreContactAtUS   int64 `json:"centre_contact_at_us"`
		EndAxis             int64 `json:"end_axis"`
		FireDamage          int   `json:"fire_damage"`
		HealthBefore        int   `json:"health_before"`
		HealthAfter         int   `json:"health_after"`
		ImmunityUntilUS     int64 `json:"immunity_until_us"`
	} `json:"segment_contact"`
	Prepared struct {
		UsesBefore int `json:"uses_before"`
		UsesAfter  int `json:"uses_after"`
		Dynamite   struct {
			Damage         int   `json:"damage"`
			BaseRangeCells int   `json:"base_range_cells"`
			FuseUS         int64 `json:"fuse_us"`
			FireDurationUS int64 `json:"fire_duration_us"`
		} `json:"dynamite"`
		MineArmUS                     int64 `json:"mine_arm_us"`
		SmokeLifetimeUS               int64 `json:"smoke_lifetime_us"`
		CapacityDelta                 int   `json:"capacity_delta"`
		SpeedDeltaMilliCellsPerSecond int   `json:"speed_delta_milli_cells_per_second"`
		HealDelta                     int   `json:"heal_delta"`
	} `json:"prepared_items"`
	Pulse struct {
		WorldNowUS    int64 `json:"world_now_us"`
		EarlyPlacedUS int64 `json:"early_placed_at_us"`
		LaterPlacedUS int64 `json:"later_placed_at_us"`
		EarlyPulseUS  int64 `json:"early_pulse_at_us"`
		LaterPulseUS  int64 `json:"later_pulse_at_us"`
		ObserveAtUS   int64 `json:"observe_at_us"`
	} `json:"bomb_pulse"`
	Opaque struct {
		OrdinaryFireID    string `json:"ordinary_fire_id"`
		DynamiteFireID    string `json:"dynamite_fire_id"`
		DestructionID     string `json:"destruction_id"`
		OrdinaryExpiresUS int64  `json:"ordinary_expires_at_us"`
		DynamiteExpiresUS int64  `json:"dynamite_expires_at_us"`
	} `json:"opaque_identity"`
}

func loadRegressionFixture(t *testing.T) regressionFixture {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "G13", "regressions-v7.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture regressionFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestRegressionFixture_G13T7CalibratesAcceptedComponents(t *testing.T) {
	fixture := loadRegressionFixture(t)
	if fixture.Version != "g13-world-compose/regressions-v7" || fixture.TimeUnit != "match-relative integer microseconds" {
		t.Fatalf("fixture identity = %q / %q", fixture.Version, fixture.TimeUnit)
	}
	if fixture.Segment.SpeedUnitsPerSecond != 100_000 || fixture.Segment.ElapsedUS != 800_000 || fixture.Segment.PartitionUS != 50_000 || fixture.Segment.FireContactAtUS != 100_000 || fixture.Segment.CentreContactAtUS != 200_000 || fixture.Segment.EndAxis != 80_000 || fixture.Segment.FireDamage != 5 || fixture.Segment.HealthBefore != 15 || fixture.Segment.HealthAfter != 10 || fixture.Segment.ImmunityUntilUS != 3_100_000 {
		t.Fatalf("segment fixture = %#v", fixture.Segment)
	}
	if fixture.Prepared.UsesBefore != 1 || fixture.Prepared.UsesAfter != 0 || fixture.Prepared.Dynamite.Damage != 15 || fixture.Prepared.Dynamite.BaseRangeCells != 5 || fixture.Prepared.Dynamite.FuseUS != 2_000_000 || fixture.Prepared.Dynamite.FireDurationUS != 1_500_000 || fixture.Prepared.MineArmUS != 2_000_000 || fixture.Prepared.SmokeLifetimeUS != 130_000_000 || fixture.Prepared.CapacityDelta != 1 || fixture.Prepared.SpeedDeltaMilliCellsPerSecond != 125 || fixture.Prepared.HealDelta != 5 {
		t.Fatalf("prepared fixture = %#v", fixture.Prepared)
	}
	if fixture.Prepared.Dynamite.FireDurationUS != blast.DynamiteFireDurationUS || fixture.Prepared.MineArmUS != mine.ArmDelayUS || fixture.Prepared.SmokeLifetimeUS != smoke.LifetimeUS {
		t.Fatalf("accepted component timing drift: fixture=%#v", fixture.Prepared)
	}
	if fixture.Pulse.WorldNowUS != 500_000 || fixture.Pulse.EarlyPlacedUS != 0 || fixture.Pulse.LaterPlacedUS != 500_000 || fixture.Pulse.EarlyPulseUS != 2_400_000 || fixture.Pulse.LaterPulseUS != 3_200_000 || fixture.Pulse.ObserveAtUS != 2_500_000 {
		t.Fatalf("pulse fixture = %#v", fixture.Pulse)
	}
	if fixture.Opaque.OrdinaryFireID != "opaque/777777/fire/not-a-source" || fixture.Opaque.DynamiteFireID != "opaque/888888/fire/not-a-source" || fixture.Opaque.DestructionID != "crate-effect#opaque" || fixture.Opaque.OrdinaryExpiresUS != 1_000_000 || fixture.Opaque.DynamiteExpiresUS != 1_500_000 {
		t.Fatalf("opaque identity fixture = %#v", fixture.Opaque)
	}

	t.Run("G01 exact axial fire contacts", func(t *testing.T) {
		for _, route := range regressionFireRoutes() {
			t.Run(route.name, func(t *testing.T) {
				grid := mustRouteMap(t).Passability()
				trace, err := geometry.TraceAxis(geometry.TraceRequest{Grid: grid, Start: route.start, Direction: route.direction, Motion: geometry.AxisMotion{SpeedUnitsPerSecond: fixture.Segment.SpeedUnitsPerSecond, ElapsedUS: fixture.Segment.ElapsedUS}, FireCells: []geometry.Cell{route.fireCell}})
				if err != nil {
					t.Fatal(err)
				}
				if len(trace.Contacts) != 1 || trace.Contacts[0].AtUS != fixture.Segment.FireContactAtUS || trace.Position != route.end {
					t.Fatalf("%s trace = %#v, want one contact at %dus and end %#v", route.name, trace, fixture.Segment.FireContactAtUS, route.end)
				}
			})
		}
	})

	t.Run("G01 centre entry", func(t *testing.T) {
		atUS, err := geometry.FirstReachedUS(geometry.AxisMotion{SpeedUnitsPerSecond: fixture.Segment.SpeedUnitsPerSecond, ElapsedUS: fixture.Segment.ElapsedUS}, geometry.UnitsPerCell/2)
		if err != nil || atUS != fixture.Segment.CentreContactAtUS {
			t.Fatalf("centre entry at = %d, err=%v", atUS, err)
		}
	})

	t.Run("G04 occupied placement", func(t *testing.T) {
		state := bomb.MatchState{Active: true, Owners: []bomb.Owner{{ID: "anna", Alive: true, Capacity: 1, AvailableCharges: 1}}}
		got, _, err := bomb.Place(state, bomb.PlaceRequest{BombID: "occupied", OwnerID: "anna", OwnerCell: geometry.Cell{}, TargetCell: geometry.Cell{}, TargetPassable: true, TargetHasItem: true})
		if !errors.Is(err, bomb.ErrOccupiedCell) || !reflect.DeepEqual(got, state) {
			t.Fatalf("occupied placement state=%#v err=%v", got, err)
		}
	})

	t.Run("G04 minimum pulse ignores slice order", func(t *testing.T) {
		for _, bombs := range regressionBombOrders(fixture) {
			state := bomb.MatchState{Active: true, Owners: []bomb.Owner{{ID: "anna", Alive: true, Capacity: 1}, {ID: "boris", Alive: true, Capacity: 1}}, Bombs: bombs}
			next, explosions, err := bomb.Activate(state, bomb.ActivationRequest{AtUS: fixture.Pulse.EarlyPulseUS})
			if err != nil || len(explosions) != 1 || explosions[0].BombID != "early" || len(next.Bombs) != 1 || next.Bombs[0].ID != "later" {
				t.Fatalf("ordered activation next=%#v explosions=%#v err=%v", next, explosions, err)
			}
		}
	})
}

func TestStep_G13T7UsesExactSegmentFireContacts(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for _, route := range regressionFireRoutes() {
		t.Run(route.name, func(t *testing.T) {
			state := segmentFireState(t, fixture, route)
			got, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.ElapsedUS})
			if err != nil {
				t.Fatalf("Step %s: %v", route.name, err)
			}
			assertExactFireContact(t, got, fixture)
			if got.State.Players[0].Movement.Position != route.end {
				t.Fatalf("%s end=%#v, want %#v", route.name, got.State.Players[0].Movement.Position, route.end)
			}
		})
	}
}

func TestStep_G13T7KeepsContactTimeAcrossStepPartition(t *testing.T) {
	fixture := loadRegressionFixture(t)
	route := regressionFireRoutes()[0]
	state := segmentFireState(t, fixture, route)
	first, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.PartitionUS})
	if err != nil {
		t.Fatalf("first partition: %v", err)
	}
	if first.State.Damage.HasAppliedMoment || first.State.Players[0].Movement.Position != (geometry.Point{X: 5_000}) {
		t.Fatalf("first partition applied early contact: %#v", first.State)
	}
	second, err := game.Step(game.Request{State: first.State, UntilUS: fixture.Segment.ElapsedUS})
	if err != nil {
		t.Fatalf("second partition: %v", err)
	}
	assertExactFireContact(t, second, fixture)
}

func TestStep_G13T7ResolvesMineAndBonusCrossedBeforeEndpoint(t *testing.T) {
	fixture := loadRegressionFixture(t)
	t.Run("mine", func(t *testing.T) {
		state := canonicalState(t)
		state.Map = mustRouteMap(t)
		state.NowUS = mine.ArmDelayUS
		if err := state.Map.AdvanceTo(state.NowUS); err != nil {
			t.Fatal(err)
		}
		state.Smoke.NowUS = state.NowUS
		state.Spiral.AdvancedUS = state.NowUS
		state.Players[0].Movement = movement.State{Position: geometry.Point{}, Held: []geometry.Direction{geometry.Right}}
		state.Players[1].Movement.Position = geometry.Point{X: 120_000}
		state.Mines = mine.State{Active: true, Mines: []mine.Mine{{ID: "crossing-mine", OwnerID: "boris", Cell: geometry.Cell{Col: 1}, PlacedAtUS: 0}}}
		validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
		validateParticipantPositionsPassable(t, state)

		got, err := game.Step(game.Request{State: state, UntilUS: state.NowUS + fixture.Segment.ElapsedUS})
		if err != nil {
			t.Fatalf("crossing mine Step: %v", err)
		}
		wantContactUS := state.NowUS + fixture.Segment.CentreContactAtUS
		if len(got.State.Mines.Mines) != 0 || got.State.Players[0].Equipment.Hero.Alive || got.State.Damage.AppliedThroughUS != wantContactUS {
			t.Fatalf("crossing mine mines=%#v damage=%#v, want exact contact %dus", got.State.Mines, got.State.Damage, wantContactUS)
		}
	})

	t.Run("bonus", func(t *testing.T) {
		state := stateWithVisibleBonus(t, mapstate.BonusGold, "crossing-gold", 7)
		got, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.ElapsedUS})
		if err != nil {
			t.Fatalf("crossing bonus Step: %v", err)
		}
		wantID := "match-1/round-1/pickup/crossing-gold/200000"
		if len(got.State.Pickups.Bonuses) != 0 || len(got.Intents) != 1 || got.Intents[0] != (game.Intent{ID: wantID, PlayerID: "anna", Kind: game.IntentGoldCredit, Amount: 7}) {
			t.Fatalf("crossing bonus pickups=%#v intents=%#v", got.State.Pickups, got.Intents)
		}
	})
}

type regressionFireRoute struct {
	name      string
	start     geometry.Point
	direction geometry.Direction
	fireCell  geometry.Cell
	end       geometry.Point
}

func regressionFireRoutes() []regressionFireRoute {
	return []regressionFireRoute{
		{name: "right", start: geometry.Point{}, direction: geometry.Right, fireCell: geometry.Cell{Col: 1}, end: geometry.Point{X: 80_000}},
		{name: "left", start: geometry.Point{X: 80_000}, direction: geometry.Left, fireCell: geometry.Cell{Col: 1}, end: geometry.Point{}},
		{name: "down", start: geometry.Point{}, direction: geometry.Down, fireCell: geometry.Cell{Row: 1}, end: geometry.Point{Y: 80_000}},
		{name: "up", start: geometry.Point{Y: 80_000}, direction: geometry.Up, fireCell: geometry.Cell{Row: 1}, end: geometry.Point{}},
	}
}

func segmentFireState(t *testing.T, fixture regressionFixture, route regressionFireRoute) game.World {
	t.Helper()
	state := canonicalState(t)
	state.Map = mustRouteMap(t)
	state.Players[0].Movement = movement.State{Position: route.start, Held: []geometry.Direction{route.direction}}
	state.Players[1].Movement.Position = geometry.Point{X: 120_000}
	state.Fires = []game.ActiveFire{{ID: "match-1/round-1/0/fire/segment", SourceID: "segment", Kind: string(blast.SourceOrdinaryBomb), Damage: fixture.Segment.FireDamage, Cells: []geometry.Cell{route.fireCell}, ExpiresAtUS: blast.OrdinaryFireDurationUS}}
	if err := state.Map.StartEffect(mapstate.Effect{ID: state.Fires[0].ID, Kind: mapstate.EffectFire, Cells: state.Fires[0].Cells, EndsAtUS: state.Fires[0].ExpiresAtUS}); err != nil {
		t.Fatal(err)
	}
	validatePositiveState(t, state, route.fireCell, true)
	validateParticipantPositionsPassable(t, state)
	return state
}

func assertExactFireContact(t *testing.T, got game.Result, fixture regressionFixture) {
	t.Helper()
	hero := got.State.Players[0].Equipment.Hero
	if hero.Health != fixture.Segment.HealthAfter || !hero.Alive || hero.InvulnerableUntilUS != fixture.Segment.ImmunityUntilUS || !got.State.Damage.HasAppliedMoment || got.State.Damage.AppliedThroughUS != fixture.Segment.FireContactAtUS {
		t.Fatalf("fire contact hero=%#v damage=%#v, want exact %dus contact", hero, got.State.Damage, fixture.Segment.FireContactAtUS)
	}
}

func TestStep_G13T7PreparedEquipmentCreatesWorldObjects(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for _, item := range []equipment.ItemCode{equipment.Dynamite, equipment.Mine, equipment.Smoke} {
		t.Run(string(item), func(t *testing.T) {
			state := stateWithItem(t, item)
			actionID := equipment.ActionID("use-" + string(item))
			used, err := game.Step(game.Request{State: state, UntilUS: 0, Commands: []game.Command{{ID: string(actionID), AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: actionID, Item: item, AtUS: 0}}}})
			if err != nil {
				t.Fatalf("use %s: %v", item, err)
			}
			if got := remainingItemUses(used.State.Players[0].Equipment, item); got != fixture.Prepared.UsesAfter || used.State.Players[0].Equipment.AvailableOrdinaryBombs != 1 {
				t.Fatalf("%s stock/ordinary charges = %#v", item, used.State.Players[0].Equipment)
			}
			wantKind := map[equipment.ItemCode]equipment.ResultKind{equipment.Dynamite: equipment.PreparedDynamite, equipment.Mine: equipment.PreparedMine, equipment.Smoke: equipment.PreparedSmoke}[item]
			if len(used.State.Players[0].Equipment.Actions) != 1 || used.State.Players[0].Equipment.Actions[0].Result.Kind != wantKind {
				t.Fatalf("%s action receipt=%#v, want %s", item, used.State.Players[0].Equipment.Actions, wantKind)
			}

			switch item {
			case equipment.Dynamite:
				wantWeapon := equipment.DynamiteResult{Damage: fixture.Prepared.Dynamite.Damage, BaseRangeCells: fixture.Prepared.Dynamite.BaseRangeCells, FuseUS: fixture.Prepared.Dynamite.FuseUS, FireDurationUS: fixture.Prepared.Dynamite.FireDurationUS}
				want := game.Dynamite{ID: string(actionID), OwnerID: "anna", Cell: geometry.Cell{}, PlacedAtUS: 0, Weapon: wantWeapon}
				if len(used.State.Dynamites) != 1 || used.State.Dynamites[0] != want {
					t.Fatalf("prepared dynamite=%#v, want %#v", used.State.Dynamites, want)
				}
				exploded, err := game.Step(game.Request{State: used.State, UntilUS: wantWeapon.FuseUS})
				if err != nil {
					t.Fatalf("advance dynamite fuse: %v", err)
				}
				fire, ok := activeFireBySource(exploded.State.Fires, string(actionID))
				if !ok || len(exploded.State.Dynamites) != 0 || fire.Kind != string(blast.SourceDynamite) || fire.Damage != wantWeapon.Damage || fire.ExpiresAtUS != wantWeapon.FuseUS+wantWeapon.FireDurationUS {
					t.Fatalf("dynamite activation state=%#v", exploded.State)
				}
			case equipment.Mine:
				want := mine.Mine{ID: string(actionID), OwnerID: "anna", Cell: geometry.Cell{}, PlacedAtUS: 0}
				if len(used.State.Mines.Mines) != 1 || used.State.Mines.Mines[0] != want {
					t.Fatalf("prepared mine=%#v, want %#v", used.State.Mines, want)
				}
			case equipment.Smoke:
				want := smoke.Area{ID: smoke.EffectID(actionID), Origin: geometry.Cell{}, StartsAtUS: 0, ExpiresAtUS: fixture.Prepared.SmokeLifetimeUS}
				if len(used.State.Smoke.Areas) != 1 || used.State.Smoke.Areas[0] != want || len(used.Snapshot.Smoke.Areas) != 1 {
					t.Fatalf("prepared smoke state=%#v snapshot=%#v, want %#v", used.State.Smoke, used.Snapshot.Smoke, want)
				}
			}
		})
	}
}

func TestStep_G13T7PickupUsesPreCommandPlayerFacts(t *testing.T) {
	for _, tc := range []struct {
		name        string
		kind        mapstate.BonusKind
		gold        int
		wantIntents int
		prepare     func(*game.World)
		assert      func(*testing.T, game.Result)
	}{
		{name: "gold", kind: mapstate.BonusGold, gold: 1, wantIntents: 1, assert: func(t *testing.T, got game.Result) {
			if got.Intents[0].Kind != game.IntentGoldCredit || got.Intents[0].PlayerID != "boris" {
				t.Fatalf("gold intent=%#v", got.Intents)
			}
		}},
		{name: "capacity", kind: mapstate.BonusCapacity, assert: func(t *testing.T, got game.Result) {
			if player := got.State.Players[1]; player.Equipment.OrdinaryBombCapacity != 2 || player.Equipment.AvailableOrdinaryBombs != 2 {
				t.Fatalf("capacity pickup player=%#v", player)
			}
		}},
		{name: "heal", kind: mapstate.BonusHeal, prepare: func(state *game.World) { state.Players[1].Equipment.Hero.Health = 10 }, assert: func(t *testing.T, got game.Result) {
			if player := got.State.Players[1]; player.Equipment.Hero.Health != 15 {
				t.Fatalf("heal pickup player=%#v", player)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := stateWithVisibleBonus(t, tc.kind, pickup.BonusID("pre-command-"+tc.name), tc.gold)
			state.Players[0].Movement = movement.State{Position: geometry.Point{X: 120_000}}
			state.Players[1].Movement = movement.State{Position: geometry.Point{}, Held: []geometry.Direction{geometry.Right}}
			if tc.prepare != nil {
				tc.prepare(&state)
			}
			got, err := game.Step(game.Request{State: state, UntilUS: 300_000, Commands: []game.Command{{ID: "anna-place", AtUS: 200_000, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "anna-bomb", TargetCell: geometry.Cell{Col: 3}}}}})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.State.Bombs.Bombs) != 1 || got.State.Players[0].Equipment.AvailableOrdinaryBombs != 1 || len(got.State.Pickups.Bonuses) != 0 || len(got.Intents) != tc.wantIntents {
				t.Fatalf("pickup after placement = bombs=%#v anna=%#v bonuses=%#v intents=%#v", got.State.Bombs, got.State.Players[0], got.State.Pickups.Bonuses, got.Intents)
			}
			if tc.assert != nil {
				tc.assert(t, got)
			}
		})
	}
}

func TestStep_G13T7PickupCanRestorePrePulseBombCharge(t *testing.T) {
	state := stateWithVisibleBonus(t, mapstate.BonusGold, "pulse-pickup", 1)
	state.Players[0].Movement = movement.State{Position: geometry.Point{X: 120_000}}
	state.Players[1].Movement = movement.State{Position: geometry.Point{}}
	got, err := game.Step(game.Request{State: state, UntilUS: 2_400_000, Commands: []game.Command{
		{ID: "anna-place", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "anna-bomb", TargetCell: geometry.Cell{Col: 3}}},
		{ID: "boris-right", AtUS: 2_200_000, PlayerID: "boris", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.State.Bombs.Bombs) != 0 || got.State.Players[0].Equipment.AvailableOrdinaryBombs != 0 || len(got.Intents) != 1 || got.Intents[0].PlayerID != "boris" {
		t.Fatalf("pickup after pulse = bombs=%#v anna=%#v intents=%#v", got.State.Bombs, got.State.Players[0], got.Intents)
	}
}

func TestStep_G13T7FullHealthMedkitRejectsWithoutStockDebit(t *testing.T) {
	state := stateWithItem(t, equipment.SmallMedkit)
	before := stateDigest(state)
	request := game.Request{State: state, UntilUS: 0, Commands: []game.Command{{ID: "full-health-medkit", AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "full-health-medkit", Item: equipment.SmallMedkit, AtUS: 0}}}}
	got, err := game.Step(request)
	if !errors.Is(err, game.ErrInvalidStep) {
		t.Fatalf("full-health medkit error=%v, want ErrInvalidStep", err)
	}
	if stateDigest(request.State) != before || stateDigest(got.State) != before || remainingItemUses(got.State.Players[0].Equipment, equipment.SmallMedkit) != 1 {
		t.Fatalf("full-health medkit changed state: before=%s result=%#v", before, got)
	}
}

func TestStep_G13T7PickupUpdatesCanonicalOwnersAndNextStep(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for _, kind := range []mapstate.BonusKind{mapstate.BonusCapacity, mapstate.BonusPower, mapstate.BonusSpeed, mapstate.BonusHeal, mapstate.BonusGold} {
		t.Run(string(kind), func(t *testing.T) {
			state := stateWithVisibleBonus(t, kind, pickup.BonusID("upgrade-"+string(kind)), 0)
			if kind == mapstate.BonusHeal {
				setFixtureHealth(&state, 0, fixture.Segment.HealthBefore-fixture.Prepared.HealDelta)
			}
			if kind == mapstate.BonusGold {
				state.Pickups.Bonuses[0].GoldAmount = 7
			}
			collected, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.CentreContactAtUS})
			if err != nil {
				t.Fatalf("collect %s: %v", kind, err)
			}
			if len(collected.State.Pickups.Bonuses) != 0 {
				t.Fatalf("%s bonus not consumed: %#v", kind, collected.State.Pickups.Bonuses)
			}

			switch kind {
			case mapstate.BonusCapacity:
				want := 1 + fixture.Prepared.CapacityDelta
				assertCapacityEverywhere(t, collected, want)
			case mapstate.BonusPower:
				if got := snapshotPlayer(t, collected.Snapshot, "anna").OrdinaryPowerCells; got != 2 {
					t.Fatalf("ordinary power cells=%d want 2", got)
				}
			case mapstate.BonusSpeed:
				want := 2500 + fixture.Prepared.SpeedDeltaMilliCellsPerSecond
				assertSpeedEverywhere(t, collected, want)
			case mapstate.BonusHeal:
				assertHealthEverywhere(t, collected, fixture.Segment.HealthBefore)
			}
			wantDelta := game.PickupDelta{PlayerID: "anna"}
			switch kind {
			case mapstate.BonusCapacity:
				wantDelta.Capacity = 1
				wantDelta.Collected.Capacity = 1
			case mapstate.BonusPower:
				wantDelta.PowerCells = 1
				wantDelta.Collected.Range = 1
			case mapstate.BonusSpeed:
				wantDelta.SpeedMilliCellsPerSecond = fixture.Prepared.SpeedDeltaMilliCellsPerSecond
				wantDelta.Collected.Speed = 1
			case mapstate.BonusHeal:
				wantDelta.HealedHealth = fixture.Prepared.HealDelta
				wantDelta.Collected.Health = 1
			case mapstate.BonusGold:
				wantDelta.Gold = 7
				wantDelta.Collected.Gold = 1
			}
			if len(collected.PickupDeltas) != 1 || collected.PickupDeltas[0] != wantDelta {
				t.Fatalf("%s pickup evidence=%#v want %#v", kind, collected.PickupDeltas, wantDelta)
			}

			next, err := game.Step(game.Request{State: collected.State, UntilUS: fixture.Segment.CentreContactAtUS + 100_000})
			if err != nil {
				t.Fatalf("next Step after %s: %v", kind, err)
			}
			if len(next.PickupDeltas) != 0 {
				t.Fatalf("%s replayed pickup evidence=%#v", kind, next.PickupDeltas)
			}
			switch kind {
			case mapstate.BonusCapacity:
				assertCapacityEverywhere(t, next, 1+fixture.Prepared.CapacityDelta)
			case mapstate.BonusPower:
				if got := snapshotPlayer(t, next.Snapshot, "anna").OrdinaryPowerCells; got != 2 {
					t.Fatalf("replayed ordinary power cells=%d want 2", got)
				}
			case mapstate.BonusSpeed:
				assertSpeedEverywhere(t, next, 2500+fixture.Prepared.SpeedDeltaMilliCellsPerSecond)
				if next.State.Players[0].Movement.Position.X != 30_500 {
					t.Fatalf("next Step used stale speed: position=%#v", next.State.Players[0].Movement.Position)
				}
			case mapstate.BonusHeal:
				assertHealthEverywhere(t, next, fixture.Segment.HealthBefore)
			}
		})
	}
}

func TestStep_G13T7RejectsBombPlacementOnMineOrVisibleBonus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T) (game.World, game.Request)
	}{
		{
			name: "mine",
			prepare: func(t *testing.T) (game.World, game.Request) {
				state := canonicalState(t)
				state.Map = mustRouteMap(t)
				state.Players[1].Movement.Position = geometry.Point{X: 120_000}
				state.Mines = mine.State{Active: true, Mines: []mine.Mine{{ID: "occupied-mine", OwnerID: "boris", Cell: geometry.Cell{}, PlacedAtUS: 0}}}
				validatePositiveState(t, state, geometry.Cell{}, true)
				validateParticipantPositionsPassable(t, state)
				request := game.Request{State: state, UntilUS: 0, Commands: []game.Command{{ID: "place-on-mine", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "bomb-on-mine", TargetCell: geometry.Cell{}}}}}
				return state, request
			},
		},
		{
			name: "visible bonus",
			prepare: func(t *testing.T) (game.World, game.Request) {
				state := stateWithVisibleBonus(t, mapstate.BonusCapacity, "occupied-bonus", 0)
				request := game.Request{State: state, UntilUS: 200_000, Commands: []game.Command{{ID: "place-on-bonus", AtUS: 200_000, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "bomb-on-bonus", TargetCell: geometry.Cell{Col: 1}}}}}
				return state, request
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, request := tc.prepare(t)
			before := stateDigest(state)
			got, err := game.Step(request)
			if !errors.Is(err, game.ErrInvalidStep) {
				t.Fatalf("occupied placement error=%v, want ErrInvalidStep", err)
			}
			if stateDigest(request.State) != before || stateDigest(got.State) != before {
				t.Fatalf("occupied placement changed state: before=%s got=%#v", before, got)
			}
		})
	}
}

func TestStep_G13T7BombExitAllowsDepartureAndBlocksReentry(t *testing.T) {
	state := canonicalState(t)
	state.Map = mustRouteMap(t)
	state.Players[1].Movement.Position = geometry.Point{X: 120_000}
	validatePositiveState(t, state, geometry.Cell{}, true)
	validateParticipantPositionsPassable(t, state)

	exited, err := game.Step(game.Request{State: state, UntilUS: 400_000, Commands: []game.Command{
		{ID: "a-place", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "exit-bomb", TargetCell: geometry.Cell{}}},
		{ID: "b-move-right", AtUS: 0, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}},
	}})
	if err != nil {
		t.Fatalf("exit own bomb: %v", err)
	}
	if exited.State.Players[0].Movement.Position != (geometry.Point{X: 40_000}) || len(exited.State.Players[0].Movement.EscapeCells) != 0 || len(exited.State.Bombs.Bombs) != 1 {
		t.Fatalf("bomb exit state=%#v", exited.State)
	}

	calibrated, err := movement.Advance(movement.AdvanceRequest{State: movement.State{Position: geometry.Point{X: 40_000}, Held: []geometry.Direction{geometry.Left}}, Grid: mustRouteMap(t).Passability(), SpeedUnitsPerSecond: 100_000, ElapsedUS: 400_000, Blockers: []movement.BlockerChange{{AtUS: 0, Cell: geometry.Cell{}, Blocked: true}}})
	if err != nil || calibrated.State.Position != (geometry.Point{X: 40_000}) {
		t.Fatalf("G02 re-entry calibration=%#v err=%v", calibrated, err)
	}

	reentry, err := game.Step(game.Request{State: exited.State, UntilUS: 800_000, Commands: []game.Command{
		{ID: "a-release-right", AtUS: 400_000, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: false}}},
		{ID: "b-move-left", AtUS: 400_000, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Left, Pressed: true}}},
	}})
	if err != nil {
		t.Fatalf("attempt bomb re-entry: %v", err)
	}
	if reentry.State.Players[0].Movement.Position != (geometry.Point{X: 40_000}) || geometry.ResolveCell(reentry.State.Players[0].Movement.Position) != (geometry.Cell{Col: 1}) {
		t.Fatalf("bomb re-entry position=%#v, want G02 blocked stop at x=40000", reentry.State.Players[0].Movement.Position)
	}
}

func TestStep_G13T7ChoosesMinimumBombPulseAcrossSliceOrder(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for index, bombs := range regressionBombOrders(fixture) {
		name := "later-first"
		if index == 1 {
			name = "early-first"
		}
		t.Run(name, func(t *testing.T) {
			state := pulseWorldState(t, fixture, bombs)
			got, err := game.Step(game.Request{State: state, UntilUS: fixture.Pulse.ObserveAtUS})
			if err != nil {
				t.Fatalf("pulse Step: %v", err)
			}
			if len(got.State.Bombs.Bombs) != 1 || got.State.Bombs.Bombs[0].ID != "later" {
				t.Fatalf("bombs at %dus=%#v, want only later bomb", fixture.Pulse.ObserveAtUS, got.State.Bombs.Bombs)
			}
			fire, ok := activeFireBySource(got.State.Fires, "early")
			if !ok || fire.ExpiresAtUS != fixture.Pulse.EarlyPulseUS+blast.OrdinaryFireDurationUS {
				t.Fatalf("early pulse fire=%#v, want activation at %dus", got.State.Fires, fixture.Pulse.EarlyPulseUS)
			}
		})
	}
}

func TestStep_G13T7TreatsFireIDsAsOpaque(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for _, tc := range []struct {
		name      string
		id        string
		kind      blast.SourceKind
		damage    int
		expiresUS int64
	}{
		{name: "ordinary", id: fixture.Opaque.OrdinaryFireID, kind: blast.SourceOrdinaryBomb, damage: 5, expiresUS: fixture.Opaque.OrdinaryExpiresUS},
		{name: "dynamite", id: fixture.Opaque.DynamiteFireID, kind: blast.SourceDynamite, damage: fixture.Prepared.Dynamite.Damage, expiresUS: fixture.Opaque.DynamiteExpiresUS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			state.Map = mustRouteMap(t)
			state.Players[0].Movement.Position = geometry.Point{Y: 80_000}
			state.Players[1].Movement.Position = geometry.Point{Y: 160_000}
			state.Fires = []game.ActiveFire{{ID: tc.id, SourceID: "source#opaque", Kind: string(tc.kind), Damage: tc.damage, Cells: []geometry.Cell{{Col: 1}}, ExpiresAtUS: tc.expiresUS}}
			if err := state.Map.StartEffect(mapstate.Effect{ID: tc.id, Kind: mapstate.EffectFire, Cells: []geometry.Cell{{Col: 1}}, EndsAtUS: tc.expiresUS}); err != nil {
				t.Fatal(err)
			}
			validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
			validateParticipantPositionsPassable(t, state)

			got, err := game.Step(game.Request{State: state, UntilUS: 0})
			if err != nil {
				t.Fatalf("opaque %s fire ID rejected: %v", tc.name, err)
			}
			if len(got.State.Fires) != 1 || got.State.Fires[0].ID != tc.id || got.State.Fires[0].Kind != string(tc.kind) || got.State.Fires[0].ExpiresAtUS != tc.expiresUS {
				t.Fatalf("opaque %s fire changed: %#v", tc.name, got.State.Fires)
			}
		})
	}
}

func TestStep_G13T7SchedulesTypedCrateDestructionsIndependently(t *testing.T) {
	fixture := loadRegressionFixture(t)
	t.Run("deep copies source IDs", func(t *testing.T) {
		state := pendingDestructionState(t, fixture)
		got, err := game.Step(game.Request{State: state, UntilUS: 0})
		if err != nil {
			t.Fatalf("copy pending destruction: %v", err)
		}
		state.PendingDestructions[0].SourceIDs[0] = "mutated-after-step"
		if len(got.State.PendingDestructions) != 1 || got.State.PendingDestructions[0].SourceIDs[0] != "dynamite-source" {
			t.Fatalf("pending destruction aliases input: %#v", got.State.PendingDestructions)
		}
	})

	t.Run("mixed source maximum lifetime", func(t *testing.T) {
		state := pendingDestructionState(t, fixture)
		ordinaryExpired, err := game.Step(game.Request{State: state, UntilUS: fixture.Opaque.OrdinaryExpiresUS})
		if err != nil {
			t.Fatalf("ordinary expiry: %v", err)
		}
		if kind := mapCellKind(t, ordinaryExpired.Snapshot.Map, geometry.Cell{Col: 1}); kind != mapstate.CellCrate || len(ordinaryExpired.State.PendingDestructions) != 1 || ordinaryExpired.State.PendingDestructions[0].ExpiresAtUS != fixture.Opaque.DynamiteExpiresUS {
			t.Fatalf("crate before mixed maximum kind=%q pending=%#v", kind, ordinaryExpired.State.PendingDestructions)
		}

		completed, err := game.Step(game.Request{State: ordinaryExpired.State, UntilUS: fixture.Opaque.DynamiteExpiresUS})
		if err != nil {
			t.Fatalf("mixed expiry: %v", err)
		}
		if kind := mapCellKind(t, completed.Snapshot.Map, geometry.Cell{Col: 1}); kind == mapstate.CellCrate || len(completed.State.PendingDestructions) != 0 {
			t.Fatalf("typed destruction completion kind=%q pending=%#v", kind, completed.State.PendingDestructions)
		}
	})

	t.Run("obsolete completion cannot open newer layer", func(t *testing.T) {
		state := canonicalState(t)
		state.Map = mustBonusMap(t, 1)
		state.Players[0].Movement.Position = geometry.Point{Y: 80_000}
		state.Players[1].Movement.Position = geometry.Point{Y: 160_000}
		cell := geometry.Cell{Col: 1}
		if err := state.Map.StartCrateDestruction(cell, "obsolete#opaque"); err != nil {
			t.Fatal(err)
		}
		if err := state.Map.StartCrateDestruction(cell, "current#opaque"); err != nil {
			t.Fatal(err)
		}
		opened, err := state.Map.CompleteCrateDestruction(cell, "obsolete#opaque")
		kind := mapCellKind(t, state.Map.PublicSnapshot(), cell)
		if err != nil || opened || kind != mapstate.CellCrate {
			t.Fatalf("G03 obsolete completion opened newer layer: opened=%t kind=%q err=%v", opened, kind, err)
		}
		state.PendingDestructions = []blast.CrateDestruction{{ID: "current#opaque", Cell: cell, SourceIDs: []string{"new"}, ExpiresAtUS: fixture.Opaque.DynamiteExpiresUS}}
		validatePositiveState(t, state, cell, false)
		validateParticipantPositionsPassable(t, state)

		current, err := game.Step(game.Request{State: state, UntilUS: fixture.Opaque.DynamiteExpiresUS})
		if err != nil {
			t.Fatalf("current completion: %v", err)
		}
		if kind := mapCellKind(t, current.Snapshot.Map, cell); kind == mapstate.CellCrate || len(current.State.PendingDestructions) != 0 {
			t.Fatalf("current completion kind=%s pending=%#v", kind, current.State.PendingDestructions)
		}
	})
}

func TestStep_G13T7SortsRealPickupTieIDsBeforePreparedDraw(t *testing.T) {
	fixture := loadRegressionFixture(t)
	for _, swapped := range []bool{false, true} {
		name := "anna-first"
		if swapped {
			name = "boris-first"
		}
		t.Run(name, func(t *testing.T) {
			state := stateWithVisibleBonus(t, mapstate.BonusCapacity, "tied-capacity", 0)
			state.Players[0].Movement.Position = geometry.Point{}
			state.Players[1].Movement = movement.State{Position: geometry.Point{}, Held: []geometry.Direction{geometry.Right}}
			if swapped {
				swapFixturePlayers(&state)
			}
			validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
			validateParticipantPositionsPassable(t, state)
			got, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.CentreContactAtUS, TieDraws: []game.TieDraw{{SubjectID: "tied-capacity", Value: 0}}})
			if err != nil {
				t.Fatalf("tied pickup Step: %v", err)
			}
			if winner := pickupReceiptWinner(got.State.Pickups.Receipts, "tied-capacity"); winner != "anna" {
				t.Fatalf("%s tie winner=%q, want sorted draw winner anna", name, winner)
			}
		})
	}
}

func mustRouteMap(t *testing.T) *mapstate.State {
	t.Helper()
	arena := catalog.Arena{
		Code: "g13-regression-route", LocationCode: "fields", Width: 9, Height: 5,
		Rows:              []string{"....+++++", ".++++++++", ".++++++++", ".++++++++", "....+++++"},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 1, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 17})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func mustBonusMap(t *testing.T, seed uint64) *mapstate.State {
	t.Helper()
	arena := catalog.Arena{
		Code: "g13-regression-bonus", LocationCode: "fields", Width: 9, Height: 5,
		Rows:              []string{".+..+++++", ".++++++++", ".++++++++", ".++++++++", "....+++++"},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}, {Column: 1, Row: 4}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: seed})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func mustMapWithVisibleBonus(t *testing.T, want mapstate.BonusKind) *mapstate.State {
	t.Helper()
	cell := geometry.Cell{Col: 1}
	for seed := uint64(1); seed <= 4096; seed++ {
		state := mustBonusMap(t, seed)
		id := fmt.Sprintf("fixture-reveal-%s-%d", want, seed)
		if err := state.StartCrateDestruction(cell, id); err != nil {
			t.Fatal(err)
		}
		opened, err := state.CompleteCrateDestruction(cell, id)
		if err != nil {
			t.Fatal(err)
		}
		if opened {
			for _, public := range state.PublicSnapshot().Cells {
				if public.Cell == cell && public.Kind == mapstate.CellVisibleBonus && public.Bonus == want {
					return state
				}
			}
		}
	}
	t.Fatalf("no deterministic seed revealed %q at %#v", want, cell)
	return nil
}

func stateWithVisibleBonus(t *testing.T, kind mapstate.BonusKind, id pickup.BonusID, gold int) game.World {
	t.Helper()
	state := canonicalState(t)
	state.Map = mustMapWithVisibleBonus(t, kind)
	state.Players[0].Movement = movement.State{Position: geometry.Point{}, Held: []geometry.Direction{geometry.Right}}
	state.Players[1].Movement.Position = geometry.Point{X: 120_000}
	state.Pickups.Bonuses = []pickup.Bonus{{ID: id, Kind: kind, Cell: geometry.Cell{Col: 1}, GoldAmount: gold}}
	validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
	validateParticipantPositionsPassable(t, state)
	if public := mapCell(t, state.Map.PublicSnapshot(), geometry.Cell{Col: 1}); public.Kind != mapstate.CellVisibleBonus || public.Bonus != kind {
		t.Fatalf("visible bonus precondition=%#v, want %q", public, kind)
	}
	return state
}

func stateWithItem(t *testing.T, item equipment.ItemCode) game.World {
	t.Helper()
	state := canonicalState(t)
	state.Map = mustRouteMap(t)
	state.Players[1].Movement.Position = geometry.Point{X: 120_000}
	prepared, err := equipment.StartMatch("match-1", equipment.Profile{
		OwnerID:   "anna",
		Character: equipment.CharacterStats{Code: "joe", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500},
		OwnedUses: []equipment.ItemUses{{Item: item, Uses: 1}}, SelectedItem: item,
	})
	if err != nil {
		t.Fatal(err)
	}
	state.Players[0].Equipment = prepared
	state.Players[0].Equipment = prepared
	validatePositiveState(t, state, geometry.Cell{}, true)
	validateParticipantPositionsPassable(t, state)
	return state
}

func setFixtureHealth(state *game.World, index, health int) {
	state.Players[index].Equipment.Hero.Health = health
	state.Players[index].Equipment.Hero.Health = health
	state.Players[index].Equipment.Hero.Health = health
}

func remainingItemUses(state equipment.State, item equipment.ItemCode) int {
	for _, stock := range state.RemainingUses {
		if stock.Item == item {
			return stock.Uses
		}
	}
	return 0
}

func activeFireBySource(fires []game.ActiveFire, sourceID string) (game.ActiveFire, bool) {
	for _, fire := range fires {
		if fire.SourceID == sourceID {
			return fire, true
		}
	}
	return game.ActiveFire{}, false
}

func assertCapacityEverywhere(t *testing.T, result game.Result, want int) {
	t.Helper()
	equipmentState := result.State.Players[0].Equipment
	pickupState := result.State.Players[0].Equipment
	public := snapshotPlayer(t, result.Snapshot, "anna")
	if equipmentState.OrdinaryBombCapacity != want || equipmentState.AvailableOrdinaryBombs != want || pickupState.OrdinaryBombCapacity != want || pickupState.AvailableOrdinaryBombs != want || public.OrdinaryCapacity != want || public.OrdinaryCharges != want {
		t.Fatalf("capacity player/snapshot = %#v / %#v, want %d", equipmentState, public, want)
	}
}

func assertSpeedEverywhere(t *testing.T, result game.Result, want int) {
	t.Helper()
	public := snapshotPlayer(t, result.Snapshot, "anna")
	if result.State.Players[0].Equipment.SpeedMilliCellsPerSecond != want || public.SpeedMilliCellsPerSecond != want {
		t.Fatalf("speed player/snapshot = %#v / %#v, want %d", result.State.Players[0].Equipment, public, want)
	}
}

func assertHealthEverywhere(t *testing.T, result game.Result, want int) {
	t.Helper()
	public := snapshotPlayer(t, result.Snapshot, "anna")
	if result.State.Players[0].Equipment.Hero.Health != want || public.Health != want {
		t.Fatalf("health player/snapshot = %#v / %#v, want %d", result.State.Players[0].Equipment.Hero, public, want)
	}
}

func snapshotPlayer(t *testing.T, snapshot game.Snapshot, id string) game.PublicPlayer {
	t.Helper()
	for _, player := range snapshot.Players {
		if player.ID == id {
			return player
		}
	}
	t.Fatalf("snapshot lacks player %q: %#v", id, snapshot.Players)
	return game.PublicPlayer{}
}

func regressionBombOrders(fixture regressionFixture) [][]bomb.Bomb {
	later := bomb.Bomb{ID: "later", OwnerID: "anna", Cell: geometry.Cell{}, PlacedAtUS: fixture.Pulse.LaterPlacedUS}
	early := bomb.Bomb{ID: "early", OwnerID: "boris", Cell: geometry.Cell{Col: 3}, PlacedAtUS: fixture.Pulse.EarlyPlacedUS}
	return [][]bomb.Bomb{{later, early}, {early, later}}
}

func pulseWorldState(t *testing.T, fixture regressionFixture, bombs []bomb.Bomb) game.World {
	t.Helper()
	state := canonicalState(t)
	state.Map = mustRouteMap(t)
	state.NowUS = fixture.Pulse.WorldNowUS
	if err := state.Map.AdvanceTo(state.NowUS); err != nil {
		t.Fatal(err)
	}
	state.Smoke.NowUS = state.NowUS
	state.Spiral.AdvancedUS = state.NowUS
	state.Players[0].Movement.Position = geometry.Point{Y: 80_000}
	state.Players[1].Movement.Position = geometry.Point{Y: 160_000}
	state.Bombs.Bombs = append([]bomb.Bomb(nil), bombs...)
	for index := range state.Players {
		state.Players[index].Equipment.AvailableOrdinaryBombs = 0
		state.Players[index].Equipment.AvailableOrdinaryBombs = 0
		state.Players[index].Equipment.AvailableOrdinaryBombs = 0
	}
	for _, placed := range state.Bombs.Bombs {
		if placed.PlacedAtUS > state.NowUS {
			t.Fatalf("future bomb fixture: %#v at NowUS=%d", placed, state.NowUS)
		}
	}
	validatePositiveState(t, state, geometry.Cell{}, true)
	validateParticipantPositionsPassable(t, state)
	return state
}

func pendingDestructionState(t *testing.T, fixture regressionFixture) game.World {
	t.Helper()
	state := canonicalState(t)
	state.Map = mustBonusMap(t, 1)
	state.Players[0].Movement.Position = geometry.Point{Y: 80_000}
	state.Players[1].Movement.Position = geometry.Point{Y: 160_000}
	cell := geometry.Cell{Col: 1}
	if err := state.Map.StartCrateDestruction(cell, fixture.Opaque.DestructionID); err != nil {
		t.Fatal(err)
	}
	state.Fires = []game.ActiveFire{
		{ID: "ordinary#opaque", SourceID: "ordinary-source", Kind: string(blast.SourceOrdinaryBomb), Damage: 5, Cells: []geometry.Cell{cell}, ExpiresAtUS: fixture.Opaque.OrdinaryExpiresUS},
		{ID: "dynamite#opaque", SourceID: "dynamite-source", Kind: string(blast.SourceDynamite), Damage: fixture.Prepared.Dynamite.Damage, Cells: []geometry.Cell{cell}, ExpiresAtUS: fixture.Opaque.DynamiteExpiresUS},
	}
	for _, fire := range state.Fires {
		if err := state.Map.StartEffect(mapstate.Effect{ID: fire.ID, Kind: mapstate.EffectFire, Cells: fire.Cells, EndsAtUS: fire.ExpiresAtUS}); err != nil {
			t.Fatal(err)
		}
	}
	state.PendingDestructions = []blast.CrateDestruction{{ID: fixture.Opaque.DestructionID, Cell: cell, SourceIDs: []string{"dynamite-source", "ordinary-source"}, ExpiresAtUS: fixture.Opaque.DynamiteExpiresUS}}
	validatePositiveState(t, state, cell, false)
	validateParticipantPositionsPassable(t, state)
	return state
}

func mapCell(t *testing.T, snapshot mapstate.PublicSnapshot, cell geometry.Cell) mapstate.PublicCell {
	t.Helper()
	for _, candidate := range snapshot.Cells {
		if candidate.Cell == cell {
			return candidate
		}
	}
	t.Fatalf("snapshot lacks cell %#v", cell)
	return mapstate.PublicCell{}
}

func mapCellKind(t *testing.T, snapshot mapstate.PublicSnapshot, cell geometry.Cell) mapstate.CellKind {
	t.Helper()
	return mapCell(t, snapshot, cell).Kind
}

func swapFixturePlayers(state *game.World) {
	state.Players[0], state.Players[1] = state.Players[1], state.Players[0]
	state.Round.Participants[0], state.Round.Participants[1] = state.Round.Participants[1], state.Round.Participants[0]
}

func pickupReceiptWinner(receipts []pickup.Receipt, bonusID pickup.BonusID) string {
	for _, receipt := range receipts {
		if receipt.Event.BonusID == bonusID {
			return string(receipt.Outcome.RecipientID)
		}
	}
	return ""
}

func TestStep_G13T7AggregatesSameMomentPickupEvidencePerPlayer(t *testing.T) {
	fixture := loadRegressionFixture(t)
	state := stateWithVisibleBonus(t, mapstate.BonusCapacity, pickup.BonusID("map/match-1/10"), 0)
	state.Pickups.Bonuses = append(state.Pickups.Bonuses, pickup.Bonus{ID: "power-at-same-centre", Kind: mapstate.BonusPower, Cell: geometry.Cell{Col: 1}})
	got, err := game.Step(game.Request{State: state, UntilUS: fixture.Segment.CentreContactAtUS})
	if err != nil {
		t.Fatalf("same-moment pickups: %v", err)
	}
	want := game.PickupDelta{PlayerID: "anna", Capacity: 1, PowerCells: 1, Collected: game.PickupCollections{Capacity: 1, Range: 1}}
	if len(got.PickupDeltas) != 1 || got.PickupDeltas[0] != want {
		t.Fatalf("same-moment pickup evidence=%#v want %#v", got.PickupDeltas, want)
	}
	if player := snapshotPlayer(t, got.Snapshot, "anna"); player.OrdinaryCapacity != 2 || player.OrdinaryPowerCells != 2 {
		t.Fatalf("same-moment HUD values=%#v", player)
	}
}
