package game_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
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

// R1's JSON is the executable cross-implementation contract.  Presets are
// deliberately named test arrangements; every command and external fact goes
// through one runner, so changing the manifest changes the executed input.
const r1BaselineSourceSHA = "fa8973109ee06fe3cfb207cc43a541aa6e980bcc"

type r1ScenarioManifest struct {
	Version     string           `json:"version"`
	TimeUnit    string           `json:"time_unit"`
	BaselineSHA string           `json:"baseline_sha"`
	Manual      []r1ManualAnchor `json:"manual_anchors"`
	Scenarios   []r1Scenario     `json:"scenarios"`
}

// r1InitialManifest is intentionally a separate, versioned input document.
// It contains semantic player/world facts rather than a serialized old
// game.World, so the R5 implementation can consume the same data without
// recreating Damage/Equipment/Pickups index adapters.
type r1InitialManifest struct {
	Version  string               `json:"version"`
	TimeUnit string               `json:"time_unit"`
	Initials map[string]r1Initial `json:"initials"`
}

type r1Initial struct {
	NowUS     int64                `json:"now_us"`
	Map       r1InitialMap         `json:"map"`
	Rewards   catalog.MatchRewards `json:"rewards"`
	Players   []r1InitialPlayer    `json:"players"`
	Mines     []r1Mine             `json:"mines"`
	Fires     []r1InitialFire      `json:"fires"`
	Smoke     []r1Smoke            `json:"smoke"`
	Dynamites []r1Dynamite         `json:"dynamites"`
	Bonuses   []r1InitialBonus     `json:"bonuses"`
}

type r1InitialMap struct {
	Code    string            `json:"code"`
	Rows    []string          `json:"rows"`
	Spawns  []catalog.Cell    `json:"spawns"`
	Seed    uint64            `json:"seed"`
	Reveals []r1InitialReveal `json:"reveals"`
}

type r1InitialReveal struct {
	Cell  geometry.Cell      `json:"cell"`
	Bonus mapstate.BonusKind `json:"bonus"`
	ID    string             `json:"id"`
}
type r1InitialFire struct {
	ID        string          `json:"id"`
	Source    string          `json:"source"`
	Kind      string          `json:"kind"`
	Damage    int             `json:"damage"`
	Cells     []geometry.Cell `json:"cells"`
	ExpiresUS int64           `json:"expires_at_us"`
}
type r1InitialBonus struct {
	ID   string             `json:"id"`
	Kind mapstate.BonusKind `json:"kind"`
	Cell geometry.Cell      `json:"cell"`
	Gold int                `json:"gold"`
}
type r1InitialPlayer struct {
	ID                  string               `json:"id"`
	Position            geometry.Point       `json:"position"`
	Held                []geometry.Direction `json:"held"`
	Carry               int64                `json:"carry"`
	EscapeCells         []geometry.Cell      `json:"escape_cells"`
	HP                  int                  `json:"hp"`
	MaxHP               int                  `json:"max_hp"`
	Alive               bool                 `json:"alive"`
	InvulnerableUntilUS int64                `json:"invulnerable_until_us"`
	Capacity            int                  `json:"ordinary_capacity"`
	Charges             int                  `json:"ordinary_charges"`
	Power               int                  `json:"power_bonus_cells"`
	Range               int                  `json:"base_range_cells"`
	Speed               int                  `json:"speed_milli_cells_per_second"`
	Selected            equipment.ItemCode   `json:"selected"`
	Remaining           []equipment.ItemUses `json:"remaining"`
	Effects             []r1Effect           `json:"effects"`
}

type r1ManualAnchor struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	Scenario string `json:"scenario"`
	Step     int    `json:"step"`
	Pointer  string `json:"pointer"`
	Want     string `json:"want_json"`
}

type r1Scenario struct {
	ID       string            `json:"id"`
	Seed     uint64            `json:"seed"`
	Initial  string            `json:"initial"`
	Requests []r1RequestRecord `json:"requests"`
}

type r1Baseline struct {
	Version     string                     `json:"version"`
	BaselineSHA string                     `json:"baseline_sha"`
	Outputs     map[string][]r1Observation `json:"outputs"`
}

type r1RequestRecord struct {
	UntilUS       int64             `json:"until_us"`
	ExpectedError string            `json:"expected_error,omitempty"`
	Commands      []r1CommandRecord `json:"commands,omitempty"`
	TieDraws      []r1TieDraw       `json:"tie_draws,omitempty"`
	Timeouts      []r1External      `json:"timeouts,omitempty"`
	Leaves        []r1External      `json:"leaves,omitempty"`
}

type r1CommandRecord struct {
	ID        string         `json:"id"`
	AtUS      int64          `json:"at_us"`
	Player    string         `json:"player"`
	Kind      string         `json:"kind"`
	Direction string         `json:"direction,omitempty"`
	Pressed   string         `json:"pressed,omitempty"`
	Item      string         `json:"item,omitempty"`
	BombID    string         `json:"bomb_id,omitempty"`
	Cell      *geometry.Cell `json:"cell,omitempty"`
}

type r1TieDraw struct {
	Subject string `json:"subject"`
	Value   uint64 `json:"value"`
}

type r1External struct {
	Player string `json:"player"`
	AtUS   int64  `json:"at_us"`
}

type r1Observation struct {
	AtUS      int64             `json:"at_us"`
	Error     string            `json:"error,omitempty"`
	Players   []r1Player        `json:"players"`
	Items     []r1Item          `json:"items"`
	Bombs     []r1Bomb          `json:"bombs"`
	Mines     []r1Mine          `json:"mines"`
	Dynamites []r1Dynamite      `json:"dynamites"`
	Smoke     []r1Smoke         `json:"smoke"`
	Map       r1Map             `json:"map"`
	Outcome   r1Outcome         `json:"outcome"`
	Intents   []r1Intent        `json:"intents"`
	Pickups   []r1Pickup        `json:"pickups"`
	Rejected  []r1Rejection     `json:"rejected"`
	Receipts  []r1PickupReceipt `json:"pickup_receipts"`
}

type r1Player struct {
	ID          string               `json:"id"`
	Position    geometry.Point       `json:"position"`
	HP          int                  `json:"hp"`
	MaxHP       int                  `json:"max_hp"`
	Alive       bool                 `json:"alive"`
	InvulnUS    int64                `json:"invulnerable_until_us"`
	Charges     int                  `json:"ordinary_charges"`
	Capacity    int                  `json:"ordinary_capacity"`
	Power       int                  `json:"ordinary_power_cells"`
	Speed       int                  `json:"speed_milli_cells_per_second"`
	Carry       int64                `json:"movement_carry"`
	Held        []geometry.Direction `json:"held"`
	EscapeCells []geometry.Cell      `json:"escape_cells"`
}

type r1Item struct {
	Player    string               `json:"player"`
	Selected  equipment.ItemCode   `json:"selected"`
	Charges   int                  `json:"ordinary_charges"`
	Capacity  int                  `json:"ordinary_capacity"`
	Range     int                  `json:"base_range_cells"`
	Speed     int                  `json:"speed_milli_cells_per_second"`
	Remaining []equipment.ItemUses `json:"remaining"`
	Effects   []r1Effect           `json:"effects"`
	Actions   []r1Action           `json:"actions"`
}

type r1Action struct {
	ID     string             `json:"id"`
	Item   equipment.ItemCode `json:"item"`
	AtUS   int64              `json:"at_us"`
	Select bool               `json:"select"`
	Result r1ActionResult     `json:"result"`
}

type r1ActionResult struct {
	ActionID string               `json:"action_id"`
	Item     equipment.ItemCode   `json:"item"`
	Kind     equipment.ResultKind `json:"kind"`
	Dynamite r1DynamiteWeapon     `json:"dynamite"`
	Healing  int                  `json:"healing"`
	Effect   r1Effect             `json:"effect"`
}

type r1DynamiteWeapon struct {
	Damage         int   `json:"damage"`
	Range          int   `json:"base_range_cells"`
	FuseUS         int64 `json:"fuse_us"`
	FireDurationUS int64 `json:"fire_duration_us"`
}

type r1Effect struct {
	Item   equipment.ItemCode `json:"item"`
	FromUS int64              `json:"from_us"`
	ToUS   int64              `json:"to_us"`
}

type r1Bomb struct {
	ID       string        `json:"id"`
	Owner    string        `json:"owner"`
	Cell     geometry.Cell `json:"cell"`
	PlacedUS int64         `json:"placed_us"`
}

type r1Mine struct {
	ID       string        `json:"id"`
	Owner    string        `json:"owner"`
	Cell     geometry.Cell `json:"cell"`
	PlacedUS int64         `json:"placed_us"`
}

type r1Dynamite struct {
	ID       string        `json:"id"`
	Owner    string        `json:"owner"`
	Cell     geometry.Cell `json:"cell"`
	PlacedUS int64         `json:"placed_us"`
	Damage   int           `json:"damage"`
	Range    int           `json:"range_cells"`
}

type r1Smoke struct {
	ID     string        `json:"id"`
	Origin geometry.Cell `json:"origin"`
	FromUS int64         `json:"from_us"`
	ToUS   int64         `json:"to_us"`
}

type r1Map struct {
	Cells   string         `json:"cells"`
	Special []r1MapSpecial `json:"special"`
}

type r1MapSpecial struct {
	Kind  string          `json:"kind"`
	Cells []geometry.Cell `json:"cells"`
}

type r1Outcome struct {
	Status       round.ResultStatus `json:"status"`
	Winner       string             `json:"winner"`
	Participants []r1Participant    `json:"participants"`
}

type r1Participant struct {
	ID     string                  `json:"id"`
	Status round.ParticipantStatus `json:"status"`
	Place  round.PlaceRange        `json:"place"`
	XP     int64                   `json:"awarded_xp"`
	Refund int64                   `json:"energy_refund"`
	Cause  round.EliminationCause  `json:"elimination_cause,omitempty"`
}

type r1Intent struct {
	ID     string          `json:"id"`
	Player string          `json:"player"`
	Kind   game.IntentKind `json:"kind"`
	Amount int             `json:"amount"`
}

type r1Pickup struct {
	Player   string `json:"player"`
	Capacity int    `json:"capacity"`
	Power    int    `json:"power_cells"`
	Speed    int    `json:"speed_milli_cells_per_second"`
	Health   int    `json:"healed_health"`
	Gold     int    `json:"gold"`
}

type r1Rejection struct {
	Command string `json:"command"`
	Player  string `json:"player"`
	Reason  string `json:"reason"`
}

type r1PickupReceipt struct {
	EventID   string          `json:"event_id"`
	BonusID   string          `json:"bonus_id"`
	Entries   []r1PickupEntry `json:"entries"`
	Outcome   string          `json:"outcome"`
	Recipient string          `json:"recipient"`
	Replayed  bool            `json:"replayed"`
	TieWinner string          `json:"tie_winner"`
}

type r1PickupEntry struct {
	Player string `json:"player"`
	AtUS   int64  `json:"at_us"`
}

func TestD97WorldBaselinePreservesUnaffectedR1Physics(t *testing.T) {
	manifest := loadR1Manifest(t)
	initials := loadR1Initials(t)
	golden := currentRulesExpected(r1SingleItemExpected(loadR1Golden(t)))
	validateR1Manifest(t, manifest)
	validateR1Initials(t, manifest, initials)
	if manifest.Version != "server-refactor-r1/scenarios-v3" || manifest.TimeUnit != "match-relative integer microseconds" || manifest.BaselineSHA != r1BaselineSourceSHA || golden.Version != manifest.Version || golden.BaselineSHA != manifest.BaselineSHA {
		t.Fatalf("baseline identity manifest=%q/%q/%q golden=%q/%q", manifest.Version, manifest.TimeUnit, manifest.BaselineSHA, golden.Version, golden.BaselineSHA)
	}
	if len(golden.Outputs) != len(manifest.Scenarios) {
		t.Fatalf("golden coverage=%d scenarios=%d", len(golden.Outputs), len(manifest.Scenarios))
	}
	got := make(map[string][]r1Observation, len(manifest.Scenarios))
	for _, scenario := range manifest.Scenarios {
		if scenario.ID == "" || scenario.Initial == "" || scenario.Seed == 0 || len(scenario.Requests) == 0 {
			t.Fatalf("incomplete executable scenario=%#v", scenario)
		}
		if _, exists := got[scenario.ID]; exists {
			t.Fatalf("duplicate scenario %q", scenario.ID)
		}
		got[scenario.ID] = r1RunScenario(t, scenario)
	}
	if !r1Equal(got, golden.Outputs) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(golden.Outputs, "", "  ")
		t.Fatalf("R1 baseline drift\nwant=%s\ngot=%s", wantJSON, gotJSON)
	}
	validateR1ManualAnchors(t, manifest, got)
}

func validateR1Initials(t *testing.T, scenarios r1ScenarioManifest, initials r1InitialManifest) {
	t.Helper()
	for _, scenario := range scenarios.Scenarios {
		initial, ok := initials.Initials[scenario.Initial]
		if !ok || initial.Map.Seed != scenario.Seed || len(initial.Players) < 2 || initial.NowUS < 0 || len(initial.Map.Rows) == 0 || len(initial.Map.Spawns) < len(initial.Players) {
			t.Fatalf("%s has invalid initial %q: %#v", scenario.ID, scenario.Initial, initial)
		}
		for _, player := range initial.Players {
			if player.ID == "" || player.MaxHP < 1 || player.HP < 0 || player.HP > player.MaxHP || player.Range < 1 || player.Speed < 1 || player.Capacity < 0 || player.Charges < 0 || player.Charges > player.Capacity {
				t.Fatalf("%s invalid semantic player=%#v", scenario.ID, player)
			}
		}
	}
}

func validateR1Manifest(t *testing.T, manifest r1ScenarioManifest) {
	t.Helper()
	seen := map[string]bool{}
	for _, scenario := range manifest.Scenarios {
		if scenario.ID == "" || scenario.Initial == "" || scenario.Seed == 0 || len(scenario.Requests) == 0 || seen[scenario.ID] {
			t.Fatalf("invalid scenario=%#v", scenario)
		}
		seen[scenario.ID] = true
		previous := int64(0)
		for index, request := range scenario.Requests {
			if request.UntilUS < previous {
				t.Fatalf("%s request %d regresses time", scenario.ID, index)
			}
			for _, command := range request.Commands {
				validateR1Command(t, scenario.ID, request, command)
			}
			for _, fact := range append(append([]r1External(nil), request.Timeouts...), request.Leaves...) {
				if fact.Player == "" || fact.AtUS < previous || fact.AtUS > request.UntilUS {
					t.Fatalf("%s external fact=%#v", scenario.ID, fact)
				}
			}
			for _, draw := range request.TieDraws {
				if draw.Subject == "" {
					t.Fatalf("%s empty tie draw", scenario.ID)
				}
			}
			previous = request.UntilUS
		}
	}
	if len(manifest.Manual) == 0 {
		t.Fatal("manual anchors are required")
	}
}

func validateR1Command(t *testing.T, scenario string, request r1RequestRecord, command r1CommandRecord) {
	t.Helper()
	if command.ID == "" || command.Player == "" || command.AtUS < 0 || command.AtUS > request.UntilUS {
		t.Fatalf("%s invalid command=%#v", scenario, command)
	}
	switch command.Kind {
	case "move":
		if command.Direction != "up" && command.Direction != "down" && command.Direction != "left" && command.Direction != "right" || (command.Pressed != "press" && command.Pressed != "release") || command.Item != "" || command.BombID != "" || command.Cell != nil {
			t.Fatalf("%s invalid move=%#v", scenario, command)
		}
	case "place_bomb":
		if command.BombID == "" || command.Cell == nil || command.Direction != "" || command.Pressed != "" || command.Item != "" {
			t.Fatalf("%s invalid bomb=%#v", scenario, command)
		}
	case "use_item", "select_item":
		if command.Item == "" || command.Direction != "" || command.Pressed != "" || command.BombID != "" || command.Cell != nil {
			t.Fatalf("%s invalid item command=%#v", scenario, command)
		}
	default:
		t.Fatalf("%s unknown command kind=%q", scenario, command.Kind)
	}
}

func validateR1ManualAnchors(t *testing.T, manifest r1ScenarioManifest, outputs map[string][]r1Observation) {
	t.Helper()
	for _, anchor := range manifest.Manual {
		if anchor.Name == "" || anchor.Source == "" || anchor.Scenario == "" || anchor.Pointer == "" || anchor.Want == "" {
			t.Fatalf("incomplete manual anchor=%#v", anchor)
		}
		if _, err := os.Stat(filepath.Join(repositoryRoot(t), r1AnchorSource(anchor.Source))); err != nil {
			t.Fatalf("manual anchor %q source: %v", anchor.Name, err)
		}
		steps := outputs[anchor.Scenario]
		if anchor.Step < 0 || anchor.Step >= len(steps) {
			t.Fatalf("manual anchor %q step=%d", anchor.Name, anchor.Step)
		}
		var value any
		data, err := json.Marshal(steps[anchor.Step])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		actual, ok := r1JSONPointer(value, anchor.Pointer)
		if !ok {
			t.Fatalf("manual anchor %q missing %s", anchor.Name, anchor.Pointer)
		}
		var want any
		if err := json.Unmarshal([]byte(anchor.Want), &want); err != nil {
			t.Fatalf("manual anchor %q want: %v", anchor.Name, err)
		}
		if !reflect.DeepEqual(actual, want) {
			t.Fatalf("manual anchor %q %s=%v want=%v", anchor.Name, anchor.Pointer, actual, want)
		}
	}
}

// R1 records the source file that established each semantic anchor. Keep the
// immutable receipt while resolving its two moved aggregate paths here.
func r1AnchorSource(source string) string {
	switch source {
	case "server/internal/simulation/world/stub.go":
		return "server/internal/game/world_step.go"
	case "server/internal/simulation/world/stub_test.go":
		return "server/internal/game/world_test.go"
	default:
		return source
	}
}

func r1JSONPointer(value any, pointer string) (any, bool) {
	if pointer == "" {
		return value, true
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	current := value
	for _, raw := range strings.Split(pointer[1:], "/") {
		key := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		switch typed := current.(type) {
		case map[string]any:
			var ok bool
			current, ok = typed[key]
			if !ok {
				return nil, false
			}
		case []any:
			index := -1
			if _, err := fmt.Sscan(key, &index); err != nil || index < 0 || index >= len(typed) {
				return nil, false
			}
			current = typed[index]
		default:
			return nil, false
		}
	}
	return current, true
}

// These controls alter the actual result returned by game.Step before the
// normalizer runs. They model R5 mistakes at state, public-snapshot and
// deferred-effect boundaries and prove that the production golden matcher
// rejects each one.
func TestR1WorldBaselineRejectsRealResultDefects(t *testing.T) {
	manifest, golden := loadR1Manifest(t), currentRulesExpected(r1SingleItemExpected(loadR1Golden(t)))
	byID := make(map[string]r1Scenario, len(manifest.Scenarios))
	for _, scenario := range manifest.Scenarios {
		byID[scenario.ID] = scenario
	}
	controls := []struct {
		name, scenario string
		mutate         func(int, *game.Result)
	}{
		{"persistent-escape-cells", "bomb_exit_continuation", func(_ int, result *game.Result) { result.State.Players[0].Movement.EscapeCells = nil }},
		{"public-player-order", "ordinary_blast_and_public_crate_open", func(_ int, result *game.Result) {
			for left, right := 0, len(result.Snapshot.Players)-1; left < right; left, right = left+1, right-1 {
				result.Snapshot.Players[left], result.Snapshot.Players[right] = result.Snapshot.Players[right], result.Snapshot.Players[left]
			}
		}},
		{"equipment-charge", "ordinary_charge_recovery", func(_ int, result *game.Result) { result.State.Players[0].Equipment.AvailableOrdinaryBombs++ }},
		{"double-intent", "gold_pickup_replay", func(step int, result *game.Result) {
			if step == 0 && len(result.Intents) != 0 {
				result.Intents = append(result.Intents, result.Intents[0])
			}
		}},
		{"nested-smoke-receipt", "smoke_and_chameleon", func(step int, result *game.Result) {
			if step != 1 {
				return
			}
			for index := range result.State.Players[0].Equipment.Actions {
				if result.State.Players[0].Equipment.Actions[index].ActionID == "r1-smoke" {
					result.State.Players[0].Equipment.Actions[index].Result.Kind = equipment.AppliedChameleon
				}
			}
		}},
		{"pickup-tie-winner", "gold_pickup_replay", func(step int, result *game.Result) {
			if step == 1 && len(result.State.Pickups.Receipts) != 0 {
				result.State.Pickups.Receipts[0].Event.TieWinnerID = "boris"
			}
		}},
	}
	for _, control := range controls {
		t.Run(control.name, func(t *testing.T) {
			scenario, ok := byID[control.scenario]
			if !ok {
				t.Fatalf("missing control scenario %q", control.scenario)
			}
			want := map[string][]r1Observation{scenario.ID: golden.Outputs[scenario.ID]}
			if baseline := map[string][]r1Observation{scenario.ID: r1RunScenario(t, scenario)}; !r1Equal(baseline, want) {
				t.Fatal("negative control has no matching unmutated baseline")
			}
			got := map[string][]r1Observation{scenario.ID: r1RunScenarioWithMutation(t, scenario, control.mutate)}
			if r1Equal(got, want) {
				t.Fatalf("golden accepted real result defect %q", control.name)
			}
		})
	}
}

func r1Equal(got, want map[string][]r1Observation) bool { return reflect.DeepEqual(got, want) }

func r1RunScenario(t *testing.T, scenario r1Scenario) []r1Observation {
	return r1RunScenarioWithMutation(t, scenario, nil)
}

func r1RunScenarioWithMutation(t *testing.T, scenario r1Scenario, mutate func(step int, result *game.Result)) []r1Observation {
	t.Helper()
	initials := loadR1Initials(t)
	initial, ok := initials.Initials[scenario.Initial]
	if !ok {
		t.Fatalf("%s initial %q is missing", scenario.ID, scenario.Initial)
	}
	if initial.Map.Seed != scenario.Seed {
		t.Fatalf("%s scenario seed=%d initial seed=%d", scenario.ID, scenario.Seed, initial.Map.Seed)
	}
	state := r1StateFromInitial(t, initial)
	got := make([]r1Observation, 0, len(scenario.Requests))
	for index, request := range scenario.Requests {
		result, err := game.Step(r1Request(state, request))
		if actual := ""; err != nil {
			actual = err.Error()
			if request.ExpectedError != actual {
				t.Fatalf("%s step %d error=%q expected=%q", scenario.ID, index, actual, request.ExpectedError)
			}
		} else if request.ExpectedError != "" {
			t.Fatalf("%s step %d error=nil expected=%q", scenario.ID, index, request.ExpectedError)
		}
		if err == nil {
			assertR1PublicProjection(t, scenario.ID, index, result)
		}
		if mutate != nil && err == nil {
			mutate(index, &result)
		}
		if err == nil {
			assertR1SnapshotPrivacy(t, scenario.ID, index, result.Snapshot)
		}
		got = append(got, normalizeR1(result, err))
		if err == nil {
			state = result.State
		}
	}
	return got
}

// Client-visible facts must agree with the authoritative result, independent
// of which internal representation the model refactor chooses. Check this
// before deliberate result corruption in the negative controls.
func assertR1PublicProjection(t *testing.T, scenario string, step int, result game.Result) {
	t.Helper()
	state, snapshot := result.State, result.Snapshot
	if snapshot.AtUS != state.NowUS || !slices.Equal(snapshot.Bombs, state.Bombs.Bombs) || !reflect.DeepEqual(snapshot.Round, state.Round) {
		t.Fatalf("%s step %d public time/bombs/round disagree with state", scenario, step)
	}
	if !reflect.DeepEqual(snapshot.Map, state.Map.PublicSnapshot()) {
		t.Fatalf("%s step %d public map differs from the map's public view", scenario, step)
	}
	publicSmoke, err := smoke.PublicSnapshot(state.Smoke)
	if err != nil || !reflect.DeepEqual(snapshot.Smoke, publicSmoke) {
		t.Fatalf("%s step %d public smoke differs from the smoke's public view", scenario, step)
	}
	if len(snapshot.Fires) != len(state.Fires) {
		t.Fatalf("%s step %d public fire count differs", scenario, step)
	}
	seen := map[string]bool{}
	for _, public := range snapshot.Fires {
		matched := false
		for _, fire := range state.Fires {
			if public.ID == fire.ID && public.Kind == mapstate.EffectFire && slices.Equal(public.Cells, fire.Cells) && !seen[public.ID] {
				matched = true
				seen[public.ID] = true
				break
			}
		}
		if !matched {
			t.Fatalf("%s step %d public fire %q differs from state", scenario, step, public.ID)
		}
	}
}

func assertR1SnapshotPrivacy(t *testing.T, scenario string, step int, snapshot game.Snapshot) {
	t.Helper()
	for _, cell := range snapshot.Map.Cells {
		if cell.Kind == mapstate.CellCrate && cell.Bonus != "" {
			t.Fatalf("%s step %d leaked hidden crate bonus at %#v", scenario, step, cell.Cell)
		}
	}
}

func r1Request(state game.World, record r1RequestRecord) game.Request {
	request := game.Request{State: state, UntilUS: record.UntilUS, ReportCommandRejections: true}
	for _, command := range record.Commands {
		request.Commands = append(request.Commands, r1Command(command))
	}
	for _, tie := range record.TieDraws {
		request.TieDraws = append(request.TieDraws, game.TieDraw{SubjectID: tie.Subject, Value: tie.Value})
	}
	for _, timeout := range record.Timeouts {
		request.External.SessionTimeouts = append(request.External.SessionTimeouts, game.SessionTimeout{PlayerID: timeout.Player, AtUS: timeout.AtUS})
	}
	for _, leave := range record.Leaves {
		request.External.VoluntaryLeaves = append(request.External.VoluntaryLeaves, game.VoluntaryLeave{PlayerID: leave.Player, AtUS: leave.AtUS})
	}
	return request
}

func r1Command(record r1CommandRecord) game.Command {
	command := game.Command{ID: record.ID, AtUS: record.AtUS, PlayerID: record.Player}
	switch record.Kind {
	case "move":
		direction := map[string]geometry.Direction{"up": geometry.Up, "down": geometry.Down, "left": geometry.Left, "right": geometry.Right}[record.Direction]
		command.Move = &game.MoveCommand{Action: movement.InputAction{Direction: direction, Pressed: record.Pressed == "press"}}
	case "place_bomb":
		command.PlaceBomb = &game.PlaceBombCommand{BombID: bomb.BombID(record.BombID), TargetCell: *record.Cell}
	case "use_item":
		command.Use = &equipment.UseRequest{MatchID: "match-1", OwnerID: equipment.OwnerID(record.Player), ActionID: equipment.ActionID(record.ID), Item: equipment.ItemCode(record.Item), AtUS: record.AtUS}
	case "select_item":
		command.Select = &equipment.SelectRequest{MatchID: "match-1", OwnerID: equipment.OwnerID(record.Player), ActionID: equipment.ActionID(record.ID), Item: equipment.ItemCode(record.Item)}
	default:
		panic("unknown R1 command kind " + record.Kind)
	}
	return command
}

func r1StateFromInitial(t *testing.T, initial r1Initial) game.World {
	t.Helper()
	if initial.NowUS < 0 || len(initial.Players) < 2 || len(initial.Players) > 4 || initial.Map.Code == "" || initial.Map.Seed == 0 || len(initial.Map.Rows) == 0 || len(initial.Map.Spawns) < len(initial.Players) {
		t.Fatalf("invalid R1 initial=%#v", initial)
	}
	arena := catalog.Arena{Code: initial.Map.Code, LocationCode: "fields", Width: len(initial.Map.Rows[0]), Height: len(initial.Map.Rows), Rows: append([]string(nil), initial.Map.Rows...), Spawns: append([]catalog.Cell(nil), initial.Map.Spawns...), HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}}
	grid, err := mapstate.New(mapstate.Config{Arena: arena, Participants: len(initial.Players), Seed: initial.Map.Seed})
	if err != nil {
		t.Fatal(err)
	}
	for _, reveal := range initial.Map.Reveals {
		if reveal.ID == "" || reveal.Bonus == "" {
			t.Fatalf("invalid reveal=%#v", reveal)
		}
		if err := grid.StartDestruction(reveal.Cell, reveal.ID); err != nil {
			t.Fatal(err)
		}
		opened, err := grid.CompleteDestruction(reveal.Cell, reveal.ID)
		if err != nil || !opened || mapCell(t, grid.PublicSnapshot(), reveal.Cell).Bonus != reveal.Bonus {
			t.Fatalf("reveal=%#v opened=%v err=%v", reveal, opened, err)
		}
	}
	state := game.World{Scope: game.Scope{MatchID: "match-1", RoundID: "round-1"}, Rewards: initial.Rewards, NowUS: initial.NowUS, Map: grid, Bombs: game.BombState{Active: true}, Mines: mine.State{Active: true}, Smoke: smoke.State{MatchActive: true, NowUS: initial.NowUS}, Pickups: game.PickupState{Active: true}, Spiral: game.SpiralProgress{Config: spiral.Config{WidthCells: int64(arena.Width), HeightCells: int64(arena.Height)}, AdvancedUS: initial.NowUS}, Round: round.State{Result: round.Result{Status: round.InProgress}}}
	for _, player := range initial.Players {
		if player.ID == "" || player.MaxHP < 1 || player.Capacity < 0 || player.Charges < 0 || player.Range < 1 || player.Speed < 1 {
			t.Fatalf("invalid R1 player=%#v", player)
		}
		equipmentState := equipment.State{MatchID: "match-1", OwnerID: equipment.OwnerID(player.ID), Active: true, Hero: equipment.Hero{Health: player.HP, MaxHealth: player.MaxHP, Alive: player.Alive, InvulnerableUntilUS: player.InvulnerableUntilUS}, OrdinaryBombCapacity: player.Capacity, AvailableOrdinaryBombs: player.Charges, BaseBombRangeCells: player.Range, SpeedMilliCellsPerSecond: player.Speed, SelectedItem: player.Selected, RemainingUses: append([]equipment.ItemUses(nil), player.Remaining...)}
		for _, effect := range player.Effects {
			equipmentState.Effects = append(equipmentState.Effects, equipment.Effect{Item: effect.Item, StartedAtUS: effect.FromUS, ExpiresAtUS: effect.ToUS})
		}
		state.Players = append(state.Players, game.Player{ID: player.ID, Movement: movement.State{Position: player.Position, Held: append([]geometry.Direction(nil), player.Held...), Carry: player.Carry, EscapeCells: append([]geometry.Cell(nil), player.EscapeCells...)}, Equipment: equipmentState, PowerBonusCells: player.Power})
		state.Round.Participants = append(state.Round.Participants, round.Participant{ID: player.ID, Status: round.Alive})
	}
	for _, item := range initial.Mines {
		state.Mines.Mines = append(state.Mines.Mines, mine.Mine{ID: item.ID, OwnerID: item.Owner, Cell: item.Cell, PlacedAtUS: item.PlacedUS})
	}
	for _, item := range initial.Dynamites {
		state.Dynamites = append(state.Dynamites, game.Dynamite{ID: item.ID, OwnerID: item.Owner, Cell: item.Cell, PlacedAtUS: item.PlacedUS, Weapon: equipment.DynamiteResult{Damage: item.Damage, BaseRangeCells: item.Range, FuseUS: 2_000_000, FireDurationUS: 1_500_000}})
	}
	for _, item := range initial.Fires {
		state.Fires = append(state.Fires, game.ActiveFire{ID: item.ID, SourceID: item.Source, Kind: item.Kind, Damage: item.Damage, Cells: append([]geometry.Cell(nil), item.Cells...), ExpiresAtUS: item.ExpiresUS})
		if err := grid.StartEffect(mapstate.Effect{ID: item.ID, Kind: mapstate.EffectFire, Cells: append([]geometry.Cell(nil), item.Cells...), EndsAtUS: item.ExpiresUS}); err != nil {
			t.Fatal(err)
		}
	}
	state.Smoke.Areas = append(state.Smoke.Areas, toSmokeAreas(initial.Smoke)...)
	for _, item := range initial.Bonuses {
		state.Pickups.Bonuses = append(state.Pickups.Bonuses, pickup.Bonus{ID: pickup.BonusID(item.ID), Kind: item.Kind, Cell: item.Cell, GoldAmount: item.Gold})
	}
	return state
}

func toSmokeAreas(values []r1Smoke) []smoke.Area {
	out := make([]smoke.Area, 0, len(values))
	for _, value := range values {
		out = append(out, smoke.Area{ID: smoke.EffectID(value.ID), Origin: value.Origin, StartsAtUS: value.FromUS, ExpiresAtUS: value.ToUS})
	}
	return out
}

func normalizeR1(result game.Result, err error) r1Observation {
	state := result.State
	obs := r1Observation{AtUS: state.NowUS}
	if err != nil {
		obs.Error = err.Error()
	}
	for _, public := range result.Snapshot.Players {
		movementState := movement.State{}
		for _, player := range state.Players {
			if player.ID == public.ID {
				movementState = player.Movement
				break
			}
		}
		obs.Players = append(obs.Players, r1Player{ID: public.ID, Position: public.Position, HP: public.Health, MaxHP: public.MaxHealth, Alive: public.Alive, InvulnUS: public.InvulnerableUntilUS, Charges: public.OrdinaryCharges, Capacity: public.OrdinaryCapacity, Power: public.OrdinaryPowerCells, Speed: public.SpeedMilliCellsPerSecond, Carry: movementState.Carry, Held: append([]geometry.Direction(nil), movementState.Held...), EscapeCells: append([]geometry.Cell(nil), movementState.EscapeCells...)})
	}
	for _, player := range state.Players {
		item := player.Equipment
		entry := r1Item{Player: string(item.OwnerID), Selected: item.SelectedItem, Charges: item.AvailableOrdinaryBombs, Capacity: item.OrdinaryBombCapacity, Range: item.BaseBombRangeCells, Speed: item.SpeedMilliCellsPerSecond, Remaining: append([]equipment.ItemUses(nil), item.RemainingUses...)}
		for _, effect := range item.Effects {
			entry.Effects = append(entry.Effects, r1Effect{Item: effect.Item, FromUS: effect.StartedAtUS, ToUS: effect.ExpiresAtUS})
		}
		for _, action := range item.Actions {
			entry.Actions = append(entry.Actions, r1Action{ID: string(action.ActionID), Item: action.Item, AtUS: action.AtUS, Select: action.Select, Result: r1ActionResult{ActionID: string(action.Result.ActionID), Item: action.Result.Item, Kind: action.Result.Kind, Dynamite: r1DynamiteWeapon{Damage: action.Result.Dynamite.Damage, Range: action.Result.Dynamite.BaseRangeCells, FuseUS: action.Result.Dynamite.FuseUS, FireDurationUS: action.Result.Dynamite.FireDurationUS}, Healing: action.Result.Healing, Effect: r1Effect{Item: action.Result.Effect.Item, FromUS: action.Result.Effect.StartedAtUS, ToUS: action.Result.Effect.ExpiresAtUS}}})
		}
		obs.Items = append(obs.Items, entry)
	}
	for _, placed := range state.Bombs.Bombs {
		obs.Bombs = append(obs.Bombs, r1Bomb{ID: string(placed.ID), Owner: string(placed.OwnerID), Cell: placed.Cell, PlacedUS: placed.PlacedAtUS})
	}
	for _, placed := range state.Mines.Mines {
		obs.Mines = append(obs.Mines, r1Mine{ID: string(placed.ID), Owner: string(placed.OwnerID), Cell: placed.Cell, PlacedUS: placed.PlacedAtUS})
	}
	for _, placed := range state.Dynamites {
		obs.Dynamites = append(obs.Dynamites, r1Dynamite{ID: placed.ID, Owner: placed.OwnerID, Cell: placed.Cell, PlacedUS: placed.PlacedAtUS, Damage: placed.Weapon.Damage, Range: placed.Weapon.BaseRangeCells})
	}
	for _, area := range result.Snapshot.Smoke.Areas {
		obs.Smoke = append(obs.Smoke, r1Smoke{ID: string(area.ID), Origin: area.Origin, FromUS: area.StartsAtUS, ToUS: area.ExpiresAtUS})
	}
	obs.Map = normalizeR1Map(result.Snapshot.Map)
	obs.Outcome = r1Outcome{Status: state.Round.Result.Status, Winner: state.Round.Result.WinnerID}
	for _, participant := range state.Round.Participants {
		obs.Outcome.Participants = append(obs.Outcome.Participants, r1Participant{ID: participant.ID, Status: participant.Status, Place: participant.Place, XP: participant.AwardedXP, Refund: participant.EnergyRefund, Cause: participant.EliminationCause})
	}
	for _, intent := range result.Intents {
		obs.Intents = append(obs.Intents, r1Intent{ID: intent.ID, Player: intent.PlayerID, Kind: intent.Kind, Amount: intent.Amount})
	}
	for _, delta := range result.PickupDeltas {
		obs.Pickups = append(obs.Pickups, r1Pickup{Player: delta.PlayerID, Capacity: delta.Capacity, Power: delta.PowerCells, Speed: delta.SpeedMilliCellsPerSecond, Health: delta.HealedHealth, Gold: delta.Gold})
	}
	for _, rejected := range result.Rejections {
		obs.Rejected = append(obs.Rejected, r1Rejection{Command: rejected.CommandID, Player: rejected.PlayerID, Reason: rejected.Reason})
	}
	for _, receipt := range state.Pickups.Receipts {
		entry := r1PickupReceipt{EventID: string(receipt.Event.ID), BonusID: string(receipt.Event.BonusID), Outcome: string(receipt.Outcome.Kind), Recipient: string(receipt.Outcome.RecipientID), Replayed: receipt.Outcome.Replayed, TieWinner: string(receipt.Event.TieWinnerID)}
		for _, value := range receipt.Event.Entries {
			entry.Entries = append(entry.Entries, r1PickupEntry{Player: string(value.PlayerID), AtUS: value.AtUS})
		}
		obs.Receipts = append(obs.Receipts, entry)
	}
	return obs
}

func normalizeR1Map(snapshot mapstate.PublicSnapshot) r1Map {
	parts := make([]string, 0, len(snapshot.Cells))
	for _, cell := range snapshot.Cells {
		parts = append(parts, fmt.Sprintf("%d,%d:%s:%s", cell.Cell.Row, cell.Cell.Col, cell.Kind, cell.Bonus))
	}
	result := r1Map{Cells: strings.Join(parts, "|")}
	for _, effect := range snapshot.Effects {
		result.Special = append(result.Special, r1MapSpecial{Kind: string(effect.Kind), Cells: append([]geometry.Cell(nil), effect.Cells...)})
	}
	return result
}

func loadR1Manifest(t *testing.T) r1ScenarioManifest {
	t.Helper()
	var value r1ScenarioManifest
	readR1JSON(t, "r1-world-scenarios.json", &value)
	return value
}
func loadR1Golden(t *testing.T) r1Baseline {
	t.Helper()
	var value r1Baseline
	readR1JSON(t, "r1-world-baseline.json", &value)
	return value
}
func loadR1Initials(t *testing.T) r1InitialManifest {
	t.Helper()
	var value r1InitialManifest
	readR1JSON(t, "r1-world-initial-v3.json", &value)
	if value.Version != "server-refactor-r1/initial-v3" || value.TimeUnit != "match-relative integer microseconds" {
		t.Fatalf("R1 initial identity=%q/%q", value.Version, value.TimeUnit)
	}
	return value
}

func readR1JSON(t *testing.T, name string, target any) {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "server-refactor", name))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(contents)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Fatalf("%s has trailing JSON value: %v", name, err)
	}
}

var r1BenchmarkResult game.Result

// BenchmarkWorldStep is the pre-R5 allocation/time anchor.  Each iteration
// starts with the same legal state at t=0, so no round terminal, wall-clock,
// accumulating command receipt, or prior iteration affects the measurement.
func BenchmarkWorldStep(b *testing.B) {
	for _, players := range []int{2, 4} {
		for _, moving := range []bool{false, true} {
			name := fmt.Sprintf("%dp_%s", players, map[bool]string{false: "idle", true: "movement"}[moving])
			b.Run(name, func(b *testing.B) {
				state := r1BenchmarkState(b, players)
				request := game.Request{State: state, UntilUS: 25_000}
				if moving {
					for _, player := range state.Players {
						request.Commands = append(request.Commands, game.Command{ID: "bench-" + player.ID, AtUS: 0, PlayerID: player.ID, Move: &game.MoveCommand{Action: movement.InputAction{Direction: geometry.Right, Pressed: true}}})
					}
				}
				b.ReportAllocs()
				b.ResetTimer()
				for index := 0; index < b.N; index++ {
					var err error
					r1BenchmarkResult, err = game.Step(request)
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func r1BenchmarkState(b *testing.B, players int) game.World {
	b.Helper()
	ids := []string{"anna", "boris"}
	positions := []geometry.Point{{}, {X: 80_000}}
	if players == 4 {
		ids = append(ids, "carla", "daria")
		positions = append(positions, geometry.Point{X: 120_000}, geometry.Point{X: 160_000, Y: 160_000})
	}
	state := game.World{
		Scope: game.Scope{MatchID: "bench-match", RoundID: "bench-round"}, Rewards: canonicalRewards(0), Map: r1MapStateBenchmark(b, players),
		Bombs: game.BombState{Active: true}, Pickups: game.PickupState{Active: true}, Mines: mine.State{Active: true}, Smoke: smoke.State{MatchActive: true},
		Spiral: game.SpiralProgress{Config: spiral.Config{WidthCells: 9, HeightCells: 5}}, Round: round.State{Result: round.Result{Status: round.InProgress}},
	}
	for index, id := range ids {
		gear := r1BenchmarkEquipment(b, id)
		position := positions[index]
		state.Players = append(state.Players, game.Player{ID: id, Movement: movement.State{Position: position}, Equipment: gear})
		state.Round.Participants = append(state.Round.Participants, round.Participant{ID: id, Status: round.Alive})
	}
	return state
}

func r1BenchmarkEquipment(b *testing.B, owner string) equipment.State {
	b.Helper()
	state, err := equipment.StartMatch("bench-match", equipment.Profile{OwnerID: equipment.OwnerID(owner), Character: equipment.CharacterStats{Code: "joe", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500}, SelectedItem: equipment.SmallMedkit, OwnedUses: []equipment.ItemUses{{Item: equipment.SmallMedkit, Uses: 1}}})
	if err != nil {
		b.Fatal(err)
	}
	return state
}

func r1MapStateBenchmark(b *testing.B, players int) *mapstate.State {
	b.Helper()
	arena := catalog.Arena{Code: "r1-benchmark", LocationCode: "fields", Width: 9, Height: 5, Rows: []string{"....+++++", "+++++++++", "+++++++++", "+++++++++", "++++....."}, Spawns: []catalog.Cell{{Column: 0, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}, {Column: 4, Row: 4}}, HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5}}
	state, err := mapstate.New(mapstate.Config{Arena: arena, Participants: players, Seed: 97})
	if err != nil {
		b.Fatal(err)
	}
	return state
}

// Only the historical multi-type scenario changes under D97. This expectation
// is derived from the rule, not captured from the new engine. All other 12
// scenarios and every non-equipment field keep the exact historical oracle.
func r1SingleItemExpected(old r1Baseline) r1Baseline {
	observations := old.Outputs["smoke_and_chameleon"]
	for step := 1; step < len(observations); step++ {
		observations[step].Items[0] = observations[0].Items[0]
		commands := []string{"r1-use-camo"}
		if step == 1 {
			commands = []string{"r1-select-camo", "r1-use-camo"}
		}
		observations[step].Rejected = nil
		for _, command := range commands {
			observations[step].Rejected = append(observations[step].Rejected, r1Rejection{Command: command, Player: "anna", Reason: equipment.ErrNotEquipped.Error()})
		}
	}
	return old
}

// The original fuse and charge recovery scenario now has two additional stub
// hits on crates beside an open north-west corridor. Its other observations
// and the historical capture are retained.
func currentRulesExpected(old r1Baseline) r1Baseline {
	observations := old.Outputs["dynamite_and_charge_recovery"]
	for step := range observations {
		for index := range observations[step].Dynamites {
			observations[step].Dynamites[index].Range = 7
		}
		for index := range observations[step].Items[0].Actions {
			observations[step].Items[0].Actions[index].Result.Dynamite.Range = 7
		}
	}
	observations[1].Map.Special[0].Cells = []geometry.Cell{
		{}, {Col: 1}, {Col: 2}, {Col: 3}, {Col: 4}, {Row: 1}, {Col: 3, Row: 1},
		{Row: 2}, {Row: 3}, {Col: 1, Row: 3}, {Row: 4},
	}
	return old
}
