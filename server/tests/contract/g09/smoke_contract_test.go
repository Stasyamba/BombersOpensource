package g09_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
)

// TestSmokePublicContract proves a downstream world can observe immutable
// remaining lifetime without importing map, damage, movement, or UI state.
func TestSmokePublicContract(t *testing.T) {
	request := smoke.StartRequest{
		ID: "public-smoke", Origin: geometry.Cell{Col: 4, Row: 3},
		AtUS: 0,
	}
	state, area, err := smoke.Start(smoke.State{MatchActive: true}, request)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if area.ExpiresAtUS != smoke.LifetimeUS {
		t.Fatalf("area expiry = %d, want %d", area.ExpiresAtUS, smoke.LifetimeUS)
	}
	state, err = smoke.AdvanceTo(state, 1)
	if err != nil {
		t.Fatalf("AdvanceTo() error = %v", err)
	}
	public, err := smoke.PublicSnapshot(state)
	if err != nil {
		t.Fatalf("PublicSnapshot() error = %v", err)
	}
	if len(public.Areas) != 1 || public.Areas[0].ExpiresAtUS-public.AtUS != smoke.LifetimeUS-1 {
		t.Fatalf("public recovery state = %#v, want one area with exact remaining lifetime", public)
	}
	restored, err := smoke.Restore(public)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if !reflect.DeepEqual(restored.Areas, []smoke.Area{area}) {
		t.Fatalf("restored areas = %#v, want %#v", restored.Areas, []smoke.Area{area})
	}
}

func TestSmokePublicContractRejectsUnrepresentableExpiryWithoutMutation(t *testing.T) {
	lastStart := int64(math.MaxInt64 - smoke.LifetimeUS)
	state := smoke.State{MatchActive: true, NowUS: lastStart, Areas: nil}
	request := smoke.StartRequest{
		ID: "overflow", Origin: geometry.Cell{}, AtUS: lastStart + 1,
	}
	beforeState := state
	beforeRequest := request
	next, _, err := smoke.Start(state, request)
	if !errors.Is(err, smoke.ErrInvalidTime) {
		t.Fatalf("Start() error = %v, want ErrInvalidTime", err)
	}
	if !reflect.DeepEqual(next, beforeState) || !reflect.DeepEqual(state, beforeState) || !reflect.DeepEqual(request, beforeRequest) {
		t.Errorf("overflow rejection mutated input or replacement: next=%#v state=%#v request=%#v", next, state, request)
	}
}

func TestSmokePublicContractRestoresLogicalClockAndRejectsMalformedSnapshot(t *testing.T) {
	public := smoke.PublicState{
		AtUS: 20_000_000, MatchActive: true,
		Areas: []smoke.PublicArea{{
			ID: "recoverable", Origin: geometry.Cell{Col: 4, Row: 3}, StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS,
		}},
	}
	restored, err := smoke.Restore(public)
	if err != nil {
		t.Fatalf("Restore(recoverable public state) error = %v", err)
	}
	if restored.NowUS != public.AtUS || !restored.MatchActive || len(restored.Areas) != 1 {
		t.Fatalf("restored public state = %#v, want active state at %d with one area", restored, public.AtUS)
	}
	equal, err := smoke.AdvanceTo(restored, public.AtUS)
	if err != nil {
		t.Fatalf("AdvanceTo(equal restored time) error = %v", err)
	}
	if !reflect.DeepEqual(equal, restored) {
		t.Errorf("equal restored AdvanceTo = %#v, want %#v", equal, restored)
	}

	expired := smoke.PublicState{
		AtUS: smoke.LifetimeUS, MatchActive: true,
		Areas: []smoke.PublicArea{{ID: "expired", StartsAtUS: 0, ExpiresAtUS: smoke.LifetimeUS}},
	}
	before := smoke.PublicState{AtUS: expired.AtUS, MatchActive: expired.MatchActive, Areas: append([]smoke.PublicArea(nil), expired.Areas...)}
	invalid, err := smoke.Restore(expired)
	if !errors.Is(err, smoke.ErrInvalidState) {
		t.Fatalf("Restore(expired public state) error = %v, want ErrInvalidState", err)
	}
	if !reflect.DeepEqual(invalid, smoke.State{}) || !reflect.DeepEqual(expired, before) {
		t.Errorf("expired Restore changed output/input: state=%#v public=%#v want zero/%#v", invalid, expired, before)
	}
}
