package mapstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

type fixture struct {
	Version string `json:"version"`
	Seed    uint64 `json:"seed"`
	Maps    []struct {
		Code string `json:"code"`
	} `json:"maps"`
	ParticipantCounts []int              `json:"participant_counts"`
	BonusQuotas       fixtureBonusQuotas `json:"accepted_hidden_bonus_quotas"`
	Destruction       struct {
		MapCode  string      `json:"map_code"`
		Cell     fixtureCell `json:"cell"`
		EffectID string      `json:"effect_id"`
	} `json:"destruction"`
	Effects struct {
		MapCode string        `json:"map_code"`
		First   fixtureEffect `json:"first"`
		Second  fixtureEffect `json:"second"`
	} `json:"effects"`
}

type fixtureCell struct {
	Col int64 `json:"col"`
	Row int64 `json:"row"`
}

type fixtureBonusQuotas struct {
	Capacity int `json:"capacity"`
	Power    int `json:"power"`
	Speed    int `json:"speed"`
	Heal     int `json:"heal"`
	Gold     int `json:"gold"`
}

type fixtureEffect struct {
	ID       string      `json:"id"`
	Kind     EffectKind  `json:"kind"`
	Cell     fixtureCell `json:"cell"`
	EndsAtUS int64       `json:"ends_at_us"`
}

func TestNew_G03K01StartsAndSeededLayout(t *testing.T) {
	data := loadFixture(t)
	for _, mapFixture := range data.Maps {
		arena := loadArena(t, mapFixture.Code)
		assertAcceptedBonusQuotas(t, arena, data.BonusQuotas)
		for _, participants := range data.ParticipantCounts {
			t.Run(fmt.Sprintf("%s/%d-participants", mapFixture.Code, participants), func(t *testing.T) {
				first := mustNewState(t, arena, data.Seed, participants)
				assertStartsPassableAndDistinct(t, first, arena, participants)
				assertInitialPassability(t, first.Passability(), arena)
				assertInitialPublicCells(t, first.PublicSnapshot(), arena)

				second := mustNewState(t, arena, data.Seed, participants)
				if got, want := second.PublicSnapshot(), first.PublicSnapshot(); !reflect.DeepEqual(got, want) {
					t.Errorf("same seed initial public layout differs: got %+v, want %+v", got, want)
				}

				revealAllCrates(t, first, arena, "first")
				revealAllCrates(t, second, arena, "second")
				if got, want := second.PublicSnapshot(), first.PublicSnapshot(); !reflect.DeepEqual(got, want) {
					t.Errorf("same seed revealed layout differs: got %+v, want %+v", got, want)
				}
				assertVisibleBonusQuotas(t, first.PublicSnapshot(), data.BonusQuotas)
			})
		}
	}
}

func TestNew_G03K01RejectsParticipantBoundaries(t *testing.T) {
	arena := loadArena(t, "fields-1")
	for _, participants := range []int{1, 5} {
		t.Run(strconv.Itoa(participants)+"-participants", func(t *testing.T) {
			_, err := New(Config{Arena: arena, Seed: loadFixture(t).Seed, Participants: participants})
			if !errors.Is(err, ErrInvalidParticipants) {
				t.Errorf("New(%d participants) error = %v, want ErrInvalidParticipants", participants, err)
			}
		})
	}
}

func TestState_G03K02StaleCrateCompletionCannotClearDeadlyWall(t *testing.T) {
	data := loadFixture(t)
	arena := loadArena(t, data.Destruction.MapCode)
	state := mustNewState(t, arena, data.Seed, 2)
	cell := toCell(data.Destruction.Cell)

	if err := state.StartCrateDestruction(cell, data.Destruction.EffectID); err != nil {
		t.Fatalf("StartCrateDestruction(%+v) error = %v", cell, err)
	}
	if err := state.PlaceDeadlyWall(cell); err != nil {
		t.Fatalf("PlaceDeadlyWall(%+v) error = %v", cell, err)
	}
	if applied, err := state.CompleteCrateDestruction(cell, data.Destruction.EffectID); err != nil {
		t.Fatalf("CompleteCrateDestruction(%+v) error = %v", cell, err)
	} else if applied {
		t.Error("stale crate-destruction completion applied after a deadly wall occupied the cell")
	}

	if passable, ok := passabilityAt(state.Passability(), cell); !ok {
		t.Fatalf("prepared passability lacks deadly-wall cell %+v", cell)
	} else if passable {
		t.Errorf("deadly-wall cell %+v is passable after stale completion", cell)
	}
	if got, ok := publicCellAt(state.PublicSnapshot(), cell); !ok {
		t.Fatalf("public snapshot lacks deadly-wall cell %+v", cell)
	} else if want := CellDeadlyWall; got.Kind != want {
		t.Errorf("public cell kind after stale completion = %q, want %q", got.Kind, want)
	}
}

func TestState_G03K03EffectsExpireIndependentlyAndPublicSnapshotKeepsSecrets(t *testing.T) {
	data := loadFixture(t)
	arena := loadArena(t, data.Effects.MapCode)
	state := mustNewState(t, arena, data.Seed, 2)

	first := toEffect(data.Effects.First)
	second := toEffect(data.Effects.Second)
	if err := state.StartEffect(first); err != nil {
		t.Fatalf("StartEffect(%q) error = %v", first.ID, err)
	}
	if err := state.StartEffect(second); err != nil {
		t.Fatalf("StartEffect(%q) error = %v", second.ID, err)
	}

	assertPublicSnapshotHasNoSecrets(t, state.PublicSnapshot(), data.Seed)
	for _, tc := range []struct {
		name      string
		atUS      int64
		activeIDs []string
	}{
		{name: "before-first-expiry", atUS: first.EndsAtUS - 1, activeIDs: []string{first.ID, second.ID}},
		{name: "at-first-expiry", atUS: first.EndsAtUS, activeIDs: []string{second.ID}},
		{name: "before-second-expiry", atUS: second.EndsAtUS - 1, activeIDs: []string{second.ID}},
		{name: "at-second-expiry", atUS: second.EndsAtUS, activeIDs: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := state.AdvanceTo(tc.atUS); err != nil {
				t.Fatalf("AdvanceTo(%d) error = %v", tc.atUS, err)
			}
			if got := activeEffectIDs(state.PublicSnapshot()); !reflect.DeepEqual(got, tc.activeIDs) {
				t.Errorf("active effects at %d microseconds = %v, want %v", tc.atUS, got, tc.activeIDs)
			}
		})
	}
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	path := filepath.Join(sourceDirectory(t), "testdata", "mapstate-v1.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var data fixture
	if err := json.Unmarshal(contents, &data); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	if data.Version != "g03-mapstate/v1" || len(data.Maps) == 0 || len(data.ParticipantCounts) == 0 {
		t.Fatalf("fixture lacks required G03 inputs: %+v", data)
	}
	if got, want := data.BonusQuotas, (fixtureBonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}); got != want {
		t.Fatalf("fixture accepted bonus quotas = %+v, want %+v", got, want)
	}
	return data
}

func loadArena(t *testing.T, code string) catalog.Arena {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS(repositoryRoot(t)))
	if err != nil {
		t.Fatalf("load published catalog: %v", err)
	}
	arena, ok := release.Map(code)
	if !ok {
		t.Fatalf("published catalog has no arena %q", code)
	}
	return arena
}

func mustNewState(t *testing.T, arena catalog.Arena, seed uint64, participants int) *State {
	t.Helper()
	state, err := New(Config{Arena: arena, Seed: seed, Participants: participants})
	if err != nil {
		t.Fatalf("New(%s, seed=%d, participants=%d): %v", arena.Code, seed, participants, err)
	}
	return state
}

func assertStartsPassableAndDistinct(t *testing.T, state *State, arena catalog.Arena, participants int) {
	t.Helper()
	starts := state.Starts()
	if got := len(starts); got != participants {
		t.Fatalf("start count = %d, want %d", got, participants)
	}
	grid := state.Passability()
	acceptedSpawns := make(map[geometry.Cell]struct{}, len(arena.Spawns))
	for _, spawn := range arena.Spawns {
		acceptedSpawns[geometry.Cell{Col: int64(spawn.Column), Row: int64(spawn.Row)}] = struct{}{}
	}
	seen := make(map[geometry.Cell]struct{}, len(starts))
	for _, start := range starts {
		if _, duplicate := seen[start]; duplicate {
			t.Errorf("duplicate start %+v", start)
		}
		seen[start] = struct{}{}
		if _, ok := acceptedSpawns[start]; !ok {
			t.Errorf("start %+v is not an accepted catalog spawn", start)
		}
		if passable, ok := passabilityAt(grid, start); !ok {
			t.Errorf("start %+v is outside prepared passability", start)
		} else if !passable {
			t.Errorf("start %+v is not passable", start)
		}
	}
}

func assertInitialPublicCells(t *testing.T, snapshot PublicSnapshot, arena catalog.Arena) {
	t.Helper()
	if got, want := snapshot.ArenaCode, arena.Code; got != want {
		t.Errorf("public snapshot arena = %q, want %q", got, want)
	}
	if got, want := len(snapshot.Cells), arena.Width*arena.Height; got != want {
		t.Fatalf("initial public cell count = %d, want %d", got, want)
	}
	publicCells := make(map[geometry.Cell]PublicCell, len(snapshot.Cells))
	for _, cell := range snapshot.Cells {
		if _, duplicate := publicCells[cell.Cell]; duplicate {
			t.Errorf("initial public snapshot duplicates cell %+v", cell.Cell)
		}
		publicCells[cell.Cell] = cell
	}
	for row, sourceRow := range arena.Rows {
		for column, sourceKind := range sourceRow {
			coordinate := geometry.Cell{Col: int64(column), Row: int64(row)}
			cell, ok := publicCells[coordinate]
			if !ok {
				t.Errorf("initial public snapshot lacks source cell %+v", coordinate)
				continue
			}
			want := initialPublicKind(sourceKind)
			if cell.Kind != want {
				t.Errorf("initial public cell %+v kind = %q, want %q for source %q", coordinate, cell.Kind, want, sourceKind)
			}
			if cell.Bonus != "" {
				t.Errorf("initial public cell %+v leaks bonus category %q", coordinate, cell.Bonus)
			}
		}
	}
	for coordinate := range publicCells {
		if coordinate.Col < 0 || coordinate.Col >= int64(arena.Width) || coordinate.Row < 0 || coordinate.Row >= int64(arena.Height) {
			t.Errorf("initial public snapshot contains out-of-arena cell %+v", coordinate)
		}
	}
}

func assertInitialPassability(t *testing.T, grid geometry.LocalGrid, arena catalog.Arena) {
	t.Helper()
	if got, want := grid.Origin, (geometry.Cell{}); got != want {
		t.Errorf("prepared grid origin = %+v, want %+v", got, want)
	}
	if got, want := grid.WidthCells, int64(arena.Width); got != want {
		t.Errorf("prepared grid width = %d, want arena width %d", got, want)
	}
	if got, want := grid.HeightCells, int64(arena.Height); got != want {
		t.Errorf("prepared grid height = %d, want arena height %d", got, want)
	}
	if got, want := len(grid.Passable), arena.Width*arena.Height; got != want {
		t.Fatalf("prepared grid passability length = %d, want %d", got, want)
	}
	for row, cells := range arena.Rows {
		for column, kind := range cells {
			cell := geometry.Cell{Col: int64(column), Row: int64(row)}
			got, ok := passabilityAt(grid, cell)
			if !ok {
				t.Errorf("prepared grid lacks source cell %+v", cell)
				continue
			}
			want := kind == '.'
			if got != want {
				t.Errorf("prepared grid passability at %+v = %t, want %t for source cell %q", cell, got, want, kind)
			}
		}
	}
}

func revealAllCrates(t *testing.T, state *State, arena catalog.Arena, prefix string) {
	t.Helper()
	for row, cells := range arena.Rows {
		for column, kind := range cells {
			if kind != '+' {
				continue
			}
			cell := geometry.Cell{Col: int64(column), Row: int64(row)}
			effectID := fmt.Sprintf("%s-%d-%d", prefix, column, row)
			if err := state.StartCrateDestruction(cell, effectID); err != nil {
				t.Fatalf("StartCrateDestruction(%+v) error = %v", cell, err)
			}
			if applied, err := state.CompleteCrateDestruction(cell, effectID); err != nil {
				t.Fatalf("CompleteCrateDestruction(%+v) error = %v", cell, err)
			} else if !applied {
				t.Fatalf("CompleteCrateDestruction(%+v) was ignored", cell)
			}
			assertOpenedCrateTransition(t, state, cell)
		}
	}
}

func assertOpenedCrateTransition(t *testing.T, state *State, cell geometry.Cell) {
	t.Helper()
	if passable, ok := passabilityAt(state.Passability(), cell); !ok {
		t.Fatalf("prepared passability lacks opened crate %+v", cell)
	} else if !passable {
		t.Errorf("opened crate %+v remains impassable", cell)
	}
	publicCell, ok := publicCellAt(state.PublicSnapshot(), cell)
	if !ok {
		t.Fatalf("public snapshot lacks opened crate %+v", cell)
	}
	switch publicCell.Kind {
	case CellFloor:
		if publicCell.Bonus != "" {
			t.Errorf("opened floor %+v has unexpected bonus category %q", cell, publicCell.Bonus)
		}
	case CellVisibleBonus:
		if !validBonusKind(publicCell.Bonus) {
			t.Errorf("opened crate %+v has invalid visible bonus category %q", cell, publicCell.Bonus)
		}
	default:
		t.Errorf("opened crate %+v public kind = %q, want floor or visible_bonus", cell, publicCell.Kind)
	}
}

func assertAcceptedBonusQuotas(t *testing.T, arena catalog.Arena, expected fixtureBonusQuotas) {
	t.Helper()
	if got, want := arena.HiddenBonusQuotas.Capacity, expected.Capacity; got != want {
		t.Errorf("catalog capacity quota = %d, want accepted %d", got, want)
	}
	if got, want := arena.HiddenBonusQuotas.Power, expected.Power; got != want {
		t.Errorf("catalog power quota = %d, want accepted %d", got, want)
	}
	if got, want := arena.HiddenBonusQuotas.Speed, expected.Speed; got != want {
		t.Errorf("catalog speed quota = %d, want accepted %d", got, want)
	}
	if got, want := arena.HiddenBonusQuotas.Heal, expected.Heal; got != want {
		t.Errorf("catalog heal quota = %d, want accepted %d", got, want)
	}
	if got, want := arena.HiddenBonusQuotas.Gold, expected.Gold; got != want {
		t.Errorf("catalog gold quota = %d, want accepted %d", got, want)
	}
}

func assertVisibleBonusQuotas(t *testing.T, snapshot PublicSnapshot, expected fixtureBonusQuotas) {
	t.Helper()
	want := expectedBonusQuotas(expected)
	got := make(map[BonusKind]int, len(want))
	for _, cell := range snapshot.Cells {
		if cell.Kind == CellVisibleBonus {
			if !validBonusKind(cell.Bonus) {
				t.Errorf("visible bonus at %+v has invalid category %q", cell.Cell, cell.Bonus)
				continue
			}
			got[cell.Bonus]++
		} else if cell.Bonus != "" {
			t.Errorf("non-bonus public cell %+v leaks category %q", cell.Cell, cell.Bonus)
		}
	}
	for category, wantCount := range want {
		if gotCount := got[category]; gotCount != wantCount {
			t.Errorf("visible %s bonus count = %d, want accepted quota %d", category, gotCount, wantCount)
		}
	}
}

func expectedBonusQuotas(quotas fixtureBonusQuotas) map[BonusKind]int {
	return map[BonusKind]int{
		BonusCapacity: quotas.Capacity,
		BonusPower:    quotas.Power,
		BonusSpeed:    quotas.Speed,
		BonusHeal:     quotas.Heal,
		BonusGold:     quotas.Gold,
	}
}

func initialPublicKind(sourceKind rune) CellKind {
	switch sourceKind {
	case '.':
		return CellFloor
	case '+':
		return CellCrate
	case '#':
		return CellHardWall
	default:
		return ""
	}
}

func validBonusKind(kind BonusKind) bool {
	return kind == BonusCapacity || kind == BonusPower || kind == BonusSpeed || kind == BonusHeal || kind == BonusGold
}

func passabilityAt(grid geometry.LocalGrid, cell geometry.Cell) (bool, bool) {
	column := cell.Col - grid.Origin.Col
	row := cell.Row - grid.Origin.Row
	if column < 0 || column >= grid.WidthCells || row < 0 || row >= grid.HeightCells {
		return false, false
	}
	index := row*grid.WidthCells + column
	if index < 0 || index >= int64(len(grid.Passable)) {
		return false, false
	}
	return grid.Passable[index], true
}

func publicCellAt(snapshot PublicSnapshot, want geometry.Cell) (PublicCell, bool) {
	for _, cell := range snapshot.Cells {
		if cell.Cell == want {
			return cell, true
		}
	}
	return PublicCell{}, false
}

func toCell(cell fixtureCell) geometry.Cell {
	return geometry.Cell{Col: cell.Col, Row: cell.Row}
}

func toEffect(effect fixtureEffect) Effect {
	return Effect{
		ID:       effect.ID,
		Kind:     effect.Kind,
		Cells:    []geometry.Cell{toCell(effect.Cell)},
		EndsAtUS: effect.EndsAtUS,
	}
}

func activeEffectIDs(snapshot PublicSnapshot) []string {
	ids := make([]string, len(snapshot.Effects))
	for index, effect := range snapshot.Effects {
		ids[index] = effect.ID
	}
	sort.Strings(ids)
	return ids
}

func assertPublicSnapshotHasNoSecrets(t *testing.T, snapshot PublicSnapshot, seed uint64) {
	t.Helper()
	contents, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal public snapshot: %v", err)
	}
	publicJSON := strings.ToLower(string(contents))
	for _, forbidden := range []string{
		"seed",
		"hidden",
		"gold",
		"capacity",
		"power",
		"speed",
		"heal",
		strconv.FormatUint(seed, 10),
	} {
		if strings.Contains(publicJSON, forbidden) {
			t.Errorf("public snapshot leaks %q: %s", forbidden, contents)
		}
	}
}

func sourceDirectory(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate mapstate test source")
	}
	return filepath.Dir(source)
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join(sourceDirectory(t), "..", "..", "..", ".."))
}
