package blast_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

type blastFixture struct {
	Version string `json:"version"`
	Units   struct {
		Time                   string `json:"time"`
		OrdinaryFireDurationUS int64  `json:"ordinary_fire_duration_us"`
		DynamiteFireDurationUS int64  `json:"dynamite_fire_duration_us"`
	} `json:"units"`
	Scenarios []blastScenario `json:"scenarios"`
}

type blastScenario struct {
	ID       string         `json:"id"`
	Arena    fixtureArena   `json:"arena"`
	Request  fixtureRequest `json:"request"`
	Expected fixtureResult  `json:"expected"`
}

type fixtureArena struct {
	WidthCells  int64    `json:"width_cells"`
	HeightCells int64    `json:"height_cells"`
	Rows        []string `json:"rows"`
}

type fixtureRequest struct {
	GroupID string          `json:"group_id"`
	AtUS    int64           `json:"at_us"`
	Sources []fixtureSource `json:"sources"`
}

type fixtureSource struct {
	ID         string        `json:"id"`
	Kind       string        `json:"kind"`
	Cell       geometry.Cell `json:"cell"`
	RangeCells int           `json:"range_cells"`
}

type fixtureResult struct {
	Fires        []fixtureFire             `json:"fires"`
	Destructions []fixtureCrateDestruction `json:"destructions"`
}

// These local fixture records deliberately do not use production output
// structs: fixture snake_case must not depend on a pure API's serialization.
type fixtureFire struct {
	ID          string          `json:"id"`
	SourceID    string          `json:"source_id"`
	Cells       []geometry.Cell `json:"cells"`
	ExpiresAtUS int64           `json:"expires_at_us"`
}

type fixtureCrateDestruction struct {
	ID          string        `json:"id"`
	Cell        geometry.Cell `json:"cell"`
	SourceIDs   []string      `json:"source_ids"`
	ExpiresAtUS int64         `json:"expires_at_us"`
}

func TestFixture_G05FullOutputTuplesDecodeWithoutProductionTags(t *testing.T) {
	fixture := loadFixture(t)
	free := fixtureScenarioByID(t, fixture, "BMB-05-free-ordinary")
	if got, want := free.Expected.Fires, []fixtureFire{{
		ID:       "bmb05/fire/ordinary-a",
		SourceID: "ordinary-a",
		Cells: []geometry.Cell{
			{Col: 3, Row: 2}, {Col: 2, Row: 3}, {Col: 3, Row: 3}, {Col: 4, Row: 3}, {Col: 3, Row: 4},
		},
		ExpiresAtUS: 2_000_000,
	}}; !reflect.DeepEqual(got, want) {
		t.Errorf("free expected fires = %#v, want nonzero full tuple %#v", got, want)
	}
	mixed := fixtureScenarioByID(t, fixture, "MAP-05-BMB-10-mixed-simultaneous")
	if got, want := mixed.Expected.Destructions, []fixtureCrateDestruction{{
		ID:          "mixed/destroy/4,3",
		Cell:        geometry.Cell{Col: 4, Row: 3},
		SourceIDs:   []string{"dynamite-right", "ordinary-left"},
		ExpiresAtUS: 10_500_000,
	}}; !reflect.DeepEqual(got, want) {
		t.Errorf("mixed expected destructions = %#v, want nonzero full tuple %#v", got, want)
	}
}

func TestFixture_G05DeclaresSupportedSourceAndPreparedCellKinds(t *testing.T) {
	fixture := loadFixture(t)
	sourceKinds := make(map[string]struct{})
	cellKinds := make(map[mapstate.CellKind]struct{})
	for _, scenario := range fixture.Scenarios {
		request := scenario.request(t)
		for _, source := range request.Sources {
			sourceKinds[string(source.Kind)] = struct{}{}
		}
		for _, cell := range request.Arena.Cells {
			cellKinds[cell.Kind] = struct{}{}
		}
	}
	if got, want := sourceKinds, map[string]struct{}{
		string(blast.SourceOrdinaryBomb): {},
		string(blast.SourceDynamite):     {},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("fixture source kinds = %#v, want %#v", got, want)
	}
	if got, want := cellKinds, map[mapstate.CellKind]struct{}{
		mapstate.CellFloor:        {},
		mapstate.CellCrate:        {},
		mapstate.CellHardWall:     {},
		mapstate.CellDeadlyWall:   {},
		mapstate.CellVisibleBonus: {},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("fixture prepared cell kinds = %#v, want %#v", got, want)
	}
}

func TestResolve_G05K01BMB05BMB07BMB08ExactRays(t *testing.T) {
	fixture := loadFixture(t)
	for _, scenarioID := range []string{"BMB-05-free-ordinary", "BMB-07-BMB-08-blockers"} {
		scenario := fixtureScenarioByID(t, fixture, scenarioID)
		t.Run(scenarioID, func(t *testing.T) {
			request := scenario.request(t)
			before := cloneRequest(request)

			got, err := blast.Resolve(request)
			if err != nil {
				t.Fatalf("Resolve(%s) error = %v, want exact ray result", scenario.ID, err)
			}
			assertResult(t, got, scenario.Expected.result())
			assertRequestUnchanged(t, request, before)
		})
	}
}

func TestResolve_G05K01BMB11VisibleBonusDoesNotStopRay(t *testing.T) {
	scenario := fixtureScenarioByID(t, loadFixture(t), "BMB-11-visible-bonus-does-not-stop")
	request := scenario.request(t)
	before := cloneRequest(request)

	got, err := blast.Resolve(request)
	if err != nil {
		t.Fatalf("Resolve(%s) error = %v, want visible-bonus traversal", scenario.ID, err)
	}
	assertResult(t, got, scenario.Expected.result())
	assertRequestUnchanged(t, request, before)
}

func TestResolve_G05K02MAP03MAP04BMB10FireAndCrateExpiry(t *testing.T) {
	fixture := loadFixture(t)
	if got, want := blast.OrdinaryFireDurationUS, fixture.Units.OrdinaryFireDurationUS; got != want {
		t.Errorf("OrdinaryFireDurationUS = %d, want %d", got, want)
	}
	if got, want := blast.DynamiteFireDurationUS, fixture.Units.DynamiteFireDurationUS; got != want {
		t.Errorf("DynamiteFireDurationUS = %d, want %d", got, want)
	}

	for _, scenarioID := range []string{"MAP-03-MAP-04-BMB-10-ordinary-crate", "BMB-10-dynamite-only-crate", "MAP-05-BMB-10-mixed-simultaneous"} {
		scenario := fixtureScenarioByID(t, fixture, scenarioID)
		t.Run(scenarioID, func(t *testing.T) {
			request := scenario.request(t)
			before := cloneRequest(request)

			got, err := blast.Resolve(request)
			if err != nil {
				t.Fatalf("Resolve(%s) error = %v, want logical expiry outputs", scenario.ID, err)
			}
			assertResult(t, got, scenario.Expected.result())
			assertRequestUnchanged(t, request, before)
		})
	}
}

func TestResolve_G05K03MAP05UsesOriginalCrateForEverySourceAndInputPermutation(t *testing.T) {
	scenario := fixtureScenarioByID(t, loadFixture(t), "MAP-05-BMB-10-mixed-simultaneous")
	request := scenario.request(t)
	permuted := cloneRequest(request)
	permuted.Sources[0], permuted.Sources[1] = permuted.Sources[1], permuted.Sources[0]

	for _, candidate := range []struct {
		name    string
		request blast.Request
	}{
		{name: "ordinary-then-dynamite", request: request},
		{name: "dynamite-then-ordinary", request: permuted},
	} {
		t.Run(candidate.name, func(t *testing.T) {
			before := cloneRequest(candidate.request)
			got, err := blast.Resolve(candidate.request)
			if err != nil {
				t.Fatalf("Resolve(%s) error = %v, want same-group result", candidate.name, err)
			}
			assertResult(t, got, scenario.Expected.result())
			assertRequestUnchanged(t, candidate.request, before)
		})
	}
}

func TestResolve_G05K03ReturnsIndependentResultsAndDoesNotAliasInput(t *testing.T) {
	scenario := fixtureScenarioByID(t, loadFixture(t), "MAP-05-BMB-10-mixed-simultaneous")
	request := scenario.request(t)
	before := cloneRequest(request)

	first, err := blast.Resolve(request)
	if err != nil {
		t.Fatalf("Resolve(first) error = %v, want result", err)
	}
	if len(first.Fires) == 0 || len(first.Fires[0].Cells) == 0 || len(first.Destructions) == 0 || len(first.Destructions[0].SourceIDs) == 0 {
		t.Fatalf("Resolve(first) returned incomplete result %#v", first)
	}
	first.Fires[0].Cells[0] = geometry.Cell{Col: 99, Row: 99}
	first.Destructions[0].SourceIDs[0] = "mutated"

	second, err := blast.Resolve(request)
	if err != nil {
		t.Fatalf("Resolve(second) error = %v, want independent result", err)
	}
	assertResult(t, second, scenario.Expected.result())
	assertRequestUnchanged(t, request, before)
}

func TestResolve_G05K03RejectsInvalidPreparedDataWithoutMutation(t *testing.T) {
	base := fixtureScenarioByID(t, loadFixture(t), "BMB-05-free-ordinary").request(t)
	tests := []struct {
		name string
		make func() blast.Request
		want error
	}{
		{
			name: "negative logical time",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.AtUS = -1
				return request
			},
			want: blast.ErrInvalidTime,
		},
		{
			name: "empty group ID",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.GroupID = ""
				return request
			},
			want: blast.ErrInvalidSource,
		},
		{
			name: "incomplete prepared arena",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Arena.Cells = request.Arena.Cells[:len(request.Arena.Cells)-1]
				return request
			},
			want: blast.ErrInvalidArena,
		},
		{
			name: "duplicate prepared coordinate",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Arena.Cells[len(request.Arena.Cells)-1].Cell = request.Arena.Cells[0].Cell
				return request
			},
			want: blast.ErrInvalidArena,
		},
		{
			name: "out of bounds prepared coordinate",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Arena.Cells[len(request.Arena.Cells)-1].Cell = geometry.Cell{Col: 7, Row: 6}
				return request
			},
			want: blast.ErrInvalidArena,
		},
		{
			name: "unsupported prepared cell kind",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Arena.Cells[0].Kind = mapstate.CellKind("unexpected")
				return request
			},
			want: blast.ErrInvalidArena,
		},
		{
			name: "duplicate source ID",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Sources = append(request.Sources, request.Sources[0])
				return request
			},
			want: blast.ErrInvalidSource,
		},
		{
			name: "empty source ID",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Sources[0].ID = ""
				return request
			},
			want: blast.ErrInvalidSource,
		},
		{
			name: "unsupported source kind",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Sources[0].Kind = blast.SourceKind("unsupported")
				return request
			},
			want: blast.ErrInvalidSource,
		},
		{
			name: "negative source range",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Sources[0].RangeCells = -1
				return request
			},
			want: blast.ErrInvalidSource,
		},
		{
			name: "source outside prepared arena",
			make: func() blast.Request {
				request := cloneRequest(base)
				request.Sources[0].Cell = geometry.Cell{Col: 7, Row: 3}
				return request
			},
			want: blast.ErrInvalidSource,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := test.make()
			before := cloneRequest(request)

			got, err := blast.Resolve(request)
			if !errors.Is(err, test.want) {
				t.Fatalf("Resolve(%s) error = %v, want %v", test.name, err, test.want)
			}
			if len(got.Fires) != 0 || len(got.Destructions) != 0 {
				t.Errorf("Resolve(%s) result = %#v, want empty result on rejection", test.name, got)
			}
			assertRequestUnchanged(t, request, before)
		})
	}
}

func (scenario blastScenario) request(t *testing.T) blast.Request {
	t.Helper()
	if int64(len(scenario.Arena.Rows)) != scenario.Arena.HeightCells {
		t.Fatalf("fixture %s rows = %d, want height %d", scenario.ID, len(scenario.Arena.Rows), scenario.Arena.HeightCells)
	}
	cells := make([]blast.PreparedCell, 0, scenario.Arena.WidthCells*scenario.Arena.HeightCells)
	for row, source := range scenario.Arena.Rows {
		if int64(len(source)) != scenario.Arena.WidthCells {
			t.Fatalf("fixture %s row %d width = %d, want %d", scenario.ID, row, len(source), scenario.Arena.WidthCells)
		}
		for column, rune := range source {
			kind, ok := fixtureCellKind(rune)
			if !ok {
				t.Fatalf("fixture %s has invalid cell rune %q", scenario.ID, rune)
			}
			cells = append(cells, blast.PreparedCell{Cell: geometry.Cell{Col: int64(column), Row: int64(row)}, Kind: kind})
		}
	}
	sources := make([]blast.Source, len(scenario.Request.Sources))
	for index, source := range scenario.Request.Sources {
		sources[index] = blast.Source{ID: source.ID, Kind: blast.SourceKind(source.Kind), Cell: source.Cell, RangeCells: source.RangeCells}
	}
	return blast.Request{
		GroupID: scenario.Request.GroupID,
		AtUS:    scenario.Request.AtUS,
		Arena:   blast.PreparedArena{WidthCells: scenario.Arena.WidthCells, HeightCells: scenario.Arena.HeightCells, Cells: cells},
		Sources: sources,
	}
}

func (result fixtureResult) result() blast.Result {
	fires := make([]blast.Fire, len(result.Fires))
	for index, fire := range result.Fires {
		fires[index] = blast.Fire{ID: fire.ID, SourceID: fire.SourceID, Cells: append([]geometry.Cell(nil), fire.Cells...), ExpiresAtUS: fire.ExpiresAtUS}
	}
	destructions := make([]blast.CrateDestruction, len(result.Destructions))
	for index, destruction := range result.Destructions {
		destructions[index] = blast.CrateDestruction{ID: destruction.ID, Cell: destruction.Cell, SourceIDs: append([]string(nil), destruction.SourceIDs...), ExpiresAtUS: destruction.ExpiresAtUS}
	}
	return blast.Result{
		Fires:        fires,
		Destructions: destructions,
	}
}

func fixtureCellKind(rune rune) (mapstate.CellKind, bool) {
	switch rune {
	case '.':
		return mapstate.CellFloor, true
	case '+':
		return mapstate.CellCrate, true
	case '#':
		return mapstate.CellHardWall, true
	case 'x':
		return mapstate.CellDeadlyWall, true
	case 'v':
		return mapstate.CellVisibleBonus, true
	default:
		return "", false
	}
}

func assertResult(t *testing.T, got, want blast.Result) {
	t.Helper()
	if len(got.Fires) != len(want.Fires) {
		t.Fatalf("fire count = %d, want %d: got %#v", len(got.Fires), len(want.Fires), got.Fires)
	}
	for index := range want.Fires {
		if !reflect.DeepEqual(got.Fires[index], want.Fires[index]) {
			t.Errorf("fire[%d] = %#v, want %#v", index, got.Fires[index], want.Fires[index])
		}
	}
	if len(got.Destructions) != len(want.Destructions) {
		t.Fatalf("destruction count = %d, want %d: got %#v", len(got.Destructions), len(want.Destructions), got.Destructions)
	}
	for index := range want.Destructions {
		if !reflect.DeepEqual(got.Destructions[index], want.Destructions[index]) {
			t.Errorf("destruction[%d] = %#v, want %#v", index, got.Destructions[index], want.Destructions[index])
		}
	}
}

func assertRequestUnchanged(t *testing.T, got, want blast.Request) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve mutated input request: got %#v, want %#v", got, want)
	}
}

func cloneRequest(request blast.Request) blast.Request {
	copy := request
	copy.Arena.Cells = append([]blast.PreparedCell(nil), request.Arena.Cells...)
	copy.Sources = append([]blast.Source(nil), request.Sources...)
	return copy
}

func loadFixture(t *testing.T) blastFixture {
	t.Helper()
	path := filepath.Join(repositoryRoot(t), "tests", "fixtures", "G05", "blast-groups.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var fixture blastFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if fixture.Version != "g05-blast-groups-v1" || fixture.Units.Time != "microseconds" {
		t.Fatalf("unexpected fixture identity: %#v", fixture)
	}
	return fixture
}

func fixtureScenarioByID(t *testing.T, fixture blastFixture, want string) blastScenario {
	t.Helper()
	for _, scenario := range fixture.Scenarios {
		if scenario.ID == want {
			return scenario
		}
	}
	t.Fatalf("fixture lacks scenario %q", want)
	return blastScenario{}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate blast test source")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(source), "..", "..", "..", ".."))
}
