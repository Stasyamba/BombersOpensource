package botbehavior_test

import (
	"fmt"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

const worldBotProfileID = "11111111-1111-4111-8111-111111111111"
const worldBotNickname = "Игрок 0001"

// Use the actual released arena and world reducer. The bot observes only the
// same public snapshot as its HTTP/WebSocket client, at a 180 ms cadence.
func TestGreedyEscapesOwnBombOnCanonicalArena(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	for _, arena := range []string{"fields-1", "fields-2", "castle-1", "castle-2"} {
		spawnCells := map[geometry.Cell]bool{}
		for botSlot := 0; botSlot < 4; botSlot++ {
			t.Run(fmt.Sprintf("%s/spawn-%d", arena, botSlot), func(t *testing.T) {
				profiles := make([]domainprofile.Snapshot, 4)
				for index := range profiles {
					profiles[index] = domainprofile.Snapshot{ID: fmt.Sprintf("22222222-2222-4222-8222-%012d", index+1), SelectedCharacterCode: "joe"}
				}
				profiles[botSlot].ID = worldBotProfileID
				world, err := match.NewWorldOnMap(release, "greedy-world", arena, 1, profiles)
				if err != nil {
					t.Fatal(err)
				}
				start, err := game.Step(game.Request{State: world, UntilUS: 0})
				if err != nil {
					t.Fatal(err)
				}
				world, public := start.State, start.Snapshot
				initial := findBot(t, public)
				spawnCells[geometry.ResolveCell(initial.Position)] = true
				memory := botbehavior.Memory{}
				held := ""
				bombsPlaced := 0
				firstBombID := ""
				firstBombFinished := false
				turned := false
				firstDirection := ""
				visited := map[geometry.Cell]bool{}
				for decision := 0; decision < 40; decision++ {
					intent, next := botbehavior.Decide(worldObservation(public), memory)
					memory = next
					if firstDirection == "" && intent.Direction != "" {
						firstDirection = intent.Direction
					} else if intent.Direction != "" && intent.Direction != firstDirection {
						turned = true
					}
					commands := make([]game.Command, 0, 3)
					if intent.Direction != held {
						if held != "" {
							commands = append(commands, moveCommand(world.NowUS, decision, "release", held, false))
						}
						if intent.Direction != "" {
							commands = append(commands, moveCommand(world.NowUS, decision, "press", intent.Direction, true))
						}
						held = intent.Direction
					}
					if intent.Bomb {
						bombsPlaced++
						if firstBombID == "" {
							firstBombID = commandID(decision, "bomb")
						}
						cell := geometry.ResolveCell(findBot(t, public).Position)
						commands = append(commands, game.Command{ID: commandID(decision, "bomb"), AtUS: world.NowUS, PlayerID: worldBotProfileID, PlaceBomb: &game.PlaceBombCommand{BombID: bomb.BombID(commandID(decision, "bomb")), TargetCell: cell}})
					}
					result, err := game.Step(game.Request{State: world, UntilUS: world.NowUS + 180_000, Commands: commands, ReportCommandRejections: true})
					if err != nil {
						t.Fatalf("decision %d intent=%+v: %v", decision, intent, err)
					}
					if len(result.Rejections) != 0 {
						t.Fatalf("decision %d intent=%+v rejected: %+v", decision, intent, result.Rejections)
					}
					world = result.State
					public = result.Snapshot
					if findBot(t, public).Health != initial.Health {
						t.Fatalf("decision %d bot took damage: %d/%d", decision, findBot(t, public).Health, initial.Health)
					}
					if firstBombID != "" {
						active := false
						for _, observed := range public.Bombs {
							if string(observed.ID) == firstBombID {
								active = true
							}
						}
						if !active && world.NowUS >= 2_400_000 {
							firstBombFinished = true
						}
					}
					visited[geometry.ResolveCell(findBot(t, public).Position)] = true
				}
				final := findBot(t, public)
				if len(visited) < 3 || bombsPlaced == 0 || !firstBombFinished || !turned {
					t.Fatalf("trajectory visited=%d bombs=%d detonated=%v turned=%v final=%+v", len(visited), bombsPlaced, firstBombFinished, turned, final.Position)
				}
			})
		}
		if len(spawnCells) != 4 {
			t.Fatalf("arena %s covered %d starts", arena, len(spawnCells))
		}
	}
}

func TestSeededGreedyEscapesOwnBombOnEveryReleasedStart(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	for _, arena := range []string{"fields-1", "fields-2", "castle-1", "castle-2"} {
		for spawn := 0; spawn < 4; spawn++ {
			for seed := 0; seed < 4; seed++ {
				t.Run(fmt.Sprintf("%s/spawn-%d/seed-%d", arena, spawn, seed), func(t *testing.T) {
					profiles := make([]domainprofile.Snapshot, 4)
					for index := range profiles {
						profiles[index] = domainprofile.Snapshot{ID: fmt.Sprintf("22222222-2222-4222-8222-%012d", index+1), SelectedCharacterCode: "joe"}
					}
					profiles[spawn].ID = worldBotProfileID
					matchID := fmt.Sprintf("seeded-safety-%s-%d-%d", arena, spawn, seed)
					world, err := match.NewWorldOnMap(release, matchID, arena, 1, profiles)
					if err != nil {
						t.Fatal(err)
					}
					start, err := game.Step(game.Request{State: world, UntilUS: 0})
					if err != nil {
						t.Fatal(err)
					}
					world, public := start.State, start.Snapshot
					memory := botbehavior.NewMemory(worldBotProfileID, matchID)
					held := ""
					initialHealth := findBot(t, public).Health
					bombsPlaced := 0
					for decision := 0; decision < 40; decision++ {
						intent, next := botbehavior.Decide(worldObservation(public), memory)
						memory = next
						commands := make([]game.Command, 0, 3)
						if intent.Direction != held {
							if held != "" {
								commands = append(commands, moveCommand(world.NowUS, decision, "release", held, false))
							}
							if intent.Direction != "" {
								commands = append(commands, moveCommand(world.NowUS, decision, "press", intent.Direction, true))
							}
							held = intent.Direction
						}
						if intent.Bomb {
							bombsPlaced++
							id := commandID(decision, "bomb")
							commands = append(commands, game.Command{ID: id, AtUS: world.NowUS, PlayerID: worldBotProfileID, PlaceBomb: &game.PlaceBombCommand{BombID: bomb.BombID(id), TargetCell: geometry.ResolveCell(findBot(t, public).Position)}})
						}
						result, err := game.Step(game.Request{State: world, UntilUS: world.NowUS + 180_000, Commands: commands, ReportCommandRejections: true})
						if err != nil || len(result.Rejections) != 0 {
							t.Fatalf("decision %d intent=%+v err=%v rejections=%+v", decision, intent, err, result.Rejections)
						}
						world, public = result.State, result.Snapshot
						if health := findBot(t, public).Health; health != initialHealth {
							t.Fatalf("decision %d lost health: %d/%d", decision, health, initialHealth)
						}
					}
					if bombsPlaced == 0 {
						t.Fatal("bot did not exercise its own bomb escape")
					}
				})
			}
		}
	}
}

func TestSeededEscapeKeepsLowerRiskShortestCastleRoute(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	arena, ok := release.Map("castle-2")
	if !ok {
		t.Fatal("castle-2 absent")
	}
	observation := botbehavior.Observation{Self: "self", Players: []botbehavior.Player{{Name: "self", X: 16, Y: 10, Alive: true}}}
	for y, row := range arena.Rows {
		for x, cell := range strings.ReplaceAll(row, "+", ".") {
			kind := "floor"
			if cell == '#' {
				kind = "hard_wall"
			}
			observation.Tiles = append(observation.Tiles, botbehavior.Tile{X: x, Y: y, Kind: kind})
		}
	}
	for _, cell := range []botbehavior.Cell{{2, 7}, {4, 6}, {4, 9}, {5, 7}, {6, 10}, {8, 7}, {10, 5}, {14, 1}, {15, 3}, {15, 7}, {16, 4}, {16, 8}} {
		observation.Bombs = append(observation.Bombs, botbehavior.Bomb{X: cell.X, Y: cell.Y, Owner: "other"})
	}
	for seed := 0; seed < 32; seed++ {
		memory := botbehavior.NewMemory("self", fmt.Sprintf("risk-tie-%d", seed))
		if seed == 0 {
			memory = botbehavior.Memory{}
		}
		intent, _ := botbehavior.Decide(observation, memory)
		if intent.Direction != "left" || intent.Bomb {
			t.Fatalf("seed %d selected higher-risk equal-depth path: %+v", seed, intent)
		}
	}
}

func findBot(t *testing.T, snapshot game.Snapshot) game.PublicPlayer {
	t.Helper()
	for _, player := range snapshot.Players {
		if player.ID == worldBotProfileID {
			return player
		}
	}
	t.Fatal("bot absent from public snapshot")
	return game.PublicPlayer{}
}

func commandID(decision int, action string) string {
	return fmt.Sprintf("greedy-%03d-%s", decision, action)
}

func moveCommand(atUS int64, decision int, action, direction string, pressed bool) game.Command {
	selected := map[string]geometry.Direction{"up": geometry.Up, "right": geometry.Right, "down": geometry.Down, "left": geometry.Left}[direction]
	return game.Command{ID: commandID(decision, action), AtUS: atUS, PlayerID: worldBotProfileID, Move: &game.MoveCommand{Action: movement.InputAction{Direction: selected, Pressed: pressed}}}
}

func worldObservation(snapshot game.Snapshot) botbehavior.Observation {
	o := botbehavior.Observation{Self: worldBotNickname, SelfProfileID: worldBotProfileID}
	for _, player := range snapshot.Players {
		name := "Opponent " + player.ID
		if player.ID == worldBotProfileID {
			name = worldBotNickname
		}
		o.Players = append(o.Players, botbehavior.Player{Name: name, X: float64(player.Position.X) / float64(geometry.UnitsPerCell), Y: float64(player.Position.Y) / float64(geometry.UnitsPerCell), Alive: player.Alive, Charges: player.OrdinaryCharges, OrdinaryPowerCells: player.OrdinaryPowerCells})
	}
	for _, cell := range snapshot.Map.Cells {
		o.Tiles = append(o.Tiles, botbehavior.Tile{X: int(cell.Cell.Col), Y: int(cell.Cell.Row), Kind: string(cell.Kind)})
	}
	for _, b := range snapshot.Bombs {
		o.Bombs = append(o.Bombs, botbehavior.Bomb{X: int(b.Cell.Col), Y: int(b.Cell.Row), Kind: "ordinary", Owner: string(b.OwnerID)})
	}
	for _, fire := range snapshot.Fires {
		if fire.Kind != mapstate.EffectFire {
			continue
		}
		for _, cell := range fire.Cells {
			o.Fires = append(o.Fires, botbehavior.Cell{X: int(cell.Col), Y: int(cell.Row)})
		}
	}
	return o
}

func TestSeededBotsDivergeFromSameCastleCellInRealWorld(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	ids := [2]string{"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"}
	names := map[string]string{ids[0]: "Alpha", ids[1]: "Bravo"}
	observe := func(snapshot game.Snapshot, selfID string) botbehavior.Observation {
		o := botbehavior.Observation{Self: names[selfID], SelfProfileID: selfID}
		for _, player := range snapshot.Players {
			o.Players = append(o.Players, botbehavior.Player{Name: names[player.ID], X: float64(player.Position.X) / float64(geometry.UnitsPerCell), Y: float64(player.Position.Y) / float64(geometry.UnitsPerCell), Alive: player.Alive, Charges: player.OrdinaryCharges, OrdinaryPowerCells: player.OrdinaryPowerCells})
		}
		for _, cell := range snapshot.Map.Cells {
			o.Tiles = append(o.Tiles, botbehavior.Tile{X: int(cell.Cell.Col), Y: int(cell.Cell.Row), Kind: string(cell.Kind)})
		}
		for _, placed := range snapshot.Bombs {
			o.Bombs = append(o.Bombs, botbehavior.Bomb{X: int(placed.Cell.Col), Y: int(placed.Cell.Row), Kind: "ordinary", Owner: string(placed.OwnerID)})
		}
		for _, fire := range snapshot.Fires {
			if fire.Kind == mapstate.EffectFire {
				for _, cell := range fire.Cells {
					o.Fires = append(o.Fires, botbehavior.Cell{X: int(cell.Col), Y: int(cell.Row)})
				}
			}
		}
		return o
	}
	type worldFrame struct {
		Intents    [2]botbehavior.Intent
		Positions  [2]geometry.Point
		Health     [2]int
		Rejections int
	}
	run := func(matchID string, seeded bool) []worldFrame {
		t.Helper()
		profiles := []domainprofile.Snapshot{{ID: ids[0], SelectedCharacterCode: "joe"}, {ID: ids[1], SelectedCharacterCode: "joe"}}
		world, err := match.NewWorldOnMap(release, matchID, "castle-2", 1, profiles)
		if err != nil {
			t.Fatal(err)
		}
		for index := range world.Players {
			world.Players[index].Movement.Position = geometry.Point{X: geometry.UnitsPerCell, Y: geometry.UnitsPerCell}
		}
		result, err := game.Step(game.Request{State: world, UntilUS: 0})
		if err != nil {
			t.Fatal(err)
		}
		memory := [2]botbehavior.Memory{}
		if seeded {
			for index, id := range ids {
				memory[index] = botbehavior.NewMemory(id, matchID)
			}
		}
		held := [2]string{}
		trace := make([]worldFrame, 0, 18)
		for tick := 0; tick < 18 && result.State.Round.Result.Status == round.InProgress; tick++ {
			var intents [2]botbehavior.Intent
			commands := make([]game.Command, 0, 6)
			for index, id := range ids {
				intents[index], memory[index] = botbehavior.Decide(observe(result.Snapshot, id), memory[index])
				sendMove := func(direction, action string, pressed bool) {
					selected := map[string]geometry.Direction{"up": geometry.Up, "right": geometry.Right, "down": geometry.Down, "left": geometry.Left}[direction]
					commands = append(commands, game.Command{ID: fmt.Sprintf("overlap-%02d-%d-%s", tick, index, action), AtUS: result.State.NowUS, PlayerID: id, Move: &game.MoveCommand{Action: movement.InputAction{Direction: selected, Pressed: pressed}}})
				}
				if intents[index].Direction != held[index] {
					if held[index] != "" {
						sendMove(held[index], "release", false)
					}
					if intents[index].Direction != "" {
						sendMove(intents[index].Direction, "press", true)
					}
					held[index] = intents[index].Direction
				}
				if intents[index].Bomb {
					cell := geometry.ResolveCell(result.Snapshot.Players[index].Position)
					bombID := fmt.Sprintf("overlap-%02d-%d-bomb", tick, index)
					commands = append(commands, game.Command{ID: bombID, AtUS: result.State.NowUS, PlayerID: id, PlaceBomb: &game.PlaceBombCommand{BombID: bomb.BombID(bombID), TargetCell: cell}})
				}
			}
			result, err = game.Step(game.Request{State: result.State, UntilUS: result.State.NowUS + 180_000, Commands: commands, ReportCommandRejections: true})
			if err != nil {
				t.Fatalf("tick %d seeded=%v: %v", tick, seeded, err)
			}
			frame := worldFrame{Intents: intents, Rejections: len(result.Rejections)}
			for index := range ids {
				frame.Positions[index] = result.Snapshot.Players[index].Position
				frame.Health[index] = result.Snapshot.Players[index].Health
			}
			trace = append(trace, frame)
		}
		return trace
	}
	legacy := run("overlap-legacy", false)
	if len(legacy) == 0 {
		t.Fatal("zero-memory negative control did not run")
	}
	for _, frame := range legacy {
		if frame.Intents[0].Direction != frame.Intents[1].Direction || frame.Positions[0] != frame.Positions[1] {
			t.Fatalf("zero-memory negative control split: %+v", legacy)
		}
	}
	diverged := 0
	withRejectedOverlapBomb := 0
	for seed := 0; seed < 32; seed++ {
		matchID := fmt.Sprintf("overlap-seed-%02d", seed)
		trace := run(matchID, true)
		if len(trace) < 5 {
			t.Fatalf("seed %s ended before trajectory evidence: %+v", matchID, trace)
		}
		distinct := false
		for _, frame := range trace {
			if frame.Positions[0] != frame.Positions[1] {
				distinct = true
			}
			if frame.Rejections > 0 {
				withRejectedOverlapBomb++
			}
		}
		if distinct {
			diverged++
		}
		replay := run(matchID, true)
		if !reflect.DeepEqual(trace, replay) {
			t.Fatalf("seed %s did not replay its trajectory", matchID)
		}
	}
	if diverged < 16 || withRejectedOverlapBomb == 0 {
		t.Fatalf("%d of 32 seeded pairs diverged; overlap command rejections=%d", diverged, withRejectedOverlapBomb)
	}
	t.Logf("%d of 32 seeded pairs diverged over their trajectories; zero-memory pair stayed synchronized", diverged)
}
