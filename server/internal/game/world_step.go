package game

import (
	"errors"
	"sort"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

// Step must derive occupancy, pulses, rays, timed map changes, centre/fire
// contacts, damage, and grouped round result from World. It
// must not call DB/network/files/locks/channels/providers or copy algorithms.
func Step(request Request) (Result, error) {
	original := request.State
	if err := validateRequest(request); err != nil {
		return rejectedResult(original), ErrInvalidStep
	}
	state := cloneState(request.State)
	state.pendingIntents = nil
	state.pendingPickupDeltas = nil
	movementEvidence := MovementEvidence{Complete: true}
	var rejected []CommandRejection
	var rejections *[]CommandRejection
	if request.ReportCommandRejections {
		rejections = &rejected
	}
	commands := append([]Command(nil), request.Commands...)
	sort.Slice(commands, func(i, j int) bool {
		if commands[i].AtUS != commands[j].AtUS {
			return commands[i].AtUS < commands[j].AtUS
		}
		return commands[i].ID < commands[j].ID
	})
	ties := make(map[string]uint64, len(request.TieDraws))
	for _, draw := range request.TieDraws {
		ties[draw.SubjectID] = draw.Value
	}

	commandAt := make(map[int64][]Command, len(commands))
	for _, command := range commands {
		if command.AtUS >= state.NowUS {
			commandAt[command.AtUS] = append(commandAt[command.AtUS], command)
		}
	}
	for _, command := range commands {
		if command.AtUS < state.NowUS && !staleCommandIsReplay(state, command) {
			return rejectedResult(original), ErrInvalidStep
		}
	}
	timeoutAt := make(map[int64][]SessionTimeout)
	for _, timeout := range request.External.SessionTimeouts {
		timeoutAt[timeout.AtUS] = append(timeoutAt[timeout.AtUS], timeout)
		if _, exists := commandAt[timeout.AtUS]; !exists {
			commandAt[timeout.AtUS] = nil
		}
	}
	leaveAt := make(map[int64][]VoluntaryLeave)
	for _, leave := range request.External.VoluntaryLeaves {
		leaveAt[leave.AtUS] = append(leaveAt[leave.AtUS], leave)
		if _, exists := commandAt[leave.AtUS]; !exists {
			commandAt[leave.AtUS] = nil
		}
	}

	now := state.NowUS
	if len(commandAt[now]) != 0 || len(timeoutAt[now]) != 0 || len(leaveAt[now]) != 0 || now == request.UntilUS {
		if err := settleMoment(&state, now, commandAt[now], ties, movementEvents{}, timeoutAt[now], leaveAt[now], rejections); err != nil {
			return rejectedResult(original), ErrInvalidStep
		}
	}
	for now < request.UntilUS {
		next, ok := nextMoment(state, request.UntilUS, commandAt, now)
		if !ok {
			return rejectedResult(original), ErrInvalidStep
		}
		if contact, found := nextMovementContact(state, now, next); found && contact < next {
			next = contact
		}
		observations, err := advanceMovement(&state, next-now)
		if err != nil {
			return rejectedResult(original), ErrInvalidStep
		}
		appendMovementEvidence(&movementEvidence, now, observations)
		deferred, err := resolveMovementObservations(&state, now, next, observations, ties)
		if err != nil {
			return rejectedResult(original), ErrInvalidStep
		}
		state.movedThisMoment = len(observations) != 0
		now = next
		if err := settleMoment(&state, now, commandAt[now], ties, deferred, timeoutAt[now], leaveAt[now], rejections); err != nil {
			return rejectedResult(original), ErrInvalidStep
		}
		state.NowUS = now
	}
	if state.NowUS != request.UntilUS {
		return rejectedResult(original), ErrInvalidStep
	}
	snapshot, err := makeSnapshot(state)
	if err != nil {
		return rejectedResult(original), ErrInvalidStep
	}
	intents := drainIntents(&state)
	pickupDeltas := drainPickupDeltas(&state)
	return Result{State: state, Snapshot: snapshot, Intents: intents, PickupDeltas: pickupDeltas, Rejections: rejected, AppliedMovement: movementEvidence}, nil
}

func appendMovementEvidence(evidence *MovementEvidence, baseUS int64, observations []movementObservation) {
	for _, observation := range observations {
		if len(evidence.Segments) == MaxMovementEvidenceSegments {
			evidence.Complete = false
			continue
		}
		segment := observation.Segment
		evidence.Segments = append(evidence.Segments, AppliedSegment{PlayerID: observation.PlayerID, FromUS: baseUS + segment.FromUS, ToUS: baseUS + segment.ToUS, From: segment.From, To: segment.To})
	}
}

// Reset returns the supplied fresh canonical round after validating no prior
// transient state leaks into it.
func Reset(_ World, request ResetRequest) (World, error) {
	if err := validateState(request.State); err != nil {
		return World{}, ErrInvalidStep
	}
	return cloneState(request.State), nil
}

func nextMoment(state World, until int64, commands map[int64][]Command, now int64) (int64, bool) {
	next := until
	for at := range commands {
		if at > now && at < next {
			next = at
		}
	}
	for _, fire := range state.Fires {
		if fire.ExpiresAtUS >= now && fire.ExpiresAtUS < next {
			next = fire.ExpiresAtUS
		}
	}
	for _, destruction := range state.PendingDestructions {
		if destruction.ExpiresAtUS >= now && destruction.ExpiresAtUS < next {
			next = destruction.ExpiresAtUS
		}
	}
	for _, area := range state.Smoke.Areas {
		if area.ExpiresAtUS >= now && area.ExpiresAtUS < next {
			next = area.ExpiresAtUS
		}
	}
	if pulse := nextPulse(state.Bombs.Bombs, now); pulse >= now && pulse < next {
		next = pulse
	}
	if fuse := nextDynamiteFuse(state.Dynamites, now); fuse >= now && fuse < next {
		next = fuse
	}
	if wall := nextSpiralMoment(state.Spiral, now); wall >= now && wall < next {
		next = wall
	}
	return next, true
}

func nextPulse(placedBombs []bomb.Bomb, now int64) int64 {
	next := int64(-1)
	for _, placed := range placedBombs {
		if placed.PlacedAtUS > now {
			continue
		}
		ready := placed.PlacedAtUS + bomb.FuseDelayUS
		pulse := ready
		if rem := pulse % bomb.PulseIntervalUS; rem != 0 {
			pulse += bomb.PulseIntervalUS - rem
		}
		if pulse < now {
			pulse = now
			if rem := pulse % bomb.PulseIntervalUS; rem != 0 {
				pulse += bomb.PulseIntervalUS - rem
			}
		}
		if next < 0 || pulse < next {
			next = pulse
		}
	}
	return next
}

func nextDynamiteFuse(dynamites []Dynamite, now int64) int64 {
	next := int64(-1)
	for _, dynamite := range dynamites {
		if dynamite.PlacedAtUS > now {
			continue
		}
		at := dynamite.PlacedAtUS + dynamite.Weapon.FuseUS
		if at < now {
			at = now
		}
		if next < 0 || at < next {
			next = at
		}
	}
	return next
}

func nextSpiralMoment(progress SpiralProgress, now int64) int64 {
	if progress.Config.WidthCells <= 0 || progress.Config.HeightCells <= 0 {
		return -1
	}
	next := spiral.StartDelayUS
	if progress.AdvancedUS >= spiral.StartDelayUS {
		next = spiral.StartDelayUS + ((progress.AdvancedUS-spiral.StartDelayUS)/spiral.IntervalUS+1)*spiral.IntervalUS
	}
	if next < now {
		next = now
	}
	return next
}

func settleMoment(state *World, now int64, commands []Command, ties map[string]uint64, moved movementEvents, timeouts []SessionTimeout, leaves []VoluntaryLeave, rejections *[]CommandRejection) error {
	externalDeaths := make([]round.Elimination, 0, len(timeouts)+len(leaves))
	if state.Round.Result.Status == round.InProgress {
		for _, timeout := range timeouts {
			index := playerIndex(state.Players, timeout.PlayerID)
			hero := &state.Players[index].Equipment.Hero
			if hero.Alive {
				hero.Alive, hero.Health, hero.InvulnerableUntilUS = false, 0, 0
				externalDeaths = append(externalDeaths, round.Elimination{ParticipantID: timeout.PlayerID, Cause: round.TechnicalTimeout})
			}
		}
		for _, leave := range leaves {
			index := playerIndex(state.Players, leave.PlayerID)
			hero := &state.Players[index].Equipment.Hero
			if hero.Alive {
				hero.Alive, hero.Health, hero.InvulnerableUntilUS = false, 0, 0
				externalDeaths = append(externalDeaths, round.Elimination{ParticipantID: leave.PlayerID, Cause: round.VoluntaryLeave})
			}
		}
	}
	opened, err := expireDestructions(state, now)
	if err != nil {
		return err
	}
	if moved.Pickups == nil {
		moved.Pickups = make(map[pickup.BonusID][]pickup.CentreEntry)
	}
	seedOpenedBonuses(state, opened)
	seedPresentEntries(state, now, moved.Pickups, opened)
	if err := state.Map.AdvanceTo(now); err != nil {
		return err
	}
	nextSmoke, err := smoke.AdvanceTo(state.Smoke, now)
	if err != nil {
		return err
	}
	state.Smoke = nextSmoke
	for index := range state.Players {
		next, err := equipment.Advance(state.Players[index].Equipment, equipment.AdvanceRequest{MatchID: state.Players[index].Equipment.MatchID, AtUS: now})
		if err != nil {
			return err
		}
		state.Players[index].Equipment = next
	}

	healing := make([]damage.Contact, 0)
	pickupPhase := pickupAdapter(*state)
	// Equipment validates a medkit against the health produced by earlier
	// commands at this exact moment. Keep that short-lived command view apart
	// from Player: grouped damage remains the sole persistent health mutation.
	commandHeroes := commandPhaseHeroes(*state)
	for _, command := range commands {
		if !state.Players[playerIndex(state.Players, command.PlayerID)].Equipment.Hero.Alive {
			if rejections != nil {
				*rejections = append(*rejections, CommandRejection{command.ID, command.PlayerID, equipment.ErrOwnerDead.Error()})
			}
			continue
		}
		if rejections != nil {
			candidate := cloneState(*state)
			candidateHeroes := append([]equipment.Hero(nil), commandHeroes...)
			var healed []damage.Contact
			if err := applyCommand(&candidate, command, candidateHeroes, &healed); err != nil {
				*rejections = append(*rejections, CommandRejection{command.ID, command.PlayerID, err.Error()})
				continue
			}
			*state = candidate
			commandHeroes = candidateHeroes
			healing = append(healing, healed...)
			continue
		}
		if err := applyCommand(state, command, commandHeroes, &healing); err != nil {
			return err
		}
	}
	firesBefore := len(state.Fires)
	if err := activateExplosions(state, now); err != nil {
		return err
	}
	terminal, err := advanceSpiral(state, now)
	if err != nil {
		return err
	}
	terminal = append(terminal, externalDeaths...)
	contacts := make([]damage.Contact, 0)
	if !state.movedThisMoment {
		var err error
		contacts, err = fireContacts(*state, now)
		if err != nil {
			return err
		}
	}
	if firesBefore < len(state.Fires) {
		newContacts, err := fireContactsFor(*state, state.Fires[firesBefore:])
		if err != nil {
			return err
		}
		contacts = append(contacts, newContacts...)
	}
	contacts = append(contacts, healing...)
	mineContacts, err := resolveMinesAt(state, now, moved.Mines, ties)
	if err != nil {
		return err
	}
	contacts = append(contacts, moved.Contacts...)
	contacts = append(contacts, mineContacts...)
	if err := resolvePickupsAt(state, &pickupPhase, now, moved.Pickups, ties); err != nil {
		return err
	}
	if err := applyDamageAndRound(state, now, contacts, terminal); err != nil {
		return err
	}
	state.movedThisMoment = false
	return nil
}

func applyCommand(state *World, command Command, commandHeroes []equipment.Hero, healing *[]damage.Contact) error {
	index := playerIndex(state.Players, command.PlayerID)
	if index < 0 {
		return ErrInvalidStep
	}
	switch {
	case command.Move != nil:
		next, err := movement.ApplyInput(state.Players[index].Movement, command.Move.Action)
		if err != nil {
			return err
		}
		state.Players[index].Movement = next
	case command.PlaceBomb != nil:
		cell := geometry.ResolveCell(state.Players[index].Movement.Position)
		grid := state.Map.Passability()
		next, _, err := bomb.Place(bombAdapter(*state), bomb.PlaceRequest{BombID: command.PlaceBomb.BombID, OwnerID: bomb.OwnerID(command.PlayerID), OwnerCell: cell, TargetCell: command.PlaceBomb.TargetCell, TargetPassable: passable(grid, command.PlaceBomb.TargetCell), TargetHasItem: occupiedPlacement(*state, command.PlaceBomb.TargetCell), PlacedAtUS: command.AtUS})
		if err != nil {
			return err
		}
		applyBombAdapter(state, next)
		state.Players[index].Movement.EscapeCells = append(state.Players[index].Movement.EscapeCells, cell)
	case command.Select != nil:
		next, _, err := equipment.Select(state.Players[index].Equipment, *command.Select)
		if err != nil {
			return err
		}
		state.Players[index].Equipment = next
	case command.Use != nil:
		if command.Use.Item == equipment.Dynamite || command.Use.Item == equipment.Mine {
			cell := geometry.ResolveCell(state.Players[index].Movement.Position)
			if !passable(state.Map.Passability(), cell) || occupiedPlacement(*state, cell) {
				return bomb.ErrOccupiedCell
			}
		}
		beforeUse := state.Players[index].Equipment
		beforeUse.Hero = commandHeroes[index]
		next, result, err := equipment.Use(beforeUse, *command.Use)
		if errors.Is(err, equipment.ErrHealthFull) && hasImmediateDamage(*state, command.PlayerID, command.AtUS) {
			prepared := beforeUse
			prepared.Hero.Health--
			next, result, err = equipment.Use(prepared, *command.Use)
		}
		if err != nil {
			return err
		}
		commandHeroes[index] = next.Hero
		// equipment.Use owns stock and receipt validation. Health belongs to
		// the grouped damage application below for every item, so a later
		// smoke or chameleon cannot persist the command-phase medkit preview.
		next.Hero = state.Players[index].Equipment.Hero
		state.Players[index].Equipment = next
		if result.Kind == equipment.AppliedHealing {
			*healing = append(*healing, damage.Contact{HeroID: command.PlayerID, Kind: damage.Healing, Amount: result.Healing})
		}
		cell := geometry.ResolveCell(state.Players[index].Movement.Position)
		switch result.Kind {
		case equipment.PreparedDynamite:
			state.Dynamites = append(state.Dynamites, Dynamite{ID: string(result.ActionID), OwnerID: command.PlayerID, Cell: cell, PlacedAtUS: command.AtUS, Weapon: result.Dynamite})
			state.Players[index].Movement.EscapeCells = append(state.Players[index].Movement.EscapeCells, cell)
		case equipment.PreparedMine:
			state.Mines.Mines = append(state.Mines.Mines, mine.Mine{ID: string(result.ActionID), OwnerID: command.PlayerID, Cell: cell, PlacedAtUS: command.AtUS})
		case equipment.PreparedSmoke:
			smokeState, _, smokeErr := smoke.Start(state.Smoke, smoke.StartRequest{ID: smoke.EffectID(result.ActionID), Origin: cell, AtUS: command.AtUS})
			if smokeErr != nil {
				return smokeErr
			}
			state.Smoke = smokeState
		}
	default:
		return ErrInvalidStep
	}
	return nil
}

func commandPhaseHeroes(state World) []equipment.Hero {
	heroes := make([]equipment.Hero, len(state.Players))
	for i, player := range state.Players {
		heroes[i] = player.Equipment.Hero
	}
	return heroes
}
