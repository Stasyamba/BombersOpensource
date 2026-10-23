package game_test

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

const r1GeneratedVersion = "server-refactor-r1/generated-pcg-v1"
const r1GeneratedSource = "4f44250c7f550bf45d6239e776f308b3e1ac2a60"

type r1GeneratedCases struct {
	Version     string            `json:"version"`
	BaselineSHA string            `json:"baseline_sha"`
	Cases       []r1GeneratedCase `json:"cases"`
}

type r1GeneratedCase struct {
	Seed       uint64            `json:"seed"`
	Players    int               `json:"players"`
	NearSpiral bool              `json:"near_spiral"`
	Initial    r1Initial         `json:"initial"`
	Requests   []r1RequestRecord `json:"requests"`
}

func (scenario r1GeneratedCase) name() string {
	return fmt.Sprintf("seed_%d_%dp_spiral_%t", scenario.Seed, scenario.Players, scenario.NearSpiral)
}

type r1GeneratedGolden struct {
	Version     string                              `json:"version"`
	BaselineSHA string                              `json:"baseline_sha"`
	Outputs     map[string][]r1GeneratedObservation `json:"outputs"`
}

type r1GeneratedObservation struct {
	World r1Observation `json:"world"`
	// The immutable public DTO is frozen independently of the internal state.
	// Strict JSON decoding rejects loss/renaming of even a zero-valued field.
	Snapshot         game.Snapshot            `json:"public_snapshot"`
	MovementComplete bool                     `json:"movement_complete"`
	Movement         []r1GeneratedSegment     `json:"movement"`
	Fires            []r1GeneratedFire        `json:"fires"`
	Destructions     []r1GeneratedDestruction `json:"destructions"`
	RemainingBonuses []r1InitialBonus         `json:"remaining_bonuses"`
	Eliminations     []r1GeneratedElimination `json:"eliminations"`
	DamageThroughUS  int64                    `json:"damage_through_us"`
	DamageApplied    bool                     `json:"damage_applied"`
	SpiralThroughUS  int64                    `json:"spiral_through_us"`
}

type r1GeneratedFire struct {
	ID        string          `json:"id"`
	Source    string          `json:"source"`
	Origin    geometry.Cell   `json:"origin"`
	Kind      string          `json:"kind"`
	Damage    int             `json:"damage"`
	Cells     []geometry.Cell `json:"cells"`
	ExpiresUS int64           `json:"expires_at_us"`
}

type r1GeneratedDestruction struct {
	ID        string        `json:"id"`
	Cell      geometry.Cell `json:"cell"`
	Sources   []string      `json:"sources"`
	ExpiresUS int64         `json:"expires_at_us"`
}

type r1GeneratedElimination struct {
	Player string            `json:"player"`
	Batch  string            `json:"batch"`
	Loot   []r1GeneratedLoot `json:"loot"`
}

type r1GeneratedLoot struct {
	Kind   string `json:"kind"`
	Amount int64  `json:"amount"`
}

type r1GeneratedSegment struct {
	Player string         `json:"player"`
	FromUS int64          `json:"from_us"`
	ToUS   int64          `json:"to_us"`
	From   geometry.Point `json:"from"`
	To     geometry.Point `json:"to"`
}

// The archived R1 inputs/oracle remain immutable. D97 keeps the same selected
// type throughout a trace. Foreign item requests are adversarial input: they
// must be rejected and have exactly the same world outcome as omitting them.
func TestD97GeneratedFrozenTypeHasNoForeignItemSideEffects(t *testing.T) {
	manifest, golden := loadR1Generated(t)
	if len(manifest.Cases) != 12 || len(golden.Outputs) != 12 {
		t.Fatal("historical coverage changed")
	}
	rejected := 0
	for _, old := range manifest.Cases {
		t.Run(old.name(), func(t *testing.T) {
			if !reflect.DeepEqual(old, generateR1Sequence(old.Seed, old.Players, old.NearSpiral)) {
				t.Fatal("historical seed/input drift")
			}
			scenario, first := d97GeneratedInputs(old, false)
			without, _ := d97GeneratedInputs(old, true)
			actual, reference := runR1Generated(t, scenario), runR1Generated(t, without)
			if first < 0 {
				t.Fatal("generated case did not exercise foreign items")
			}
			if firstR1GeneratedDifference(actual[:first], golden.Outputs[old.name()][:first]) >= 0 {
				t.Fatal("pre-D97 prefix changed historical physics")
			}
			for step := range actual {
				foreign := map[string]bool{}
				for _, command := range scenario.Requests[step].Commands {
					if d97ForeignItem(scenario.Initial, command) {
						foreign[command.ID] = true
					}
				}
				kept := []r1Rejection(nil)
				for _, failure := range actual[step].World.Rejected {
					if foreign[failure.Command] {
						if failure.Reason == "" {
							t.Fatal("empty rejection")
						}
						delete(foreign, failure.Command)
						rejected++
					} else {
						kept = append(kept, failure)
					}
				}
				if len(foreign) > 0 {
					t.Fatalf("step%d foreign commands not explicitly rejected: %v", step, foreign)
				}
				actual[step].World.Rejected = kept
			}
			if index := firstR1GeneratedDifference(actual, reference); index >= 0 {
				t.Fatalf("step%d foreign item changed state/public/movement/fire/pickup/outcome", index)
			}
			t.Logf("D97 first intentional old-oracle difference seed%d step%d; remaining576-observation coverage is paired no-side-effect, not a recaptured golden", old.Seed, first)
		})
	}
	if rejected < 100 {
		t.Fatal("foreign-item rejection coverage lost", rejected)
	}
}

// Only a formerly accepted replay of a now-forbidden item needs a new current
// timestamp. D97 never accepted that action, so it is not a valid past receipt.
// This deterministic input adaptation does not consult the engine output.
func d97GeneratedInputs(old r1GeneratedCase, omitForeign bool) (r1GeneratedCase, int) {
	raw, _ := json.Marshal(old)
	var next r1GeneratedCase
	_ = json.Unmarshal(raw, &next)
	now, first := next.Initial.NowUS, -1
	for step := range next.Requests {
		commands := []r1CommandRecord(nil)
		for _, command := range next.Requests[step].Commands {
			if d97ForeignItem(next.Initial, command) {
				if first < 0 {
					first = step
				}
				if omitForeign {
					continue
				}
				if command.AtUS < now {
					command.AtUS = now + 1
				}
			}
			commands = append(commands, command)
		}
		next.Requests[step].Commands = commands
		now = next.Requests[step].UntilUS
	}
	return next, first
}
func d97ForeignItem(initial r1Initial, command r1CommandRecord) bool {
	if command.Kind != "use_item" && command.Kind != "select_item" {
		return false
	}
	for _, player := range initial.Players {
		if player.ID == command.Player {
			return string(player.Selected) != command.Item
		}
	}
	return false
}

func TestD97GeneratedSequenceRejectsChangedInput(t *testing.T) {
	manifest, _ := loadR1Generated(t)
	scenario, _ := d97GeneratedInputs(manifest.Cases[0], false)
	expected := runR1Generated(t, scenario)
	// Keep the seed, timeline, IDs, and all other commands. Suppressing the
	// first real movement input must change the actual old-engine result and
	// the earliest failing prefix, rather than just perturbing expected JSON.
	changed := false
	for index := range scenario.Requests[0].Commands {
		command := &scenario.Requests[0].Commands[index]
		if command.Player == "anna" && command.Kind == "move" {
			command.Pressed = "release"
			changed = true
			break
		}
	}
	if !changed {
		t.Fatal("generated movement control has no command")
	}
	if firstR1GeneratedDifference(runR1Generated(t, scenario), expected) != 0 {
		t.Fatal("generated oracle failed to isolate changed real movement at the first prefix")
	}
}

func TestD97GeneratedSequenceRejectsRealResultDefects(t *testing.T) {
	manifest, _ := loadR1Generated(t)
	scenario, _ := d97GeneratedInputs(manifest.Cases[0], false)
	expected := runR1Generated(t, scenario)
	for _, defect := range []string{"fire-expiry", "movement-completeness", "public-bombs", "public-round", "public-fires", "public-time"} {
		t.Run(defect, func(t *testing.T) {
			changed := false
			actual := runR1GeneratedWithMutation(t, scenario, func(result *game.Result) {
				switch defect {
				case "fire-expiry":
					if len(result.State.Fires) > 0 {
						result.State.Fires = append([]game.ActiveFire(nil), result.State.Fires...)
						result.State.Fires[0].ExpiresAtUS++
						changed = true
					}
				case "movement-completeness":
					if len(result.AppliedMovement.Segments) > 0 && result.AppliedMovement.Complete {
						result.AppliedMovement.Complete = false
						changed = true
					}
				case "public-bombs":
					if len(result.Snapshot.Bombs) > 0 {
						result.Snapshot.Bombs = nil
						changed = true
					}
				case "public-round":
					result.Snapshot.Round.Result.WinnerID = "not-a-player"
					changed = true
				case "public-fires":
					if len(result.Snapshot.Fires) > 0 {
						result.Snapshot.Fires = nil
						changed = true
					}
				case "public-time":
					result.Snapshot.AtUS++
					changed = true
				}
			})
			if !changed || firstR1GeneratedDifference(actual, expected) < 0 {
				t.Fatal("generated oracle accepted a defect in a real engine result")
			}
		})
	}
}

func firstR1GeneratedDifference(actual, expected []r1GeneratedObservation) int {
	for index := 0; index < min(len(actual), len(expected)); index++ {
		if !reflect.DeepEqual(actual[index], expected[index]) {
			return index
		}
	}
	if len(actual) != len(expected) {
		return min(len(actual), len(expected))
	}
	return -1
}

func loadR1Generated(t *testing.T) (r1GeneratedCases, r1GeneratedGolden) {
	t.Helper()
	var manifest r1GeneratedCases
	readR1JSON(t, "generated-world-inputs-v1.json", &manifest)
	file, err := os.Open(filepath.Join(repositoryRoot(t), "tests/fixtures/server-refactor/generated-world-golden-v1.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = compressed.Close() }()
	var golden r1GeneratedGolden
	decoder := json.NewDecoder(io.LimitReader(compressed, 32<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&golden); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		t.Fatalf("generated golden has trailing/invalid data: %v", err)
	}
	if manifest.Version != r1GeneratedVersion || golden.Version != manifest.Version || manifest.BaselineSHA != r1GeneratedSource || golden.BaselineSHA != manifest.BaselineSHA {
		t.Fatal("generated oracle identity differs from frozen old engine")
	}
	return manifest, golden
}

func runR1Generated(t *testing.T, scenario r1GeneratedCase) []r1GeneratedObservation {
	t.Helper()
	return runR1GeneratedWithMutation(t, scenario, nil)
}

func runR1GeneratedWithMutation(t *testing.T, scenario r1GeneratedCase, mutate func(*game.Result)) []r1GeneratedObservation {
	t.Helper()
	state := r1StateFromInitial(t, scenario.Initial)
	observations := make([]r1GeneratedObservation, 0, len(scenario.Requests))
	for index, request := range scenario.Requests {
		result, err := game.Step(r1Request(state, request))
		if err != nil {
			t.Fatalf("seed=%d step=%d at=%d unexpected error: %v; fires=%+v request=%+v", scenario.Seed, index, state.NowUS, err, state.Fires, request)
		}
		next := result.State
		if mutate != nil {
			mutate(&result)
		}
		assertR1SnapshotPrivacy(t, scenario.name(), index, result.Snapshot)
		observation := r1GeneratedObservation{World: normalizeR1(result, nil), Snapshot: result.Snapshot, MovementComplete: result.AppliedMovement.Complete}
		observation.DamageThroughUS, observation.DamageApplied = result.State.Damage.AppliedThroughUS, result.State.Damage.HasAppliedMoment
		observation.SpiralThroughUS = result.State.Spiral.AdvancedUS
		for _, fire := range result.State.Fires {
			observation.Fires = append(observation.Fires, r1GeneratedFire{ID: fire.ID, Source: fire.SourceID, Origin: fire.Origin, Kind: fire.Kind, Damage: fire.Damage, Cells: append([]geometry.Cell(nil), fire.Cells...), ExpiresUS: fire.ExpiresAtUS})
		}
		for _, destruction := range result.State.PendingDestructions {
			observation.Destructions = append(observation.Destructions, r1GeneratedDestruction{ID: destruction.ID, Cell: destruction.Cell, Sources: append([]string(nil), destruction.SourceIDs...), ExpiresUS: destruction.ExpiresAtUS})
		}
		for _, bonus := range result.State.Pickups.Bonuses {
			observation.RemainingBonuses = append(observation.RemainingBonuses, r1InitialBonus{ID: string(bonus.ID), Kind: bonus.Kind, Cell: bonus.Cell, Gold: bonus.GoldAmount})
		}
		for _, participant := range result.State.Round.Participants {
			elimination := r1GeneratedElimination{Player: participant.ID, Batch: participant.EliminationBatchID}
			for _, loot := range participant.ConfirmedLoot {
				elimination.Loot = append(elimination.Loot, r1GeneratedLoot{Kind: loot.Kind, Amount: loot.Amount})
			}
			observation.Eliminations = append(observation.Eliminations, elimination)
		}
		for _, segment := range result.AppliedMovement.Segments {
			observation.Movement = append(observation.Movement, r1GeneratedSegment{Player: segment.PlayerID, FromUS: segment.FromUS, ToUS: segment.ToUS, From: segment.From, To: segment.To})
		}
		observations = append(observations, observation)
		state = next
	}
	return observations
}

func generateR1Sequence(seed uint64, players int, nearSpiral bool) r1GeneratedCase {
	random := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	spawns := []catalog.Cell{{Column: 0, Row: 0}, {Column: 0, Row: 10}, {Column: 16, Row: 0}, {Column: 16, Row: 10}}
	initial := r1Initial{Map: r1InitialMap{Code: "r1-generated-fields", Seed: seed, Spawns: spawns,
		Rows: []string{"..+.#++.#.++#.+..", ".+#+.##+.+##.+#+.", "+#+#++#.#.#++#+#+", "+#.##+.+++.+##+#+", ".#+##.#####.##+#.", "+....+.+.+.+....+", ".#+##.#####.##+#.", "+#.##+.+++.+##+#+", "+#+#++#.#.#++#+#+", ".+#+.##+.+##.+#+.", "..+.#++.#.++#.+.."}},
		Rewards: catalog.MatchRewards{Winner: 20, Second: 10, Third: 5}}
	if nearSpiral {
		initial.NowUS = 89_000_000
	}
	items := []equipment.ItemCode{equipment.Dynamite, equipment.Mine, equipment.Smoke, equipment.Chameleon, equipment.SmallMedkit, equipment.MediumMedkit}
	for index, id := range []string{"anna", "boris", "carla", "daria"}[:players] {
		capacity := 2 + random.IntN(2)
		player := r1InitialPlayer{ID: id, Position: geometry.Point{X: int64(spawns[index].Column) * geometry.UnitsPerCell, Y: int64(spawns[index].Row) * geometry.UnitsPerCell},
			HP: 10 + random.IntN(6), MaxHP: 15, Alive: true, Capacity: capacity, Charges: capacity, Range: 1, Power: random.IntN(3),
			Speed: 2500 + random.IntN(501), Carry: random.Int64N(1_000_000), Selected: equipment.SmallMedkit}
		for _, item := range items {
			player.Remaining = append(player.Remaining, equipment.ItemUses{Item: item, Uses: 3})
		}
		initial.Players = append(initial.Players, player)
	}
	scenario := r1GeneratedCase{Seed: seed, Players: players, NearSpiral: nearSpiral, Initial: initial}
	// A prepared loose pickup beside each spawn exercises collection during
	// movement, including the durable gold intent. These are explicit initial
	// facts, separate from the arena's seeded hidden crate bonuses.
	bonusKinds := []mapstate.BonusKind{mapstate.BonusGold, mapstate.BonusPower, mapstate.BonusSpeed, mapstate.BonusCapacity}
	for index := range initial.Players {
		column := int64(1)
		if index >= 2 {
			column = 15
		}
		scenario.Initial.Bonuses = append(scenario.Initial.Bonuses, r1InitialBonus{ID: fmt.Sprintf("generated-pickup-%d", index), Kind: bonusKinds[index], Cell: geometry.Cell{Col: column, Row: int64(spawns[index].Row)}, Gold: 1 + random.IntN(5)})
	}
	now := initial.NowUS
	var replay r1CommandRecord
	for step := 0; step < 48; step++ {
		delta := []int64{25_000, 50_000, 100_000, 200_000, 400_000, 800_000}[random.IntN(6)]
		if step == 0 {
			delta = 500_000
		}
		request := r1RequestRecord{UntilUS: now + delta}
		if step == 3 {
			request.Commands = append(request.Commands, replay)
		}
		at := now + 1 // Do not re-settle damage already applied at the previous boundary.
		for index, player := range initial.Players {
			prefix := fmt.Sprintf("g-%d-%02d-%s-", seed, step, player.ID)
			if step == 0 {
				cell := geometry.Cell{Col: int64(spawns[index].Column), Row: int64(spawns[index].Row)}
				request.Commands = append(request.Commands, r1CommandRecord{ID: prefix + "a-bomb", AtUS: at, Player: player.ID, Kind: "place_bomb", BombID: prefix + "bomb", Cell: &cell})
			}
			direction := []string{"up", "down", "left", "right"}[random.IntN(4)]
			if step == 0 {
				direction = "right"
				if index >= 2 {
					direction = "left"
				}
			}
			pressed := "press"
			if step > 0 && random.IntN(4) == 0 {
				pressed = "release"
			}
			request.Commands = append(request.Commands, r1CommandRecord{ID: prefix + "b-move", AtUS: at, Player: player.ID, Kind: "move", Direction: direction, Pressed: pressed})
			if step%3 == 1 || step < 6 && index == step%players {
				item := items[random.IntN(len(items))]
				if step < 6 {
					item = items[step]
				}
				selection := r1CommandRecord{ID: prefix + "c-select", AtUS: at, Player: player.ID, Kind: "select_item", Item: string(item)}
				use := r1CommandRecord{ID: prefix + "d-use", AtUS: at, Player: player.ID, Kind: "use_item", Item: string(item)}
				request.Commands = append(request.Commands, selection, use)
				if step == 2 {
					replay = use
				}
			}
		}
		if step == 47 {
			for index, player := range initial.Players {
				fact := r1External{Player: player.ID, AtUS: request.UntilUS}
				if index%2 == 0 {
					request.Timeouts = append(request.Timeouts, fact)
				} else {
					request.Leaves = append(request.Leaves, fact)
				}
			}
		}
		scenario.Requests = append(scenario.Requests, request)
		now = request.UntilUS
	}
	return scenario
}
