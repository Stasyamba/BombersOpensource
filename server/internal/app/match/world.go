package match

import (
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

// newWorld translates only trusted, frozen D05 profile snapshots and the
// accepted F04 release into the G13 aggregate. Network input is added later as
// game.Command; this constructor never receives a client position or damage.
func newWorld(release catalog.Release, matchID string, profiles []domainprofile.Snapshot) (game.World, error) {
	return NewWorldOnMap(release, matchID, "fields-1", 1, profiles)
}

func NewWorldOnMap(release catalog.Release, matchID, mapCode string, seed uint64, profiles []domainprofile.Snapshot) (game.World, error) {
	if len(profiles) < 2 || len(profiles) > 4 {
		return game.World{}, fmt.Errorf("participants must be 2 through 4")
	}
	arena, ok := release.Map(mapCode)
	if !ok {
		return game.World{}, fmt.Errorf("accepted map %q missing", mapCode)
	}
	mapState, err := mapstate.New(mapstate.Config{Arena: arena, Participants: len(profiles), Seed: seed})
	if err != nil {
		return game.World{}, err
	}
	manifest := release.Manifest()
	chars := map[string]catalog.Character{}
	for _, character := range manifest.Characters {
		chars[character.Code] = character
	}
	itemTierCaps := make(map[string]int64, len(manifest.Items))
	for _, item := range manifest.Items {
		itemTierCaps[item.Code] = int64(item.MaxUsesPerMatch)
	}
	state := game.World{Scope: game.Scope{MatchID: matchID, RoundID: matchID + ":1"}, Rewards: manifest.Rewards, Map: mapState, Mines: mine.State{Active: true}, Smoke: smoke.State{MatchActive: true}, Spiral: game.SpiralProgress{Config: spiral.Config{WidthCells: int64(arena.Width), HeightCells: int64(arena.Height)}}, Round: round.State{Result: round.Result{Status: round.InProgress}}}
	starts := mapState.Starts()
	for index, profile := range profiles {
		character, found := chars[profile.SelectedCharacterCode]
		if !found {
			return game.World{}, fmt.Errorf("selected character %q absent", profile.SelectedCharacterCode)
		}
		uses := make([]equipment.ItemUses, 0, len(profile.OwnedItems))
		for _, item := range profile.OwnedItems {
			if item.Code == profile.SelectedItemCode && item.OwnedUses > 0 {
				if item.OwnedUses > itemTierCaps[item.Code] {
					return game.World{}, fmt.Errorf("invalid frozen purchase tiers for %q", item.Code)
				}
				uses = append(uses, equipment.ItemUses{Item: equipment.ItemCode(item.Code), Uses: int(item.OwnedUses) * catalog.ItemUsesPerTier(item.Code)})
			}
		}
		equip, err := equipment.StartMatch(equipment.MatchID(matchID), equipment.Profile{OwnerID: equipment.OwnerID(profile.ID), Character: equipment.CharacterStats{Code: character.Code, MaxHealth: character.MaxHealth, BaseBombCapacity: character.BaseBombCapacity, BaseBombRangeCells: character.BaseBombRangeCells, SpeedMilliCellsPerSecond: character.SpeedMilliCellsPerSecond}, SelectedItem: equipment.ItemCode(profile.SelectedItemCode), OwnedUses: uses})
		if err != nil {
			return game.World{}, err
		}
		position := geometry.Point{X: starts[index].Col * 40_000, Y: starts[index].Row * 40_000}
		state.Players = append(state.Players, game.Player{ID: profile.ID, Movement: movement.State{Position: position}, Equipment: equip})
		state.Round.Participants = append(state.Round.Participants, round.Participant{ID: profile.ID, Status: round.Alive})
	}
	state.Bombs.Active = true
	state.Pickups.Active = true
	return state, nil
}
