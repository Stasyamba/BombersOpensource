package game

import (
	"strconv"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
)

func activateExplosions(state *World, now int64) error {
	sources := make([]blast.Source, 0)
	sourceDamage := make(map[string]int)
	sourceKind := make(map[string]blast.SourceKind)
	sourceCell := make(map[string]geometry.Cell)
	if now%bomb.PulseIntervalUS == 0 {
		next, explosions, err := bomb.Activate(bombAdapter(*state), bomb.ActivationRequest{AtUS: now})
		if err != nil {
			return err
		}
		applyBombAdapter(state, next)
		for _, explosion := range explosions {
			sources = append(sources, blast.Source{ID: string(explosion.BombID), Kind: blast.SourceOrdinaryBomb, Cell: explosion.Cell, RangeCells: explosion.RangeCells})
			sourceDamage[string(explosion.BombID)] = 5
			sourceKind[string(explosion.BombID)] = blast.SourceOrdinaryBomb
			sourceCell[string(explosion.BombID)] = explosion.Cell
		}
	}
	remainingDynamites := state.Dynamites[:0]
	for _, dynamite := range state.Dynamites {
		if dynamite.PlacedAtUS+dynamite.Weapon.FuseUS > now {
			remainingDynamites = append(remainingDynamites, dynamite)
			continue
		}
		sources = append(sources, blast.Source{ID: dynamite.ID, Kind: blast.SourceDynamite, Cell: dynamite.Cell, RangeCells: dynamite.Weapon.BaseRangeCells})
		sourceDamage[dynamite.ID] = dynamite.Weapon.Damage
		sourceKind[dynamite.ID] = blast.SourceDynamite
		sourceCell[dynamite.ID] = dynamite.Cell
	}
	state.Dynamites = append([]Dynamite(nil), remainingDynamites...)
	if len(sources) == 0 {
		return nil
	}
	public := state.Map.PublicSnapshot()
	arena := blast.PreparedArena{WidthCells: int64(len(public.Cells)), HeightCells: 1}
	grid := state.Map.Passability()
	arena.WidthCells, arena.HeightCells = grid.WidthCells, grid.HeightCells
	arena.Cells = make([]blast.PreparedCell, len(public.Cells))
	for i, cell := range public.Cells {
		arena.Cells[i] = blast.PreparedCell{Cell: cell.Cell, Kind: cell.Kind}
	}
	groupID := state.Scope.MatchID + "/" + state.Scope.RoundID + "/" + strconv.FormatInt(now, 10)
	resolved, err := blast.Resolve(blast.Request{GroupID: groupID, AtUS: now, Arena: arena, Sources: sources})
	if err != nil {
		return err
	}
	for _, destruction := range resolved.Destructions {
		if err := state.Map.StartCrateDestruction(destruction.Cell, destruction.ID); err != nil {
			return err
		}
		state.PendingDestructions = replaceDestruction(state.PendingDestructions, destruction)
	}
	for _, fire := range resolved.Fires {
		if err := state.Map.StartEffect(mapstate.Effect{ID: fire.ID, Kind: mapstate.EffectFire, Cells: fire.Cells, EndsAtUS: fire.ExpiresAtUS}); err != nil {
			return err
		}
		state.Fires = append(state.Fires, ActiveFire{ID: fire.ID, SourceID: fire.SourceID, Origin: sourceCell[fire.SourceID], Kind: string(sourceKind[fire.SourceID]), Damage: sourceDamage[fire.SourceID], Cells: append([]geometry.Cell(nil), fire.Cells...), ExpiresAtUS: fire.ExpiresAtUS})
	}
	return nil
}

func replaceDestruction(destructions []blast.CrateDestruction, replacement blast.CrateDestruction) []blast.CrateDestruction {
	replacement.SourceIDs = append([]string(nil), replacement.SourceIDs...)
	for index := range destructions {
		if destructions[index].Cell == replacement.Cell {
			destructions[index] = replacement
			return destructions
		}
	}
	return append(destructions, replacement)
}

func expireDestructions(state *World, now int64) ([]geometry.Cell, error) {
	opened := make([]geometry.Cell, 0)
	pending := state.PendingDestructions[:0]
	for _, destruction := range state.PendingDestructions {
		if destruction.ExpiresAtUS > now {
			pending = append(pending, destruction)
			continue
		}
		completed, err := state.Map.CompleteCrateDestruction(destruction.Cell, destruction.ID)
		if err != nil {
			return nil, err
		}
		if completed {
			opened = append(opened, destruction.Cell)
		}
	}
	state.PendingDestructions = cloneDestructions(pending)
	active := state.Fires[:0]
	for _, fire := range state.Fires {
		if fire.ExpiresAtUS > now {
			active = append(active, fire)
		}
	}
	state.Fires = append([]ActiveFire(nil), active...)
	return opened, nil
}
