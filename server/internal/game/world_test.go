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
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

type fixture struct {
	TimeUnit string `json:"time_unit"`
	Ordinary struct {
		PlacedAtUS        int64 `json:"placed_at_us"`
		ReadyAtUS         int64 `json:"ready_at_us"`
		PulseAtUS         int64 `json:"pulse_at_us"`
		AtUS              int64 `json:"at_us"`
		RangeCells        int   `json:"range_cells"`
		Damage            int   `json:"damage"`
		FireExpiresUS     int64 `json:"fire_expires_at_us"`
		CrateBlockedAtUS  int64 `json:"crate_still_blocked_at_us"`
		CrateOpensAtUS    int64 `json:"crate_opens_at_us"`
		CentreEnteredAtUS int64 `json:"centre_entered_at_us"`
		Hero              struct {
			HealthAfter     int   `json:"health_after"`
			ImmunityUntilUS int64 `json:"immunity_until_us"`
		} `json:"hero"`
	} `json:"ordinary_blast"`
	Mine struct {
		PlacedAtUS        int64  `json:"placed_at_us"`
		MoveStartedAtUS   int64  `json:"move_started_at_us"`
		ContactAtUS       int64  `json:"contact_at_us"`
		CentreX           int64  `json:"centre_x"`
		Damage            int    `json:"damage"`
		TieDraw           uint64 `json:"tie_draw"`
		Winner            string `json:"winner"`
		WinnerHealthAfter int    `json:"winner_health_after"`
		WinnerAliveAfter  bool   `json:"winner_alive_after"`
		ImmunityUntilUS   int64  `json:"immunity_until_us"`
	} `json:"mine_contact"`
	Gold struct {
		BonusID   string `json:"bonus_id"`
		EventID   string `json:"event_id"`
		Recipient string `json:"recipient"`
		Amount    int    `json:"amount"`
	} `json:"gold_pickup"`
}

func TestFixture_G13HasIndependentInputsAndLiteralExpectations(t *testing.T) {
	f := loadFixture(t)
	if f.TimeUnit != "match-relative integer microseconds" {
		t.Fatalf("time unit = %q", f.TimeUnit)
	}
	if f.Ordinary.PlacedAtUS != 0 || f.Ordinary.ReadyAtUS != 2_000_000 || f.Ordinary.PulseAtUS != 2_400_000 || f.Ordinary.Damage != 5 || f.Ordinary.FireExpiresUS != 3_400_000 || f.Ordinary.CrateBlockedAtUS != 3_000_000 || f.Ordinary.CrateOpensAtUS != 3_400_000 || f.Ordinary.CentreEnteredAtUS != 3_600_000 {
		t.Fatalf("ordinary literal pulse timeline = %#v", f.Ordinary)
	}
	if f.Mine.MoveStartedAtUS != 2_000_001 || f.Mine.ContactAtUS != 2_200_001 || f.Mine.CentreX != 20_000 || f.Mine.Damage != 15 || f.Mine.Winner != "boris" {
		t.Fatalf("mine literal expectation = %#v, want armed 15-damage tie winner boris", f.Mine)
	}
	if f.Gold.EventID != "match-1/round-1/pickup/gold-1/2200001" || f.Gold.BonusID == "" || f.Gold.Recipient != "anna" || f.Gold.Amount != 7 {
		t.Fatalf("gold literal expectation = %#v", f.Gold)
	}
}

func TestFixture_G13OrdinaryRouteUsesAcceptedG02BlockedStop(t *testing.T) {
	f := loadFixture(t)
	state, err := movement.ApplyInput(movement.State{}, movement.InputAction{Direction: geometry.Right, Pressed: true})
	if err != nil {
		t.Fatal(err)
	}
	blocked := geometry.LocalGrid{WidthCells: 3, HeightCells: 1, Passable: []bool{true, false, true}}
	stopped, err := movement.Advance(movement.AdvanceRequest{State: state, Grid: blocked, SpeedUnitsPerSecond: 100_000, ElapsedUS: f.Ordinary.CrateOpensAtUS})
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State.Position.X != 0 {
		t.Fatalf("G02 blocked stop = %#v, want the last free cell centre x=0", stopped.State)
	}
	opened := blocked
	opened.Passable = []bool{true, true, true}
	entered, err := movement.Advance(movement.AdvanceRequest{State: stopped.State, Grid: opened, SpeedUnitsPerSecond: 100_000, ElapsedUS: f.Ordinary.CentreEnteredAtUS - f.Ordinary.CrateOpensAtUS})
	if err != nil {
		t.Fatal(err)
	}
	if entered.State.Position.X != 20_000 || geometry.ResolveCell(entered.State.Position) != (geometry.Cell{Col: 1, Row: 0}) {
		t.Fatalf("G02 post-open entry = %#v, want x=20000 at cell (1,0)", entered.State)
	}
}

func TestStep_G13K01DerivesOrdinaryBlastTimelineAndMovementBlocker(t *testing.T) {
	f := loadFixture(t)
	state := canonicalState(t)
	state.Players[0].Movement = movement.State{Position: geometry.Point{}, Carry: 17}
	validatePositiveState(t, state, geometry.Cell{Col: 1, Row: 0}, false)

	got, err := game.Step(game.Request{
		State: state, UntilUS: f.Ordinary.CentreEnteredAtUS,
		Commands: []game.Command{
			{ID: "place-ordinary", AtUS: f.Ordinary.PlacedAtUS, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: bomb.BombID("ordinary-1"), TargetCell: geometry.Cell{}}},
			{ID: "hold-right", AtUS: 0, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}},
		},
	})
	if err != nil {
		t.Fatalf("Step ordinary placement through %dus: %v; it must derive 2.4s pulse, rays, crate life and G02 blocker changes", f.Ordinary.CentreEnteredAtUS, err)
	}
	if got.Snapshot.AtUS != f.Ordinary.CentreEnteredAtUS || hasCellKind(got.Snapshot.Map, geometry.Cell{Col: 1, Row: 0}, mapstate.CellCrate) {
		t.Fatalf("snapshot after exact crate expiry = %#v, want opened route at %dus", got.Snapshot, f.Ordinary.CentreEnteredAtUS)
	}
	if got.State.Players[0].Equipment.Hero.Health != f.Ordinary.Hero.HealthAfter || got.State.Players[0].Equipment.Hero.InvulnerableUntilUS != f.Ordinary.Hero.ImmunityUntilUS {
		t.Fatalf("ordinary fire damage state = %#v, want fixture HP %d and immunity through %d", got.State.Players[0].Equipment.Hero, f.Ordinary.Hero.HealthAfter, f.Ordinary.Hero.ImmunityUntilUS)
	}
	if got.State.Players[0].Movement.Position.X != 20_000 || len(got.State.Players[0].Movement.Held) != 1 || len(got.State.Players[0].Movement.EscapeCells) != 0 {
		t.Fatalf("movement after actual route opening = %#v, want centre cell 1 and consumed bomb exit", got.State.Players[0].Movement)
	}
}

func TestStep_G13K01DerivesCentreTieMineAndDamageBeforeHealing(t *testing.T) {
	f := loadFixture(t)
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Mines = mine.State{Active: true, Mines: []mine.Mine{{ID: "mine-1", OwnerID: "anna", Cell: geometry.Cell{Col: 1, Row: 0}, PlacedAtUS: f.Mine.PlacedAtUS}}}
	state.Players[1].Equipment.Hero.Health = 15
	state.Players[1].Equipment.Hero.Health = 15

	state.Players[0].Movement.Position = geometry.Point{}
	state.Players[1].Movement.Position = geometry.Point{}
	validatePositiveState(t, state, geometry.Cell{Col: 1, Row: 0}, true)
	got, err := game.Step(game.Request{State: state, UntilUS: f.Mine.ContactAtUS, TieDraws: []game.TieDraw{{SubjectID: "mine-1", Value: f.Mine.TieDraw}}, Commands: []game.Command{{ID: "anna-right-after-arm", AtUS: f.Mine.MoveStartedAtUS, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}}, {ID: "boris-right-after-arm", AtUS: f.Mine.MoveStartedAtUS, PlayerID: "boris", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}}, {ID: "heal-at-contact", AtUS: f.Mine.ContactAtUS, PlayerID: "boris", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "boris", ActionID: "heal-at-contact", Item: equipment.SmallMedkit, AtUS: f.Mine.ContactAtUS}}}})
	if err != nil {
		t.Fatalf("Step mine centre tie: %v; world must produce entries then adapt G08/G06", err)
	}
	if got.State.Players[1].ID != f.Mine.Winner || got.State.Players[1].Equipment.Hero.Health != f.Mine.WinnerHealthAfter || got.State.Players[1].Equipment.Hero.Alive != f.Mine.WinnerAliveAfter || got.State.Players[1].Equipment.Hero.InvulnerableUntilUS != f.Mine.ImmunityUntilUS {
		t.Fatalf("mine and same-moment healing = %#v, want winner boris dead at HP 0: healing cannot revive", got.State.Players)
	}
	if got.State.Players[0].MineTriggers != 0 || got.State.Players[1].MineTriggers != 1 || state.Players[1].MineTriggers != 0 {
		t.Fatal("mine contact must produce one victim-only receipt without mutating prior state")
	}
	resumed, err := game.Step(game.Request{State: got.State, UntilUS: f.Mine.ContactAtUS})
	if err != nil || resumed.State.Players[1].MineTriggers != 1 {
		t.Fatal("a later snapshot must not repeat the mine contact")
	}
}

func TestStep_G13K01ComposesPlacementOccupancyStatsAndFirstGoldIntent(t *testing.T) {
	f := loadFixture(t)
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Pickups.Bonuses = []pickup.Bonus{{ID: pickup.BonusID(f.Gold.BonusID), Kind: mapstate.BonusGold, Cell: geometry.Cell{Col: 1, Row: 0}, GoldAmount: f.Gold.Amount}}
	validatePositiveState(t, state, geometry.Cell{Col: 1, Row: 0}, true)

	got, err := game.Step(game.Request{State: state, UntilUS: f.Mine.ContactAtUS, Commands: []game.Command{
		{ID: "place-ordinary", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "ordinary-placed", TargetCell: geometry.Cell{}}},
		{ID: "move-to-gold", AtUS: f.Mine.MoveStartedAtUS, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}},
	}})
	if err != nil {
		t.Fatalf("Step placement/gold: %v; world must derive occupancy and centre pickup", err)
	}
	if got.State.Players[0].Equipment.AvailableOrdinaryBombs != 0 || len(got.State.Bombs.Bombs) != 1 {
		t.Fatalf("placement did not debit one charge and retain occupied bomb: bombs=%#v player=%#v", got.State.Bombs, got.State.Players[0])
	}
	if len(got.Intents) != 1 || got.Intents[0] != (game.Intent{ID: f.Gold.EventID, PlayerID: f.Gold.Recipient, Kind: game.IntentGoldCredit, Amount: f.Gold.Amount}) {
		t.Fatalf("first gold intent = %#v, want stable owner/amount from fixture", got.Intents)
	}
}

func TestStep_G13K03ReplayConflictAndIndependentOwnership(t *testing.T) {
	f := loadFixture(t)
	state := canonicalState(t)
	state.Map = mustOpenMap(t)
	state.Pickups.Bonuses = []pickup.Bonus{{ID: pickup.BonusID(f.Gold.BonusID), Kind: mapstate.BonusGold, Cell: geometry.Cell{Col: 1, Row: 0}, GoldAmount: f.Gold.Amount}}
	validatePositiveState(t, state, geometry.Cell{Col: 1, Row: 0}, true)
	request := game.Request{State: state, UntilUS: f.Mine.ContactAtUS, Commands: []game.Command{{ID: "move-to-gold", AtUS: f.Mine.MoveStartedAtUS, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}}}}
	first, err := game.Step(request)
	if err != nil {
		t.Fatalf("first gold Step: %v", err)
	}
	if len(first.Intents) != 1 || first.Intents[0].ID != f.Gold.EventID || first.Intents[0].PlayerID != "anna" || first.Intents[0].Amount != 7 {
		t.Fatalf("first result lacks durable gold intent: %#v", first.Intents)
	}
	second, err := game.Step(game.Request{State: first.State, UntilUS: f.Mine.ContactAtUS, Commands: request.Commands})
	if err != nil {
		t.Fatalf("replay Step: %v", err)
	}
	if !reflect.DeepEqual(second.State, first.State) || !reflect.DeepEqual(second.Snapshot, first.Snapshot) || len(second.Intents) != 0 {
		t.Fatalf("replay changed state or re-emitted intent: first=%#v second=%#v", first, second)
	}
	_, err = game.Step(game.Request{State: first.State, UntilUS: f.Mine.ContactAtUS, Commands: []game.Command{{ID: "conflicting-move", AtUS: f.Mine.MoveStartedAtUS, PlayerID: "boris", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Left, Pressed: true}}}}})
	if !errors.Is(err, game.ErrInvalidStep) {
		t.Fatalf("conflicting replay error = %v, want ErrInvalidStep", err)
	}
}

func TestStep_G13K03UsesOneCanonicalPlayerRecord(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*game.World)
	}{
		{"hp", func(s *game.World) { s.Players[0].Equipment.Hero.Health-- }},
		{"alive", func(s *game.World) { s.Players[0].Equipment.Hero.Alive = false }},
		{"charges", func(s *game.World) { s.Players[0].Equipment.AvailableOrdinaryBombs-- }},
		{"speed", func(s *game.World) { s.Players[0].Equipment.SpeedMilliCellsPerSecond++ }},
		{"range", func(s *game.World) { s.Players[0].PowerBonusCells++ }},
		{"effects", func(s *game.World) {
			s.Players[0].Equipment.Effects = []equipment.Effect{{Item: equipment.Chameleon, StartedAtUS: 0, ExpiresAtUS: 15_000_000}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			tc.mutate(&state)
			got, err := game.Step(game.Request{State: state, UntilUS: 0})
			if err != nil {
				t.Fatalf("Step canonical %s: %v", tc.name, err)
			}
			if !reflect.DeepEqual(got.State.Players[0], state.Players[0]) {
				t.Fatalf("canonical %s was not retained: got=%#v want=%#v", tc.name, got.State.Players[0], state.Players[0])
			}
		})
	}
}

func TestStep_G13K03PlayerStateDoesNotAliasReplacement(t *testing.T) {
	state := canonicalState(t)
	replacement, err := game.Step(game.Request{State: state, UntilUS: 0})
	if err != nil {
		t.Fatal(err)
	}
	replacement.State.Players[0].Movement.Held = append(replacement.State.Players[0].Movement.Held, geometry.Right)
	replacement.State.Players[0].Equipment.RemainingUses[0].Uses = 99
	if len(state.Players[0].Movement.Held) != 0 || state.Players[0].Equipment.RemainingUses[0].Uses != 1 {
		t.Fatalf("replacement aliases input player: input=%#v replacement=%#v", state.Players[0], replacement.State.Players[0])
	}
	state.Players[0].Movement.Held = append(state.Players[0].Movement.Held, geometry.Left)
	state.Players[0].Equipment.RemainingUses[0].Uses = 77
	if len(replacement.State.Players[0].Movement.Held) != 1 || replacement.State.Players[0].Equipment.RemainingUses[0].Uses != 99 {
		t.Fatalf("input aliases replacement player: input=%#v replacement=%#v", state.Players[0], replacement.State.Players[0])
	}
}

func TestStep_G13K03KeepsLegacyDuplicateIDReducerPositions(t *testing.T) {
	t.Run("bomb placement and pulse", func(t *testing.T) {
		state := duplicateAnnaState(t)
		placed, err := game.Step(game.Request{State: state, UntilUS: 0, Commands: []game.Command{{ID: "place", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "placed", TargetCell: geometry.Cell{}}}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(placed.State.Bombs.Bombs) != 1 || placed.State.Players[0].Equipment.AvailableOrdinaryBombs != 0 || placed.State.Players[1].Equipment.AvailableOrdinaryBombs != 1 {
			t.Fatalf("duplicate placement=%#v", placed.State)
		}
		pulsed, err := game.Step(game.Request{State: placed.State, UntilUS: 2_400_000})
		if err != nil {
			t.Fatal(err)
		}
		if len(pulsed.State.Bombs.Bombs) != 0 || pulsed.State.Players[0].Equipment.AvailableOrdinaryBombs != 1 || pulsed.State.Players[1].Equipment.AvailableOrdinaryBombs != 1 {
			t.Fatalf("duplicate pulse=%#v", pulsed.State)
		}
	})

	t.Run("damage", func(t *testing.T) {
		state := duplicateAnnaState(t)
		fire := game.ActiveFire{ID: "duplicate-fire", SourceID: "prior-bomb", Kind: "ordinary_bomb", Damage: 5, Cells: []geometry.Cell{{Col: 1}}, ExpiresAtUS: blast.OrdinaryFireDurationUS}
		state.Fires = []game.ActiveFire{fire}
		if err := state.Map.StartEffect(mapstate.Effect{ID: fire.ID, Kind: mapstate.EffectFire, Cells: fire.Cells, EndsAtUS: fire.ExpiresAtUS}); err != nil {
			t.Fatal(err)
		}
		got, err := game.Step(game.Request{State: state, UntilUS: 0})
		if err != nil {
			t.Fatal(err)
		}
		if got.State.Players[0].Equipment.Hero.Health != 15 || got.State.Players[1].Equipment.Hero.Health != 10 {
			t.Fatalf("duplicate damage=%#v", got.State.Players)
		}
	})

	t.Run("pickup remains invalid", func(t *testing.T) {
		state := stateWithVisibleBonus(t, mapstate.BonusGold, "duplicate-pickup", 1)
		state.Players[1].ID = "anna"
		state.Players[1].Equipment.OwnerID = "anna"
		state.Round.Participants[1].ID = "anna"
		if _, err := game.Step(game.Request{State: state, UntilUS: 200_000}); !errors.Is(err, game.ErrInvalidStep) {
			t.Fatalf("duplicate pickup error=%v, want ErrInvalidStep", err)
		}
	})
}

func duplicateAnnaState(t *testing.T) game.World {
	t.Helper()
	state := canonicalState(t)
	state.Players[1].ID = "anna"
	state.Players[1].Equipment.OwnerID = "anna"
	state.Round.Participants[1].ID = "anna"
	return state
}

func TestStep_G13K03KeepsSameMomentMedkitValidationAndReplayOrder(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		health                            int
		immediateDamage                   bool
		actionIDs                         []string
		wantHealth, wantUses, wantActions int
		wantRejections                    int
		wantImmunity                      int64
	}{
		{name: "second-capped-medkit-is-rejected", health: 12, actionIDs: []string{"heal-1", "heal-2"}, wantHealth: 15, wantUses: 1, wantActions: 1, wantRejections: 1},
		{name: "replay-keeps-its-original-healing-contact", health: 9, actionIDs: []string{"heal-1", "heal-1"}, wantHealth: 15, wantUses: 1, wantActions: 1},
		{name: "active-fire-admits-two-distinct-medkits", health: 12, immediateDamage: true, actionIDs: []string{"heal-1", "heal-2"}, wantHealth: 15, wantUses: 0, wantActions: 2, wantImmunity: 3_000_000},
		{name: "active-fire-replay-does-not-spend-twice", health: 9, immediateDamage: true, actionIDs: []string{"heal-1", "heal-1"}, wantHealth: 14, wantUses: 1, wantActions: 1, wantImmunity: 3_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			state.Players[0].Equipment.Hero.Health = tc.health
			state.Players[0].Equipment.RemainingUses[0].Uses = 2
			if tc.immediateDamage {
				fire := game.ActiveFire{ID: "immediate-fire", SourceID: "prior-bomb", Kind: "ordinary_bomb", Damage: 5, Cells: []geometry.Cell{{}}, ExpiresAtUS: blast.OrdinaryFireDurationUS}
				state.Fires = []game.ActiveFire{fire}
				if err := state.Map.StartEffect(mapstate.Effect{ID: fire.ID, Kind: mapstate.EffectFire, Cells: fire.Cells, EndsAtUS: fire.ExpiresAtUS}); err != nil {
					t.Fatal(err)
				}
			}
			commands := make([]game.Command, 0, len(tc.actionIDs))
			for index, actionID := range tc.actionIDs {
				commands = append(commands, game.Command{ID: fmt.Sprintf("command-%d", index), AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: equipment.ActionID(actionID), Item: equipment.SmallMedkit, AtUS: 0}})
			}
			got, err := game.Step(game.Request{State: state, UntilUS: 0, ReportCommandRejections: true, Commands: commands})
			if err != nil {
				t.Fatal(err)
			}
			player := got.State.Players[0]
			if player.Equipment.Hero.Health != tc.wantHealth || player.Equipment.Hero.InvulnerableUntilUS != tc.wantImmunity || player.Equipment.RemainingUses[0].Uses != tc.wantUses || len(player.Equipment.Actions) != tc.wantActions || len(got.Rejections) != tc.wantRejections {
				t.Fatalf("player=%#v rejections=%#v, want health/immune/uses/actions/rejections=%d/%d/%d/%d/%d", player, got.Rejections, tc.wantHealth, tc.wantImmunity, tc.wantUses, tc.wantActions, tc.wantRejections)
			}
		})
	}
}

func TestStep_G13K03DoesNotPersistCommandPhaseHealthThroughOtherItems(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		health                                     int
		immediateDamage                            bool
		commands                                   []game.Command
		wantHealth, wantSmall, wantSmoke           int
		wantChameleon, wantActions, wantSmokeAreas int
		wantSelected                               equipment.ItemCode
		wantRejections                             int
	}{
		{name: "medkit-then-smoke", health: 3, commands: []game.Command{sameMomentUse("01-heal", "heal", equipment.SmallMedkit), sameMomentUse("02-smoke", "smoke", equipment.Smoke)}, wantHealth: 8, wantSmall: 1, wantSmoke: 2, wantChameleon: 2, wantActions: 1, wantSmokeAreas: 0, wantSelected: equipment.SmallMedkit, wantRejections: 1},
		{name: "medkit-then-chameleon", health: 3, commands: []game.Command{sameMomentUse("01-heal", "heal", equipment.SmallMedkit), sameMomentUse("02-camo", "camo", equipment.Chameleon)}, wantHealth: 8, wantSmall: 1, wantSmoke: 2, wantChameleon: 2, wantActions: 1, wantSelected: equipment.SmallMedkit, wantRejections: 1},
		{name: "active-fire-medkit-then-smoke", health: 3, immediateDamage: true, commands: []game.Command{sameMomentUse("01-heal", "heal", equipment.SmallMedkit), sameMomentUse("02-smoke", "smoke", equipment.Smoke)}, wantHealth: 0, wantSmall: 1, wantSmoke: 2, wantChameleon: 2, wantActions: 1, wantSmokeAreas: 0, wantSelected: equipment.SmallMedkit, wantRejections: 1},
		{name: "medkit-select-medkit", health: 12, commands: []game.Command{sameMomentUse("01-heal", "heal-1", equipment.SmallMedkit), {ID: "02-select", AtUS: 0, PlayerID: "anna", Select: &equipment.SelectRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "select", Item: equipment.Smoke}}, sameMomentUse("03-heal", "heal-2", equipment.SmallMedkit)}, wantHealth: 15, wantSmall: 1, wantSmoke: 2, wantChameleon: 2, wantActions: 1, wantSelected: equipment.SmallMedkit, wantRejections: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			state.Players[0].Equipment.Hero.Health = tc.health
			state.Players[0].Equipment.RemainingUses = []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 2}, {Item: equipment.Smoke, Uses: 2}, {Item: equipment.Chameleon, Uses: 2}}
			if tc.immediateDamage {
				fire := game.ActiveFire{ID: "phase-fire", SourceID: "prior-bomb", Kind: "ordinary_bomb", Damage: 5, Cells: []geometry.Cell{{}}, ExpiresAtUS: blast.OrdinaryFireDurationUS}
				state.Fires = []game.ActiveFire{fire}
				if err := state.Map.StartEffect(mapstate.Effect{ID: fire.ID, Kind: mapstate.EffectFire, Cells: fire.Cells, EndsAtUS: fire.ExpiresAtUS}); err != nil {
					t.Fatal(err)
				}
			}
			got, err := game.Step(game.Request{State: state, UntilUS: 0, ReportCommandRejections: true, Commands: tc.commands})
			if err != nil {
				t.Fatal(err)
			}
			player := got.State.Players[0]
			if player.Equipment.Hero.Health != tc.wantHealth || remainingItemUses(player.Equipment, equipment.SmallMedkit) != tc.wantSmall || remainingItemUses(player.Equipment, equipment.Smoke) != tc.wantSmoke || remainingItemUses(player.Equipment, equipment.Chameleon) != tc.wantChameleon || len(player.Equipment.Actions) != tc.wantActions || player.Equipment.SelectedItem != tc.wantSelected || len(got.State.Smoke.Areas) != tc.wantSmokeAreas || len(got.Rejections) != tc.wantRejections {
				t.Fatalf("player=%#v smoke=%#v rejections=%#v", player, got.State.Smoke, got.Rejections)
			}
		})
	}
}

func sameMomentUse(commandID, actionID string, item equipment.ItemCode) game.Command {
	return game.Command{ID: commandID, AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: equipment.ActionID(actionID), Item: item, AtUS: 0}}
}

func TestStep_G13K03PublishesCompleteGroupedDeathsAndRoundIntent(t *testing.T) {
	state := canonicalState(t)
	state.Rewards = canonicalRewards(7)
	state.Players[0].Equipment.Hero.Health, state.Players[1].Equipment.Hero.Health = 5, 5
	state.Players[0].Equipment.Hero.Health, state.Players[1].Equipment.Hero.Health = 5, 5
	state.Players[0].Equipment.Hero.Health, state.Players[1].Equipment.Hero.Health = 5, 5
	if err := state.Map.StartEffect(mapstate.Effect{ID: "same-fire", Kind: mapstate.EffectFire, Cells: []geometry.Cell{{Col: 0, Row: 0}, {Col: 2, Row: 0}}, EndsAtUS: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	state.Fires = []game.ActiveFire{{ID: "same-fire", SourceID: "ordinary-group", Kind: "ordinary_bomb", Damage: 5, Cells: []geometry.Cell{{Col: 0, Row: 0}, {Col: 2, Row: 0}}, ExpiresAtUS: 1_000_000}}
	state.Players[1].Movement.Position = geometry.Point{X: 80_000}
	validatePositiveStateWithRewards(t, state, geometry.Cell{Col: 0, Row: 0}, true, canonicalRewards(7))
	validateParticipantPositionsPassable(t, state)
	validateFireFixture(t, state)
	got, err := game.Step(game.Request{State: state, UntilUS: 0})
	if err != nil {
		t.Fatalf("grouped final death Step: %v", err)
	}
	if got.Snapshot.Round.Result != (round.Result{Status: round.Finished}) || got.Snapshot.Round.Participants[0].Place != (round.PlaceRange{From: 1, To: 2}) || got.Snapshot.Round.Participants[1].Place != (round.PlaceRange{From: 1, To: 2}) || got.Snapshot.Round.Participants[0].AwardedXP != 7 || got.Snapshot.Round.Participants[1].AwardedXP != 7 || got.Snapshot.Players[0].Alive || got.Snapshot.Players[1].Alive || len(got.Intents) != 1 || got.Intents[0].Kind != game.IntentRoundResult || got.Intents[0].ID == "" {
		t.Fatalf("incomplete same-time public result: %#v", got)
	}
	for _, cell := range got.Snapshot.Map.Cells {
		if cell.Kind == mapstate.CellCrate && cell.Bonus != "" {
			t.Fatalf("crate leaked hidden content: %#v", cell)
		}
	}
}

func TestStep_G13K01SpiralFirstWallEliminatesAtExactBoundary(t *testing.T) {
	state := canonicalState(t)
	state.Map = mustCenterOpenMap(t)
	state.Players[1].Movement.Position = geometry.Point{X: 160_000, Y: 80_000}
	validatePositiveState(t, state, geometry.Cell{Col: 0, Row: 0}, true)
	validateParticipantPositionsPassable(t, state)
	before, err := game.Step(game.Request{State: state, UntilUS: spiral.StartDelayUS - 1})
	if err != nil {
		t.Fatalf("pre-wall Step: %v", err)
	}
	if hasCellKind(before.Snapshot.Map, geometry.Cell{}, mapstate.CellDeadlyWall) || !before.Snapshot.Players[0].Alive {
		t.Fatalf("wall/death before G11 boundary: %#v", before)
	}
	got, err := game.Step(game.Request{State: before.State, UntilUS: spiral.StartDelayUS})
	if err != nil {
		t.Fatalf("first-wall Step: %v", err)
	}
	if !hasCellKind(got.Snapshot.Map, geometry.Cell{}, mapstate.CellDeadlyWall) || got.Snapshot.Players[0].Alive || !got.Snapshot.Players[1].Alive || got.Snapshot.Round.Result != (round.Result{Status: round.Finished, WinnerID: "boris"}) || got.Snapshot.Round.Participants[0].Place != (round.PlaceRange{From: 2, To: 2}) || got.Snapshot.Round.Participants[1].AwardedXP != 20 || len(got.Intents) != 1 || got.Intents[0].Kind != game.IntentRoundResult {
		t.Fatalf("first G11 wall result=%#v", got)
	}
}

func TestStep_G13K01SmokeExpiryInStillInProgressWorld(t *testing.T) {
	state := canonicalState(t)
	state.Map = mustCenterOpenMap(t)
	// G11 claims the outer ring first; (4,2) remains safe through 130 seconds.
	state.Players[0].Movement.Position = geometry.Point{X: 160_000, Y: 80_000}
	state.Players[1].Movement.Position = geometry.Point{X: 160_000, Y: 80_000}
	state.Smoke = smoke.State{MatchActive: true, NowUS: 0, Areas: []smoke.Area{{ID: "smoke", Origin: geometry.Cell{Col: 4, Row: 2}, StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}}}
	validatePositiveState(t, state, geometry.Cell{Col: 4, Row: 2}, true)
	justBefore, err := game.Step(game.Request{State: state, UntilUS: smoke.LifetimeUS - 1})
	if err != nil {
		t.Fatalf("pre-expiry Step: %v", err)
	}
	if len(justBefore.Snapshot.Smoke.Areas) != 1 || justBefore.Snapshot.Round.Result.Status != round.InProgress {
		t.Fatalf("smoke before expiry=%#v", justBefore)
	}
	expired, err := game.Step(game.Request{State: justBefore.State, UntilUS: smoke.LifetimeUS})
	if err != nil {
		t.Fatalf("expiry Step: %v", err)
	}
	if len(expired.Snapshot.Smoke.Areas) != 0 || expired.Snapshot.Round.Result.Status != round.InProgress || !expired.Snapshot.Players[0].Alive || !expired.Snapshot.Players[1].Alive {
		t.Fatalf("smoke deadline=%#v", expired)
	}
}

func TestStep_G13K03RejectsEachMalformedFactAtomically(t *testing.T) {
	for _, tc := range []struct {
		name    string
		request func(game.World) game.Request
	}{
		{"backward_until", func(s game.World) game.Request { return game.Request{State: s, UntilUS: -1} }},
		{"duplicate_command", func(s game.World) game.Request {
			return game.Request{State: s, UntilUS: 1, Commands: []game.Command{{ID: "same", AtUS: 0, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}}, {ID: "same", AtUS: 1, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Left, Pressed: true}}}}}
		}},
		{"unknown_owner", func(s game.World) game.Request {
			return game.Request{State: s, UntilUS: 1, Commands: []game.Command{{ID: "unknown", AtUS: 0, PlayerID: "nobody", PlaceBomb: &game.PlaceBombCommand{BombID: "no", TargetCell: geometry.Cell{}}}}}
		}},
		{"duplicate_tie_subject", func(s game.World) game.Request {
			return game.Request{State: s, UntilUS: 1, TieDraws: []game.TieDraw{{SubjectID: "mine-1", Value: 0}, {SubjectID: "mine-1", Value: 1}}}
		}},
		{"exactly_one_command_variant", func(s game.World) game.Request {
			return game.Request{State: s, UntilUS: 1, Commands: []game.Command{{ID: "two", AtUS: 0, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}, PlaceBomb: &game.PlaceBombCommand{BombID: "two", TargetCell: geometry.Cell{}}}}}
		}},
		{"nested_use_owner_mismatch", func(s game.World) game.Request {
			return game.Request{State: s, UntilUS: 1, Commands: []game.Command{{ID: "owner", AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "boris", ActionID: "owner", Item: equipment.SmallMedkit, AtUS: 0}}}}
		}},
		{"nested_use_time_mismatch", func(s game.World) game.Request {
			return game.Request{State: s, UntilUS: 2, Commands: []game.Command{{ID: "time", AtUS: 0, PlayerID: "anna", Use: &equipment.UseRequest{MatchID: "match-1", OwnerID: "anna", ActionID: "time", Item: equipment.SmallMedkit, AtUS: 1}}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canonicalState(t)
			before := stateDigest(state)
			beforeMap := state.Map.PublicSnapshot()
			got, err := game.Step(tc.request(state))
			if !errors.Is(err, game.ErrInvalidStep) {
				t.Fatalf("Step error = %v, want ErrInvalidStep", err)
			}
			if stateDigest(state) != before || !reflect.DeepEqual(state.Map.PublicSnapshot(), beforeMap) || stateDigest(got.State) != before {
				t.Fatalf("malformed input mutated or returned non-atomic state: input=%#v result=%#v", state, got.State)
			}
		})
	}
}

func TestReset_G13K03DropsComponentTransientStateAndReceipts(t *testing.T) {
	previous := canonicalState(t)
	previous.Bombs.Bombs = []bomb.Bomb{{ID: "old", OwnerID: "anna"}}
	previous.Mines.Mines = []mine.Mine{{ID: "old-mine", OwnerID: "anna"}}
	previous.Smoke.Areas = []smoke.Area{{ID: "old-smoke", StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}}
	previous.Dynamites = []game.Dynamite{{ID: "old-dynamite", OwnerID: "anna", Weapon: equipment.DynamiteResult{Damage: 15, BaseRangeCells: 5, FuseUS: 2_000_000, FireDurationUS: 1_500_000}}}
	previous.PendingDestructions = []blast.CrateDestruction{{ID: "old-destruction", Cell: geometry.Cell{Col: 1}, SourceIDs: []string{"old-source"}, ExpiresAtUS: 1_500_000}}
	previous.Pickups.Receipts = []pickup.Receipt{{Event: pickup.Event{ID: "old-pickup"}}}
	previous.Players[0].Equipment.Actions = []equipment.ActionReceipt{{ActionID: "old-action"}}
	previous.Damage.HasAppliedMoment, previous.Damage.AppliedThroughUS = true, 9_000_000
	previous.Round.Result = round.Result{Status: round.Finished, WinnerID: "anna"}
	fresh := canonicalState(t)
	got, err := game.Reset(previous, game.ResetRequest{State: fresh})
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if len(got.Bombs.Bombs) != 0 || len(got.Dynamites) != 0 || len(got.Mines.Mines) != 0 || len(got.Smoke.Areas) != 0 || len(got.PendingDestructions) != 0 || len(got.Pickups.Receipts) != 0 || len(got.Players[0].Equipment.Actions) != 0 || got.Damage.HasAppliedMoment || got.Damage.AppliedThroughUS != 0 || got.Round.Result.Status != round.InProgress {
		t.Fatalf("Reset retained transient state: %#v", got)
	}
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "G13", "world-scenarios.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(contents, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func canonicalState(t *testing.T) game.World {
	t.Helper()
	anna := mustEquipment(t, "anna")
	boris := mustEquipment(t, "boris")
	grid := mustMap(t)
	return game.World{Scope: game.Scope{MatchID: "match-1", RoundID: "round-1"}, Rewards: canonicalRewards(0), NowUS: 0, Map: grid,
		Players: []game.Player{{ID: "anna", Movement: movement.State{Position: geometry.Point{}}, Equipment: anna}, {ID: "boris", Movement: movement.State{Position: geometry.Point{X: 40_000}}, Equipment: boris}},
		Bombs:   game.BombState{Active: true}, Pickups: game.PickupState{Active: true},
		Mines: mine.State{Active: true}, Smoke: smoke.State{MatchActive: true}, Spiral: game.SpiralProgress{Config: spiral.Config{WidthCells: 9, HeightCells: 5}},
		Round: round.State{Result: round.Result{Status: round.InProgress}, Participants: []round.Participant{{ID: "anna", Status: round.Alive}, {ID: "boris", Status: round.Alive}}},
	}
}

func mustEquipment(t *testing.T, owner string) equipment.State {
	t.Helper()
	state, err := equipment.StartMatch("match-1", equipment.Profile{OwnerID: equipment.OwnerID(owner), Character: equipment.CharacterStats{Code: "joe", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500}, SelectedItem: equipment.SmallMedkit, OwnedUses: []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func mustMap(t *testing.T) *mapstate.State {
	t.Helper()
	arena := catalog.Arena{Code: "g13", LocationCode: "fields", Width: 9, Height: 5, Rows: []string{".+..+++++", "+++++++++", "+++++++++", "+++++++++", "++++....."}, Spawns: []catalog.Cell{{Column: 0, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}, {Column: 4, Row: 4}}, HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func mustOpenMap(t *testing.T) *mapstate.State {
	t.Helper()
	arena := catalog.Arena{Code: "g13-open", LocationCode: "fields", Width: 9, Height: 5, Rows: []string{"....+++++", "+++++++++", "+++++++++", "+++++++++", "++++....."}, Spawns: []catalog.Cell{{Column: 0, Row: 0}, {Column: 1, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}}, HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 2})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func mustCenterOpenMap(t *testing.T) *mapstate.State {
	t.Helper()
	arena := catalog.Arena{Code: "g13-center", LocationCode: "fields", Width: 9, Height: 5, Rows: []string{"....+++++", "+++++++++", "++++.++++", "+++++++++", "++++....."}, Spawns: []catalog.Cell{{Column: 0, Row: 0}, {Column: 1, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}}, HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: 2, Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func hasCellKind(snapshot mapstate.PublicSnapshot, cell geometry.Cell, kind mapstate.CellKind) bool {
	for _, candidate := range snapshot.Cells {
		if candidate.Cell == cell {
			return candidate.Kind == kind
		}
	}
	return false
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	directory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(directory, "..", "..", ".."))
}

func stateDigest(state game.World) string {
	if state.Map == nil {
		return fmt.Sprintf("world=%#v map=<nil>", state)
	}
	mapContents := fmt.Sprintf("%#v", *state.Map)
	state.Map = nil
	return fmt.Sprintf("world=%#v map=%s", state, mapContents)
}

func canonicalRewards(simultaneousFinalDefeat int) catalog.MatchRewards {
	return catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, Fourth: 0, TechnicalDefeat: 0, SimultaneousFinalDefeat: simultaneousFinalDefeat}
}

func validatePositiveState(t *testing.T, state game.World, target geometry.Cell, wantPassable bool) {
	t.Helper()
	validatePositiveStateWithRewards(t, state, target, wantPassable, canonicalRewards(0))
}

func validatePositiveStateWithRewards(t *testing.T, state game.World, target geometry.Cell, wantPassable bool, wantRewards catalog.MatchRewards) {
	t.Helper()
	if state.Scope.MatchID == "" || state.Scope.RoundID == "" || len(state.Round.Participants) < 2 || len(state.Round.Participants) > 4 || state.Rewards != wantRewards {
		t.Fatalf("invalid canonical scope/participants/rewards")
	}
	grid := state.Map.Passability()
	index := int((target.Row-grid.Origin.Row)*grid.WidthCells + target.Col - grid.Origin.Col)
	if index < 0 || index >= len(grid.Passable) || grid.Passable[index] != wantPassable {
		t.Fatalf("target passability precondition failed")
	}
	for index, player := range state.Players {
		if player.ID == "" || string(player.Equipment.OwnerID) != player.ID {
			t.Fatalf("invalid player %d: %#v", index, player)
		}
	}
}

func validateParticipantPositionsPassable(t *testing.T, state game.World) {
	t.Helper()
	grid := state.Map.Passability()
	for _, player := range state.Players {
		cell := geometry.ResolveCell(player.Movement.Position)
		index := int((cell.Row-grid.Origin.Row)*grid.WidthCells + cell.Col - grid.Origin.Col)
		if index < 0 || index >= len(grid.Passable) || !grid.Passable[index] {
			t.Fatalf("participant %q starts at non-passable cell %#v", player.ID, cell)
		}
	}
}
