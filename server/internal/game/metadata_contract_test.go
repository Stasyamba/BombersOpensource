package game_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
)

func TestStep_G13K03ScopesGoldContactAcrossResetRounds(t *testing.T) {
	f := loadFixture(t)
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Pickups.Bonuses = []pickup.Bonus{{ID: "gold-1", Kind: mapstate.BonusGold, Cell: geometry.Cell{Col: 1}, GoldAmount: 7}}
	validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
	request := game.Request{State: state, UntilUS: 2_200_001, Commands: []game.Command{{ID: "move", AtUS: 2_000_001, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}}}}
	first, err := game.Step(request)
	if err != nil {
		t.Fatalf("round-1 Step: %v", err)
	}
	if len(first.Intents) != 1 || first.Intents[0].ID != f.Gold.EventID || first.Intents[0].PlayerID != "anna" || first.Intents[0].Amount != 7 {
		t.Fatalf("round-1 scoped intent = %#v", first.Intents)
	}
	secondState := canonicalState(t)
	secondState.Map = mustOpenMap(t)
	secondState.Scope.RoundID = "round-2"
	secondState.Pickups.Bonuses = append([]pickup.Bonus(nil), state.Pickups.Bonuses...)
	validatePositiveState(t, secondState, geometry.Cell{Col: 1}, true)
	resetState, err := game.Reset(first.State, game.ResetRequest{State: secondState})
	if err != nil {
		t.Fatalf("round reset: %v", err)
	}
	second, err := game.Step(game.Request{State: resetState, UntilUS: request.UntilUS, Commands: request.Commands})
	if err != nil {
		t.Fatalf("round-2 Step: %v", err)
	}
	if len(second.Intents) != 1 || second.Intents[0].ID != "match-1/round-2/pickup/gold-1/2200001" || second.Intents[0].ID == first.Intents[0].ID {
		t.Fatalf("reset-round scoped intent collision: first=%#v second=%#v", first.Intents, second.Intents)
	}
}

func TestStep_G13K01LateEntryUsesActiveFireAfterBombRemoval(t *testing.T) {
	for _, tc := range []struct {
		name, kind  string
		damage      int
		expiresAtUS int64
	}{{"ordinary", "ordinary_bomb", 5, 1_000_000}, {"dynamite", "dynamite", 15, 1_500_000}} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			state.Map = mustOpenMap(t)
			state.Players[1].Movement.Position = geometry.Point{X: 80_000}
			state.Fires = []game.ActiveFire{{ID: "fire-1", SourceID: "removed-bomb", Kind: tc.kind, Damage: tc.damage, Cells: []geometry.Cell{{Col: 1}}, ExpiresAtUS: tc.expiresAtUS}}
			if err := state.Map.StartEffect(mapstate.Effect{ID: "fire-1", Kind: mapstate.EffectFire, Cells: []geometry.Cell{{Col: 1}}, EndsAtUS: tc.expiresAtUS}); err != nil {
				t.Fatal(err)
			}
			validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
			validateParticipantPositionsPassable(t, state)
			validateFireFixture(t, state)
			calibrateFireEntry(t, tc.damage)
			got, err := game.Step(game.Request{State: state, UntilUS: 100_000, Commands: []game.Command{{ID: "late-entry", AtUS: 0, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}}}})
			if err != nil {
				t.Fatalf("late %s fire Step: %v", tc.name, err)
			}
			wantHP, wantImmunity := 15-tc.damage, int64(3_100_000)
			if tc.damage == 15 {
				wantHP, wantImmunity = 0, 0
			}
			if got.State.Players[0].Equipment.Hero.Health != wantHP || got.State.Players[0].Equipment.Hero.InvulnerableUntilUS != wantImmunity || len(got.State.Bombs.Bombs) != 0 {
				t.Fatalf("late %s fire result=%#v", tc.name, got)
			}
			if got.State.Players[1].Equipment.Hero != state.Players[1].Equipment.Hero || got.State.Players[1].Movement.Position != state.Players[1].Movement.Position {
				t.Fatalf("late %s fire changed safe boris: damage=%#v equipment=%#v movement=%#v", tc.name, got.State.Players[1].Equipment.Hero, got.State.Players[1].Equipment.Hero, got.State.Players[1].Movement)
			}
			wantBoris := game.PublicPlayer{ID: "boris", Position: geometry.Point{X: 80_000}, Health: 15, MaxHealth: 15, Alive: true, OrdinaryCharges: 1, OrdinaryCapacity: 1, OrdinaryPowerCells: 1, SpeedMilliCellsPerSecond: 2500}
			if len(got.Snapshot.Players) != 2 || got.Snapshot.Players[1] != wantBoris {
				t.Fatalf("late %s fire public boris=%#v, want unchanged %#v", tc.name, got.Snapshot.Players, wantBoris)
			}
		})
	}
}

func TestStep_G13K03RejectsFireMetadataMismatchAtomically(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*game.ActiveFire)
	}{{"kind", func(f *game.ActiveFire) { f.Kind = "dynamite" }}, {"damage", func(f *game.ActiveFire) { f.Damage = 15 }}, {"cells", func(f *game.ActiveFire) { f.Cells = []geometry.Cell{{Col: 2}} }}, {"expiry", func(f *game.ActiveFire) { f.ExpiresAtUS = 1_000_001 }}} {
		t.Run(tc.name, func(t *testing.T) {
			state := validFireState(t)
			tc.alter(&state.Fires[0])
			before := stateDigest(state)
			beforeMap := state.Map.PublicSnapshot()
			got, err := game.Step(game.Request{State: state, UntilUS: 0})
			if !errors.Is(err, game.ErrInvalidStep) {
				t.Fatalf("%s mismatch error=%v", tc.name, err)
			}
			if stateDigest(state) != before || !reflect.DeepEqual(state.Map.PublicSnapshot(), beforeMap) || stateDigest(got.State) != before {
				t.Fatalf("%s mismatch not atomic", tc.name)
			}
		})
	}
}

func TestStep_G13K03ExpiresAndResetClearsActiveFire(t *testing.T) {
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Fires = []game.ActiveFire{{ID: "fire-1", SourceID: "gone", Kind: "ordinary_bomb", Damage: 5, Cells: []geometry.Cell{{Col: 1}}, ExpiresAtUS: 1_000_000}}
	if err := state.Map.StartEffect(mapstate.Effect{ID: "fire-1", Kind: mapstate.EffectFire, Cells: []geometry.Cell{{Col: 1}}, EndsAtUS: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
	validateFireFixture(t, state)
	expired, err := game.Step(game.Request{State: state, UntilUS: 1_000_000})
	if err != nil {
		t.Fatalf("expiry Step: %v", err)
	}
	if len(expired.State.Fires) != 0 {
		t.Fatalf("expired fire retained: %#v", expired.State.Fires)
	}
	fresh := canonicalState(t)
	fresh.Scope.RoundID = "round-2"
	reset, err := game.Reset(state, game.ResetRequest{State: fresh})
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if len(reset.Fires) != 0 {
		t.Fatalf("Reset retained fire: %#v", reset.Fires)
	}
}

func validFireState(t *testing.T) game.World {
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Fires = []game.ActiveFire{{ID: "fire-1", SourceID: "gone", Kind: "ordinary_bomb", Damage: 5, Cells: []geometry.Cell{{Col: 1}}, ExpiresAtUS: 1_000_000}}
	if err := state.Map.StartEffect(mapstate.Effect{ID: "fire-1", Kind: mapstate.EffectFire, Cells: []geometry.Cell{{Col: 1}}, EndsAtUS: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	validatePositiveState(t, state, geometry.Cell{Col: 1}, true)
	validateFireFixture(t, state)
	return state
}

func calibrateFireEntry(t *testing.T, amount int) {
	grid := geometry.LocalGrid{WidthCells: 2, HeightCells: 1, Passable: []bool{true, true}}
	trace, err := geometry.TraceAxis(geometry.TraceRequest{Grid: grid, Start: geometry.Point{}, Direction: geometry.Right, Motion: geometry.AxisMotion{SpeedUnitsPerSecond: 100_000, ElapsedUS: 100_000}, FireCells: []geometry.Cell{{Col: 1}}})
	if err != nil || len(trace.Contacts) != 1 || trace.Contacts[0].AtUS != 100_000 {
		t.Fatalf("G01 fire calibration=%#v err=%v", trace, err)
	}
	got, _, err := damage.ApplyMoment(damage.State{Heroes: []damage.Hero{{ID: "anna", Health: 15, MaxHealth: 15, Alive: true}}}, damage.Batch{AtUS: 100_000, Contacts: []damage.Contact{{HeroID: "anna", Kind: damage.OrdinaryDamage, Amount: amount}}})
	if err != nil {
		t.Fatal(err)
	}
	if amount == 5 && (got.Heroes[0].Health != 10 || got.Heroes[0].InvulnerableUntilUS != 3_100_000) {
		t.Fatalf("G06 ordinary calibration=%#v", got)
	}
	if amount == 15 && (got.Heroes[0].Health != 0 || got.Heroes[0].Alive) {
		t.Fatalf("G06 dynamite calibration=%#v", got)
	}
}

func validateFireFixture(t *testing.T, state game.World) {
	t.Helper()
	public := state.Map.PublicSnapshot()
	for _, fire := range state.Fires {
		found := false
		for _, effect := range public.Effects {
			if effect.ID == fire.ID && effect.Kind == mapstate.EffectFire && reflect.DeepEqual(effect.Cells, fire.Cells) {
				found = true
			}
		}
		if !found || fire.Damage <= 0 || fire.ExpiresAtUS <= state.NowUS || (fire.Kind != "ordinary_bomb" && fire.Kind != "dynamite") {
			t.Fatalf("invalid active fire fixture: %#v / %#v", fire, public)
		}
	}
}
