package botbehavior

import (
	"math"
	"math/bits"
)

// Public power grows the owner’s ordinary bomb rays by one cell per pickup.
// Positive addBomb ranges belong only to self or a proposed self placement;
// Dynamite, foreign zero-range rays and already emitted fire never grow here.
func (field *hazards) afterPowerGain(gain int) *hazards {
	if gain == 0 || len(field.ownedPowers) == 0 {
		return field
	}
	future := field.clone()
	for origin, power := range field.ownedPowers {
		limit := math.MaxInt
		if gain <= math.MaxInt-power {
			limit = power + gain
		}
		future.ownedPowers[origin] = limit
		for _, direction := range directions {
			for cell, d := advance(origin, direction), 1; passable(field.tiles[cell]) && d <= limit; cell, d = advance(cell, direction), d+1 {
				if d > power {
					future.danger[cell]++
				}
			}
		}
	}
	return future
}

type powerForecast struct {
	field   *hazards
	enabled bool
	cache   map[int]*hazards
}

func forecastPower(field *hazards, player Player) powerForecast {
	return powerForecast{field: field, enabled: player.Name == field.selfName && len(field.ownedPowers) > 0 && field.powerCount > 0,
		cache: map[int]*hazards{0: field}}
}

func (forecast *powerForecast) model(mask uint64) *hazards {
	count := bits.OnesCount64(mask)
	if cached, found := forecast.cache[count]; found {
		return cached
	}
	projected := forecast.field.afterPowerGain(count)
	forecast.cache[count] = projected
	return projected
}

func (forecast *powerForecast) pickup(mask uint64, cell Cell) (uint64, bool) {
	if !forecast.enabled {
		return mask, true
	}
	bit, power := forecast.field.powerBits[cell]
	if power && forecast.field.powerOverflow {
		// Official release maps have eight power bonuses. An oversized
		// malformed observation cannot silently lose an unrepresentable bit.
		return mask, false
	}
	return mask | bit, true
}

// A pickup occurs on entry, before reaching the new cell centre. Evaluate the
// actual containing-cell boundary, including the turn's axis alignment.
func pickupEntry(player Player, from Cell, direction step) Player {
	entry := player
	entry.X, entry.Y = float64(from.X), float64(from.Y)
	entry.X += float64(direction.dx) * .5
	entry.Y += float64(direction.dy) * .5
	return entry
}

func (field *hazards) afterApproachPower(routes []routeNode, index int, self Player) (*hazards, Player) {
	mask := uint64(0)
	for cursor := index; cursor >= 0; cursor = routes[cursor].parent {
		if routes[cursor].depth > 0 {
			mask |= field.powerBits[routes[cursor].cell]
		}
	}
	if mask == 0 {
		return field, self
	}
	gain := bits.OnesCount64(mask)
	if gain > math.MaxInt-self.OrdinaryPowerCells {
		self.OrdinaryPowerCells = math.MaxInt
	} else {
		self.OrdinaryPowerCells += gain
	}
	future := field.afterPowerGain(gain).clone()
	future.tiles = make(map[Cell]string, len(field.tiles))
	for cell, kind := range field.tiles {
		future.tiles[cell] = kind
	}
	future.powerBits = make(map[Cell]uint64, len(field.powerBits))
	for cell, bit := range field.powerBits {
		if bit&mask != 0 {
			future.tiles[cell] = "floor"
		} else {
			future.powerBits[cell] = bit
		}
	}
	future.powerCount = len(future.powerBits)
	return future, self
}
