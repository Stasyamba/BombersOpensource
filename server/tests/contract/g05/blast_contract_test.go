package g05_test

import (
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

func TestReplayStateContract_G03ExpiryAndDeterministicReveal(t *testing.T) {
	state := replayState(t)
	target := geometry.Cell{Col: 4, Row: 4}
	initial := publicCellAt(t, state.PublicSnapshot(), target)
	if initial.Kind != mapstate.CellCrate || initial.Bonus != "" || visibleBonusCount(state.PublicSnapshot()) != 0 {
		t.Fatalf("deterministic replay setup = %#v with %d visible bonuses, want hidden target crate and none visible", initial, visibleBonusCount(state.PublicSnapshot()))
	}
	effect := mapstate.Effect{ID: "replay-fire", Kind: mapstate.EffectFire, Cells: []geometry.Cell{{Col: 4, Row: 5}}, EndsAtUS: 8_000_000}
	if err := state.StartEffect(effect); err != nil {
		t.Fatalf("StartEffect(first) error = %v", err)
	}
	if err := state.StartCrateDestruction(target, "replay-destroy"); err != nil {
		t.Fatalf("StartCrateDestruction(first) error = %v", err)
	}
	if err := state.AdvanceTo(7_999_999); err != nil {
		t.Fatalf("AdvanceTo(before expiry) error = %v", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 1 || effects[0].ID != effect.ID {
		t.Fatalf("effects before expiry = %#v, want %q", effects, effect.ID)
	}
	if err := state.AdvanceTo(effect.EndsAtUS); err != nil {
		t.Fatalf("AdvanceTo(expiry) error = %v", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 0 {
		t.Fatalf("effects at expiry = %#v, want none", effects)
	}
	applied, err := state.CompleteCrateDestruction(target, "replay-destroy")
	if err != nil || !applied {
		t.Fatalf("CompleteCrateDestruction(first) = (%t, %v), want (true, nil)", applied, err)
	}
	assertOneVisibleHeal(t, state, target)
	if replayed, err := state.CompleteCrateDestruction(target, "replay-destroy"); err != nil || replayed {
		t.Fatalf("CompleteCrateDestruction(replay) = (%t, %v), want (false, nil)", replayed, err)
	}
	assertOneVisibleHeal(t, state, target)

	if err := state.StartEffect(effect); err != nil {
		t.Fatalf("StartEffect(replay at expired logical time) error = %v, want accepted G03 effect", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 1 || effects[0].ID != effect.ID {
		t.Fatalf("accepted replay effect = %#v, want immediately due effect %q", effects, effect.ID)
	}
	if err := state.AdvanceTo(effect.EndsAtUS); err != nil {
		t.Fatalf("AdvanceTo(replayed expiry) error = %v", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 0 {
		t.Fatalf("effects after replayed expiry = %#v, want none", effects)
	}
	assertOneVisibleHeal(t, state, target)
}

func TestResolveContract_G05K02ExpiryReplayDoesNotDuplicateReveal(t *testing.T) {
	state := replayState(t)
	initial := publicCellAt(t, state.PublicSnapshot(), geometry.Cell{Col: 4, Row: 4})
	if initial.Kind != mapstate.CellCrate || initial.Bonus != "" {
		t.Fatalf("deterministic hidden-bonus cell before destruction = %#v, want crate without public bonus", initial)
	}
	if got := visibleBonusCount(state.PublicSnapshot()); got != 0 {
		t.Fatalf("visible bonuses before destruction = %d, want 0", got)
	}
	request := requestForState(t, state, "replay", 7_000_000, blast.Source{
		ID:         "ordinary",
		Kind:       blast.SourceOrdinaryBomb,
		Cell:       geometry.Cell{Col: 4, Row: 5},
		RangeCells: 1,
	})
	beforeRequest := cloneContractRequest(request)

	result, err := blast.Resolve(request)
	if err != nil {
		t.Fatalf("Resolve(replay) error = %v, want fire and one destruction request", err)
	}
	if len(result.Fires) != 1 || len(result.Destructions) != 1 {
		t.Fatalf("Resolve(replay) result = %#v, want one fire and one destruction", result)
	}
	if got, want := result.Fires[0].ExpiresAtUS, int64(8_000_000); got != want {
		t.Fatalf("ordinary fire expiry = %d, want %d", got, want)
	}
	destruction := result.Destructions[0]
	if got, want := destruction.Cell, (geometry.Cell{Col: 4, Row: 4}); got != want {
		t.Fatalf("destruction cell = %#v, want %#v", got, want)
	}
	if got, want := destruction.ExpiresAtUS, int64(8_000_000); got != want {
		t.Fatalf("destruction expiry = %d, want %d", got, want)
	}

	if err := state.StartEffect(mapstate.Effect{ID: result.Fires[0].ID, Kind: mapstate.EffectFire, Cells: result.Fires[0].Cells, EndsAtUS: result.Fires[0].ExpiresAtUS}); err != nil {
		t.Fatalf("StartEffect(first) error = %v", err)
	}
	if err := state.StartCrateDestruction(destruction.Cell, destruction.ID); err != nil {
		t.Fatalf("StartCrateDestruction(first) error = %v", err)
	}
	if err := state.AdvanceTo(destruction.ExpiresAtUS - 1); err != nil {
		t.Fatalf("AdvanceTo(before expiry) error = %v", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 1 || effects[0].ID != result.Fires[0].ID {
		t.Fatalf("effects before expiry = %#v, want exactly active fire %q", effects, result.Fires[0].ID)
	}
	if err := state.AdvanceTo(destruction.ExpiresAtUS); err != nil {
		t.Fatalf("AdvanceTo(expiry) error = %v", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 0 {
		t.Fatalf("effects at expiry = %#v, want none", effects)
	}
	applied, err := state.CompleteCrateDestruction(destruction.Cell, destruction.ID)
	if err != nil || !applied {
		t.Fatalf("CompleteCrateDestruction(first) = (%t, %v), want (true, nil)", applied, err)
	}
	replayed, err := state.CompleteCrateDestruction(destruction.Cell, destruction.ID)
	if err != nil || replayed {
		t.Fatalf("CompleteCrateDestruction(replay) = (%t, %v), want (false, nil)", replayed, err)
	}
	opened := publicCellAt(t, state.PublicSnapshot(), destruction.Cell)
	if opened.Kind != mapstate.CellVisibleBonus || opened.Bonus != mapstate.BonusHeal {
		t.Fatalf("deterministic opened crate = %#v, want exactly visible heal bonus", opened)
	}
	if got := visibleBonusCount(state.PublicSnapshot()); got != 1 {
		t.Fatalf("visible bonuses after first completion = %d, want exactly 1", got)
	}

	repeatedResult, err := blast.Resolve(request)
	if err != nil {
		t.Fatalf("Resolve(replay input again) error = %v", err)
	}
	if !reflect.DeepEqual(repeatedResult, result) {
		t.Errorf("replayed Resolve result = %#v, want %#v", repeatedResult, result)
	}
	if err := state.StartEffect(mapstate.Effect{ID: result.Fires[0].ID, Kind: mapstate.EffectFire, Cells: result.Fires[0].Cells, EndsAtUS: result.Fires[0].ExpiresAtUS}); err != nil {
		t.Fatalf("StartEffect(replay at expired logical time) error = %v, want accepted G03 effect", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 1 || effects[0].ID != result.Fires[0].ID {
		t.Fatalf("accepted replay effect at expiry = %#v, want one immediately due effect", effects)
	}
	if err := state.AdvanceTo(destruction.ExpiresAtUS); err != nil {
		t.Fatalf("AdvanceTo(replayed expiry) error = %v", err)
	}
	if effects := state.PublicSnapshot().Effects; len(effects) != 0 {
		t.Fatalf("effects after replayed expiry advance = %#v, want none", effects)
	}
	if replayed, err := state.CompleteCrateDestruction(destruction.Cell, destruction.ID); err != nil || replayed {
		t.Fatalf("CompleteCrateDestruction(after replayed effect) = (%t, %v), want (false, nil)", replayed, err)
	}
	if openedAgain := publicCellAt(t, state.PublicSnapshot(), destruction.Cell); openedAgain.Kind != mapstate.CellVisibleBonus || openedAgain.Bonus != mapstate.BonusHeal {
		t.Errorf("opened crate after replay = %#v, want one unchanged visible heal bonus", openedAgain)
	}
	if got := visibleBonusCount(state.PublicSnapshot()); got != 1 {
		t.Errorf("visible bonuses after replay = %d, want exactly 1", got)
	}
	assertContractRequestUnchanged(t, request, beforeRequest)
}

func TestResolveContract_G05K01PreservesPreparedG04ExplosionTuple(t *testing.T) {
	explosion := bomb.Explosion{
		BombID:       "g04-bomb",
		OwnerID:      "owner",
		Cell:         geometry.Cell{Col: 3, Row: 3},
		ExplodedAtUS: 2_400_000,
		RangeCells:   1,
	}
	beforeExplosion := explosion
	request := preparedFloorRequest("g04-consumer", explosion.ExplodedAtUS, blast.Source{
		ID:         string(explosion.BombID),
		Kind:       blast.SourceOrdinaryBomb,
		Cell:       explosion.Cell,
		RangeCells: explosion.RangeCells,
	})
	beforeRequest := cloneContractRequest(request)

	result, err := blast.Resolve(request)
	if err != nil {
		t.Fatalf("Resolve(prepared G04 explosion) error = %v, want fire", err)
	}
	if got, want := result.Fires, []blast.Fire{{
		ID:       "g04-consumer/fire/g04-bomb",
		SourceID: "g04-bomb",
		Cells: []geometry.Cell{
			{Col: 3, Row: 2}, {Col: 2, Row: 3}, {Col: 3, Row: 3}, {Col: 4, Row: 3}, {Col: 3, Row: 4},
		},
		ExpiresAtUS: 3_400_000,
	}}; !reflect.DeepEqual(got, want) {
		t.Errorf("fires = %#v, want %#v", got, want)
	}
	if explosion != beforeExplosion {
		t.Errorf("Resolve changed G04 explosion tuple: got %#v, want %#v", explosion, beforeExplosion)
	}
	assertContractRequestUnchanged(t, request, beforeRequest)
}

func replayState(t *testing.T) *mapstate.State {
	t.Helper()
	rows := make([][]rune, 11)
	for row := range rows {
		rows[row] = []rune(".................")
	}
	crateCount := 0
	for row := 1; row < 11 && crateCount < 33; row++ {
		for column := 1; column < 16 && crateCount < 33; column++ {
			if column == 4 && row == 4 {
				continue
			}
			rows[row][column] = '+'
			crateCount++
		}
	}
	rows[4][4] = '+'
	arenaRows := make([]string, len(rows))
	for index, row := range rows {
		arenaRows[index] = string(row)
	}
	state, err := mapstate.New(mapstate.Config{
		Arena: catalog.Arena{
			Code:              "g05-replay",
			Width:             17,
			Height:            11,
			Rows:              arenaRows,
			Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 16, Row: 0}, {Column: 0, Row: 10}, {Column: 16, Row: 10}},
			HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
		},
		Seed:         1,
		Participants: 2,
	})
	if err != nil {
		t.Fatalf("mapstate.New(replay arena): %v", err)
	}
	return state
}

func requestForState(t *testing.T, state *mapstate.State, groupID string, atUS int64, source blast.Source) blast.Request {
	t.Helper()
	snapshot := state.PublicSnapshot()
	cells := make([]blast.PreparedCell, len(snapshot.Cells))
	for index, cell := range snapshot.Cells {
		cells[index] = blast.PreparedCell{Cell: cell.Cell, Kind: cell.Kind}
	}
	return blast.Request{GroupID: groupID, AtUS: atUS, Arena: blast.PreparedArena{WidthCells: 17, HeightCells: 11, Cells: cells}, Sources: []blast.Source{source}}
}

func preparedFloorRequest(groupID string, atUS int64, source blast.Source) blast.Request {
	cells := make([]blast.PreparedCell, 49)
	for row := int64(0); row < 7; row++ {
		for column := int64(0); column < 7; column++ {
			index := row*7 + column
			cells[index] = blast.PreparedCell{Cell: geometry.Cell{Col: column, Row: row}, Kind: mapstate.CellFloor}
		}
	}
	return blast.Request{GroupID: groupID, AtUS: atUS, Arena: blast.PreparedArena{WidthCells: 7, HeightCells: 7, Cells: cells}, Sources: []blast.Source{source}}
}

func publicCellAt(t *testing.T, snapshot mapstate.PublicSnapshot, want geometry.Cell) mapstate.PublicCell {
	t.Helper()
	for _, cell := range snapshot.Cells {
		if cell.Cell == want {
			return cell
		}
	}
	t.Fatalf("snapshot lacks cell %#v", want)
	return mapstate.PublicCell{}
}

func visibleBonusCount(snapshot mapstate.PublicSnapshot) int {
	count := 0
	for _, cell := range snapshot.Cells {
		if cell.Kind == mapstate.CellVisibleBonus {
			count++
		}
	}
	return count
}

func assertOneVisibleHeal(t *testing.T, state *mapstate.State, target geometry.Cell) {
	t.Helper()
	opened := publicCellAt(t, state.PublicSnapshot(), target)
	if opened.Kind != mapstate.CellVisibleBonus || opened.Bonus != mapstate.BonusHeal {
		t.Fatalf("opened deterministic target = %#v, want visible heal bonus", opened)
	}
	if got := visibleBonusCount(state.PublicSnapshot()); got != 1 {
		t.Fatalf("visible bonus count = %d, want exactly 1", got)
	}
}

func cloneContractRequest(request blast.Request) blast.Request {
	copy := request
	copy.Arena.Cells = append([]blast.PreparedCell(nil), request.Arena.Cells...)
	copy.Sources = append([]blast.Source(nil), request.Sources...)
	return copy
}

func assertContractRequestUnchanged(t *testing.T, got, want blast.Request) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve mutated prepared request: got %#v, want %#v", got, want)
	}
}
