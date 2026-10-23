package game

import (
	"sort"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
)

func advanceMovement(state *World, elapsed int64) ([]movementObservation, error) {
	if elapsed < 0 {
		return nil, ErrInvalidStep
	}
	observations := make([]movementObservation, 0)
	for index := range state.Players {
		if !state.Players[index].Equipment.Hero.Alive {
			continue
		}
		grid := movementGrid(*state, index)
		speed := int64(state.Players[index].Equipment.SpeedMilliCellsPerSecond) * geometry.UnitsPerCell / 1000
		advanced, err := movement.Advance(movement.AdvanceRequest{State: state.Players[index].Movement, Grid: grid, SpeedUnitsPerSecond: speed, ElapsedUS: elapsed})
		if err != nil {
			return nil, err
		}
		state.Players[index].Movement = advanced.State
		for _, segment := range advanced.Segments {
			observations = append(observations, movementObservation{PlayerID: state.Players[index].ID, Segment: segment})
		}
	}
	return observations, nil
}

func nextMovementContact(state World, baseUS, untilUS int64) (int64, bool) {
	projection := cloneState(state)
	observations, err := advanceMovement(&projection, untilUS-baseUS)
	if err != nil {
		return 0, false
	}
	next := int64(0)
	found := false
	consider := func(at int64) {
		if at <= baseUS || at > untilUS || found && at >= next {
			return
		}
		next, found = at, true
	}
	for _, observation := range observations {
		for _, fire := range state.Fires {
			for _, cell := range fire.Cells {
				if at, _, ok := segmentCrossing(observation, baseUS, cell, true, movementSpeed(state, observation.PlayerID)); ok {
					consider(at)
				}
			}
		}
		for _, placed := range state.Mines.Mines {
			if at, _, ok := segmentCrossing(observation, baseUS, placed.Cell, false, movementSpeed(state, observation.PlayerID)); ok && at >= placed.PlacedAtUS+mine.ArmDelayUS {
				consider(at)
			}
		}
		for _, bonus := range state.Pickups.Bonuses {
			if at, _, ok := segmentCrossing(observation, baseUS, bonus.Cell, false, movementSpeed(state, observation.PlayerID)); ok {
				consider(at)
			}
		}
	}
	return next, found
}

func movementGrid(state World, moverIndex int) geometry.LocalGrid {
	grid := state.Map.Passability()
	for _, placed := range state.Bombs.Bombs {
		setPassable(&grid, placed.Cell, false)
	}
	for _, dynamite := range state.Dynamites {
		setPassable(&grid, dynamite.Cell, false)
	}
	for _, cell := range state.Players[moverIndex].Movement.EscapeCells {
		setPassable(&grid, cell, true)
	}
	return grid
}

func setPassable(grid *geometry.LocalGrid, cell geometry.Cell, value bool) {
	column, row := cell.Col-grid.Origin.Col, cell.Row-grid.Origin.Row
	if column >= 0 && row >= 0 && column < grid.WidthCells && row < grid.HeightCells {
		grid.Passable[row*grid.WidthCells+column] = value
	}
}

func occupiedPlacement(state World, cell geometry.Cell) bool {
	if hasBomb(state.Bombs.Bombs, cell) {
		return true
	}
	for _, mine := range state.Mines.Mines {
		if mine.Cell == cell {
			return true
		}
	}
	for _, bonus := range state.Pickups.Bonuses {
		if bonus.Cell == cell {
			return true
		}
	}
	for _, visible := range state.Map.PublicSnapshot().Cells {
		if visible.Cell == cell && visible.Kind == mapstate.CellVisibleBonus {
			return true
		}
	}
	for _, dynamite := range state.Dynamites {
		if dynamite.Cell == cell {
			return true
		}
	}
	return false
}

func resolveMovementObservations(state *World, baseUS, endUS int64, observations []movementObservation, ties map[string]uint64) (movementEvents, error) {
	fireByTime := make(map[int64][]damage.Contact)
	mineByTime := make(map[int64]map[string][]mine.Entry)
	pickupByTime := make(map[int64]map[pickup.BonusID][]pickup.CentreEntry)
	times := make(map[int64]struct{})
	for _, observation := range observations {
		for _, fire := range state.Fires {
			for _, cell := range fire.Cells {
				if at, _, ok := segmentCrossing(observation, baseUS, cell, true, movementSpeed(*state, observation.PlayerID)); ok {
					fireByTime[at] = append(fireByTime[at], damage.Contact{HeroID: observation.PlayerID, Kind: damage.OrdinaryDamage, Amount: fire.Damage})
					times[at] = struct{}{}
				}
			}
		}
		for _, placed := range state.Mines.Mines {
			if at, position, ok := segmentCrossing(observation, baseUS, placed.Cell, false, movementSpeed(*state, observation.PlayerID)); ok {
				entries := mineByTime[at]
				if entries == nil {
					entries = make(map[string][]mine.Entry)
					mineByTime[at] = entries
				}
				entries[placed.ID] = append(entries[placed.ID], mine.Entry{HeroID: observation.PlayerID, Position: position, EnteredAtUS: at})
				times[at] = struct{}{}
			}
		}
		for _, bonus := range state.Pickups.Bonuses {
			if at, _, ok := segmentCrossing(observation, baseUS, bonus.Cell, false, movementSpeed(*state, observation.PlayerID)); ok {
				entries := pickupByTime[at]
				if entries == nil {
					entries = make(map[pickup.BonusID][]pickup.CentreEntry)
					pickupByTime[at] = entries
				}
				entries[bonus.ID] = append(entries[bonus.ID], pickup.CentreEntry{PlayerID: pickup.PlayerID(observation.PlayerID), AtUS: at})
				times[at] = struct{}{}
			}
		}
	}
	ordered := make([]int64, 0, len(times))
	for at := range times {
		ordered = append(ordered, at)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	for _, at := range ordered {
		if at <= baseUS || at == endUS {
			continue
		}
		contacts := append([]damage.Contact(nil), fireByTime[at]...)
		mineContacts, err := resolveMinesAt(state, at, mineByTime[at], ties)
		if err != nil {
			return movementEvents{}, err
		}
		contacts = append(contacts, mineContacts...)
		pickupPhase := pickupAdapter(*state)
		if err := resolvePickupsAt(state, &pickupPhase, at, pickupByTime[at], ties); err != nil {
			return movementEvents{}, err
		}
		if err := applyDamageAndRound(state, at, contacts, nil); err != nil {
			return movementEvents{}, err
		}
	}
	return movementEvents{AtUS: endUS, Contacts: fireByTime[endUS], Mines: mineByTime[endUS], Pickups: pickupByTime[endUS]}, nil
}

func movementSpeed(state World, id string) int64 {
	return int64(state.Players[playerIndex(state.Players, id)].Equipment.SpeedMilliCellsPerSecond) * geometry.UnitsPerCell / 1000
}

func segmentCrossing(observation movementObservation, baseUS int64, cell geometry.Cell, fire bool, speed int64) (int64, geometry.Point, bool) {
	segment := observation.Segment
	from, to := segment.From, segment.To
	axisFrom, axisTo, fixed, target, valid := int64(0), int64(0), int64(0), int64(0), false
	switch segment.Direction {
	case geometry.Right:
		axisFrom, axisTo, fixed = from.X, to.X, from.Y
		target = cell.Col*geometry.UnitsPerCell - geometry.UnitsPerCell/2
		if fire {
			target = cell.Col*geometry.UnitsPerCell - 3*geometry.UnitsPerCell/4
		}
		valid = geometry.ResolveCell(geometry.Point{Y: fixed}).Row == cell.Row
	case geometry.Left:
		axisFrom, axisTo, fixed = from.X, to.X, from.Y
		target = cell.Col*geometry.UnitsPerCell + geometry.UnitsPerCell/2
		if fire {
			target = cell.Col*geometry.UnitsPerCell + 3*geometry.UnitsPerCell/4
		}
		valid = geometry.ResolveCell(geometry.Point{Y: fixed}).Row == cell.Row
	case geometry.Down:
		axisFrom, axisTo, fixed = from.Y, to.Y, from.X
		target = cell.Row*geometry.UnitsPerCell - geometry.UnitsPerCell/2
		if fire {
			target = cell.Row*geometry.UnitsPerCell - 3*geometry.UnitsPerCell/4
		}
		valid = geometry.ResolveCell(geometry.Point{X: fixed}).Col == cell.Col
	case geometry.Up:
		axisFrom, axisTo, fixed = from.Y, to.Y, from.X
		target = cell.Row*geometry.UnitsPerCell + geometry.UnitsPerCell/2
		if fire {
			target = cell.Row*geometry.UnitsPerCell + 3*geometry.UnitsPerCell/4
		}
		valid = geometry.ResolveCell(geometry.Point{X: fixed}).Col == cell.Col
	}
	if !valid || (axisTo >= axisFrom && (target < axisFrom || target > axisTo)) || (axisTo < axisFrom && (target > axisFrom || target < axisTo)) {
		return 0, geometry.Point{}, false
	}
	targetDistance := target - axisFrom
	if targetDistance < 0 {
		targetDistance = -targetDistance
	}
	elapsed := (targetDistance*1_000_000 + speed - 1) / speed
	if elapsed > segment.ToUS-segment.FromUS {
		return 0, geometry.Point{}, false
	}
	point := from
	switch segment.Direction {
	case geometry.Right, geometry.Left:
		point.X = target
	case geometry.Up, geometry.Down:
		point.Y = target
	}
	return baseUS + segment.FromUS + elapsed, point, true
}
