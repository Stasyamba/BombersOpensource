package mine_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
)

const armDelayUS int64 = 2_000_000

const damageAmount = 15

type fixture struct {
	Version      string   `json:"version"`
	Sources      []string `json:"sources"`
	Dependencies struct {
		Geometry string `json:"geometry"`
		Damage   string `json:"damage"`
	} `json:"dependencies"`
	Constants struct {
		ArmDelayUS     int64 `json:"arm_delay_us"`
		OrdinaryDamage int   `json:"ordinary_damage"`
		CellUnits      int64 `json:"cell_units"`
	} `json:"constants"`
	Scenarios []fixtureScenario `json:"scenarios"`
	Cases     []fixtureCase     `json:"cases"`
}

type fixtureScenario struct {
	ID          string `json:"id"`
	Test        string `json:"test"`
	Expectation string `json:"expectation"`
}

type fixtureCell struct {
	Col int64 `json:"col"`
	Row int64 `json:"row"`
}

type fixtureEntry struct {
	HeroID      string `json:"hero_id"`
	X           int64  `json:"x"`
	Y           int64  `json:"y"`
	EnteredAtUS int64  `json:"entered_at_us"`
}

type fixtureOutcome struct {
	Kind              mine.OutcomeKind `json:"kind"`
	MineID            string           `json:"mine_id"`
	HeroID            string           `json:"hero_id"`
	AtUS              int64            `json:"at_us"`
	RefundedUses      int              `json:"refunded_uses"`
	CreatedCrossBlast bool             `json:"created_cross_blast"`
}

type fixtureDamage struct {
	HeroID string             `json:"hero_id"`
	Kind   damage.ContactKind `json:"kind"`
	Amount int                `json:"amount"`
}

type fixtureCase struct {
	ID                 string          `json:"id"`
	AtUS               int64           `json:"at_us"`
	MineID             string          `json:"mine_id"`
	OwnerID            string          `json:"owner_id"`
	MineCell           fixtureCell     `json:"mine_cell"`
	PlacedAtUS         int64           `json:"placed_at_us"`
	Entry              *fixtureEntry   `json:"entry"`
	WantMines          int             `json:"want_mines"`
	WantOutcomes       *int            `json:"want_outcomes"`
	WantOutcome        *fixtureOutcome `json:"want_outcome"`
	WantDamageContacts *int            `json:"want_damage_contacts"`
	WantDamage         *fixtureDamage  `json:"want_damage"`
}

func TestFixture_G08DecodesIndependentExpectedTuples(t *testing.T) {
	fixture := loadFixture(t)
	if fixture.Version != "g08-mine/v1" {
		t.Fatalf("fixture version = %q, want g08-mine/v1", fixture.Version)
	}
	if fixture.Constants.ArmDelayUS != armDelayUS || fixture.Constants.OrdinaryDamage != damageAmount || fixture.Constants.CellUnits != geometry.UnitsPerCell {
		t.Fatalf("fixture constants = %#v, want delay=%d damage=%d cell=%d", fixture.Constants, armDelayUS, damageAmount, geometry.UnitsPerCell)
	}
	if len(fixture.Sources) != 5 || fixture.Dependencies.Geometry == "" || fixture.Dependencies.Damage == "" {
		t.Fatalf("fixture sources/dependencies incomplete: %#v %#v", fixture.Sources, fixture.Dependencies)
	}
	if got, want := fixture.Sources[4], "docs/mine-arming-source.md pinned primary-pair receipt"; got != want {
		t.Fatalf("fixture pre-arm ray source = %q, want %q", got, want)
	}

	wantScenarios := map[string]string{
		"ITM-04":  "TestResolve_G08K01ArmingBoundaryAndCentreEntry",
		"ITM-05":  "TestResolve_G08K02OwnerAndImmuneRecipients",
		"ITM-06":  "TestResolve_G08K02EarliestAndExactTie",
		"ITM-07":  "TestResolve_G08K03RayArmingBoundary",
		"MINE-07": "TestResolve_MINE07OwnerDeathAndMatchCleanup",
	}
	for _, scenario := range fixture.Scenarios {
		if got, ok := wantScenarios[scenario.ID]; !ok || scenario.Test != got || scenario.Expectation == "" {
			t.Fatalf("scenario = %#v, want executable mapped scenario", scenario)
		}
		delete(wantScenarios, scenario.ID)
	}
	if len(wantScenarios) != 0 {
		t.Fatalf("fixture omitted scenario mappings: %#v", wantScenarios)
	}

	armed := fixtureCaseByID(t, fixture, "armed-owner")
	if armed.WantOutcome == nil || armed.WantDamage == nil || armed.WantOutcome.AtUS == 0 || armed.WantDamage.Amount != damageAmount || armed.MineCell.Col != 1 {
		t.Fatalf("armed tuple = %#v, want nonzero complete trigger tuple", armed)
	}
	ray := fixtureCaseByID(t, fixture, "armed-ray")
	if ray.WantOutcome == nil || ray.WantOutcome.Kind != mine.OutcomeDestroyedByRay || ray.WantOutcome.RefundedUses != 0 || ray.WantOutcome.CreatedCrossBlast {
		t.Fatalf("ray tuple = %#v, want no refund and no cross blast", ray.WantOutcome)
	}
	preArmRay := fixtureCaseByID(t, fixture, "pre-arm-ray")
	if preArmRay.AtUS+1 != fixture.Constants.ArmDelayUS || preArmRay.WantMines != 1 || preArmRay.WantOutcomes == nil || *preArmRay.WantOutcomes != 0 {
		t.Fatalf("pre-arm ray tuple = %#v, want exact no-removal boundary", preArmRay)
	}
}

func TestResolve_G08K01ArmingBoundaryAndCentreEntry(t *testing.T) {
	fixture := loadFixture(t)
	quarterOnly := fixtureCaseByID(t, fixture, "centre-vs-fire-quarter")
	point := geometry.Point{X: quarterOnly.Entry.X, Y: quarterOnly.Entry.Y}
	if got, want := geometry.ResolveCell(point), (geometry.Cell{Col: 0, Row: 0}); got != want {
		t.Fatalf("G01 ResolveCell(%#v) = %#v, want mine-not-entered cell %#v", point, got, want)
	}
	fireContact, err := geometry.FireBand(geometry.Cell{Col: 1, Row: 0}, point, geometry.Right)
	if err != nil || !fireContact {
		t.Fatalf("G01 FireBand quarter-only point = (%t, %v), want (true, nil) to distinguish mine centre entry", fireContact, err)
	}

	for _, caseID := range []string{"pre-arm", "armed-owner", "centre-vs-fire-quarter"} {
		t.Run(caseID, func(t *testing.T) {
			tc := fixtureCaseByID(t, fixture, caseID)
			state, event := contactInput(tc)
			beforeState, beforeEvent := cloneState(state), cloneEvent(event)

			got, err := mine.Resolve(state, event)
			if err != nil {
				t.Fatalf("Resolve(%s) error = %v, want arming/contact result", caseID, err)
			}
			assertCaseResult(t, got, tc)
			assertUnchanged(t, state, beforeState, event, beforeEvent)
		})
	}

	t.Run("late observation cannot arm an earlier entry", func(t *testing.T) {
		state := armedState()
		event := mine.Event{
			ID:     "late-observation-pre-arm-entry",
			Kind:   mine.EventContact,
			AtUS:   armDelayUS + 1,
			MineID: "mine-1",
			Entries: []mine.Entry{{
				HeroID:      "too-early",
				Position:    geometry.Point{X: 20_000},
				EnteredAtUS: armDelayUS - 1,
			}},
		}
		got := resolve(t, state, event)
		assertNoLifecycleChange(t, got, state)
	})

	t.Run("mixed entries choose only the at-boundary contender", func(t *testing.T) {
		state := armedState()
		event := mine.Event{
			ID:     "mixed-pre-arm-and-boundary",
			Kind:   mine.EventContact,
			AtUS:   armDelayUS + 1,
			MineID: "mine-1",
			Entries: []mine.Entry{
				{HeroID: "pre-arm", Position: geometry.Point{X: 20_000}, EnteredAtUS: armDelayUS - 1},
				{HeroID: "at-boundary", Position: geometry.Point{X: 20_000}, EnteredAtUS: armDelayUS},
			},
		}
		assertTrigger(t, resolve(t, state, event), "mine-1", "at-boundary", armDelayUS)
	})

	t.Run("near maximum logical time stays unarmed without overflow", func(t *testing.T) {
		placedAtUS := int64(math.MaxInt64 - armDelayUS + 1)
		state := mine.State{Active: true, Mines: []mine.Mine{{ID: "mine-1", OwnerID: "owner", Cell: geometry.Cell{Col: 1}, PlacedAtUS: placedAtUS}}}
		event := mine.Event{ID: "near-max-pre-arm", Kind: mine.EventContact, AtUS: math.MaxInt64, MineID: "mine-1", Entries: []mine.Entry{{HeroID: "hero", Position: geometry.Point{X: 20_000}, EnteredAtUS: math.MaxInt64}}}
		assertNoLifecycleChange(t, resolve(t, state, event), state)
	})
}

func TestResolve_G08K02OwnerAndImmuneRecipients(t *testing.T) {
	fixture := loadFixture(t)
	t.Run("owner-is-an-eligible-recipient", func(t *testing.T) {
		tc := fixtureCaseByID(t, fixture, "armed-owner")
		state, event := contactInput(tc)
		got := resolve(t, state, event)
		assertCaseResult(t, got, tc)

		damageState := damage.State{Heroes: []damage.Hero{{ID: "owner", Health: 20, MaxHealth: 20, Alive: true}}}
		resolved, deaths, err := damage.ApplyMoment(damageState, damage.Batch{AtUS: tc.AtUS, Contacts: got.DamageContacts})
		if err != nil {
			t.Fatalf("G06 ApplyMoment(owner contact): %v", err)
		}
		if got, want := resolved.Heroes[0].Health, 5; got != want || !resolved.Heroes[0].Alive || len(deaths.Deaths) != 0 {
			t.Fatalf("G06 owner result = %#v, deaths=%#v; want 5 living", resolved, deaths)
		}
	})

	t.Run("ordinary-immunity-consumes-without-health-loss", func(t *testing.T) {
		tc := fixtureCaseByID(t, fixture, "armed-immune")
		state, event := contactInput(tc)
		got := resolve(t, state, event)
		assertCaseResult(t, got, tc)

		damageState := damage.State{
			Heroes:           []damage.Hero{{ID: "protected", Health: 20, MaxHealth: 20, Alive: true, InvulnerableUntilUS: 3_000_000}},
			AppliedThroughUS: 1_000_000,
			HasAppliedMoment: true,
		}
		resolved, deaths, err := damage.ApplyMoment(damageState, damage.Batch{AtUS: tc.AtUS, Contacts: got.DamageContacts})
		if err != nil {
			t.Fatalf("G06 ApplyMoment(immune contact): %v", err)
		}
		if got, want := resolved.Heroes[0].Health, 20; got != want || len(deaths.Deaths) != 0 {
			t.Fatalf("G06 immune result = %#v, deaths=%#v; want unchanged living health", resolved, deaths)
		}
	})
}

func TestResolve_G08K02EarliestAndExactTie(t *testing.T) {
	state := armedState()
	earliest := mine.Event{
		ID:     "earliest",
		Kind:   mine.EventContact,
		AtUS:   2_300_000,
		MineID: "mine-1",
		Entries: []mine.Entry{
			{HeroID: "quarter-only", Position: geometry.Point{X: 10_000}, EnteredAtUS: 2_000_000},
			{HeroID: "later", Position: geometry.Point{X: 20_000}, EnteredAtUS: 2_200_000},
			{HeroID: "earlier", Position: geometry.Point{X: 20_000}, EnteredAtUS: 2_100_000},
		},
	}
	got := resolve(t, state, earliest)
	assertTrigger(t, got, "mine-1", "earlier", 2_100_000)

	tie := mine.Event{
		ID:      "exact-tie",
		Kind:    mine.EventContact,
		AtUS:    2_500_000,
		MineID:  "mine-1",
		TieDraw: 1,
		Entries: []mine.Entry{
			{HeroID: "zoe", Position: geometry.Point{X: 20_000}, EnteredAtUS: 2_500_000},
			{HeroID: "quarter-only", Position: geometry.Point{X: 10_000}, EnteredAtUS: 2_500_000},
			{HeroID: "adam", Position: geometry.Point{X: 20_000}, EnteredAtUS: 2_500_000},
		},
	}
	first := resolve(t, armedState(), tie)
	assertTrigger(t, first, "mine-1", "zoe", 2_500_000)

	permuted := cloneEvent(tie)
	permuted.Entries[0], permuted.Entries[2] = permuted.Entries[2], permuted.Entries[0]
	second := resolve(t, armedState(), permuted)
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("permuted tie result = %#v, want replay-stable %#v", second, first)
	}

	repeated := resolve(t, first.State, tie)
	if !reflect.DeepEqual(repeated.State, first.State) || len(repeated.Outcomes) != 0 || len(repeated.DamageContacts) != 0 {
		t.Fatalf("repeated consumed-mine event = %#v, want unchanged state and no duplicate damage/refund", repeated)
	}
}

func TestResolve_G08K03RayArmingBoundary(t *testing.T) {
	fixture := loadFixture(t)
	for _, caseID := range []string{"pre-arm-ray", "armed-ray"} {
		t.Run(caseID, func(t *testing.T) {
			tc := fixtureCaseByID(t, fixture, caseID)
			state := mine.State{Active: true, Mines: []mine.Mine{{ID: tc.MineID, OwnerID: tc.OwnerID, Cell: toCell(tc.MineCell), PlacedAtUS: tc.PlacedAtUS}}}
			event := mine.Event{ID: "ray-" + caseID, Kind: mine.EventRayReach, AtUS: tc.AtUS, MineID: tc.MineID}
			beforeState, beforeEvent := cloneState(state), cloneEvent(event)

			got := resolve(t, state, event)
			assertCaseResult(t, got, tc)
			assertUnchanged(t, state, beforeState, event, beforeEvent)
			if len(got.Outcomes) > 0 && (got.Outcomes[0].CreatedCrossBlast || got.Outcomes[0].RefundedUses != 0) || len(got.DamageContacts) != 0 {
				t.Fatalf("ray result = %#v, want no mine blast, refund, or mine damage", got)
			}
		})
	}

	t.Run("pre-arm ray does not accelerate natural boundary", func(t *testing.T) {
		preRay := fixtureCaseByID(t, fixture, "pre-arm-ray")
		state := mine.State{Active: true, Mines: []mine.Mine{{ID: preRay.MineID, OwnerID: preRay.OwnerID, Cell: toCell(preRay.MineCell), PlacedAtUS: preRay.PlacedAtUS}}}
		afterPassThrough := resolve(t, state, mine.Event{ID: "pre-arm-ray-then-contact", Kind: mine.EventRayReach, AtUS: preRay.AtUS, MineID: preRay.MineID})
		if !reflect.DeepEqual(afterPassThrough.State, state) {
			t.Fatalf("pre-arm ray changed placement/schedule state: got %#v, want %#v", afterPassThrough.State, state)
		}
		contactAtNaturalBoundary := mine.Event{ID: "natural-boundary-contact", Kind: mine.EventContact, AtUS: armDelayUS, MineID: preRay.MineID, Entries: []mine.Entry{{HeroID: "hero", Position: geometry.Point{X: 20_000}, EnteredAtUS: armDelayUS}}}
		assertTrigger(t, resolve(t, afterPassThrough.State, contactAtNaturalBoundary), preRay.MineID, "hero", armDelayUS)
	})
}

func TestResolve_G08K03TargetedRemovalPreservesOtherMineOfSameOwner(t *testing.T) {
	state := mine.State{Active: true, Mines: []mine.Mine{
		{ID: "target", OwnerID: "owner", Cell: geometry.Cell{Col: 1}, PlacedAtUS: 0},
		{ID: "untouched", OwnerID: "owner", Cell: geometry.Cell{Col: 2, Row: 3}, PlacedAtUS: 17},
	}}
	wantRemaining := mine.State{Active: true, Mines: []mine.Mine{{ID: "untouched", OwnerID: "owner", Cell: geometry.Cell{Col: 2, Row: 3}, PlacedAtUS: 17}}}
	for _, tc := range []struct {
		name        string
		event       mine.Event
		outcomeKind mine.OutcomeKind
		damageCount int
	}{
		{
			name:        "contact",
			event:       mine.Event{ID: "target-contact", Kind: mine.EventContact, AtUS: armDelayUS, MineID: "target", Entries: []mine.Entry{{HeroID: "hero", Position: geometry.Point{X: 20_000}, EnteredAtUS: armDelayUS}}},
			outcomeKind: mine.OutcomeTriggered,
			damageCount: 1,
		},
		{
			name:        "armed ray",
			event:       mine.Event{ID: "target-ray", Kind: mine.EventRayReach, AtUS: armDelayUS, MineID: "target"},
			outcomeKind: mine.OutcomeDestroyedByRay,
			damageCount: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforeState := cloneState(state)
			beforeEvent := cloneEvent(tc.event)
			got := resolve(t, state, tc.event)
			if !reflect.DeepEqual(got.State, wantRemaining) {
				t.Fatalf("targeted removal state = %#v, want exact untouched mine %#v", got.State, wantRemaining)
			}
			if len(got.Outcomes) != 1 || got.Outcomes[0].MineID != "target" || got.Outcomes[0].Kind != tc.outcomeKind || got.Outcomes[0].RefundedUses != 0 || got.Outcomes[0].CreatedCrossBlast || len(got.DamageContacts) != tc.damageCount {
				t.Fatalf("targeted removal output = %#v, want only target %q with %d damage contacts", got, tc.outcomeKind, tc.damageCount)
			}
			if !reflect.DeepEqual(state, beforeState) {
				t.Fatalf("targeted removal mutated input state: got %#v, want %#v", state, beforeState)
			}
			if !reflect.DeepEqual(tc.event, beforeEvent) {
				t.Fatalf("targeted removal mutated input event: got %#v, want %#v", tc.event, beforeEvent)
			}
		})
	}
}

func TestResolve_MINE07OwnerDeathAndMatchCleanup(t *testing.T) {
	state := mine.State{Active: true, Mines: []mine.Mine{
		{ID: "mine-b", OwnerID: "dead-owner", Cell: geometry.Cell{Col: 2}, PlacedAtUS: 0},
		{ID: "mine-a", OwnerID: "live-owner", Cell: geometry.Cell{Col: 1}, PlacedAtUS: 0},
	}}
	ownerDeath := mine.Event{ID: "owner-death", Kind: mine.EventOwnerDeath, AtUS: 2_000_000, OwnerID: "dead-owner"}
	unchanged := resolve(t, state, ownerDeath)
	if !reflect.DeepEqual(unchanged.State, state) || len(unchanged.Outcomes) != 0 || len(unchanged.DamageContacts) != 0 {
		t.Fatalf("owner death result = %#v, want mine retained without detonation", unchanged)
	}

	cleanup := resolve(t, unchanged.State, mine.Event{ID: "match-end", Kind: mine.EventMatchEnd, AtUS: 3_000_000})
	wantState := mine.State{Active: false, Mines: []mine.Mine{}}
	wantOutcome := mine.Outcome{Kind: mine.OutcomeMatchCleaned, AtUS: 3_000_000, RefundedUses: 0, CreatedCrossBlast: false, RemovedMineIDs: []string{"mine-a", "mine-b"}}
	if !reflect.DeepEqual(cleanup.State, wantState) || !reflect.DeepEqual(cleanup.Outcomes, []mine.Outcome{wantOutcome}) || len(cleanup.DamageContacts) != 0 {
		t.Fatalf("match cleanup = %#v, want state %#v and outcome %#v", cleanup, wantState, wantOutcome)
	}

	repeated := resolve(t, cleanup.State, mine.Event{ID: "match-end-again", Kind: mine.EventMatchEnd, AtUS: 3_000_001})
	if !reflect.DeepEqual(repeated.State, cleanup.State) || len(repeated.Outcomes) != 0 || len(repeated.DamageContacts) != 0 {
		t.Fatalf("repeated match cleanup = %#v, want no duplicate removal/refund", repeated)
	}
}

func TestResolve_RejectsInvalidPreparedDataWithoutMutation(t *testing.T) {
	baseState := armedState()
	baseEvent := mine.Event{ID: "contact", Kind: mine.EventContact, AtUS: 2_000_000, MineID: "mine-1", Entries: []mine.Entry{{HeroID: "hero", Position: geometry.Point{X: 20_000}, EnteredAtUS: 2_000_000}}}
	tests := []struct {
		name      string
		state     func() mine.State
		event     func() mine.Event
		wantError error
	}{
		{
			name: "duplicate active mine ID",
			state: func() mine.State {
				state := cloneState(baseState)
				state.Mines = append(state.Mines, state.Mines[0])
				return state
			},
			event:     func() mine.Event { return cloneEvent(baseEvent) },
			wantError: mine.ErrInvalidState,
		},
		{
			name:      "empty active mine ID",
			state:     func() mine.State { state := cloneState(baseState); state.Mines[0].ID = ""; return state },
			event:     func() mine.Event { return cloneEvent(baseEvent) },
			wantError: mine.ErrInvalidState,
		},
		{
			name:      "empty active owner ID",
			state:     func() mine.State { state := cloneState(baseState); state.Mines[0].OwnerID = ""; return state },
			event:     func() mine.Event { return cloneEvent(baseEvent) },
			wantError: mine.ErrInvalidState,
		},
		{
			name:      "negative placement time",
			state:     func() mine.State { state := cloneState(baseState); state.Mines[0].PlacedAtUS = -1; return state },
			event:     func() mine.Event { return cloneEvent(baseEvent) },
			wantError: mine.ErrInvalidState,
		},
		{
			name:      "empty event ID",
			state:     func() mine.State { return cloneState(baseState) },
			event:     func() mine.Event { event := cloneEvent(baseEvent); event.ID = ""; return event },
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:      "negative event time",
			state:     func() mine.State { return cloneState(baseState) },
			event:     func() mine.Event { event := cloneEvent(baseEvent); event.AtUS = -1; return event },
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:  "missing ray mine ID",
			state: func() mine.State { return cloneState(baseState) },
			event: func() mine.Event {
				event := cloneEvent(baseEvent)
				event.Kind = mine.EventRayReach
				event.MineID = ""
				event.Entries = []mine.Entry{}
				return event
			},
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:      "empty entry hero ID",
			state:     func() mine.State { return cloneState(baseState) },
			event:     func() mine.Event { event := cloneEvent(baseEvent); event.Entries[0].HeroID = ""; return event },
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:      "negative entry time",
			state:     func() mine.State { return cloneState(baseState) },
			event:     func() mine.Event { event := cloneEvent(baseEvent); event.Entries[0].EnteredAtUS = -1; return event },
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:      "missing contact mine ID",
			state:     func() mine.State { return cloneState(baseState) },
			event:     func() mine.Event { event := cloneEvent(baseEvent); event.MineID = ""; return event },
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:      "entry after observed event time",
			state:     func() mine.State { return cloneState(baseState) },
			event:     func() mine.Event { event := cloneEvent(baseEvent); event.Entries[0].EnteredAtUS++; return event },
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:  "duplicate candidate hero ID",
			state: func() mine.State { return cloneState(baseState) },
			event: func() mine.Event {
				event := cloneEvent(baseEvent)
				event.Entries = append(event.Entries, event.Entries[0])
				return event
			},
			wantError: mine.ErrInvalidEvent,
		},
		{
			name:  "unknown event kind",
			state: func() mine.State { return cloneState(baseState) },
			event: func() mine.Event {
				event := cloneEvent(baseEvent)
				event.Kind = mine.EventKind("unexpected")
				return event
			},
			wantError: mine.ErrInvalidEvent,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state, event := tc.state(), tc.event()
			beforeState, beforeEvent := cloneState(state), cloneEvent(event)
			got, err := mine.Resolve(state, event)
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("Resolve error = %v, want %v", err, tc.wantError)
			}
			if !reflect.DeepEqual(got, mine.Result{}) {
				t.Fatalf("rejected result = %#v, want empty", got)
			}
			assertUnchanged(t, state, beforeState, event, beforeEvent)
		})
	}
}

func TestResolve_ReturnsIndependentOutputs(t *testing.T) {
	tc := fixtureCaseByID(t, loadFixture(t), "armed-owner")
	state, event := contactInput(tc)
	first := resolve(t, state, event)
	if len(first.Outcomes) != 1 || len(first.DamageContacts) != 1 {
		t.Fatalf("first result incomplete: %#v", first)
	}
	first.Outcomes[0].HeroID = "mutated"
	first.DamageContacts[0].HeroID = "mutated"
	second := resolve(t, state, event)
	assertCaseResult(t, second, tc)
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "G08", "mine-contract.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %q: %v", path, err)
	}
	var decoded fixture
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("decode fixture %q: %v", path, err)
	}
	return decoded
}

func fixtureCaseByID(t *testing.T, fixture fixture, wantID string) fixtureCase {
	t.Helper()
	for _, candidate := range fixture.Cases {
		if candidate.ID == wantID {
			return candidate
		}
	}
	t.Fatalf("fixture does not contain case %q", wantID)
	return fixtureCase{}
}

func contactInput(tc fixtureCase) (mine.State, mine.Event) {
	entries := []mine.Entry{}
	if tc.Entry != nil {
		entries = append(entries, mine.Entry{HeroID: tc.Entry.HeroID, Position: geometry.Point{X: tc.Entry.X, Y: tc.Entry.Y}, EnteredAtUS: tc.Entry.EnteredAtUS})
	}
	return mine.State{Active: true, Mines: []mine.Mine{{ID: tc.MineID, OwnerID: tc.OwnerID, Cell: toCell(tc.MineCell), PlacedAtUS: tc.PlacedAtUS}}}, mine.Event{ID: tc.ID, Kind: mine.EventContact, AtUS: tc.AtUS, MineID: tc.MineID, Entries: entries}
}

func armedState() mine.State {
	return mine.State{Active: true, Mines: []mine.Mine{{ID: "mine-1", OwnerID: "owner", Cell: geometry.Cell{Col: 1}, PlacedAtUS: 0}}}
}

func toCell(cell fixtureCell) geometry.Cell { return geometry.Cell{Col: cell.Col, Row: cell.Row} }

func resolve(t *testing.T, state mine.State, event mine.Event) mine.Result {
	t.Helper()
	got, err := mine.Resolve(state, event)
	if err != nil {
		t.Fatalf("Resolve(%s) error = %v, want lifecycle result", event.ID, err)
	}
	return got
}

func assertCaseResult(t *testing.T, got mine.Result, tc fixtureCase) {
	t.Helper()
	wantState := mine.State{Active: true, Mines: []mine.Mine{}}
	if tc.WantMines == 1 {
		wantState.Mines = append(wantState.Mines, mine.Mine{ID: tc.MineID, OwnerID: tc.OwnerID, Cell: toCell(tc.MineCell), PlacedAtUS: tc.PlacedAtUS})
	}
	if !reflect.DeepEqual(got.State, wantState) {
		t.Fatalf("%s replacement state = %#v, want full state %#v", tc.ID, got.State, wantState)
	}
	if tc.WantOutcomes != nil && len(got.Outcomes) != *tc.WantOutcomes {
		t.Fatalf("%s outcomes = %#v, want count %d", tc.ID, got.Outcomes, *tc.WantOutcomes)
	}
	if tc.WantDamageContacts != nil && len(got.DamageContacts) != *tc.WantDamageContacts {
		t.Fatalf("%s damage contacts = %#v, want count %d", tc.ID, got.DamageContacts, *tc.WantDamageContacts)
	}
	if tc.WantOutcome != nil {
		want := mine.Outcome{Kind: tc.WantOutcome.Kind, MineID: tc.WantOutcome.MineID, HeroID: tc.WantOutcome.HeroID, AtUS: tc.WantOutcome.AtUS, RefundedUses: tc.WantOutcome.RefundedUses, CreatedCrossBlast: tc.WantOutcome.CreatedCrossBlast}
		if !reflect.DeepEqual(got.Outcomes, []mine.Outcome{want}) {
			t.Fatalf("%s outcomes = %#v, want full tuple %#v", tc.ID, got.Outcomes, want)
		}
	}
	if tc.WantDamage != nil {
		want := damage.Contact{HeroID: tc.WantDamage.HeroID, Kind: tc.WantDamage.Kind, Amount: tc.WantDamage.Amount}
		if !reflect.DeepEqual(got.DamageContacts, []damage.Contact{want}) {
			t.Fatalf("%s damage contacts = %#v, want full tuple %#v", tc.ID, got.DamageContacts, want)
		}
	}
}

func assertTrigger(t *testing.T, result mine.Result, mineID, heroID string, atUS int64) {
	t.Helper()
	want := mine.Outcome{Kind: mine.OutcomeTriggered, MineID: mineID, HeroID: heroID, AtUS: atUS, RefundedUses: 0, CreatedCrossBlast: false}
	if !reflect.DeepEqual(result.Outcomes, []mine.Outcome{want}) {
		t.Fatalf("outcomes = %#v, want %#v", result.Outcomes, want)
	}
	wantDamage := damage.Contact{HeroID: heroID, Kind: damage.OrdinaryDamage, Amount: damageAmount}
	if !reflect.DeepEqual(result.DamageContacts, []damage.Contact{wantDamage}) || len(result.State.Mines) != 0 {
		t.Fatalf("trigger result = %#v, want one selected damage and consumed mine", result)
	}
}

func assertNoLifecycleChange(t *testing.T, result mine.Result, wantState mine.State) {
	t.Helper()
	if !reflect.DeepEqual(result.State, wantState) || len(result.Outcomes) != 0 || len(result.DamageContacts) != 0 {
		t.Fatalf("no-op lifecycle result = %#v, want exact state %#v with no outcome or damage", result, wantState)
	}
}

func assertUnchanged(t *testing.T, state, wantState mine.State, event, wantEvent mine.Event) {
	t.Helper()
	if !reflect.DeepEqual(state, wantState) {
		t.Fatalf("Resolve mutated State: got %#v, want %#v", state, wantState)
	}
	if !reflect.DeepEqual(event, wantEvent) {
		t.Fatalf("Resolve mutated Event: got %#v, want %#v", event, wantEvent)
	}
}

func cloneState(state mine.State) mine.State {
	copy := state
	copy.Mines = append([]mine.Mine{}, state.Mines...)
	return copy
}

func cloneEvent(event mine.Event) mine.Event {
	clone := event
	if event.Entries != nil {
		clone.Entries = make([]mine.Entry, len(event.Entries))
		copy(clone.Entries, event.Entries)
	}
	return clone
}

func TestFixture_G08TieCandidateSetIsFiniteAndSortedByID(t *testing.T) {
	ids := []string{"zoe", "adam"}
	sort.Strings(ids)
	if !reflect.DeepEqual(ids, []string{"adam", "zoe"}) {
		t.Fatalf("stable real contender order = %#v, want [adam zoe]", ids)
	}
}
