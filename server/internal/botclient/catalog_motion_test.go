//go:build integration

package botclient

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
	"github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func motionFixture(t *testing.T, arena, matchID string, seed uint64, slot int) (game.Result, *OfflineController) {
	t.Helper()
	return motionWorld(t, arena, matchID, seed, 2), motionController(t, matchID, "self", slot)
}

func motionWorld(t *testing.T, arena, matchID string, seed uint64, participants int) game.Result {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	players := []profile.Snapshot{
		{ID: "self", SelectedCharacterCode: "joe"}, {ID: "other", SelectedCharacterCode: "joe"},
		{ID: "third", SelectedCharacterCode: "joe"}, {ID: "fourth", SelectedCharacterCode: "joe"},
	}
	state, err := match.NewWorldOnMap(release, matchID, arena, seed, players[:participants])
	if err != nil {
		t.Fatal(err)
	}
	return motionStep(t, state, 0, nil)
}

func motionController(t *testing.T, matchID, player string, slot int) *OfflineController {
	t.Helper()
	models, err := botbehavior.LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	binding, err := models.Binding(slot, false)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := models.Resolve(binding)
	if err != nil {
		t.Fatal(err)
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: player, MatchID: matchID, Behavior: botcontrol.BehaviorCatalog, Catalog: &binding})
	control.previewFacts = &facts
	return &OfflineController{control: control, self: player}
}

func motionStep(t *testing.T, state game.World, until int64, commands []game.Command) game.Result {
	t.Helper()
	// Same-instant contacts have already settled. Match owner defers new
	// commands arriving on that boundary to the end of its next tick.
	if state.Damage.HasAppliedMoment && state.Damage.AppliedThroughUS == state.NowUS {
		for i := range commands {
			commands[i].AtUS = until
		}
	}
	var draws []game.TieDraw
	for _, bonus := range state.Pickups.Bonuses {
		draws = append(draws, game.TieDraw{SubjectID: string(bonus.ID)})
	}
	result, err := game.Step(game.Request{State: state, UntilUS: until, Commands: commands, TieDraws: draws, ReportCommandRejections: true})
	if err != nil {
		t.Fatalf("world %s %d→%d: %v", state.Scope.MatchID, state.NowUS, until, err)
	}
	return result
}

var motionDirections = map[string]geometry.Direction{"up": geometry.Up, "right": geometry.Right, "down": geometry.Down, "left": geometry.Left}

func motionFrame(result game.Result, sequence uint64) PublicFrame {
	frame := PublicFrame{Type: "snapshot", Phase: "playing", MatchID: result.State.Scope.MatchID,
		Sequence: sequence, ServerEpochID: "virtual", AtUS: result.Snapshot.AtUS}
	frame.Spiral.StartsAtUS, frame.Spiral.Active = spiral.StartDelayUS, frame.AtUS >= spiral.StartDelayUS
	for i, player := range result.Snapshot.Players {
		wire := PublicPlayer{Name: player.ID, Alive: player.Alive, Health: player.Health, MaxHealth: player.MaxHealth,
			X: float64(player.Position.X) / 40000, Y: float64(player.Position.Y) / 40000, Speed: player.SpeedMilliCellsPerSecond,
			Character: "joe", Charges: player.OrdinaryCharges, OrdinaryPowerCells: player.OrdinaryPowerCells,
			InvulnerableUntilUS: player.InvulnerableUntilUS}
		for _, held := range result.State.Players[i].Movement.Held {
			for name, direction := range motionDirections {
				if held == direction {
					wire.Held = append(wire.Held, name)
				}
			}
		}
		frame.Players = append(frame.Players, wire)
	}
	for _, tile := range result.Snapshot.Map.Cells {
		frame.Tiles = append(frame.Tiles, PublicTile{X: int(tile.Cell.Col), Y: int(tile.Cell.Row), Kind: string(tile.Kind), Bonus: string(tile.Bonus)})
	}
	for _, placed := range result.Snapshot.Bombs {
		frame.Bombs = append(frame.Bombs, PublicBomb{X: int(placed.Cell.Col), Y: int(placed.Cell.Row), Kind: "ordinary", Owner: string(placed.OwnerID)})
	}
	for _, fire := range result.Snapshot.Fires {
		for _, cell := range fire.Cells {
			frame.Fires = append(frame.Fires, PublicCell{X: int(cell.Col), Y: int(cell.Row)})
		}
	}
	return frame
}

func motionCommands(result game.Result, plan PlannedFrame, player int) []game.Command {
	commands := make([]game.Command, 0, len(plan.Commands))
	for _, input := range plan.Commands {
		id := fmt.Sprintf("bot-%d-%020d", player, input.Cursor)
		command := game.Command{ID: id, PlayerID: result.State.Players[player].ID, AtUS: result.State.NowUS}
		switch input.Kind {
		case "move":
			command.Move = &game.MoveCommand{Action: movement.InputAction{Direction: motionDirections[input.Direction], Pressed: input.Pressed}}
		case "bomb":
			command.PlaceBomb = &game.PlaceBombCommand{BombID: bomb.BombID(id), TargetCell: geometry.ResolveCell(result.Snapshot.Players[player].Position)}
		default:
			continue
		}
		commands = append(commands, command)
	}
	return commands
}

var motionMaps = []string{"fields-1", "fields-2", "castle-1", "castle-2"}
var motionCadence = []int64{50_000, 100_000, 150_000}

const motionTick = 25_000

type motionMetrics struct {
	episodes, durationMS, reversals, dangerReversals int
	cells, planted, waves, pickups, damage           int
	firstPlantMS, lastPlantMS                        int64
	offers, advances                                 int
}

// Count sustained physical backtracking separately from deliberate bomb retreats
// and responses to danger. The same small region must be retraced at least three
// times for at least 250ms. Count new cells and actual placements independently.
func openingMotion(t *testing.T, arena string, slot int, seed uint64, cadence, delay, horizon int64) motionMetrics {
	t.Helper()
	id := fmt.Sprintf("%s/%d/%d", arena, slot, seed)
	result, primary := motionFixture(t, arena, id, seed, slot)
	type issuedCommand struct {
		game.Command
		danger bool
	}
	var queued []issuedCommand
	var metrics motionMetrics
	cells := map[geometry.Cell]bool{}
	last := result.Snapshot.Players[0].Position
	previous := last
	var pivot geometry.Point
	var loop, reversals int
	var loopAt int64
	var sequence uint64
	danger := false
	for result.State.NowUS < horizon && result.State.Round.Result.Status != round.Finished {
		if result.State.NowUS%cadence == 0 {
			sequence++
			frame := motionFrame(result, sequence)
			plan := observeMotion(t, primary, frame)
			action := plan.Adaptive.Action
			reacting := action == "escape" || action == "attack" || action == "advance" ||
				plan.Adaptive.Reason == "no_verified_escape"
			for _, command := range motionCommands(result, plan, 0) {
				command.AtUS += delay
				queued = append(queued, issuedCommand{command, reacting})
			}
			metrics.observeRisk(plan)
		}
		now := result.State.NowUS
		var commands []game.Command
		for len(queued) > 0 && queued[0].AtUS <= now {
			command := queued[0]
			queued = queued[1:]
			// Match owner resolves the bomb target at command application time.
			if command.PlaceBomb != nil {
				command.PlaceBomb.TargetCell = geometry.ResolveCell(result.Snapshot.Players[0].Position)
			}
			danger = command.danger
			commands = append(commands, command.Command)
		}
		health := result.Snapshot.Players[0].Health
		result = motionStep(t, result.State, now+motionTick, commands)
		metrics.damage += max(0, health-result.Snapshot.Players[0].Health)
		metrics.pickups += len(result.PickupDeltas)
		if len(result.Snapshot.Bombs) > 0 && metrics.planted == metrics.waves {
			metrics.planted++
			metrics.lastPlantMS = result.State.NowUS / 1000
			if metrics.firstPlantMS == 0 {
				metrics.firstPlantMS = result.State.NowUS / 1000
			}
		}
		if len(result.Snapshot.Bombs) == 0 && metrics.planted > metrics.waves {
			metrics.waves++
		}
		pos := result.Snapshot.Players[0].Position
		cells[geometry.ResolveCell(pos)] = true
		if pos == last {
			continue
		}
		dx, dy := pos.X-last.X, pos.Y-last.Y
		reverse := dx*(last.X-previous.X)+dy*(last.Y-previous.Y) < 0

		if reverse {
			if danger {
				metrics.dangerReversals++
			} else {
				metrics.reversals++
			}
		}
		if danger || (loop != 0 && squaredDistance(pos, pivot) > 4*geometry.UnitsPerCell*geometry.UnitsPerCell) {
			loop, reversals = 0, 0
		}
		if reverse && !danger {
			if loop == 0 {
				pivot, loopAt, loop = pos, now, 1
			}
			reversals++
			if reversals >= 3 && now-loopAt >= 250_000 {
				if loop == 1 {
					metrics.episodes++
					metrics.durationMS += int((now - loopAt) / 1000)
					loop = 2
				}
			}
		}
		if loop == 2 {
			metrics.durationMS += motionTick / 1000
		}
		previous, last = last, pos
	}
	metrics.cells = len(cells)
	return metrics
}

func squaredDistance(a, b geometry.Point) int64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

func observeMotion(t *testing.T, controller *OfflineController, frame PublicFrame) PlannedFrame {
	t.Helper()
	plan, err := controller.ObserveFrame(frame, time.UnixMicro(frame.AtUS))
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func (metrics *motionMetrics) observeRisk(plan PlannedFrame) {
	if !plan.Decided {
		return
	}
	switch plan.Adaptive.Reason {
	case "late_fire_wait":
		metrics.offers++
	case "late_fire_advance":
		metrics.offers++
		metrics.advances++
	}
}

func addMotion(sum *motionMetrics, sample motionMetrics) {
	sum.episodes += sample.episodes
	sum.durationMS += sample.durationMS
	sum.reversals += sample.reversals
	sum.dangerReversals += sample.dangerReversals
	sum.cells += sample.cells
	sum.planted += sample.planted
	sum.pickups += sample.pickups
	sum.damage += sample.damage
	sum.offers += sample.offers
	sum.advances += sample.advances
}

func TestOrdinaryOpeningAcceptance(t *testing.T) {
	for _, cadence := range motionCadence {
		var sum motionMetrics
		unproductive := 0
		for _, arena := range motionMaps {
			for slot := 1; slot <= 3; slot++ {
				for seed := uint64(1); seed <= 3; seed++ {
					sample := openingMotion(t, arena, slot, seed, cadence, 0, 8_000_000)
					if sample.planted == 0 || sample.cells < 3 {
						unproductive++
					}
					addMotion(&sum, sample)
				}
			}
		}
		t.Logf("OPENING cadence_ms=%d matches=36 loops=%d loop_ms=%d reverse=%d danger_reverse=%d cells=%d planted=%d unproductive=%d hp_lost=%d",
			cadence/1000, sum.episodes, sum.durationMS, sum.reversals, sum.dangerReversals, sum.cells, sum.planted, unproductive, sum.damage)
		if unproductive > 0 || sum.damage > 0 || cadence == 50_000 && sum.episodes != 0 {
			t.Errorf("opening regression at %dms: unproductive=%d %+v", cadence/1000, unproductive, sum)
		}
	}
	for _, tc := range []struct {
		arena string
		seed  uint64
		delay int64
	}{
		{"fields-2", 3, 100_000}, {"castle-1", 10, 25_000},
	} {
		sample := openingMotion(t, tc.arena, 1, tc.seed, 50_000, tc.delay, 8_000_000)
		t.Logf("REPRO %s seed=%d loops=%d loop_ms=%d cells=%d planted=%d first_plant_ms=%d pickups=%d hp_lost=%d",
			tc.arena, tc.seed, sample.episodes, sample.durationMS, sample.cells, sample.planted, sample.firstPlantMS, sample.pickups, sample.damage)
		if sample.episodes != 0 || sample.planted < 2 || sample.cells < 5 || sample.damage > 0 {
			t.Errorf("%s did not make sustained progress after the first blast: %+v", tc.arena, sample)
		}
	}
	for _, tc := range []struct {
		arena   string
		seed    uint64
		slot    int
		cadence int64
	}{
		{"fields-1", 2, 2, 100_000}, {"castle-1", 1, 1, 150_000}, {"fields-2", 3, 1, 150_000},
	} {
		sample := openingMotion(t, tc.arena, tc.slot, tc.seed, tc.cadence, 0, 24_000_000)
		t.Logf("LONG %s slot=%d seed=%d cadence_ms=%d loops=%d loop_ms=%d cells=%d planted=%d last_plant_ms=%d hp_lost=%d",
			tc.arena, tc.slot, tc.seed, tc.cadence/1000, sample.episodes, sample.durationMS, sample.cells, sample.planted, sample.lastPlantMS, sample.damage)
		if sample.durationMS > 2000 || sample.lastPlantMS <= 16_000 || sample.cells < 8 || sample.damage != 0 {
			t.Errorf("%s stalled at a terminal waypoint: %+v", tc.arena, sample)
		}
	}
	for _, slot := range []int{2, 3} {
		sample := openingMotion(t, "fields-1", slot, 2, 150_000, 50_000, 8_000_000)
		t.Logf("COMPOUND fields-1 slot=%d cadence_ms=150 command_delay_ms=50 planted=%d cells=%d hp_lost=%d",
			slot, sample.planted, sample.cells, sample.damage)
		if sample.damage != 0 || sample.planted < 2 {
			t.Errorf("slot %d failed to brake before the adjacent flame: %+v", slot, sample)
		}
	}
}

func TestOrdinaryLateFireAcceptance(t *testing.T) {
	for _, tc := range []struct {
		arena       string
		self, enemy geometry.Cell
	}{
		{"fields-2", geometry.Cell{Col: 5, Row: 3}, geometry.Cell{Col: 4, Row: 2}},
		{"castle-2", geometry.Cell{Col: 8, Row: 2}, geometry.Cell{Col: 7, Row: 3}},
	} {
		for slot := 1; slot <= 3; slot++ {
			var sum motionMetrics
			for seed := 1; seed <= 32; seed++ {
				id := fmt.Sprintf("late/%s/%d/%d", tc.arena, slot, seed)
				result, controller := motionFixture(t, tc.arena, id, 1, slot)
				state := result.State
				state.Players[0].Movement.Position, _ = geometry.CellCenter(tc.self)
				state.Players[1].Movement.Position, _ = geometry.CellCenter(tc.enemy)
				result = motionStep(t, state, 0, []game.Command{{
					ID: "opponent-bomb", PlayerID: "other", PlaceBomb: &game.PlaceBombCommand{BombID: "opponent-bomb", TargetCell: tc.enemy},
				}})
				var metrics motionMetrics
				for result.State.NowUS < 3_600_000 {
					now := result.State.NowUS
					var commands []game.Command
					if now%50_000 == 0 {
						plan := observeMotion(t, controller, motionFrame(result, uint64(now/50_000)+1))
						metrics.observeRisk(plan)
						commands = motionCommands(result, plan, 0)
					}
					result = motionStep(t, result.State, now+motionTick, commands)
				}
				metrics.damage = 15 - result.Snapshot.Players[0].Health
				if metrics.offers > 1 || metrics.damage != metrics.advances*5 {
					t.Errorf("%s exposure mismatch: %+v", id, metrics)
				}
				addMotion(&sum, metrics)
			}
			t.Logf("FIRE %s slot=%d controlled=32 eligible=%d advances=%d hp_lost=%d", tc.arena, slot, sum.offers, sum.advances, sum.damage)
			if sum.offers != 32 || sum.advances < 1 || sum.advances > 16 {
				t.Errorf("%s slot %d did not produce an occasional risk: %+v", tc.arena, slot, sum)
			}
		}
	}
}

type selfPlayFixture struct {
	seed  uint64
	slots []int
}

func TestOrdinarySelfPlayAcceptance(t *testing.T) {
	for _, bank := range []struct {
		label    string
		fixtures []selfPlayFixture
	}{
		{"PLAY", []selfPlayFixture{{1, []int{1, 2}}, {2, []int{3, 1, 2, 1}}, {3, []int{2, 3, 1, 2}}, {4, []int{1, 3, 2, 1}}}},
		{"HOLDOUT", []selfPlayFixture{{811, []int{2, 1, 3, 1}}, {1709, []int{1, 3, 2, 2}}}},
	} {
		var offers, advances int
		for _, arena := range motionMaps {
			var sum motionMetrics
			for index, fixture := range bank.fixtures {
				id := fmt.Sprintf("play/%s/%d", arena, index)
				if bank.label == "HOLDOUT" {
					id = fmt.Sprintf("play-check/%s/%d", arena, fixture.seed)
				}
				addMotion(&sum, selfPlayMotion(t, arena, id, fixture))
			}
			offers += sum.offers
			advances += sum.advances
			t.Logf("%s %s matches=%d virtual_ms=%d eligible=%d advances=%d hp_lost=%d pickups=%d",
				bank.label, arena, len(bank.fixtures), sum.durationMS, sum.offers, sum.advances, sum.damage, sum.pickups)
		}
		if advances == 0 || advances >= offers {
			t.Errorf("%s self-play produced %d early advances in %d opportunities", bank.label, advances, offers)
		}
	}
}

func selfPlayMotion(t *testing.T, arena, id string, fixture selfPlayFixture) motionMetrics {
	t.Helper()
	var sum motionMetrics
	result := motionWorld(t, arena, id, fixture.seed, len(fixture.slots))
	controllers := make([]*OfflineController, len(fixture.slots))
	for i, slot := range fixture.slots {
		controllers[i] = motionController(t, id, result.State.Players[i].ID, slot)
	}
	for result.State.NowUS < 80_000_000 && result.State.Round.Result.Status != round.Finished {
		now := result.State.NowUS
		var commands []game.Command
		if now%50_000 == 0 {
			frame := motionFrame(result, uint64(now/50_000)+1)
			for index, controller := range controllers {
				plan := observeMotion(t, controller, frame)
				sum.observeRisk(plan)
				commands = append(commands, motionCommands(result, plan, index)...)
			}
		}
		prior := result.Snapshot.Players
		result = motionStep(t, result.State, now+motionTick, commands)
		for index, player := range result.Snapshot.Players {
			sum.damage += max(0, prior[index].Health-player.Health)
		}
		sum.pickups += len(result.PickupDeltas)
	}
	sum.durationMS = int(result.State.NowUS / 1000)
	return sum
}

func TestOrdinarySpiralAcceptance(t *testing.T) {
	for slot := 1; slot <= 3; slot++ {
		result, controller := motionFixture(t, "fields-1", fmt.Sprintf("spiral/%d", slot), 2, slot)
		result = motionStep(t, result.State, spiral.StartDelayUS-6_000_000, nil)
		start := result.Snapshot.Players[0].Position
		if start != (geometry.Point{}) {
			t.Fatalf("expected bot at first spiral cell: %v", start)
		}
		plan := observeMotion(t, controller, motionFrame(result, 1))
		if !plan.Decided || plan.Adaptive.Action != "escape" {
			t.Fatalf("slot %d did not immediately route off the closing cell: %+v", slot, plan)
		}
		result = motionStep(t, result.State, result.State.NowUS+400_000, motionCommands(result, plan, 0))
		if geometry.ResolveCell(result.Snapshot.Players[0].Position) == geometry.ResolveCell(start) {
			t.Fatalf("slot %d pressed an escape that stayed on the closing cell", slot)
		}
	}
}
