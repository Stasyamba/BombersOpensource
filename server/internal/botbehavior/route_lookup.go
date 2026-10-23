package botbehavior

import "math/bits"

// This view belongs to one frozen reachable query. It copies existing map
// predicates, never projects a new threat rule or reuses another query's data.
type routeQueryLookup struct {
	width, height int
	powers        []routePowerCell
	models        [65]*routeLookupModel
}

type routePowerCell struct {
	bit   uint64
	known bool
}

type routeSafetyCell struct {
	closing int64
	safe    bool
	known   bool
}

type routeLookupModel struct {
	field *hazards
	cells []routeSafetyCell
}

func newRouteQueryLookup(field *hazards, seen *routeSeen) routeQueryLookup {
	lookup := routeQueryLookup{}
	// Sparse/unsupported rectangles keep the original map operations. Bounds
	// were checked for exact indexing by newRouteSeen; no search is truncated.
	if seen.width == 0 || len(field.tiles) != seen.width*seen.height {
		return lookup
	}
	lookup.width, lookup.height = seen.width, seen.height
	lookup.powers = make([]routePowerCell, len(field.tiles))
	for cell := range field.tiles {
		bit, known := field.powerBits[cell]
		lookup.powers[cell.Y*lookup.width+cell.X] = routePowerCell{bit, known}
	}
	return lookup
}

func (lookup *routeQueryLookup) index(cell Cell) (int, bool) {
	if lookup.width == 0 || cell.X < 0 || cell.Y < 0 || cell.X >= lookup.width || cell.Y >= lookup.height {
		return 0, false
	}
	return cell.Y*lookup.width + cell.X, true
}

func (lookup *routeQueryLookup) pickup(forecast *powerForecast, mask uint64, cell Cell) (uint64, bool) {
	index, ok := lookup.index(cell)
	if !ok || !forecast.enabled {
		return forecast.pickup(mask, cell)
	}
	power := lookup.powers[index]
	if power.known && forecast.field.powerOverflow {
		return mask, false
	}
	return mask | power.bit, true
}

func (lookup *routeQueryLookup) model(forecast *powerForecast, mask uint64) (*hazards, *routeLookupModel) {
	if lookup.width == 0 {
		return forecast.model(mask), nil
	}
	// The sole key is popcount(uint64), exactly the existing model cache key.
	// It always lies in0..64, even for sparse/high-bit initial masks.
	count := bits.OnesCount64(mask)
	if model := lookup.models[count]; model != nil {
		return model.field, model
	}
	future := forecast.model(mask)
	model := &routeLookupModel{field: future, cells: make([]routeSafetyCell, len(lookup.powers))}
	for index := range model.cells {
		cell := Cell{index % lookup.width, index / lookup.width}
		closing, known := future.spiralAt[cell]
		model.cells[index] = routeSafetyCell{closing: closing, known: known, safe: future.safe(cell)}
	}
	lookup.models[count] = model
	return future, model
}

func (lookup *routeQueryLookup) safe(model *routeLookupModel, future *hazards, cell Cell) bool {
	if index, ok := lookup.index(cell); ok && model != nil {
		return model.cells[index].safe
	}
	return future.safe(cell)
}

func (lookup *routeQueryLookup) safeThrough(model *routeLookupModel, future *hazards, cell Cell, untilUS int64) bool {
	if index, ok := lookup.index(cell); ok && model != nil {
		entry := model.cells[index]
		return !entry.known || untilUS+spiralClearanceUS < entry.closing
	}
	return future.safeThrough(cell, untilUS)
}
