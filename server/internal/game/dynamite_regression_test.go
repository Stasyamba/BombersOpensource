package game_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
)

type dynamiteRegressionFixture struct {
	Version  string `json:"version"`
	TimeUnit string `json:"time_unit"`
	Dynamite struct {
		ID                 string          `json:"id"`
		OwnerID            string          `json:"owner_id"`
		PlacedAtUS         int64           `json:"placed_at_us"`
		PreFuseObserveAtUS int64           `json:"pre_fuse_observe_at_us"`
		FuseUS             int64           `json:"fuse_us"`
		Damage             int             `json:"damage"`
		BaseRangeCells     int             `json:"base_range_cells"`
		FireDurationUS     int64           `json:"fire_duration_us"`
		FireExpiresAtUS    int64           `json:"fire_expires_at_us"`
		SourceCell         geometry.Cell   `json:"source_cell"`
		BlockingCrateCell  geometry.Cell   `json:"blocking_crate_cell"`
		ExpectedFireCells  []geometry.Cell `json:"expected_fire_cells"`
	} `json:"dynamite"`
	Occupancy struct {
		Cell               geometry.Cell  `json:"cell"`
		ExitObserveAtUS    int64          `json:"exit_observe_at_us"`
		ReentryObserveAtUS int64          `json:"reentry_observe_at_us"`
		ReentryStop        geometry.Point `json:"reentry_stop"`
	} `json:"occupancy"`
}

func TestRegressionFixture_G13T8CalibratesPreparedDynamiteRay(t *testing.T) {
	fixture := loadDynamiteRegressionFixture(t)
	if fixture.Version != "g13-world-compose/dynamite-regressions-v8" || fixture.TimeUnit != "match-relative integer microseconds" || fixture.Dynamite.ID != "pending-dynamite#opaque" || fixture.Dynamite.OwnerID != "anna" || fixture.Dynamite.PlacedAtUS != 0 || fixture.Dynamite.PreFuseObserveAtUS != 1 || fixture.Dynamite.FuseUS != 2_000_000 || fixture.Dynamite.Damage != 15 || fixture.Dynamite.BaseRangeCells != 7 || fixture.Dynamite.FireDurationUS != 1_500_000 || fixture.Dynamite.FireExpiresAtUS != 3_500_000 || fixture.Dynamite.SourceCell != (geometry.Cell{}) || fixture.Dynamite.BlockingCrateCell != (geometry.Cell{Col: 4}) || fixture.Occupancy.Cell != (geometry.Cell{}) || fixture.Occupancy.ExitObserveAtUS != 400_000 || fixture.Occupancy.ReentryObserveAtUS != 800_000 || fixture.Occupancy.ReentryStop != (geometry.Point{X: 40_000}) {
		t.Fatalf("dynamite regression fixture=%#v", fixture)
	}
	wantCells := []geometry.Cell{{}, {Col: 1}, {Col: 2}, {Col: 3}, {Col: 4}, {Row: 1}, {Col: 3, Row: 1}, {Row: 2}, {Row: 3}, {Col: 1, Row: 3}, {Row: 4}}
	if !reflect.DeepEqual(fixture.Dynamite.ExpectedFireCells, wantCells) {
		t.Fatalf("literal fire cells=%#v, want %#v", fixture.Dynamite.ExpectedFireCells, wantCells)
	}

	resolved, err := blast.Resolve(blast.Request{
		GroupID: "g05-calibration",
		AtUS:    fixture.Dynamite.FuseUS,
		Arena:   preparedRegressionArena(t, mustRouteMap(t)),
		Sources: []blast.Source{{ID: fixture.Dynamite.ID, Kind: blast.SourceDynamite, Cell: fixture.Dynamite.SourceCell, RangeCells: fixture.Dynamite.BaseRangeCells}},
	})
	if err != nil {
		t.Fatalf("G05 calibration: %v", err)
	}
	if len(resolved.Fires) != 1 || resolved.Fires[0].SourceID != fixture.Dynamite.ID || resolved.Fires[0].ExpiresAtUS != fixture.Dynamite.FireExpiresAtUS || !reflect.DeepEqual(resolved.Fires[0].Cells, fixture.Dynamite.ExpectedFireCells) {
		t.Fatalf("G05 calibrated fire=%#v", resolved.Fires)
	}
	wantDestructions := []geometry.Cell{fixture.Dynamite.BlockingCrateCell, {Col: 3, Row: 1}, {Col: 1, Row: 3}}
	if len(resolved.Destructions) != len(wantDestructions) {
		t.Fatalf("G05 calibrated destruction=%#v", resolved.Destructions)
	}
	for index, destruction := range resolved.Destructions {
		if destruction.Cell != wantDestructions[index] || destruction.ExpiresAtUS != fixture.Dynamite.FireExpiresAtUS ||
			!reflect.DeepEqual(destruction.SourceIDs, []string{fixture.Dynamite.ID}) {
			t.Fatalf("G05 calibrated destruction=%#v", resolved.Destructions)
		}
	}
}

func TestStep_G13T8DynamiteUsesPreparedG05Range(t *testing.T) {
	fixture := loadDynamiteRegressionFixture(t)
	state := pendingDynamiteState(t, fixture)
	got, err := game.Step(game.Request{State: state, UntilUS: fixture.Dynamite.FuseUS})
	if err != nil {
		t.Fatalf("advance prepared dynamite: %v", err)
	}
	fire, ok := activeFireBySource(got.State.Fires, fixture.Dynamite.ID)
	if !ok || len(got.State.Dynamites) != 0 || fire.Kind != string(blast.SourceDynamite) || fire.Damage != fixture.Dynamite.Damage || fire.ExpiresAtUS != fixture.Dynamite.FireExpiresAtUS || !reflect.DeepEqual(fire.Cells, fixture.Dynamite.ExpectedFireCells) {
		t.Fatalf("prepared range fire=%#v remaining=%#v", got.State.Fires, got.State.Dynamites)
	}
	if !snapshotHasFireCells(got.Snapshot, fire.ID, fixture.Dynamite.ExpectedFireCells) {
		t.Fatalf("public fire does not expose G05 cells: %#v", got.Snapshot.Fires)
	}
}

func TestStep_G13T8DynamiteReplacementIsDetached(t *testing.T) {
	fixture := loadDynamiteRegressionFixture(t)

	inputMutation := pendingDynamiteState(t, fixture)
	replacement, err := game.Step(game.Request{State: inputMutation, UntilUS: fixture.Dynamite.PreFuseObserveAtUS})
	if err != nil {
		t.Fatalf("pre-fuse input mutation probe: %v", err)
	}
	inputMutation.Dynamites[0].Weapon.Damage++
	if replacement.State.Dynamites[0].Weapon.Damage != fixture.Dynamite.Damage {
		t.Errorf("replacement aliases input dynamite: %#v", replacement.State.Dynamites)
	}

	replacementMutation := pendingDynamiteState(t, fixture)
	second, err := game.Step(game.Request{State: replacementMutation, UntilUS: fixture.Dynamite.PreFuseObserveAtUS})
	if err != nil {
		t.Fatalf("pre-fuse replacement mutation probe: %v", err)
	}
	second.State.Dynamites[0].ID = "mutated-replacement"
	if replacementMutation.Dynamites[0].ID != fixture.Dynamite.ID {
		t.Errorf("input aliases replacement dynamite: %#v", replacementMutation.Dynamites)
	}
}

func TestStep_G13T8DynamiteOccupancyRejectsPlacement(t *testing.T) {
	fixture := loadDynamiteRegressionFixture(t)
	state := dynamiteOccupancyState(t, fixture)
	before := stateDigest(state)
	got, err := game.Step(game.Request{State: state, UntilUS: 0, Commands: []game.Command{{ID: "place-on-dynamite", AtUS: 0, PlayerID: "anna", PlaceBomb: &game.PlaceBombCommand{BombID: "ordinary-on-dynamite", TargetCell: fixture.Occupancy.Cell}}}})
	if !errors.Is(err, game.ErrInvalidStep) {
		t.Fatalf("place on dynamite error=%v, want ErrInvalidStep", err)
	}
	if stateDigest(state) != before || stateDigest(got.State) != before {
		t.Fatalf("rejected placement changed state")
	}
}

func TestStep_G13T8DynamiteExitAllowsDepartureAndBlocksReentry(t *testing.T) {
	fixture := loadDynamiteRegressionFixture(t)
	state := dynamiteOccupancyState(t, fixture)
	state.Players[0].Movement.Held = []geometry.Direction{geometry.Right}
	state.Players[0].Movement.EscapeCells = []geometry.Cell{fixture.Occupancy.Cell}

	exited, err := game.Step(game.Request{State: state, UntilUS: fixture.Occupancy.ExitObserveAtUS})
	if err != nil {
		t.Fatalf("exit dynamite cell: %v", err)
	}
	if exited.State.Players[0].Movement.Position != (geometry.Point{X: 40_000}) || len(exited.State.Players[0].Movement.EscapeCells) != 0 || len(exited.State.Dynamites) != 1 {
		t.Fatalf("dynamite exit state=%#v dynamites=%#v", exited.State.Players[0].Movement, exited.State.Dynamites)
	}

	reentered, err := game.Step(game.Request{State: exited.State, UntilUS: fixture.Occupancy.ReentryObserveAtUS, Commands: []game.Command{
		{ID: "a-release-right", AtUS: fixture.Occupancy.ExitObserveAtUS, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: false}}},
		{ID: "b-move-left", AtUS: fixture.Occupancy.ExitObserveAtUS, PlayerID: "anna", Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Left, Pressed: true}}},
	}})
	if err != nil {
		t.Fatalf("attempt dynamite re-entry: %v", err)
	}
	if reentered.State.Players[0].Movement.Position != fixture.Occupancy.ReentryStop || geometry.ResolveCell(reentered.State.Players[0].Movement.Position) != (geometry.Cell{Col: 1}) {
		t.Fatalf("dynamite re-entry position=%#v, want %#v", reentered.State.Players[0].Movement.Position, fixture.Occupancy.ReentryStop)
	}
}

func loadDynamiteRegressionFixture(t *testing.T) dynamiteRegressionFixture {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "G13", "dynamite-regressions-v8.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture dynamiteRegressionFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func pendingDynamiteState(t *testing.T, fixture dynamiteRegressionFixture) game.World {
	t.Helper()
	state := stateWithAcceptedPendingDynamite(t, fixture)
	state.Players[0].Movement.Position = geometry.Point{X: 40_000, Y: 160_000}
	state.Players[1].Movement.Position = geometry.Point{X: 120_000, Y: 160_000}
	validatePositiveState(t, state, fixture.Dynamite.SourceCell, true)
	validateParticipantPositionsPassable(t, state)
	return state
}

func dynamiteOccupancyState(t *testing.T, fixture dynamiteRegressionFixture) game.World {
	t.Helper()
	state := stateWithAcceptedPendingDynamite(t, fixture)
	state.Players[1].Movement.Position = geometry.Point{X: 120_000}
	state.Players[0].Movement.EscapeCells = []geometry.Cell{fixture.Occupancy.Cell}
	validatePositiveState(t, state, fixture.Occupancy.Cell, true)
	validateParticipantPositionsPassable(t, state)
	return state
}

func stateWithAcceptedPendingDynamite(t *testing.T, fixture dynamiteRegressionFixture) game.World {
	t.Helper()
	state := stateWithItem(t, equipment.Dynamite)
	preparedEquipment, result, err := equipment.Use(state.Players[0].Equipment, equipment.UseRequest{MatchID: "match-1", OwnerID: equipment.OwnerID(fixture.Dynamite.OwnerID), ActionID: equipment.ActionID(fixture.Dynamite.ID), Item: equipment.Dynamite, AtUS: fixture.Dynamite.PlacedAtUS})
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != equipment.PreparedDynamite || result.Dynamite != fixtureWeapon(fixture) || remainingItemUses(preparedEquipment, equipment.Dynamite) != 0 {
		t.Fatalf("G07 pending dynamite calibration equipment=%#v result=%#v", preparedEquipment, result)
	}
	state.Players[0].Equipment = preparedEquipment
	state.Players[0].Equipment = preparedEquipment
	state.Dynamites = []game.Dynamite{{ID: fixture.Dynamite.ID, OwnerID: fixture.Dynamite.OwnerID, Cell: fixture.Dynamite.SourceCell, PlacedAtUS: fixture.Dynamite.PlacedAtUS, Weapon: result.Dynamite}}
	return state
}

func fixtureWeapon(fixture dynamiteRegressionFixture) equipment.DynamiteResult {
	return equipment.DynamiteResult{Damage: fixture.Dynamite.Damage, BaseRangeCells: fixture.Dynamite.BaseRangeCells, FuseUS: fixture.Dynamite.FuseUS, FireDurationUS: fixture.Dynamite.FireDurationUS}
}

func preparedRegressionArena(t *testing.T, state *mapstate.State) blast.PreparedArena {
	t.Helper()
	grid := state.Passability()
	public := state.PublicSnapshot()
	cells := make([]blast.PreparedCell, len(public.Cells))
	for index, cell := range public.Cells {
		cells[index] = blast.PreparedCell{Cell: cell.Cell, Kind: cell.Kind}
	}
	return blast.PreparedArena{WidthCells: grid.WidthCells, HeightCells: grid.HeightCells, Cells: cells}
}

func snapshotHasFireCells(snapshot game.Snapshot, id string, cells []geometry.Cell) bool {
	for _, fire := range snapshot.Fires {
		if fire.ID == id && reflect.DeepEqual(fire.Cells, cells) {
			return true
		}
	}
	return false
}
