package mapstate

import "github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"

// Clone returns an independent copy of state.
func (state *State) Clone() *State {
	if state == nil {
		return nil
	}

	clone := &State{
		arenaCode: state.arenaCode,
		width:     state.width,
		height:    state.height,
		nowUS:     state.nowUS,
	}
	if state.starts != nil {
		clone.starts = make([]geometry.Cell, len(state.starts))
		copy(clone.starts, state.starts)
	}
	if state.cells != nil {
		clone.cells = make([]stateCell, len(state.cells))
		copy(clone.cells, state.cells)
	}
	if state.destroying != nil {
		clone.destroying = make(map[geometry.Cell]string, len(state.destroying))
		for cell, effectID := range state.destroying {
			clone.destroying[cell] = effectID
		}
	}
	if state.effects != nil {
		clone.effects = make(map[string]Effect, len(state.effects))
		for id, effect := range state.effects {
			if effect.Cells != nil {
				cells := make([]geometry.Cell, len(effect.Cells))
				copy(cells, effect.Cells)
				effect.Cells = cells
			}
			clone.effects[id] = effect
		}
	}
	return clone
}
