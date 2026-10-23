package damage_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

const immunityUS int64 = 3_000_000

type fixture struct {
	Version   string `json:"version"`
	Constants struct {
		OrdinaryDamageImmunityUS int64 `json:"ordinary_damage_immunity_us"`
		QuarterCellWorldUnits    int64 `json:"quarter_cell_world_units"`
	} `json:"constants"`
	ValidationBoundary struct {
		FirstNonemptyBatchAtUS int64  `json:"first_nonempty_batch_at_us"`
		NegativeTime           string `json:"negative_time"`
		UnknownTarget          string `json:"unknown_target"`
		RepeatedOrEarlier      string `json:"repeated_or_earlier_after_accepted_moment"`
		InputMutation          string `json:"input_mutation"`
	} `json:"validation_boundary"`
	Scenarios []scenario    `json:"scenarios"`
	Cases     []fixtureCase `json:"cases"`
}

type scenario struct {
	ID                            string `json:"id"`
	ResolverTest                  string `json:"resolver_test"`
	ResolverEvidence              string `json:"resolver_evidence"`
	ProducerIntegrationObligation string `json:"producer_integration_obligation"`
}

type fixtureCase struct {
	ID                  string `json:"id"`
	AtUS                int64  `json:"at_us"`
	Health              int    `json:"health"`
	MaxHealth           int    `json:"max_health"`
	Contacts            []int  `json:"contacts"`
	Healing             int    `json:"healing"`
	WantHealth          int    `json:"want_health"`
	WantAlive           bool   `json:"want_alive"`
	WantImmunityUntilUS int64  `json:"want_immunity_until_us"`
	WantDeath           bool   `json:"want_death"`
}

func TestApplyMoment_G06K01SimultaneousDamageUsesMaximum(t *testing.T) {
	for _, tc := range loadFixture(t).Cases {
		if tc.ID != "DMG-05" && tc.ID != "DMG-06" {
			continue
		}
		t.Run(tc.ID, func(t *testing.T) {
			state := stateFor(tc)
			got, result := apply(t, state, batchFor(tc))
			assertHero(t, got, tc)
			if len(result.Deaths) != 0 {
				t.Fatalf("deaths = %v, want survivor", result.Deaths)
			}
		})
	}
}

func TestApplyMoment_G06K01SeparateMomentsAndExactImmunityBoundaries(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}
	state, _ = apply(t, state, damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
	assertHeroAt(t, state, 10, true, 4_000_000)

	for _, tc := range []struct {
		name       string
		atUS       int64
		wantHealth int
		wantUntil  int64
	}{
		{name: "before-expiry-is-protected", atUS: 3_999_999, wantHealth: 10, wantUntil: 4_000_000},
		{name: "at-expiry-is-damaged", atUS: 4_000_000, wantHealth: 5, wantUntil: 7_000_000},
		{name: "after-expiry-is-damaged", atUS: 4_000_001, wantHealth: 5, wantUntil: 7_000_001},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := cloneState(state)
			got, _ := apply(t, base, damage.Batch{AtUS: tc.atUS, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
			assertHeroAt(t, got, tc.wantHealth, true, tc.wantUntil)
		})
	}
}

func TestApplyMoment_G06K01DistinctMomentsCannotBeReapplied(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}
	state, _ = apply(t, state, damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
	before := cloneState(state)
	batch := damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}}
	batchBefore := cloneBatch(batch)
	_, _, err := damage.ApplyMoment(state, batch)
	if !errors.Is(err, damage.ErrOutOfOrder) {
		t.Fatalf("same logical moment error = %v, want ErrOutOfOrder", err)
	}
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("ApplyMoment mutated input on rejected repeated moment: got %+v, want %+v", state, before)
	}
	if !reflect.DeepEqual(batch, batchBefore) {
		t.Fatalf("ApplyMoment mutated rejected Batch: got %+v, want %+v", batch, batchBefore)
	}
}

func TestApplyMoment_G06K02QuarterCellContactFromAcceptedG01(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.Constants.QuarterCellWorldUnits != 10_000 {
		t.Fatalf("fixture quarter cell = %d, want 10000", fixture.Constants.QuarterCellWorldUnits)
	}
	for _, tc := range []struct {
		name    string
		pointX  int64
		contact bool
	}{
		{name: "entry-024-is-safe", pointX: 9_600, contact: false},
		{name: "entry-025-is-contact", pointX: 10_000, contact: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contact, err := geometry.FireBand(geometry.Cell{Col: 1}, geometry.Point{X: tc.pointX}, geometry.Right)
			if err != nil {
				t.Fatalf("G01 FireBand: %v", err)
			}
			if contact != tc.contact {
				t.Fatalf("G01 FireBand contact = %t, want %t", contact, tc.contact)
			}
			if !contact {
				return
			}
			got, _ := apply(t, damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}, damage.Batch{AtUS: 2_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
			assertHeroAt(t, got, 10, true, 5_000_000)
		})
	}
}

func TestApplyMoment_G06K02ContactTimeDoesNotDependOnFrames(t *testing.T) {
	request := geometry.TraceRequest{
		Grid:      geometry.LocalGrid{WidthCells: 2, HeightCells: 1, Passable: []bool{true, true}},
		Start:     geometry.Point{X: 9_000},
		Direction: geometry.Right,
		Motion:    geometry.AxisMotion{SpeedUnitsPerSecond: 100_000, ElapsedUS: 25_000},
		FireCells: []geometry.Cell{{Col: 1}},
	}
	trace, err := geometry.TraceAxis(request)
	if err != nil {
		t.Fatalf("single-frame G01 trace: %v", err)
	}
	if len(trace.Contacts) != 1 || trace.Contacts[0].AtUS != 10_000 {
		t.Fatalf("single-frame contact = %+v, want one contact at 10000us", trace.Contacts)
	}

	request.Motion.ElapsedUS = 10_000
	firstFrame, err := geometry.TraceAxis(request)
	if err != nil {
		t.Fatalf("split-frame G01 trace: %v", err)
	}
	if len(firstFrame.Contacts) != 1 || firstFrame.Contacts[0].AtUS != trace.Contacts[0].AtUS {
		t.Fatalf("split-frame contact = %+v, want same 10000us contact as %+v", firstFrame.Contacts, trace.Contacts)
	}
	got, _ := apply(t, damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}, damage.Batch{AtUS: 1_010_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
	assertHeroAt(t, got, 10, true, 4_010_000)
}

func TestApplyMoment_G06K03HealingCaps(t *testing.T) {
	for _, tc := range loadFixture(t).Cases {
		if tc.ID != "DMG-07" && tc.ID != "DMG-07-zombie" {
			continue
		}
		t.Run(tc.ID, func(t *testing.T) {
			got, _ := apply(t, stateFor(tc), batchFor(tc))
			assertHero(t, got, tc)
		})
	}
}

func TestApplyMoment_G06K03HealingDoesNotResetExistingImmunity(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 10, MaxHealth: 15, Alive: true, InvulnerableUntilUS: 4_000_000}}, AppliedThroughUS: 1_000_000, HasAppliedMoment: true}
	got, _ := apply(t, state, damage.Batch{AtUS: 2_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.Healing, Amount: 5}}})
	assertHeroAt(t, got, 15, true, 4_000_000)
}

func TestApplyMoment_DMG10DamagePrecedesHealingInBothPermutations(t *testing.T) {
	var lethal fixtureCase
	for _, tc := range loadFixture(t).Cases {
		if tc.ID == "DMG-10" {
			lethal = tc
			break
		}
	}
	for _, tc := range []struct {
		name     string
		contacts []damage.Contact
	}{
		{name: "damage-then-healing", contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}, {HeroID: "joe", Kind: damage.Healing, Amount: 5}}},
		{name: "healing-then-damage", contacts: []damage.Contact{{HeroID: "joe", Kind: damage.Healing, Amount: 5}, {HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, result := apply(t, stateFor(lethal), damage.Batch{AtUS: lethal.AtUS, Contacts: tc.contacts})
			assertHero(t, got, lethal)
			assertDeaths(t, result.Deaths, "joe")
		})
	}

	t.Run("earlier-healing-then-later-damage", func(t *testing.T) {
		state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 5, MaxHealth: 15, Alive: true}}}
		state, _ = apply(t, state, damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.Healing, Amount: 5}}})
		assertHeroAt(t, state, 10, true, 0)
		got, result := apply(t, state, damage.Batch{AtUS: 2_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
		assertHeroAt(t, got, 5, true, 5_000_000)
		assertDeaths(t, result.Deaths)
	})

	t.Run("post-death-healing-cannot-revive", func(t *testing.T) {
		dead := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 0, MaxHealth: 15, Alive: false}}, AppliedThroughUS: lethal.AtUS, HasAppliedMoment: true}
		got, result := apply(t, dead, damage.Batch{AtUS: lethal.AtUS + 1, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.Healing, Amount: 10}}})
		assertHeroAt(t, got, 0, false, 0)
		assertDeaths(t, result.Deaths)
	})
}

func TestApplyMoment_G06K01MixedHeroesReturnCompleteStateAndExactDeaths(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{
		{ID: "already-dead", Health: 0, MaxHealth: 15, Alive: false},
		{ID: "uncontacted", Health: 15, MaxHealth: 15, Alive: true},
		{ID: "new-death", Health: 5, MaxHealth: 15, Alive: true},
		{ID: "damaged-survivor", Health: 20, MaxHealth: 20, Alive: true},
	}}
	batch := damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{
		{HeroID: "already-dead", Kind: damage.OrdinaryDamage, Amount: 15},
		{HeroID: "new-death", Kind: damage.OrdinaryDamage, Amount: 5},
		{HeroID: "damaged-survivor", Kind: damage.OrdinaryDamage, Amount: 5},
		{HeroID: "damaged-survivor", Kind: damage.OrdinaryDamage, Amount: 15},
	}}
	got, result := apply(t, state, batch)
	want := damage.State{Heroes: []damage.Hero{
		{ID: "already-dead", Health: 0, MaxHealth: 15, Alive: false},
		{ID: "uncontacted", Health: 15, MaxHealth: 15, Alive: true},
		{ID: "new-death", Health: 0, MaxHealth: 15, Alive: false},
		{ID: "damaged-survivor", Health: 5, MaxHealth: 20, Alive: true, InvulnerableUntilUS: 4_000_000},
	}, AppliedThroughUS: 1_000_000, HasAppliedMoment: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replacement state = %+v, want %+v", got, want)
	}
	assertDeaths(t, result.Deaths, "new-death")
}

func TestApplyMoment_DMG01ThreeSeparateHits(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}
	for _, tc := range []struct {
		atUS       int64
		wantHealth int
		wantAlive  bool
		wantUntil  int64
		deaths     []string
	}{
		{atUS: 1_000_000, wantHealth: 10, wantAlive: true, wantUntil: 4_000_000},
		{atUS: 4_000_000, wantHealth: 5, wantAlive: true, wantUntil: 7_000_000},
		{atUS: 7_000_000, wantHealth: 0, wantAlive: false, wantUntil: 0, deaths: []string{"joe"}},
	} {
		var result damage.Result
		state, result = apply(t, state, damage.Batch{AtUS: tc.atUS, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
		assertHeroAt(t, state, tc.wantHealth, tc.wantAlive, tc.wantUntil)
		assertDeaths(t, result.Deaths, tc.deaths...)
	}
}

func TestApplyMoment_DMG02ImmunityBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name       string
		atUS       int64
		wantHealth int
		wantUntil  int64
	}{
		{name: "before-expiry-is-protected", atUS: 3_999_999, wantHealth: 10, wantUntil: 4_000_000},
		{name: "at-expiry-is-damaged", atUS: 4_000_000, wantHealth: 5, wantUntil: 7_000_000},
		{name: "after-expiry-is-damaged", atUS: 4_000_001, wantHealth: 5, wantUntil: 7_000_001},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 10, MaxHealth: 15, Alive: true, InvulnerableUntilUS: 4_000_000}}, AppliedThroughUS: 1_000_000, HasAppliedMoment: true}
			got, result := apply(t, state, damage.Batch{AtUS: tc.atUS, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
			assertHeroAt(t, got, tc.wantHealth, true, tc.wantUntil)
			assertDeaths(t, result.Deaths)
		})
	}
}

func TestApplyMoment_DMG03ConsumesOwnBombContact(t *testing.T) {
	fixture := loadFixture(t)
	if got := scenarioByID(t, fixture, "DMG-03").ProducerIntegrationObligation; got == "" {
		t.Fatal("DMG-03 must record contact-producer obligation outside G06")
	}
	got, result := apply(t, damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}, damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
	assertHeroAt(t, got, 10, true, 4_000_000)
	assertDeaths(t, result.Deaths)
}

func TestApplyMoment_DMG04QuarterCellContactFromAcceptedG01(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pointX  int64
		contact bool
	}{
		{name: "entry-024-is-safe", pointX: 9_600, contact: false},
		{name: "entry-025-is-contact", pointX: 10_000, contact: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contact, err := geometry.FireBand(geometry.Cell{Col: 1}, geometry.Point{X: tc.pointX}, geometry.Right)
			if err != nil {
				t.Fatalf("G01 FireBand: %v", err)
			}
			if contact != tc.contact {
				t.Fatalf("G01 FireBand contact = %t, want %t", contact, tc.contact)
			}
			if !contact {
				return
			}
			got, result := apply(t, damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}, damage.Batch{AtUS: 2_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
			assertHeroAt(t, got, 10, true, 5_000_000)
			assertDeaths(t, result.Deaths)
		})
	}
}

func TestApplyMoment_DMG09HealingKeepsOriginalExpiry(t *testing.T) {
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}
	state, _ = apply(t, state, damage.Batch{AtUS: 1_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
	assertHeroAt(t, state, 10, true, 4_000_000)
	state, _ = apply(t, state, damage.Batch{AtUS: 2_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.Healing, Amount: 5}}})
	assertHeroAt(t, state, 15, true, 4_000_000)
	got, result := apply(t, state, damage.Batch{AtUS: 4_000_000, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
	assertHeroAt(t, got, 10, true, 7_000_000)
	assertDeaths(t, result.Deaths)
}

func TestApplyMoment_G06K01FirstNonemptyZeroAndRepeatedZero(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.ValidationBoundary.FirstNonemptyBatchAtUS != 0 {
		t.Fatalf("first nonempty batch time = %d, want 0", fixture.ValidationBoundary.FirstNonemptyBatchAtUS)
	}
	t.Run("first-nonempty-batch-at-zero-is-valid", func(t *testing.T) {
		got, result := apply(t, damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}, damage.Batch{AtUS: 0, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}})
		assertHeroAt(t, got, 10, true, 3_000_000)
		assertDeaths(t, result.Deaths)
	})
	t.Run("repeated-zero-is-rejected", func(t *testing.T) {
		state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 10, MaxHealth: 15, Alive: true, InvulnerableUntilUS: 3_000_000}}, AppliedThroughUS: 0, HasAppliedMoment: true}
		assertRejected(t, state, damage.Batch{AtUS: 0, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}}, damage.ErrOutOfOrder)
	})
}

func TestApplyMoment_G06K03ValidationBoundariesDoNotMutateInputs(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.ValidationBoundary.NegativeTime != "invalid_batch" || fixture.ValidationBoundary.UnknownTarget != "invalid_batch" || fixture.ValidationBoundary.RepeatedOrEarlier != "out_of_order" || fixture.ValidationBoundary.InputMutation != "forbidden" {
		t.Fatalf("validation boundary fixture = %+v, want documented G06 boundary", fixture.ValidationBoundary)
	}
	state := damage.State{Heroes: []damage.Hero{{ID: "joe", Health: 15, MaxHealth: 15, Alive: true}}}
	t.Run("negative-time", func(t *testing.T) {
		assertRejected(t, state, damage.Batch{AtUS: -1, Contacts: []damage.Contact{{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: 5}}}, damage.ErrInvalidBatch)
	})
	t.Run("unknown-target", func(t *testing.T) {
		assertRejected(t, state, damage.Batch{AtUS: 1, Contacts: []damage.Contact{{HeroID: "unknown", Kind: damage.OrdinaryDamage, Amount: 5}}}, damage.ErrInvalidBatch)
	})
}

func TestFixture_G06ScenarioMappingIsComplete(t *testing.T) {
	fixture := loadFixture(t)
	want := map[string]string{
		"DMG-01": "TestApplyMoment_DMG01ThreeSeparateHits",
		"DMG-02": "TestApplyMoment_DMG02ImmunityBoundaries",
		"DMG-03": "TestApplyMoment_DMG03ConsumesOwnBombContact",
		"DMG-04": "TestApplyMoment_DMG04QuarterCellContactFromAcceptedG01",
		"DMG-05": "TestApplyMoment_G06K01SimultaneousDamageUsesMaximum/DMG-05",
		"DMG-06": "TestApplyMoment_G06K01SimultaneousDamageUsesMaximum/DMG-06",
		"DMG-07": "TestApplyMoment_G06K03HealingCaps/DMG-07",
		"DMG-09": "TestApplyMoment_DMG09HealingKeepsOriginalExpiry",
		"DMG-10": "TestApplyMoment_DMG10DamagePrecedesHealingInBothPermutations",
	}
	if len(fixture.Scenarios) != len(want) {
		t.Fatalf("scenario count = %d, want %d", len(fixture.Scenarios), len(want))
	}
	for id, testName := range want {
		scenario := scenarioByID(t, fixture, id)
		if scenario.ResolverTest != testName || scenario.ResolverEvidence == "" {
			t.Fatalf("%s mapping = %+v, want test %q with evidence", id, scenario, testName)
		}
	}
}

func assertRejected(t *testing.T, state damage.State, batch damage.Batch, want error) {
	t.Helper()
	stateBefore := cloneState(state)
	batchBefore := cloneBatch(batch)
	_, _, err := damage.ApplyMoment(state, batch)
	if !errors.Is(err, want) {
		t.Fatalf("ApplyMoment rejection error = %v, want %v", err, want)
	}
	if !reflect.DeepEqual(state, stateBefore) {
		t.Fatalf("ApplyMoment mutated rejected State: got %+v, want %+v", state, stateBefore)
	}
	if !reflect.DeepEqual(batch, batchBefore) {
		t.Fatalf("ApplyMoment mutated rejected Batch: got %+v, want %+v", batch, batchBefore)
	}
}

func assertDeaths(t *testing.T, got []string, want ...string) {
	t.Helper()
	gotSet := make(map[string]struct{}, len(got))
	for _, id := range got {
		if _, duplicate := gotSet[id]; duplicate {
			t.Fatalf("deaths contain duplicate %q: %v", id, got)
		}
		gotSet[id] = struct{}{}
	}
	wantSet := make(map[string]struct{}, len(want))
	for _, id := range want {
		wantSet[id] = struct{}{}
	}
	if !reflect.DeepEqual(gotSet, wantSet) {
		t.Fatalf("death set = %v, want %v", gotSet, wantSet)
	}
}

func apply(t *testing.T, state damage.State, batch damage.Batch) (damage.State, damage.Result) {
	t.Helper()
	before := cloneState(state)
	batchBefore := cloneBatch(batch)
	got, result, err := damage.ApplyMoment(state, batch)
	if err != nil {
		t.Fatalf("ApplyMoment(at_us=%d, contacts=%+v) error = %v", batch.AtUS, batch.Contacts, err)
	}
	if !reflect.DeepEqual(state, before) {
		t.Fatalf("ApplyMoment mutated input: got %+v, want %+v", state, before)
	}
	if !reflect.DeepEqual(batch, batchBefore) {
		t.Fatalf("ApplyMoment mutated Batch: got %+v, want %+v", batch, batchBefore)
	}
	if !got.HasAppliedMoment || got.AppliedThroughUS != batch.AtUS {
		t.Fatalf("output moment = (%t, %d), want (true, %d)", got.HasAppliedMoment, got.AppliedThroughUS, batch.AtUS)
	}
	return got, result
}

func stateFor(tc fixtureCase) damage.State {
	return damage.State{Heroes: []damage.Hero{{ID: "joe", Health: tc.Health, MaxHealth: tc.MaxHealth, Alive: true}}}
}

func batchFor(tc fixtureCase) damage.Batch {
	contacts := make([]damage.Contact, 0, len(tc.Contacts)+1)
	for _, amount := range tc.Contacts {
		contacts = append(contacts, damage.Contact{HeroID: "joe", Kind: damage.OrdinaryDamage, Amount: amount})
	}
	if tc.Healing != 0 {
		contacts = append(contacts, damage.Contact{HeroID: "joe", Kind: damage.Healing, Amount: tc.Healing})
	}
	return damage.Batch{AtUS: tc.AtUS, Contacts: contacts}
}

func assertHero(t *testing.T, state damage.State, tc fixtureCase) {
	t.Helper()
	assertHeroAt(t, state, tc.WantHealth, tc.WantAlive, tc.WantImmunityUntilUS)
}

func assertHeroAt(t *testing.T, state damage.State, health int, alive bool, immunityUntilUS int64) {
	t.Helper()
	if len(state.Heroes) != 1 {
		t.Fatalf("heroes = %+v, want one hero", state.Heroes)
	}
	hero := state.Heroes[0]
	if hero.Health != health || hero.Alive != alive || hero.InvulnerableUntilUS != immunityUntilUS {
		t.Fatalf("hero = %+v, want health=%d alive=%t immunity_until_us=%d", hero, health, alive, immunityUntilUS)
	}
}

func cloneState(state damage.State) damage.State {
	copy := state
	copy.Heroes = append([]damage.Hero(nil), state.Heroes...)
	return copy
}

func cloneBatch(batch damage.Batch) damage.Batch {
	copy := batch
	copy.Contacts = append([]damage.Contact(nil), batch.Contacts...)
	return copy
}

func scenarioByID(t *testing.T, fixture fixture, id string) scenario {
	t.Helper()
	for _, scenario := range fixture.Scenarios {
		if scenario.ID == id {
			return scenario
		}
	}
	t.Fatalf("fixture does not contain scenario %q", id)
	return scenario{}
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	path := filepath.Join(filepath.Dir(file), "../../../../tests/fixtures/G06/damage-contract.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture fixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if fixture.Version != "g06-damage/v1" || fixture.Constants.OrdinaryDamageImmunityUS != immunityUS {
		t.Fatalf("fixture contract = %+v, want g06-damage/v1 and 3s immunity", fixture)
	}
	return fixture
}
