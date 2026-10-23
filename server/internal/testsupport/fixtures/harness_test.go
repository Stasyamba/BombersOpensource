package fixtures

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const maxExactJavaScriptSeed = "18446744073709551615"

func TestLoad_F03K01RejectsSharedInvalidFixtures(t *testing.T) {
	for _, tc := range readNegativeExpectations(t).Cases {
		t.Run(tc.Fixture, func(t *testing.T) {
			_, err := Load(readFixture(t, tc.Fixture))
			var validation *ValidationError
			if !errors.As(err, &validation) {
				t.Fatalf("F03-K01 Load(%s) error = %v, want validation error %q at %q", tc.Fixture, err, tc.Error.Code, tc.Error.Field)
			}
			if validation.Code != ErrorCode(tc.Error.Code) || validation.Field != tc.Error.Field {
				t.Fatalf("F03-K01 Load(%s) error = %q at %q, want %q at %q", tc.Fixture, validation.Code, validation.Field, tc.Error.Code, tc.Error.Field)
			}
		})
	}
}

func TestLoad_F03A02AcceptsLongZeroFractionalInteger(t *testing.T) {
	scenario, err := Load(readFixture(t, "valid-integer-lexical-form.json"))
	if err != nil {
		t.Fatalf("F03-A02 Load(long lexical integer): %v", err)
	}
	if got, want := scenario.Content.Movement.DurationUS, int64(1000000); got != want {
		t.Fatalf("F03-A02 duration_us = %d, want mathematical integer %d", got, want)
	}
}

func TestLoad_F03A03PreservesMovementScene(t *testing.T) {
	scenario, err := Load(readFixture(t, "movement-scene-roundtrip.json"))
	if err != nil {
		t.Fatalf("F03-A03 Load(movement scene): %v", err)
	}
	scene := scenario.Content.MovementScene
	if scene == nil {
		t.Fatal("F03-A03 movement_scene = nil, want complete local map/actor/bombs/inputs")
	}
	if scenario.Source.Document != "specs/tech/implementation.md" || strings.Join(scenario.Source.Sections, "|") != "16.1|5.2" {
		t.Errorf("scene source = %#v, want specs/tech/implementation.md §§16.1,5.2", scenario.Source)
	}
	if scene.Map.WidthCells != 4 || scene.Map.HeightCells != 1 || len(scene.Map.Cells) != 4 {
		t.Errorf("scene map = %#v, want complete 4×1 topology", scene.Map)
	}
	wantCells := []SceneCell{{Col: 0, Row: 0, Passable: true}, {Col: 1, Row: 0, Passable: true}, {Col: 2, Row: 0, Passable: true}, {Col: 3, Row: 0, Passable: true}}
	for index, want := range wantCells {
		if index >= len(scene.Map.Cells) || scene.Map.Cells[index] != want {
			t.Errorf("scene map cell[%d] = %#v, want %#v", index, scene.Map.Cells, want)
		}
	}
	if scene.Actor != (InitialActor{ID: "actor-1", Position: Point{}, State: "alive"}) || scene.Actor.Position != scenario.Content.Movement.Start {
		t.Errorf("scene actor = %#v, want alive actor-1 at movement start", scene.Actor)
	}
	if len(scene.Bombs) != 1 || scene.Bombs[0] != (BombState{ID: "bomb-1", OwnerID: "actor-2", Position: Point{X: 120000}, OccupiesCell: true, State: "armed"}) {
		t.Errorf("scene bombs = %#v, want occupied armed bomb outside expected path", scene.Bombs)
	}
	if len(scene.Inputs) != 2 || scene.Inputs[0] != (TimedDirection{AtUS: 0, Direction: "right"}) || scene.Inputs[1] != (TimedDirection{AtUS: 1000000, Direction: "none"}) {
		t.Errorf("scene inputs = %#v, want ordered normalized directions", scene.Inputs)
	}
}

func TestLoad_F03NoContactScenarioAllowsEmptyCollections(t *testing.T) {
	scenario, err := Load(readFixture(t, "movement-no-contact.json"))
	if err != nil {
		t.Fatalf("F03 no-contact Load: %v", err)
	}
	if len(scenario.Content.Hazards) != 0 || len(scenario.Expected.Contacts) != 0 {
		t.Errorf("no-contact hazards/contacts = %#v/%#v, want empty collections", scenario.Content.Hazards, scenario.Expected.Contacts)
	}
	if scenario.Content.MovementScene == nil || len(scenario.Content.MovementScene.Bombs) != 0 {
		t.Errorf("no-contact scene = %#v, want present scene without bombs", scenario.Content.MovementScene)
	}
}

func TestCompare_F03K02AcceptsMatchingOutcome(t *testing.T) {
	expected, defect := readComparisonInputs(t)
	comparison := Compare(expected, expected)
	if !comparison.Matches || len(comparison.Mismatches) != 0 {
		t.Fatalf("F03-K02 Compare(matching outcome) = %#v, want matches=true and no mismatches; control defect was %q", comparison, defect.Reason)
	}
}

func TestCompare_F03K02ReportsControlDefect(t *testing.T) {
	expected, defect := readComparisonInputs(t)
	comparison := Compare(expected, defect.Outcome)
	if comparison.Matches {
		t.Fatalf("F03-K02 Compare(control defect) = %#v, want mismatch for %q", comparison, defect.Reason)
	}
	if len(comparison.Mismatches) != 1 {
		t.Fatalf("F03-K02 Compare(control defect) mismatches = %#v, want one first-contact mismatch", comparison.Mismatches)
	}
	got := comparison.Mismatches[0]
	if got.Code != ValueMismatch || got.Field != "expected.contacts[0].first_contact_us" {
		t.Fatalf("F03-K02 Compare(control defect) mismatch = %#v, want value_mismatch at expected.contacts[0].first_contact_us", got)
	}
}

func TestLoad_F03K03PreservesCompleteScenario(t *testing.T) {
	scenario, err := Load(readFixture(t, "valid-linear-contact.json"))
	if err != nil {
		t.Fatalf("F03-K03 Load(valid fixture): %v; F03-C must implement the local fixture harness", err)
	}
	if scenario.Version != "bombers.fixture/v1" {
		t.Errorf("version = %q, want bombers.fixture/v1", scenario.Version)
	}
	if scenario.Units != (Units{Coordinate: "world_units", CoordinateUnitsPerCell: 40000, Time: "microseconds"}) {
		t.Errorf("units = %#v, want world_units/40000/microseconds", scenario.Units)
	}
	if scenario.Source.Document != "specs/tech/accepted-foundation.md" || strings.Join(scenario.Source.Sections, "|") != "Data, formats, and geometry|first-contact rounding" {
		t.Errorf("source = %#v, want exact accepted-foundation source and sections", scenario.Source)
	}
	if scenario.Case != (Case{ID: "F03-FIXTURE-001", Title: "linear path reaches a hazard at the first rounded-up microsecond"}) {
		t.Errorf("case = %#v, want stable F03-FIXTURE-001 identity", scenario.Case)
	}
	if scenario.Rules.Revision != "accepted-foundation-2026-09-09" {
		t.Errorf("rules revision = %q, want accepted-foundation-2026-09-09", scenario.Rules.Revision)
	}
	if scenario.Content.Movement != (Movement{Start: Point{}, SpeedUnitsPerSecond: 66667, DurationUS: 1000000}) || len(scenario.Content.Hazards) != 1 || scenario.Content.Hazards[0] != (Hazard{ID: "hazard-mid-cell", Position: Point{X: 25001}}) {
		t.Errorf("content = %#v, want original movement and hazard input", scenario.Content)
	}
	if scenario.Seed != maxExactJavaScriptSeed || scenario.Phase != "after_step" {
		t.Errorf("seed/phase = %q/%q, want %q/after_step", scenario.Seed, scenario.Phase, maxExactJavaScriptSeed)
	}
	wantExpected, wantDefect := readComparisonInputs(t)
	if !outcomesEqual(scenario.Expected, wantExpected) {
		t.Errorf("expected = %#v, want path/contact values from fixture", scenario.Expected)
	}
	if scenario.ControlDefect == nil || !outcomesEqual(scenario.ControlDefect.Outcome, wantDefect.Outcome) || scenario.ControlDefect.Reason != wantDefect.Reason {
		t.Errorf("control_defect = %#v, want preserved defect outcome and reason", scenario.ControlDefect)
	}
}

func TestFixtureSchemaIntegrityOnly_UsesSharedStrictOutcomeDefinitions(t *testing.T) {
	schema := string(readFixture(t, "schema.json"))
	for _, needle := range []string{
		"\"$defs\"",
		"\"pathPoint\"",
		"\"contact\"",
		"\"$ref\": \"#/$defs/path\"",
		"\"$ref\": \"#/$defs/contacts\"",
		"\"movement_scene\"",
		"\"movementScene\"",
		"\"timedDirection\"",
		"\"owner_id\"",
		"9007199254740991",
	} {
		if !strings.Contains(schema, needle) {
			t.Errorf("integrity-only schema check missing %q", needle)
		}
	}
}

func readComparisonInputs(t *testing.T) (Outcome, ControlDefect) {
	t.Helper()
	var raw struct {
		Expected      Outcome       `json:"expected"`
		ControlDefect ControlDefect `json:"control_defect"`
	}
	if err := json.Unmarshal(readFixture(t, "valid-linear-contact.json"), &raw); err != nil {
		t.Fatalf("decode comparison fixture inputs: %v", err)
	}
	if raw.ControlDefect.Reason == "" {
		t.Fatal("comparison fixture has no control-defect reason")
	}
	return raw.Expected, raw.ControlDefect
}

type negativeExpectationDocument struct {
	Version string `json:"version"`
	Cases   []struct {
		Fixture string `json:"fixture"`
		Error   struct {
			Code  string `json:"code"`
			Field string `json:"field"`
		} `json:"error"`
	} `json:"cases"`
}

func readNegativeExpectations(t *testing.T) negativeExpectationDocument {
	t.Helper()
	var document negativeExpectationDocument
	if err := json.Unmarshal(readFixture(t, "negative-expectations.json"), &document); err != nil {
		t.Fatalf("decode negative expectation manifest: %v", err)
	}
	if document.Version != "bombers.fixture-negative-expectations/v1" || len(document.Cases) == 0 {
		t.Fatalf("negative expectation manifest = %#v, want v1 with cases", document)
	}
	return document
}

func readFixture(t *testing.T, file string) []byte {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate F03 fixture test source")
	}
	path := filepath.Join(filepath.Dir(source), "../../../../tests/fixtures/F03/v1", file)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func outcomesEqual(left, right Outcome) bool {
	if len(left.Path) != len(right.Path) || len(left.Contacts) != len(right.Contacts) {
		return false
	}
	for index := range left.Path {
		if left.Path[index] != right.Path[index] {
			return false
		}
	}
	for index := range left.Contacts {
		if left.Contacts[index] != right.Contacts[index] {
			return false
		}
	}
	return true
}
