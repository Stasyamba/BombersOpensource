package botbehavior

import legacy "github.com/Stasyamba/BombersOpensource/server/internal/legacybotbehavior"

func decideLegacy(o Observation, m Memory) (Intent, Memory) {
	in := legacy.Observation{Self: o.Self, SelfProfileID: o.SelfProfileID}
	for _, p := range o.Players {
		in.Players = append(in.Players, legacy.Player{Name: p.Name, X: p.X, Y: p.Y, Alive: p.Alive, Charges: p.Charges, OrdinaryPowerCells: p.OrdinaryPowerCells})
	}
	for _, p := range o.Tiles {
		in.Tiles = append(in.Tiles, legacy.Tile{X: p.X, Y: p.Y, Kind: p.Kind})
	}
	for _, p := range o.Bombs {
		in.Bombs = append(in.Bombs, legacy.Bomb{X: p.X, Y: p.Y, Kind: p.Kind, Owner: p.Owner})
	}
	for _, p := range o.Fires {
		in.Fires = append(in.Fires, legacy.Cell{X: p.X, Y: p.Y})
	}
	memory := legacy.Memory{RandomState: m.RandomState, LastDirection: m.LastDirection, TargetCell: legacy.Cell(m.TargetCell), TargetRisk: m.TargetRisk, TargetTicks: m.TargetTicks, TargetValid: m.TargetValid, LastBombCell: legacy.Cell(m.LastBombCell), PendingTicks: m.PendingTicks, Bombed: m.Bombed}
	intent, next := legacy.Decide(in, memory)
	m.RandomState, m.LastDirection, m.TargetCell, m.TargetRisk, m.TargetTicks, m.TargetValid, m.LastBombCell, m.PendingTicks, m.Bombed = next.RandomState, next.LastDirection, Cell(next.TargetCell), next.TargetRisk, next.TargetTicks, next.TargetValid, Cell(next.LastBombCell), next.PendingTicks, next.Bombed
	return Intent{Direction: intent.Direction, Bomb: intent.Bomb}, m
}
