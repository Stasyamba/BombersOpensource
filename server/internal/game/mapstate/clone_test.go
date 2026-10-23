package mapstate

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

func TestState_CloneNilState(t *testing.T) {
	var state *State
	if got := state.Clone(); got != nil {
		t.Errorf("nil State Clone() = %#v, want nil", got)
	}
}

func TestState_ClonePreservesNilContainerShapes(t *testing.T) {
	source := &State{}
	beforeClone := captureCloneState(source)
	clone := source.Clone()
	if clone == nil {
		t.Fatal("Clone() = nil for a non-nil State")
	}
	if clone == source {
		t.Fatal("Clone() returned the source State")
	}
	assertCloneStateCapture(t, "source after Clone()", source, beforeClone)
	assertCloneStateCapture(t, "clone after Clone()", clone, beforeClone)
	if clone.starts != nil || clone.cells != nil || clone.destroying != nil || clone.effects != nil {
		t.Errorf("Clone() changed nil container shapes: %#v", clone)
	}
}

func TestState_ClonePreservesClosedStateAndOwnership(t *testing.T) {
	source, hiddenCrate, sourceOnlyFloor, cloneOnlyFloor := cloneTestState(t)
	wantBonus := source.cells[source.index(hiddenCrate)].concealedBonus
	beforeClone := captureCloneState(source)
	clone := source.Clone()
	if clone == nil {
		t.Fatal("Clone() = nil for a populated State")
	}
	if clone == source {
		t.Fatal("Clone() returned the populated source State")
	}
	assertCloneStateCapture(t, "source after Clone()", source, beforeClone)
	assertCloneStateCapture(t, "clone after Clone()", clone, beforeClone)
	if got, want := clone.nowUS, int64(100); got != want {
		t.Errorf("clone logical time = %d, want preserved %d", got, want)
	}
	if &clone.starts[0] == &source.starts[0] || &clone.cells[0] == &source.cells[0] {
		t.Fatal("Clone() shares starts or cells backing storage with its source")
	}

	originalStart := source.Starts()[0]
	clone.starts[0] = geometry.Cell{Col: 6, Row: 5}
	if got := source.Starts()[0]; got != originalStart {
		t.Errorf("source Starts() changed through clone: got %+v, want %+v", got, originalStart)
	}
	clone.starts[0] = originalStart

	clone.destroying[hiddenCrate] = "clone-only-destruction"
	if got := source.destroying[hiddenCrate]; got != "crate-current" {
		t.Errorf("source current destruction = %q after clone mutation, want crate-current", got)
	}
	source.destroying[hiddenCrate] = "crate-current"
	clone.destroying[hiddenCrate] = "crate-current"

	cloneFire := clone.effects["fire"]
	sourceFire := source.effects["fire"]
	if &cloneFire.Cells[0] == &sourceFire.Cells[0] {
		t.Fatal("Clone() shares nested Effect.Cells backing storage with its source")
	}
	cloneFire.Cells[0] = cloneOnlyFloor
	clone.effects[cloneFire.ID] = cloneFire
	if got, want := source.effects["fire"].Cells[0], sourceOnlyFloor; got != want {
		t.Errorf("source fire cell = %+v after clone mutation, want %+v", got, want)
	}

	if err := source.PlaceDeadlyWall(sourceOnlyFloor); err != nil {
		t.Fatalf("source PlaceDeadlyWall(%+v): %v", sourceOnlyFloor, err)
	}
	assertClonePassability(t, source, sourceOnlyFloor, false)
	assertClonePassability(t, clone, sourceOnlyFloor, true)
	if err := clone.PlaceDeadlyWall(cloneOnlyFloor); err != nil {
		t.Fatalf("clone PlaceDeadlyWall(%+v): %v", cloneOnlyFloor, err)
	}
	assertClonePassability(t, clone, cloneOnlyFloor, false)
	assertClonePassability(t, source, cloneOnlyFloor, true)

	if applied, err := source.CompleteCrateDestruction(hiddenCrate, "crate-current"); err != nil || !applied {
		t.Fatalf("source CompleteCrateDestruction() = (%t, %v), want (true, nil)", applied, err)
	}
	if got := clone.cells[clone.index(hiddenCrate)]; got.kind != CellCrate || got.concealedBonus != wantBonus {
		t.Errorf("clone hidden crate after source reveal = %#v, want crate with hidden %q", got, wantBonus)
	}
	if applied, err := clone.CompleteCrateDestruction(hiddenCrate, "crate-current"); err != nil || !applied {
		t.Fatalf("clone CompleteCrateDestruction() = (%t, %v), want (true, nil)", applied, err)
	}
	if got := cloneVisibleBonus(t, clone, hiddenCrate); got != wantBonus {
		t.Errorf("clone revealed bonus = %q, want preserved hidden %q", got, wantBonus)
	}
	if got := cloneVisibleBonus(t, source, hiddenCrate); got != wantBonus {
		t.Errorf("source revealed bonus = %q, want %q", got, wantBonus)
	}

	if err := source.AdvanceTo(120); err != nil {
		t.Fatalf("source AdvanceTo(120): %v", err)
	}
	if got, want := cloneEffectIDs(source), []string{"smoke"}; !reflect.DeepEqual(got, want) {
		t.Errorf("source effects after expiry = %v, want %v", got, want)
	}
	if got, want := cloneEffectIDs(clone), []string{"fire", "smoke"}; !reflect.DeepEqual(got, want) {
		t.Errorf("clone effects after source expiry = %v, want %v", got, want)
	}
	if err := clone.AdvanceTo(200); err != nil {
		t.Fatalf("clone AdvanceTo(200): %v", err)
	}
	if got, want := cloneEffectIDs(clone), []string{}; !reflect.DeepEqual(got, want) {
		t.Errorf("clone effects after expiry = %v, want %v", got, want)
	}
	if got, want := cloneEffectIDs(source), []string{"smoke"}; !reflect.DeepEqual(got, want) {
		t.Errorf("source effects after clone expiry = %v, want %v", got, want)
	}
	if got, want := source.nowUS, int64(120); got != want {
		t.Errorf("source logical time = %d, want %d", got, want)
	}
	if got, want := clone.nowUS, int64(200); got != want {
		t.Errorf("clone logical time = %d, want %d", got, want)
	}
}

func cloneTestState(t *testing.T) (*State, geometry.Cell, geometry.Cell, geometry.Cell) {
	t.Helper()
	state, err := New(Config{Arena: cloneTestArena(), Seed: 17, Participants: 2})
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	hiddenCrate, ok := cloneHiddenCrate(state)
	if !ok {
		t.Fatal("prepared State has no hidden crate")
	}
	if err := state.AdvanceTo(100); err != nil {
		t.Fatalf("AdvanceTo(100): %v", err)
	}
	sourceOnlyFloor := geometry.Cell{Col: 2, Row: 0}
	cloneOnlyFloor := geometry.Cell{Col: 3, Row: 0}
	for _, effect := range []Effect{
		{ID: "fire", Kind: EffectFire, Cells: []geometry.Cell{sourceOnlyFloor}, EndsAtUS: 120},
		{ID: "smoke", Kind: EffectSmoke, Cells: []geometry.Cell{cloneOnlyFloor}, EndsAtUS: 200},
	} {
		if err := state.StartEffect(effect); err != nil {
			t.Fatalf("StartEffect(%q): %v", effect.ID, err)
		}
	}
	if err := state.StartCrateDestruction(hiddenCrate, "crate-current"); err != nil {
		t.Fatalf("StartCrateDestruction(%+v): %v", hiddenCrate, err)
	}
	return state, hiddenCrate, sourceOnlyFloor, cloneOnlyFloor
}

func cloneTestArena() catalog.Arena {
	return catalog.Arena{
		Code:              "clone-test",
		Width:             7,
		Height:            6,
		Rows:              []string{"....+++", "+++++++", "+++++++", "+++++++", "+++++++", "+++++++"},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 1, Row: 0}, {Column: 2, Row: 0}, {Column: 3, Row: 0}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
}

func cloneHiddenCrate(state *State) (geometry.Cell, bool) {
	for index, cell := range state.cells {
		if cell.kind == CellCrate && cell.concealedBonus != "" {
			return state.cellAt(index), true
		}
	}
	return geometry.Cell{}, false
}

func assertClonePassability(t *testing.T, state *State, cell geometry.Cell, want bool) {
	t.Helper()
	grid := state.Passability()
	got := grid.Passable[state.index(cell)]
	if got != want {
		t.Errorf("Passability() at %+v = %t, want %t", cell, got, want)
	}
}

func cloneVisibleBonus(t *testing.T, state *State, cell geometry.Cell) BonusKind {
	t.Helper()
	for _, public := range state.PublicSnapshot().Cells {
		if public.Cell == cell {
			if public.Kind != CellVisibleBonus {
				t.Fatalf("public cell %+v kind = %q, want %q", cell, public.Kind, CellVisibleBonus)
			}
			return public.Bonus
		}
	}
	t.Fatalf("PublicSnapshot() lacks cell %+v", cell)
	return ""
}

func cloneEffectIDs(state *State) []string {
	snapshot := state.PublicSnapshot()
	ids := make([]string, len(snapshot.Effects))
	for index, effect := range snapshot.Effects {
		ids[index] = effect.ID
	}
	return ids
}

func captureCloneState(state *State) string {
	var captured strings.Builder
	fmt.Fprintf(&captured, "arena=%q;width=%d;height=%d;now_us=%d;", state.arenaCode, state.width, state.height, state.nowUS)
	writeCloneCells(&captured, "starts", state.starts)
	writeCloneStateCells(&captured, state.cells)
	writeCloneDestructions(&captured, state.destroying)
	writeCloneEffects(&captured, state.effects)
	return captured.String()
}

func assertCloneStateCapture(t *testing.T, label string, state *State, want string) {
	t.Helper()
	if got := captureCloneState(state); got != want {
		t.Errorf("%s differs from the pre-call State:\n got: %s\nwant: %s", label, got, want)
	}
}

func writeCloneCells(captured *strings.Builder, name string, cells []geometry.Cell) {
	fmt.Fprintf(captured, "%s=", name)
	if cells == nil {
		captured.WriteString("nil;")
		return
	}
	fmt.Fprintf(captured, "[%d:", len(cells))
	for _, cell := range cells {
		fmt.Fprintf(captured, "(%d,%d)", cell.Col, cell.Row)
	}
	captured.WriteString("];")
}

func writeCloneStateCells(captured *strings.Builder, cells []stateCell) {
	captured.WriteString("cells=")
	if cells == nil {
		captured.WriteString("nil;")
		return
	}
	fmt.Fprintf(captured, "[%d:", len(cells))
	for _, cell := range cells {
		fmt.Fprintf(captured, "{kind=%q;bonus=%q}", cell.kind, cell.concealedBonus)
	}
	captured.WriteString("];")
}

func writeCloneDestructions(captured *strings.Builder, destroying map[geometry.Cell]string) {
	captured.WriteString("destroying=")
	if destroying == nil {
		captured.WriteString("nil;")
		return
	}
	cells := make([]geometry.Cell, 0, len(destroying))
	for cell := range destroying {
		cells = append(cells, cell)
	}
	sort.Slice(cells, func(left, right int) bool {
		if cells[left].Row != cells[right].Row {
			return cells[left].Row < cells[right].Row
		}
		return cells[left].Col < cells[right].Col
	})
	fmt.Fprintf(captured, "[%d:", len(cells))
	for _, cell := range cells {
		fmt.Fprintf(captured, "(%d,%d)=%q", cell.Col, cell.Row, destroying[cell])
	}
	captured.WriteString("];")
}

func writeCloneEffects(captured *strings.Builder, effects map[string]Effect) {
	captured.WriteString("effects=")
	if effects == nil {
		captured.WriteString("nil;")
		return
	}
	ids := make([]string, 0, len(effects))
	for id := range effects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	fmt.Fprintf(captured, "[%d:", len(ids))
	for _, id := range ids {
		effect := effects[id]
		fmt.Fprintf(captured, "{key=%q;id=%q;kind=%q;ends_at_us=%d;", id, effect.ID, effect.Kind, effect.EndsAtUS)
		writeCloneCells(captured, "cells", effect.Cells)
		captured.WriteString("}")
	}
	captured.WriteString("];")
}
