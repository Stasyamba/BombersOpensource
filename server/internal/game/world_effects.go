package game

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

var ErrInvalidResultMoment = errors.New("game: invalid result moment")

// ResultMomentUS decodes the exact logical moment written by applyDamageAndRound.
// A terminal consumer must reject malformed metadata instead of awarding zero
// survival time or using the later end of its Step request.
func ResultMomentUS(scope Scope, batchID string, observedNowUS int64) (int64, error) {
	prefix := scope.MatchID + "/" + scope.RoundID + "/result/"
	if scope.MatchID == "" || scope.RoundID == "" || observedNowUS < 0 || !strings.HasPrefix(batchID, prefix) {
		return 0, ErrInvalidResultMoment
	}
	suffix := strings.TrimPrefix(batchID, prefix)
	moment, err := strconv.ParseInt(suffix, 10, 64)
	if err != nil || moment < 0 || moment > observedNowUS || strconv.FormatInt(moment, 10) != suffix {
		return 0, ErrInvalidResultMoment
	}
	return moment, nil
}

func advanceSpiral(state *World, now int64) ([]round.Elimination, error) {
	if state.Spiral.Config.WidthCells <= 0 || state.Spiral.Config.HeightCells <= 0 {
		return nil, nil
	}
	scheduler, err := spiral.New(state.Spiral.Config)
	if err != nil {
		return nil, err
	}
	if _, err := scheduler.AdvanceTo(state.Spiral.AdvancedUS); err != nil {
		return nil, err
	}
	events, err := scheduler.AdvanceTo(now)
	if err != nil {
		return nil, err
	}
	state.Spiral.AdvancedUS = now
	deaths := make([]round.Elimination, 0)
	for _, event := range events {
		if err := state.Map.PlaceDeadlyWall(event.Cell); err != nil {
			return nil, err
		}
		for i, player := range state.Players {
			if geometry.ResolveCell(player.Movement.Position) == event.Cell && player.Equipment.Hero.Alive {
				state.Players[i].Equipment.Hero.Alive, state.Players[i].Equipment.Hero.Health, state.Players[i].Equipment.Hero.InvulnerableUntilUS = false, 0, 0
				deaths = append(deaths, round.Elimination{ParticipantID: player.ID, Cause: round.NormalDeath})
			}
		}
	}
	return deaths, nil
}

func fireContacts(state World, _ int64) ([]damage.Contact, error) {
	return fireContactsFor(state, state.Fires)
}

func fireContactsFor(state World, fires []ActiveFire) ([]damage.Contact, error) {
	contacts := make([]damage.Contact, 0)
	for _, fire := range fires {
		for index, player := range state.Players {
			if !state.Players[index].Equipment.Hero.Alive {
				continue
			}
			for _, cell := range fire.Cells {
				inside, err := geometry.FireBand(cell, player.Movement.Position, geometry.Right)
				if err != nil {
					return nil, err
				}
				if inside && geometry.ResolveCell(player.Movement.Position).Row == cell.Row {
					contacts = append(contacts, damage.Contact{HeroID: player.ID, Kind: damage.OrdinaryDamage, Amount: fire.Damage})
					break
				}
			}
			_ = index
		}
	}
	return contacts, nil
}

func resolveMinesAt(state *World, now int64, byMine map[string][]mine.Entry, ties map[string]uint64) ([]damage.Contact, error) {
	contacts := make([]damage.Contact, 0)
	for _, placed := range append([]mine.Mine(nil), state.Mines.Mines...) {
		entries := byMine[placed.ID]
		if len(entries) == 0 {
			continue
		}
		resolved, err := mine.Resolve(state.Mines, mine.Event{ID: state.Scope.MatchID + "/" + state.Scope.RoundID + "/mine/" + placed.ID + "/" + strconv.FormatInt(now, 10), Kind: mine.EventContact, AtUS: now, MineID: placed.ID, Entries: entries, TieDraw: ties[placed.ID]})
		if err != nil {
			return nil, err
		}
		state.Mines = resolved.State
		for _, outcome := range resolved.Outcomes {
			if outcome.Kind == mine.OutcomeTriggered {
				if index := playerIndex(state.Players, outcome.HeroID); index >= 0 {
					state.Players[index].MineTriggers++
				}
			}
		}
		contacts = append(contacts, resolved.DamageContacts...)
	}
	return contacts, nil
}

func resolvePickupsAt(state *World, phase *pickup.State, now int64, byBonus map[pickup.BonusID][]pickup.CentreEntry, ties map[string]uint64) error {
	for _, bonus := range append([]pickup.Bonus(nil), phase.Bonuses...) {
		entries := append([]pickup.CentreEntry(nil), byBonus[bonus.ID]...)
		if len(entries) == 0 {
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].PlayerID < entries[j].PlayerID })
		winner := pickup.PlayerID("")
		if len(entries) > 1 {
			winner = entries[int(ties[string(bonus.ID)]%uint64(len(entries)))].PlayerID
		}
		id := state.Scope.MatchID + "/" + state.Scope.RoundID + "/pickup/" + string(bonus.ID) + "/" + strconv.FormatInt(now, 10)
		resolved, err := pickup.Resolve(*phase, pickup.Event{ID: pickup.EventID(id), BonusID: bonus.ID, Entries: entries, TieWinnerID: winner})
		if err != nil {
			return err
		}
		before, found := pickupPlayer(*phase, resolved.Outcome.RecipientID)
		*phase = resolved.State
		applyPickupPhase(state, resolved.State)
		observePickupDelta(state, bonus, resolved, before, found)
		if resolved.Outcome.Kind == pickup.OutcomeCollected && isMapBonusID(bonus.ID) {
			if _, err := state.Map.ConsumeVisibleBonus(bonus.Cell, bonus.Kind); err != nil {
				return err
			}
		}
		for _, intent := range resolved.GoldIntents {
			state.pendingIntents = append(state.pendingIntents, Intent{ID: string(intent.EventID), PlayerID: string(intent.RecipientID), Kind: IntentGoldCredit, Amount: intent.Amount})
		}
	}
	return nil
}

func pickupPlayer(state pickup.State, id pickup.PlayerID) (pickup.Player, bool) {
	for _, player := range state.Players {
		if player.ID == id {
			return player, true
		}
	}
	return pickup.Player{}, false
}

func observePickupDelta(state *World, bonus pickup.Bonus, resolved pickup.Result, before pickup.Player, foundBefore bool) {
	if resolved.Outcome.Kind != pickup.OutcomeCollected || resolved.Outcome.Replayed || !foundBefore {
		return
	}
	after, foundAfter := pickupPlayer(pickupAdapter(*state), resolved.Outcome.RecipientID)
	if !foundAfter {
		return
	}
	delta := PickupDelta{PlayerID: string(resolved.Outcome.RecipientID)}
	// These differences are captured immediately around pickup.Resolve, before
	// same-moment damage or any other world mutation can affect the recipient.
	switch bonus.Kind {
	case mapstate.BonusCapacity:
		delta.Collected.Capacity = 1
		delta.Capacity = after.Equipment.OrdinaryBombCapacity - before.Equipment.OrdinaryBombCapacity
	case mapstate.BonusPower:
		delta.Collected.Range = 1
		delta.PowerCells = after.PowerBonusCells - before.PowerBonusCells
	case mapstate.BonusSpeed:
		delta.Collected.Speed = 1
		delta.SpeedMilliCellsPerSecond = after.Equipment.SpeedMilliCellsPerSecond - before.Equipment.SpeedMilliCellsPerSecond
	case mapstate.BonusHeal:
		delta.Collected.Health = 1
		delta.HealedHealth = after.Equipment.Hero.Health - before.Equipment.Hero.Health
	case mapstate.BonusGold:
		delta.Collected.Gold = 1
		for _, intent := range resolved.GoldIntents {
			if intent.RecipientID == resolved.Outcome.RecipientID {
				delta.Gold = intent.Amount
				break
			}
		}
	}
	appendPickupDelta(state, delta)
}

func appendPickupDelta(state *World, delta PickupDelta) {
	if delta.PlayerID == "" {
		return
	}
	for index := range state.pendingPickupDeltas {
		if state.pendingPickupDeltas[index].PlayerID != delta.PlayerID {
			continue
		}
		state.pendingPickupDeltas[index].Capacity += delta.Capacity
		state.pendingPickupDeltas[index].PowerCells += delta.PowerCells
		state.pendingPickupDeltas[index].SpeedMilliCellsPerSecond += delta.SpeedMilliCellsPerSecond
		state.pendingPickupDeltas[index].HealedHealth += delta.HealedHealth
		state.pendingPickupDeltas[index].Gold += delta.Gold
		state.pendingPickupDeltas[index].Collected.Add(delta.Collected)
		return
	}
	if len(state.pendingPickupDeltas) < MaxPickupDeltas {
		state.pendingPickupDeltas = append(state.pendingPickupDeltas, delta)
	}
}

func drainPickupDeltas(state *World) []PickupDelta {
	deltas := append([]PickupDelta(nil), state.pendingPickupDeltas...)
	state.pendingPickupDeltas = nil
	sort.Slice(deltas, func(i, j int) bool { return deltas[i].PlayerID < deltas[j].PlayerID })
	return deltas
}

func seedOpenedBonuses(state *World, opened []geometry.Cell) {
	for _, cell := range state.Map.PublicSnapshot().Cells {
		if cell.Kind != mapstate.CellVisibleBonus || !openedCell(opened, cell.Cell) || pickupBonusAt(state.Pickups.Bonuses, cell.Cell) {
			continue
		}
		gold := 0
		if cell.Bonus == mapstate.BonusGold {
			gold = 1
		}
		id := pickup.BonusID("map/" + state.Scope.MatchID + "/" + strconv.FormatInt(cell.Cell.Col, 10) + "/" + strconv.FormatInt(cell.Cell.Row, 10))
		state.Pickups.Bonuses = append(state.Pickups.Bonuses, pickup.Bonus{ID: id, Kind: cell.Bonus, Cell: cell.Cell, GoldAmount: gold})
	}
}
func seedPresentEntries(state *World, now int64, entries map[pickup.BonusID][]pickup.CentreEntry, opened []geometry.Cell) {
	for _, bonus := range state.Pickups.Bonuses {
		if !openedCell(opened, bonus.Cell) || len(entries[bonus.ID]) != 0 {
			continue
		}
		for _, player := range state.Players {
			if geometry.ResolveCell(player.Movement.Position) != bonus.Cell {
				continue
			}
			index := playerIndex(state.Players, player.ID)
			if index >= 0 && state.Players[index].Equipment.Hero.Alive {
				entries[bonus.ID] = []pickup.CentreEntry{{PlayerID: pickup.PlayerID(player.ID), AtUS: now}}
				break
			}
		}
	}
}
func openedCell(cells []geometry.Cell, target geometry.Cell) bool {
	for _, cell := range cells {
		if cell == target {
			return true
		}
	}
	return false
}
func pickupBonusAt(bonuses []pickup.Bonus, cell geometry.Cell) bool {
	for _, bonus := range bonuses {
		if bonus.Cell == cell {
			return true
		}
	}
	return false
}
func isMapBonusID(id pickup.BonusID) bool { return len(id) >= 4 && string(id[:4]) == "map/" }

func applyDamageAndRound(state *World, now int64, contacts []damage.Contact, terminal []round.Elimination) error {
	deaths := append([]round.Elimination(nil), terminal...)
	if len(contacts) != 0 {
		next, result, err := damage.ApplyMoment(damageAdapter(*state), damage.Batch{AtUS: now, Contacts: contacts})
		if err != nil {
			return err
		}
		applyDamageAdapter(state, next)
		for _, id := range result.Deaths {
			deaths = append(deaths, round.Elimination{ParticipantID: id, Cause: round.NormalDeath})
		}
	}
	if len(deaths) == 0 {
		return nil
	}
	resolved, err := round.Resolve(state.Round, round.Batch{ID: state.Scope.MatchID + "/" + state.Scope.RoundID + "/result/" + strconv.FormatInt(now, 10), Eliminations: deaths}, state.Rewards)
	if err != nil {
		return err
	}
	wasRunning := state.Round.Result.Status == round.InProgress
	state.Round = resolved
	if wasRunning && resolved.Result.Status != round.InProgress {
		state.pendingIntents = append(state.pendingIntents, Intent{ID: state.Scope.MatchID + "/" + state.Scope.RoundID + "/result", Kind: IntentRoundResult})
	}
	return nil
}

func makeSnapshot(state World) (Snapshot, error) {
	smokeSnapshot, err := smoke.PublicSnapshot(state.Smoke)
	if err != nil {
		return Snapshot{}, err
	}
	players := make([]PublicPlayer, len(state.Players))
	for index, player := range state.Players {
		equipmentState := player.Equipment
		players[index] = PublicPlayer{ID: player.ID, Position: player.Movement.Position, Health: equipmentState.Hero.Health, MaxHealth: equipmentState.Hero.MaxHealth, Alive: equipmentState.Hero.Alive, InvulnerableUntilUS: equipmentState.Hero.InvulnerableUntilUS, OrdinaryCharges: equipmentState.AvailableOrdinaryBombs, OrdinaryCapacity: equipmentState.OrdinaryBombCapacity, OrdinaryPowerCells: 1 + player.PowerBonusCells, SpeedMilliCellsPerSecond: equipmentState.SpeedMilliCellsPerSecond}
	}
	mapSnapshot := state.Map.PublicSnapshot()
	fires := make([]mapstate.VisibleEffect, 0)
	for _, effect := range mapSnapshot.Effects {
		if effect.Kind == mapstate.EffectFire {
			fires = append(fires, effect)
		}
	}
	return Snapshot{AtUS: state.NowUS, Players: players, Map: mapSnapshot, Bombs: append([]bomb.Bomb(nil), state.Bombs.Bombs...), Fires: fires, Smoke: smokeSnapshot, Round: cloneRound(state.Round)}, nil
}

func drainIntents(state *World) []Intent {
	intents := append([]Intent(nil), state.pendingIntents...)
	state.pendingIntents = nil
	return intents
}
