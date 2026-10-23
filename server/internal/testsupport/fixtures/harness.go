// Package fixtures is the local shared-fixture boundary used by F03 tests.
package fixtures

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"regexp"
)

// ErrorCode is stable across the Go and TypeScript local fixture loaders.
type ErrorCode string

const (
	UnsupportedVersion ErrorCode = "unsupported_version"
	InvalidUnits       ErrorCode = "invalid_units"
	UnknownField       ErrorCode = "unknown_field"
	SchemaViolation    ErrorCode = "schema_violation"
	OutOfRange         ErrorCode = "out_of_range"
	ValueMismatch      ErrorCode = "value_mismatch"
	HarnessUnavailable ErrorCode = "harness_unavailable"
)

// ValidationError explains why a local fixture was rejected.
type ValidationError struct {
	Code  ErrorCode
	Field string
}

func (err *ValidationError) Error() string {
	return fmt.Sprintf("fixture validation %s at %s", err.Code, err.Field)
}

// Point is a JavaScript-safe integer world-unit coordinate.
type Point struct {
	X int64 `json:"x"`
	Y int64 `json:"y"`
}

// PathPoint is an expected point on a path at a microsecond timestamp.
type PathPoint struct {
	AtUS     int64 `json:"at_us"`
	Position Point `json:"position"`
}

// Contact is an expected first contact in the scenario.
type Contact struct {
	ID             string `json:"id"`
	FirstContactUS int64  `json:"first_contact_us"`
	Position       Point  `json:"position"`
}

// Outcome is an independently supplied path and contact result.
type Outcome struct {
	Path     []PathPoint `json:"path"`
	Contacts []Contact   `json:"contacts"`
}

// Units defines the integer coordinate and time measurements of a fixture.
type Units struct {
	Coordinate             string `json:"coordinate"`
	CoordinateUnitsPerCell int64  `json:"coordinate_units_per_cell"`
	Time                   string `json:"time"`
}

// Source cites the accepted rule document used for the expected outcome.
type Source struct {
	Document string   `json:"document"`
	Sections []string `json:"sections"`
}

// Case identifies a stable executable scenario.
type Case struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Rules identifies the accepted rule revision used for the expected outcome.
type Rules struct {
	Revision string `json:"revision"`
}

// Movement is the fixture input rather than a simulation implementation.
type Movement struct {
	Start               Point `json:"start"`
	SpeedUnitsPerSecond int64 `json:"speed_units_per_second"`
	DurationUS          int64 `json:"duration_us"`
}

// Hazard is a fixture input contact target.
type Hazard struct {
	ID       string `json:"id"`
	Position Point  `json:"position"`
}

// SceneCell records one map-topology cell without choosing movement rules.
type SceneCell struct {
	Col      int64 `json:"col"`
	Row      int64 `json:"row"`
	Passable bool  `json:"passable"`
}

// MapTopology supplies the local map input for shared movement fixtures.
type MapTopology struct {
	WidthCells  int64       `json:"width_cells"`
	HeightCells int64       `json:"height_cells"`
	Cells       []SceneCell `json:"cells"`
}

// InitialActor supplies a position and opaque state label for a fixture.
type InitialActor struct {
	ID       string `json:"id"`
	Position Point  `json:"position"`
	State    string `json:"state"`
}

// BombState records fixture occupancy/state without simulating a bomb.
type BombState struct {
	ID           string `json:"id"`
	OwnerID      string `json:"owner_id"`
	Position     Point  `json:"position"`
	OccupiesCell bool   `json:"occupies_cell"`
	State        string `json:"state"`
}

// TimedDirection is an ordered, normalized local input record.
type TimedDirection struct {
	AtUS      int64  `json:"at_us"`
	Direction string `json:"direction"`
}

// MovementScene is optional fixture context for future movement consumers.
type MovementScene struct {
	Map    MapTopology      `json:"map"`
	Actor  InitialActor     `json:"actor"`
	Bombs  []BombState      `json:"bombs"`
	Inputs []TimedDirection `json:"inputs"`
}

// Content contains the fixture inputs used by future executors.
type Content struct {
	Movement      Movement       `json:"movement"`
	Hazards       []Hazard       `json:"hazards"`
	MovementScene *MovementScene `json:"movement_scene,omitempty"`
}

// ControlDefect is a deliberately wrong observed result for F03-K02.
type ControlDefect struct {
	Outcome
	Reason string `json:"reason"`
}

// Scenario is the stable local fixture API consumed by future F03 checks.
type Scenario struct {
	Version       string         `json:"version"`
	Units         Units          `json:"units"`
	Source        Source         `json:"source"`
	Case          Case           `json:"case"`
	Rules         Rules          `json:"rules"`
	Content       Content        `json:"content"`
	Seed          string         `json:"seed"`
	Phase         string         `json:"phase"`
	Expected      Outcome        `json:"expected"`
	ControlDefect *ControlDefect `json:"control_defect,omitempty"`
}

// Mismatch is a stable comparator result, independent of its future algorithm.
type Mismatch struct {
	Code  ErrorCode `json:"code"`
	Field string    `json:"field"`
}

// Comparison is the result of comparing an observed outcome with fixture data.
type Comparison struct {
	Matches    bool       `json:"matches"`
	Mismatches []Mismatch `json:"mismatches"`
}

const maxSafeInteger int64 = 9007199254740991

var canonicalSeed = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// Load validates and decodes the F03 v1 JSON Schema contract. It deliberately
// validates the JSON tree before building Scenario so no numeric value can be
// silently rounded while crossing the Go/TypeScript boundary.
func Load(data []byte) (Scenario, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var raw any
	if err := decoder.Decode(&raw); err != nil {
		return Scenario{}, invalid(SchemaViolation, "$")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Scenario{}, invalid(SchemaViolation, "$")
	}
	root, err := object(raw, "$", []string{"version", "units", "source", "case", "rules", "content", "seed", "phase", "expected", "control_defect"}, []string{"version", "units", "source", "case", "rules", "content", "seed", "phase", "expected"})
	if err != nil {
		return Scenario{}, err
	}

	version, err := stringValue(root["version"], "version")
	if err != nil {
		return Scenario{}, err
	}
	if version != "bombers.fixture/v1" {
		return Scenario{}, invalid(UnsupportedVersion, "version")
	}
	units, err := decodeUnits(root["units"])
	if err != nil {
		return Scenario{}, err
	}
	source, err := decodeSource(root["source"])
	if err != nil {
		return Scenario{}, err
	}
	caseValue, err := decodeCase(root["case"])
	if err != nil {
		return Scenario{}, err
	}
	rules, err := decodeRules(root["rules"])
	if err != nil {
		return Scenario{}, err
	}
	content, err := decodeContent(root["content"])
	if err != nil {
		return Scenario{}, err
	}
	seed, err := stringValue(root["seed"], "seed")
	if err != nil {
		return Scenario{}, err
	}
	if !canonicalSeed.MatchString(seed) {
		return Scenario{}, invalid(SchemaViolation, "seed")
	}
	phase, err := stringValue(root["phase"], "phase")
	if err != nil {
		return Scenario{}, err
	}
	if phase != "after_step" {
		return Scenario{}, invalid(SchemaViolation, "phase")
	}
	expected, err := decodeOutcome(root["expected"], "expected")
	if err != nil {
		return Scenario{}, err
	}
	scenario := Scenario{Version: version, Units: units, Source: source, Case: caseValue, Rules: rules, Content: content, Seed: seed, Phase: phase, Expected: expected}
	if rawDefect, ok := root["control_defect"]; ok {
		defect, err := decodeControlDefect(rawDefect)
		if err != nil {
			return Scenario{}, err
		}
		scenario.ControlDefect = &defect
	}
	return scenario, nil
}

func decodeUnits(raw any) (Units, error) {
	v, err := object(raw, "units", []string{"coordinate", "coordinate_units_per_cell", "time"}, []string{"coordinate", "coordinate_units_per_cell", "time"})
	if err != nil {
		return Units{}, err
	}
	coordinate, err := stringValue(v["coordinate"], "units.coordinate")
	if err != nil {
		return Units{}, err
	}
	scale, err := integer(v["coordinate_units_per_cell"], "units.coordinate_units_per_cell", 0, maxSafeInteger)
	if err != nil {
		return Units{}, err
	}
	time, err := stringValue(v["time"], "units.time")
	if err != nil {
		return Units{}, err
	}
	if coordinate != "world_units" || scale != 40000 || time != "microseconds" {
		return Units{}, invalid(InvalidUnits, "units")
	}
	return Units{Coordinate: coordinate, CoordinateUnitsPerCell: scale, Time: time}, nil
}

func decodeSource(raw any) (Source, error) {
	v, err := object(raw, "source", []string{"document", "sections"}, []string{"document", "sections"})
	if err != nil {
		return Source{}, err
	}
	document, err := stringValue(v["document"], "source.document")
	if err != nil {
		return Source{}, err
	}
	if document != "specs/tech/accepted-foundation.md" && document != "specs/tech/implementation.md" {
		return Source{}, invalid(SchemaViolation, "source.document")
	}
	sections, err := stringSlice(v["sections"], "source.sections", 1)
	if err != nil {
		return Source{}, err
	}
	return Source{Document: document, Sections: sections}, nil
}

func decodeCase(raw any) (Case, error) {
	v, err := object(raw, "case", []string{"id", "title"}, []string{"id", "title"})
	if err != nil {
		return Case{}, err
	}
	id, err := nonEmptyString(v["id"], "case.id")
	if err != nil {
		return Case{}, err
	}
	title, err := nonEmptyString(v["title"], "case.title")
	if err != nil {
		return Case{}, err
	}
	return Case{ID: id, Title: title}, nil
}

func decodeRules(raw any) (Rules, error) {
	v, err := object(raw, "rules", []string{"revision"}, []string{"revision"})
	if err != nil {
		return Rules{}, err
	}
	revision, err := nonEmptyString(v["revision"], "rules.revision")
	if err != nil {
		return Rules{}, err
	}
	return Rules{Revision: revision}, nil
}

func decodeContent(raw any) (Content, error) {
	v, err := object(raw, "content", []string{"movement", "hazards", "movement_scene"}, []string{"movement", "hazards"})
	if err != nil {
		return Content{}, err
	}
	movementRaw, err := object(v["movement"], "content.movement", []string{"start", "speed_units_per_second", "duration_us"}, []string{"start", "speed_units_per_second", "duration_us"})
	if err != nil {
		return Content{}, err
	}
	start, err := decodePoint(movementRaw["start"], "content.movement.start")
	if err != nil {
		return Content{}, err
	}
	speed, err := integer(movementRaw["speed_units_per_second"], "content.movement.speed_units_per_second", 1, maxSafeInteger)
	if err != nil {
		return Content{}, err
	}
	duration, err := integer(movementRaw["duration_us"], "content.movement.duration_us", 1, maxSafeInteger)
	if err != nil {
		return Content{}, err
	}
	hazardsRaw, ok := v["hazards"].([]any)
	if !ok {
		return Content{}, invalid(SchemaViolation, "content.hazards")
	}
	hazards := make([]Hazard, len(hazardsRaw))
	for i, entry := range hazardsRaw {
		field := fmt.Sprintf("content.hazards[%d]", i)
		hazardRaw, err := object(entry, field, []string{"id", "position"}, []string{"id", "position"})
		if err != nil {
			return Content{}, err
		}
		id, err := nonEmptyString(hazardRaw["id"], field+".id")
		if err != nil {
			return Content{}, err
		}
		position, err := decodePoint(hazardRaw["position"], field+".position")
		if err != nil {
			return Content{}, err
		}
		hazards[i] = Hazard{ID: id, Position: position}
	}
	content := Content{Movement: Movement{Start: start, SpeedUnitsPerSecond: speed, DurationUS: duration}, Hazards: hazards}
	if rawScene, ok := v["movement_scene"]; ok {
		scene, err := decodeMovementScene(rawScene, content.Movement.Start)
		if err != nil {
			return Content{}, err
		}
		content.MovementScene = &scene
	}
	return content, nil
}

func decodeMovementScene(raw any, movementStart Point) (MovementScene, error) {
	const field = "content.movement_scene"
	v, err := object(raw, field, []string{"map", "actor", "bombs", "inputs"}, []string{"map", "actor", "bombs", "inputs"})
	if err != nil {
		return MovementScene{}, err
	}
	topology, err := decodeMapTopology(v["map"])
	if err != nil {
		return MovementScene{}, err
	}
	actorRaw, err := object(v["actor"], field+".actor", []string{"id", "position", "state"}, []string{"id", "position", "state"})
	if err != nil {
		return MovementScene{}, err
	}
	actorID, err := nonEmptyString(actorRaw["id"], field+".actor.id")
	if err != nil {
		return MovementScene{}, err
	}
	actorPosition, err := decodePoint(actorRaw["position"], field+".actor.position")
	if err != nil {
		return MovementScene{}, err
	}
	if actorPosition != movementStart {
		return MovementScene{}, invalid(SchemaViolation, field+".actor.position")
	}
	actorState, err := nonEmptyString(actorRaw["state"], field+".actor.state")
	if err != nil {
		return MovementScene{}, err
	}
	bombsRaw, ok := v["bombs"].([]any)
	if !ok {
		return MovementScene{}, invalid(SchemaViolation, field+".bombs")
	}
	bombs := make([]BombState, len(bombsRaw))
	for i, entry := range bombsRaw {
		item := fmt.Sprintf("%s.bombs[%d]", field, i)
		bombRaw, err := object(entry, item, []string{"id", "owner_id", "position", "occupies_cell", "state"}, []string{"id", "owner_id", "position", "occupies_cell", "state"})
		if err != nil {
			return MovementScene{}, err
		}
		id, err := nonEmptyString(bombRaw["id"], item+".id")
		if err != nil {
			return MovementScene{}, err
		}
		ownerID, err := nonEmptyString(bombRaw["owner_id"], item+".owner_id")
		if err != nil {
			return MovementScene{}, err
		}
		position, err := decodePoint(bombRaw["position"], item+".position")
		if err != nil {
			return MovementScene{}, err
		}
		occupies, ok := bombRaw["occupies_cell"].(bool)
		if !ok {
			return MovementScene{}, invalid(SchemaViolation, item+".occupies_cell")
		}
		state, err := nonEmptyString(bombRaw["state"], item+".state")
		if err != nil {
			return MovementScene{}, err
		}
		bombs[i] = BombState{ID: id, OwnerID: ownerID, Position: position, OccupiesCell: occupies, State: state}
	}
	inputsRaw, ok := v["inputs"].([]any)
	if !ok || len(inputsRaw) == 0 {
		return MovementScene{}, invalid(SchemaViolation, field+".inputs")
	}
	inputs := make([]TimedDirection, len(inputsRaw))
	for i, entry := range inputsRaw {
		item := fmt.Sprintf("%s.inputs[%d]", field, i)
		inputRaw, err := object(entry, item, []string{"at_us", "direction"}, []string{"at_us", "direction"})
		if err != nil {
			return MovementScene{}, err
		}
		at, err := integer(inputRaw["at_us"], item+".at_us", 0, maxSafeInteger)
		if err != nil {
			return MovementScene{}, err
		}
		if i > 0 && at <= inputs[i-1].AtUS {
			return MovementScene{}, invalid(SchemaViolation, item+".at_us")
		}
		direction, err := stringValue(inputRaw["direction"], item+".direction")
		if err != nil {
			return MovementScene{}, err
		}
		if direction != "up" && direction != "down" && direction != "left" && direction != "right" && direction != "none" {
			return MovementScene{}, invalid(SchemaViolation, item+".direction")
		}
		inputs[i] = TimedDirection{AtUS: at, Direction: direction}
	}
	return MovementScene{Map: topology, Actor: InitialActor{ID: actorID, Position: actorPosition, State: actorState}, Bombs: bombs, Inputs: inputs}, nil
}

func decodeMapTopology(raw any) (MapTopology, error) {
	const field = "content.movement_scene.map"
	v, err := object(raw, field, []string{"width_cells", "height_cells", "cells"}, []string{"width_cells", "height_cells", "cells"})
	if err != nil {
		return MapTopology{}, err
	}
	width, err := integer(v["width_cells"], field+".width_cells", 1, maxSafeInteger)
	if err != nil {
		return MapTopology{}, err
	}
	height, err := integer(v["height_cells"], field+".height_cells", 1, maxSafeInteger)
	if err != nil {
		return MapTopology{}, err
	}
	cellsRaw, ok := v["cells"].([]any)
	if !ok || len(cellsRaw) == 0 {
		return MapTopology{}, invalid(SchemaViolation, field+".cells")
	}
	cells := make([]SceneCell, len(cellsRaw))
	coordinates := make(map[string]struct{}, len(cellsRaw))
	for i, entry := range cellsRaw {
		item := fmt.Sprintf("%s.cells[%d]", field, i)
		cellRaw, err := object(entry, item, []string{"col", "row", "passable"}, []string{"col", "row", "passable"})
		if err != nil {
			return MapTopology{}, err
		}
		col, err := integer(cellRaw["col"], item+".col", 0, maxSafeInteger)
		if err != nil {
			return MapTopology{}, err
		}
		row, err := integer(cellRaw["row"], item+".row", 0, maxSafeInteger)
		if err != nil {
			return MapTopology{}, err
		}
		passable, ok := cellRaw["passable"].(bool)
		if !ok {
			return MapTopology{}, invalid(SchemaViolation, item+".passable")
		}
		if col >= width || row >= height {
			return MapTopology{}, invalid(SchemaViolation, item)
		}
		key := fmt.Sprintf("%d,%d", col, row)
		if _, exists := coordinates[key]; exists {
			return MapTopology{}, invalid(SchemaViolation, item)
		}
		coordinates[key] = struct{}{}
		cells[i] = SceneCell{Col: col, Row: row, Passable: passable}
	}
	expectedCount := new(big.Int).Mul(big.NewInt(width), big.NewInt(height))
	if expectedCount.Cmp(big.NewInt(int64(len(cells)))) != 0 {
		return MapTopology{}, invalid(SchemaViolation, field+".cells")
	}
	return MapTopology{WidthCells: width, HeightCells: height, Cells: cells}, nil
}

func decodeControlDefect(raw any) (ControlDefect, error) {
	v, err := object(raw, "control_defect", []string{"path", "contacts", "reason"}, []string{"path", "contacts", "reason"})
	if err != nil {
		return ControlDefect{}, err
	}
	outcome, err := decodeOutcomeObject(v, "control_defect", true)
	if err != nil {
		return ControlDefect{}, err
	}
	reason, err := nonEmptyString(v["reason"], "control_defect.reason")
	if err != nil {
		return ControlDefect{}, err
	}
	return ControlDefect{Outcome: outcome, Reason: reason}, nil
}

func decodeOutcome(raw any, field string) (Outcome, error) {
	v, err := object(raw, field, []string{"path", "contacts"}, []string{"path", "contacts"})
	if err != nil {
		return Outcome{}, err
	}
	return decodeOutcomeObject(v, field, false)
}

func decodeOutcomeObject(v map[string]any, field string, hasReason bool) (Outcome, error) {
	if hasReason {
		if _, err := object(v, field, []string{"path", "contacts", "reason"}, []string{"path", "contacts", "reason"}); err != nil {
			return Outcome{}, err
		}
	}
	pathRaw, ok := v["path"].([]any)
	if !ok || len(pathRaw) < 2 {
		return Outcome{}, invalid(SchemaViolation, field+".path")
	}
	path := make([]PathPoint, len(pathRaw))
	for i, entry := range pathRaw {
		item := fmt.Sprintf("%s.path[%d]", field, i)
		pointRaw, err := object(entry, item, []string{"at_us", "position"}, []string{"at_us", "position"})
		if err != nil {
			return Outcome{}, err
		}
		at, err := integer(pointRaw["at_us"], item+".at_us", 0, maxSafeInteger)
		if err != nil {
			return Outcome{}, err
		}
		position, err := decodePoint(pointRaw["position"], item+".position")
		if err != nil {
			return Outcome{}, err
		}
		path[i] = PathPoint{AtUS: at, Position: position}
	}
	contactsRaw, ok := v["contacts"].([]any)
	if !ok {
		return Outcome{}, invalid(SchemaViolation, field+".contacts")
	}
	contacts := make([]Contact, len(contactsRaw))
	for i, entry := range contactsRaw {
		item := fmt.Sprintf("%s.contacts[%d]", field, i)
		contactRaw, err := object(entry, item, []string{"id", "first_contact_us", "position"}, []string{"id", "first_contact_us", "position"})
		if err != nil {
			return Outcome{}, err
		}
		id, err := nonEmptyString(contactRaw["id"], item+".id")
		if err != nil {
			return Outcome{}, err
		}
		at, err := integer(contactRaw["first_contact_us"], item+".first_contact_us", 0, maxSafeInteger)
		if err != nil {
			return Outcome{}, err
		}
		position, err := decodePoint(contactRaw["position"], item+".position")
		if err != nil {
			return Outcome{}, err
		}
		contacts[i] = Contact{ID: id, FirstContactUS: at, Position: position}
	}
	return Outcome{Path: path, Contacts: contacts}, nil
}

func decodePoint(raw any, field string) (Point, error) {
	v, err := object(raw, field, []string{"x", "y"}, []string{"x", "y"})
	if err != nil {
		return Point{}, err
	}
	x, err := integer(v["x"], field+".x", -maxSafeInteger, maxSafeInteger)
	if err != nil {
		return Point{}, err
	}
	y, err := integer(v["y"], field+".y", -maxSafeInteger, maxSafeInteger)
	if err != nil {
		return Point{}, err
	}
	return Point{X: x, Y: y}, nil
}

func object(raw any, field string, allowed, required []string) (map[string]any, error) {
	v, ok := raw.(map[string]any)
	if !ok {
		return nil, invalid(SchemaViolation, field)
	}
	allowedSet := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = true
	}
	for key := range v {
		if !allowedSet[key] {
			return nil, invalid(UnknownField, field+"."+key)
		}
	}
	for _, key := range required {
		if _, ok := v[key]; !ok {
			return nil, invalid(SchemaViolation, field+"."+key)
		}
	}
	return v, nil
}

func stringValue(raw any, field string) (string, error) {
	v, ok := raw.(string)
	if !ok {
		return "", invalid(SchemaViolation, field)
	}
	return v, nil
}
func nonEmptyString(raw any, field string) (string, error) {
	v, err := stringValue(raw, field)
	if err != nil || v == "" {
		if err != nil {
			return "", err
		}
		return "", invalid(SchemaViolation, field)
	}
	return v, nil
}
func stringSlice(raw any, field string, minimum int) ([]string, error) {
	values, ok := raw.([]any)
	if !ok || len(values) < minimum {
		return nil, invalid(SchemaViolation, field)
	}
	result := make([]string, len(values))
	for i, value := range values {
		item, err := nonEmptyString(value, fmt.Sprintf("%s[%d]", field, i))
		if err != nil {
			return nil, err
		}
		result[i] = item
	}
	return result, nil
}

func integer(raw any, field string, min, max int64) (int64, error) {
	number, ok := raw.(json.Number)
	if !ok {
		return 0, invalid(SchemaViolation, field)
	}
	rational, ok := new(big.Rat).SetString(number.String())
	if !ok || !rational.IsInt() {
		return 0, invalid(SchemaViolation, field)
	}
	value := rational.Num()
	if !value.IsInt64() || value.Cmp(big.NewInt(min)) < 0 || value.Cmp(big.NewInt(max)) > 0 {
		return 0, invalid(OutOfRange, field)
	}
	return value.Int64(), nil
}

func invalid(code ErrorCode, field string) error { return &ValidationError{Code: code, Field: field} }

// Compare checks the complete ordered path and contact data supplied by an
// independent fixture expectation. It never derives expectations from a
// movement algorithm, so a shared algorithm defect cannot make this pass.
func Compare(expected, observed Outcome) Comparison {
	mismatches := make([]Mismatch, 0)
	if len(expected.Path) != len(observed.Path) {
		mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: "expected.path.length"})
	}
	for i := 0; i < len(expected.Path) && i < len(observed.Path); i++ {
		if expected.Path[i].AtUS != observed.Path[i].AtUS {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.path[%d].at_us", i)})
		}
		if expected.Path[i].Position.X != observed.Path[i].Position.X {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.path[%d].position.x", i)})
		}
		if expected.Path[i].Position.Y != observed.Path[i].Position.Y {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.path[%d].position.y", i)})
		}
	}
	if len(expected.Contacts) != len(observed.Contacts) {
		mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: "expected.contacts.length"})
	}
	for i := 0; i < len(expected.Contacts) && i < len(observed.Contacts); i++ {
		if expected.Contacts[i].ID != observed.Contacts[i].ID {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.contacts[%d].id", i)})
		}
		if expected.Contacts[i].FirstContactUS != observed.Contacts[i].FirstContactUS {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.contacts[%d].first_contact_us", i)})
		}
		if expected.Contacts[i].Position.X != observed.Contacts[i].Position.X {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.contacts[%d].position.x", i)})
		}
		if expected.Contacts[i].Position.Y != observed.Contacts[i].Position.Y {
			mismatches = append(mismatches, Mismatch{Code: ValueMismatch, Field: fmt.Sprintf("expected.contacts[%d].position.y", i)})
		}
	}
	return Comparison{Matches: len(mismatches) == 0, Mismatches: mismatches}
}
