package game

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
)

func rejectedResult(state World) Result {
	clone := cloneState(state)
	restoreRejectedShapes(state, &clone)
	return Result{State: clone}
}

// restoreRejectedShapes keeps the error replacement's nil-versus-empty slice
// shape. cloneState remains the sole deep-copy
// implementation; this helper only replaces zero-length headers.
func restoreRejectedShapes(original World, clone *World) {
	clone.Players = preserveEmptyShape(original.Players, clone.Players)
	for index := range original.Players {
		clone.Players[index].Movement.Held = preserveEmptyShape(original.Players[index].Movement.Held, clone.Players[index].Movement.Held)
		clone.Players[index].Movement.EscapeCells = preserveEmptyShape(original.Players[index].Movement.EscapeCells, clone.Players[index].Movement.EscapeCells)
		clone.Players[index].Equipment.RemainingUses = preserveEmptyShape(original.Players[index].Equipment.RemainingUses, clone.Players[index].Equipment.RemainingUses)
		clone.Players[index].Equipment.Effects = preserveEmptyShape(original.Players[index].Equipment.Effects, clone.Players[index].Equipment.Effects)
		clone.Players[index].Equipment.Actions = preserveEmptyShape(original.Players[index].Equipment.Actions, clone.Players[index].Equipment.Actions)
	}
	clone.Bombs.Bombs = preserveEmptyShape(original.Bombs.Bombs, clone.Bombs.Bombs)
	clone.Pickups.Bonuses = preserveEmptyShape(original.Pickups.Bonuses, clone.Pickups.Bonuses)
	clone.Pickups.Receipts = preserveEmptyShape(original.Pickups.Receipts, clone.Pickups.Receipts)
	for index := range original.Pickups.Receipts {
		clone.Pickups.Receipts[index].Event.Entries = preserveEmptyShape(original.Pickups.Receipts[index].Event.Entries, clone.Pickups.Receipts[index].Event.Entries)
	}
	clone.Mines.Mines = preserveEmptyShape(original.Mines.Mines, clone.Mines.Mines)
	clone.Smoke.Areas = preserveEmptyShape(original.Smoke.Areas, clone.Smoke.Areas)
	clone.Dynamites = preserveEmptyShape(original.Dynamites, clone.Dynamites)
	clone.Fires = preserveEmptyShape(original.Fires, clone.Fires)
	for index := range original.Fires {
		clone.Fires[index].Cells = preserveEmptyShape(original.Fires[index].Cells, clone.Fires[index].Cells)
	}
	clone.PendingDestructions = preserveEmptyShape(original.PendingDestructions, clone.PendingDestructions)
	for index := range original.PendingDestructions {
		clone.PendingDestructions[index].SourceIDs = preserveEmptyShape(original.PendingDestructions[index].SourceIDs, clone.PendingDestructions[index].SourceIDs)
	}
	clone.Round.Participants = preserveEmptyShape(original.Round.Participants, clone.Round.Participants)
	for index := range original.Round.Participants {
		clone.Round.Participants[index].ConfirmedLoot = preserveEmptyShape(original.Round.Participants[index].ConfirmedLoot, clone.Round.Participants[index].ConfirmedLoot)
	}
	clone.pendingIntents = preserveEmptyShape(original.pendingIntents, clone.pendingIntents)
	clone.pendingPickupDeltas = preserveEmptyShape(original.pendingPickupDeltas, clone.pendingPickupDeltas)
}

func preserveEmptyShape[T any](original, clone []T) []T {
	if original == nil {
		return nil
	}
	if len(original) == 0 {
		return make([]T, 0)
	}
	return clone
}

func cloneState(state World) World {
	clone := state
	clone.Map = state.Map.Clone()
	clone.Players = make([]Player, len(state.Players))
	for i, player := range state.Players {
		clone.Players[i] = player
		clone.Players[i].Movement.Held = append([]geometry.Direction(nil), player.Movement.Held...)
		clone.Players[i].Movement.EscapeCells = append([]geometry.Cell(nil), player.Movement.EscapeCells...)
		clone.Players[i].Equipment = cloneEquipment(player.Equipment)
	}
	clone.Bombs.Bombs = append([]bomb.Bomb(nil), state.Bombs.Bombs...)
	clone.Pickups.Bonuses = append([]pickup.Bonus(nil), state.Pickups.Bonuses...)
	clone.Pickups.Receipts = clonePickupReceipts(state.Pickups.Receipts)
	clone.Mines.Mines = append([]mine.Mine(nil), state.Mines.Mines...)
	clone.Smoke.Areas = append([]smoke.Area(nil), state.Smoke.Areas...)
	clone.Dynamites = append([]Dynamite(nil), state.Dynamites...)
	clone.Fires = make([]ActiveFire, len(state.Fires))
	for i, fire := range state.Fires {
		clone.Fires[i] = fire
		clone.Fires[i].Cells = append([]geometry.Cell(nil), fire.Cells...)
	}
	clone.PendingDestructions = cloneDestructions(state.PendingDestructions)
	clone.Round = cloneRound(state.Round)
	clone.pendingIntents = append([]Intent(nil), state.pendingIntents...)
	clone.pendingPickupDeltas = append([]PickupDelta(nil), state.pendingPickupDeltas...)
	return clone
}

func cloneDestructions(state []blast.CrateDestruction) []blast.CrateDestruction {
	clone := make([]blast.CrateDestruction, len(state))
	for i, destruction := range state {
		clone[i] = destruction
		clone[i].SourceIDs = append([]string(nil), destruction.SourceIDs...)
	}
	return clone
}

func cloneEquipment(state equipment.State) equipment.State {
	clone := state
	clone.RemainingUses = append([]equipment.ItemUses(nil), state.RemainingUses...)
	clone.Effects = append([]equipment.Effect(nil), state.Effects...)
	clone.Actions = append([]equipment.ActionReceipt(nil), state.Actions...)
	return clone
}
func clonePickupReceipts(state []pickup.Receipt) []pickup.Receipt {
	clone := make([]pickup.Receipt, len(state))
	for i, receipt := range state {
		clone[i] = receipt
		clone[i].Event.Entries = append([]pickup.CentreEntry(nil), receipt.Event.Entries...)
	}
	return clone
}

// The component packages use complete value snapshots. These adapters exist
// only for one reducer call: World never keeps the generated owner/player or
// hero arrays, so a later decision cannot read a stale mirror.
func bombAdapter(state World) bomb.MatchState {
	owners := make([]bomb.Owner, len(state.Players))
	for i, player := range state.Players {
		owners[i] = bomb.Owner{ID: bomb.OwnerID(player.ID), Alive: player.Equipment.Hero.Alive, Capacity: player.Equipment.OrdinaryBombCapacity, AvailableCharges: player.Equipment.AvailableOrdinaryBombs, PowerBoosts: player.PowerBonusCells}
	}
	return bomb.MatchState{Active: state.Bombs.Active, Owners: owners, Bombs: append([]bomb.Bomb(nil), state.Bombs.Bombs...)}
}

func applyBombAdapter(state *World, resolved bomb.MatchState) {
	state.Bombs.Bombs = append([]bomb.Bomb(nil), resolved.Bombs...)
	// bomb preserves the supplied owner order. Keep that ephemeral order on
	// writeback: IDs may be malformed and duplicated in legacy test state.
	for index := 0; index < len(state.Players) && index < len(resolved.Owners); index++ {
		state.Players[index].Equipment.AvailableOrdinaryBombs = resolved.Owners[index].AvailableCharges
	}
}

func damageAdapter(state World) damage.State {
	heroes := make([]damage.Hero, len(state.Players))
	for i, player := range state.Players {
		heroes[i] = damage.Hero{ID: player.ID, Health: player.Equipment.Hero.Health, MaxHealth: player.Equipment.Hero.MaxHealth, Alive: player.Equipment.Hero.Alive, InvulnerableUntilUS: player.Equipment.Hero.InvulnerableUntilUS}
	}
	return damage.State{Heroes: heroes, AppliedThroughUS: state.Damage.AppliedThroughUS, HasAppliedMoment: state.Damage.HasAppliedMoment}
}

func applyDamageAdapter(state *World, resolved damage.State) {
	state.Damage = DamageProgress{AppliedThroughUS: resolved.AppliedThroughUS, HasAppliedMoment: resolved.HasAppliedMoment}
	// damage returns heroes in its input order. Do not remap its output by ID:
	// the accepted legacy state can carry duplicate IDs.
	for index := 0; index < len(state.Players) && index < len(resolved.Heroes); index++ {
		hero := resolved.Heroes[index]
		state.Players[index].Equipment.Hero = equipment.Hero{Health: hero.Health, MaxHealth: hero.MaxHealth, Alive: hero.Alive, InvulnerableUntilUS: hero.InvulnerableUntilUS}
	}
}

func pickupAdapter(state World) pickup.State {
	players := make([]pickup.Player, len(state.Players))
	for i, player := range state.Players {
		players[i] = pickup.Player{ID: pickup.PlayerID(player.ID), Equipment: cloneEquipment(player.Equipment), PowerBonusCells: player.PowerBonusCells}
	}
	return pickup.State{MatchID: pickup.MatchID(state.Scope.MatchID), Active: state.Pickups.Active, Players: players, Bonuses: append([]pickup.Bonus(nil), state.Pickups.Bonuses...), Receipts: clonePickupReceipts(state.Pickups.Receipts)}
}

// applyPickupPhase mirrors the former world ordering: pickup receives the
// player facts from before commands at this moment, then returns only the
// facts the former owner application could replace. Action stock, effects,
// selection, and receipts remain the current Player values.
func applyPickupPhase(state *World, resolved pickup.State) {
	state.Pickups.Bonuses = append([]pickup.Bonus(nil), resolved.Bonuses...)
	state.Pickups.Receipts = clonePickupReceipts(resolved.Receipts)
	for _, player := range resolved.Players {
		if index := playerIndex(state.Players, string(player.ID)); index >= 0 {
			current := &state.Players[index].Equipment
			current.OrdinaryBombCapacity = player.Equipment.OrdinaryBombCapacity
			current.AvailableOrdinaryBombs = player.Equipment.AvailableOrdinaryBombs
			current.SpeedMilliCellsPerSecond = player.Equipment.SpeedMilliCellsPerSecond
			current.Hero = player.Equipment.Hero
			state.Players[index].PowerBonusCells = player.PowerBonusCells
		}
	}
}
func cloneRound(state round.State) round.State {
	clone := state
	clone.Participants = make([]round.Participant, len(state.Participants))
	for i, p := range state.Participants {
		clone.Participants[i] = p
		clone.Participants[i].ConfirmedLoot = append([]round.Loot(nil), p.ConfirmedLoot...)
	}
	return clone
}
func playerIndex(players []Player, id string) int {
	for i, player := range players {
		if player.ID == id {
			return i
		}
	}
	return -1
}
func hasBomb(bombs []bomb.Bomb, cell geometry.Cell) bool {
	for _, placed := range bombs {
		if placed.Cell == cell {
			return true
		}
	}
	return false
}
func passable(grid geometry.LocalGrid, cell geometry.Cell) bool {
	col, row := cell.Col-grid.Origin.Col, cell.Row-grid.Origin.Row
	if col < 0 || row < 0 || col >= grid.WidthCells || row >= grid.HeightCells {
		return false
	}
	return grid.Passable[row*grid.WidthCells+col]
}
func sameCells(a, b []geometry.Cell) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func sameMovement(a, b movement.State) bool {
	return a.Position == b.Position && a.Carry == b.Carry && sameCells(a.EscapeCells, b.EscapeCells) && len(a.Held) == len(b.Held) && func() bool {
		for i := range a.Held {
			if a.Held[i] != b.Held[i] {
				return false
			}
		}
		return true
	}()
}
func hasImmediateDamage(state World, playerID string, now int64) bool {
	for _, fire := range state.Fires {
		if fire.ExpiresAtUS <= now {
			continue
		}
		for _, player := range state.Players {
			if player.ID != playerID {
				continue
			}
			for _, cell := range fire.Cells {
				inside, err := geometry.FireBand(cell, player.Movement.Position, geometry.Right)
				if err == nil && inside && geometry.ResolveCell(player.Movement.Position).Row == cell.Row {
					return true
				}
			}
		}
	}
	for _, placed := range state.Mines.Mines {
		if now < placed.PlacedAtUS+mine.ArmDelayUS {
			continue
		}
		for _, player := range state.Players {
			if player.ID == playerID && geometry.ResolveCell(player.Movement.Position) == placed.Cell {
				return true
			}
		}
	}
	return false
}
