package match

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
)

// Owner owns G13 state in exactly one goroutine. Its input and subscription
// links are bounded; neither game.Step nor snapshot publication waits on I/O.
type Owner struct {
	state               game.World
	snapshot            game.Snapshot
	inputs              chan input
	controls            chan actorControl
	subscriptions       map[string]map[*subscription]struct{}
	subscriptionChanges chan subscriptionChange
	done                chan struct{}
	finished            chan struct{}
	stopOnce            sync.Once
	ended               bool
	next                uint64
	names               map[string]string
	botTypes            map[string]string
	characters          map[string]string
	colors              map[string]string
	startingUses        map[string]map[string]int
	arenaCode           string
	actions             map[string]app.MatchActionResultView
	random              *rand.Rand
	cursors             map[string]uint64
	sequence            uint64
	owner               ownership.ReadOnlyView
	closed              bool
	lost                chan struct{}
	durable             chan DurableEvent
	pathEvidence        map[string]pathEvidence
	appliedCursors      map[string]uint64
	appliedAtUS         map[string]int64
	startedAt           time.Time
	originWorldUS       int64
	deadlines           []actorDeadline
	pendingTimeouts     []game.SessionTimeout
	pendingForfeits     map[string]bool
	boundSessions       map[string]string
	matchID             string
	telemetryClock      telemetryarchive.Clock
	telemetryMetrics    *telemetryarchive.ActorMetrics
	pickupTotals        map[string]game.PickupDelta
	levels              map[string]int16

	// Only connection admission and external shutdown use this gate. The
	// owner loop never acquires it or waits for a registering connection.
	registrationMu      sync.Mutex
	registrationStopped bool
	revokedAdmissions   map[string]string
}

const (
	pathEvidenceRetentionUS = int64(200_000)
	maxPathEvidenceSegments = 16
)

type pathEvidence struct {
	segments      []game.AppliedSegment
	truncatedAtUS int64
}

type actorDeadline struct {
	profileID string
	sessionID string
	handle    *session.DeadlineHandle
	reported  bool
}

type actorControl struct {
	death     chan DeathWitness
	profileID string
	sessionID string
	forfeit   chan ForfeitAck
	state     *forfeitRequestState
}

type forfeitRequestState struct{ value atomic.Uint32 }

const (
	forfeitQueued uint32 = iota + 1
	forfeitProcessing
	forfeitCanceled
	forfeitCommitted
)

type subscriptionChange struct {
	profileID    string
	subscription *subscription
	add          bool
}
type input struct {
	profileID             string
	sessionID             string
	controller            session.AdmissionView
	controllerBound       bool
	kind, direction, item string
	pressed               bool
	cursor                uint64
}
type DurableEvent struct {
	State    game.World
	Intents  []game.Intent
	Terminal bool
}
type subscription struct {
	out               chan app.MatchView
	done              chan struct{}
	closes            chan app.MatchTerminal
	stopOnce          sync.Once
	terminalRequested atomic.Pointer[app.MatchTerminal]
	metrics           *telemetryarchive.ActorMetrics
	handlerDone       <-chan struct{}
	writerDone        <-chan struct{}
	closerDone        <-chan struct{}
}

func (subscription *subscription) stop() {
	if subscription.done != nil {
		subscription.stopOnce.Do(func() { close(subscription.done) })
	}
}

func (subscription *subscription) requestClose(cause app.MatchTerminalCause) {
	request := &app.MatchTerminal{Cause: cause}
	// Publish the immutable terminal request before waking the closer. If done
	// wins its select between these lines, it still loads this authoritative
	// request and preserves the protocol close code.
	if !subscription.terminalRequested.CompareAndSwap(nil, request) || subscription.closes == nil {
		return
	}
	select {
	case subscription.closes <- *request:
	default:
	}
}

// replaceSnapshot is a one-slot latest-value mailbox. The actor is its only
// sender; the writer is its only receiver. Dropping the stale value means a
// slow client can never make the actor retain an old snapshot queue.
func (subscription *subscription) replaceSnapshot(snapshot app.MatchView) (enqueued, replaced bool) {
	select {
	case <-subscription.done:
		return false, false
	default:
	}
	select {
	case subscription.out <- snapshot:
		return true, false
	default:
	}
	// The writer can consume the old value between the failed send above and
	// this drain attempt. Count a drop only when this actor actually removed a
	// stale mailbox value.
	drained := false
	select {
	case <-subscription.out:
		drained = true
	default:
	}
	select {
	case <-subscription.done:
		return false, drained
	case subscription.out <- snapshot:
		return true, drained
	default:
		return false, drained
	}
}

func NewOwner(state game.World, names map[string]string, owner ownership.ReadOnlyView) *Owner {
	initial, _ := game.Step(game.Request{State: state, UntilUS: state.NowUS})
	startingUses := make(map[string]map[string]int, len(state.Players))
	for _, player := range state.Players {
		eq := player.Equipment
		stock := make(map[string]int, len(eq.RemainingUses))
		for _, item := range eq.RemainingUses {
			stock[string(item.Item)] = item.Uses
		}
		startingUses[player.ID] = stock
	}
	// Each accepted arena emits at most five gold intents, a terminal event, and one
	// spare envelope; the eight-slot durable FIFO stays bounded under DB stall.
	return &Owner{state: state, snapshot: initial.Snapshot, inputs: make(chan input, 128), controls: make(chan actorControl, 4), subscriptions: map[string]map[*subscription]struct{}{}, subscriptionChanges: make(chan subscriptionChange, 16), done: make(chan struct{}), finished: make(chan struct{}), lost: make(chan struct{}, 1), durable: make(chan DurableEvent, 8), startingUses: startingUses, random: rand.New(rand.NewPCG(1, 2)), names: names, botTypes: map[string]string{}, characters: map[string]string{}, colors: map[string]string{}, arenaCode: "fields-1", actions: map[string]app.MatchActionResultView{}, cursors: map[string]uint64{}, pathEvidence: map[string]pathEvidence{}, appliedCursors: map[string]uint64{}, appliedAtUS: map[string]int64{}, owner: owner, telemetryMetrics: &telemetryarchive.ActorMetrics{}, pickupTotals: map[string]game.PickupDelta{}, levels: map[string]int16{}, startedAt: time.Now(), originWorldUS: state.NowUS, pendingForfeits: map[string]bool{}, boundSessions: map[string]string{}, matchID: state.Scope.MatchID}
}

// bindSessions runs after durable match admission and before actor publication.
// It copies only immutable session identities and lock-free timeout handles.
func (a *Owner) bindSessions(bindings []session.ActorBinding, startedAt time.Time) {
	a.startedAt, a.originWorldUS = startedAt, a.state.NowUS
	a.deadlines = make([]actorDeadline, 0, len(bindings))
	for _, binding := range bindings {
		a.deadlines = append(a.deadlines, actorDeadline{profileID: binding.ProfileID, sessionID: binding.SessionID, handle: binding.Deadline})
		a.boundSessions[binding.ProfileID] = binding.SessionID
	}
}
func (a *Owner) run() {
	defer close(a.finished)
	defer close(a.durable)
	tick := time.NewTicker(25 * time.Millisecond)
	snap := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	defer snap.Stop()
	for {
		select {
		case <-a.done:
			return
		case registration := <-a.subscriptionChanges:
			if registration.add {
				if a.subscriptions[registration.profileID] == nil {
					a.subscriptions[registration.profileID] = map[*subscription]struct{}{}
				}
				a.subscriptions[registration.profileID][registration.subscription] = struct{}{}
			} else {
				delete(a.subscriptions[registration.profileID], registration.subscription)
			}
		case control := <-a.controls:
			a.handleControl(control)
		case scheduled := <-tick.C:
			a.stepScheduled(scheduled)
			if a.closed {
				return
			}
		case <-snap.C:
			if a.closed {
				return
			}
			started := time.Now()
			a.broadcast()
			a.telemetryMetrics.ObserveSnapshotCallback(uint64(time.Since(started).Microseconds()))
		}
	}
}
func (a *Owner) stop() {
	a.registrationMu.Lock()
	a.registrationStopped = true
	a.stopOnce.Do(func() { close(a.done) })
	a.registrationMu.Unlock()
	<-a.finished
}
func (a *Owner) step() {
	now := time.Now()
	a.stepAt(now, now)
}

// stepScheduled preserves runtime scheduling semantics: scheduled measures
// lateness, while sampled is the fresh wall time used for guard, deadlines and
// world target. Tests call stepAt with explicit values without a clock callback.
func (a *Owner) stepScheduled(scheduled time.Time) { a.stepAt(scheduled, time.Now()) }

func (a *Owner) stepAt(scheduled, sampled time.Time) {
	stepStarted := time.Now()
	lateUS := uint64(0)
	if stepStarted.After(scheduled) {
		lateUS = uint64(stepStarted.Sub(scheduled).Microseconds())
	}

	worldBeforeUS := a.state.NowUS
	worldElapsed := time.Duration(0)
	completed := false
	defer func() {
		totalUS := uint64(time.Since(stepStarted).Microseconds())
		if completed {
			a.telemetryMetrics.ObserveStep(uint64(worldElapsed.Microseconds()), totalUS, lateUS, uint64(a.state.NowUS-worldBeforeUS))
			return
		}
		a.telemetryMetrics.ObserveStepSkipped(totalUS, lateUS)
	}()
	now := sampled
	if !a.guard(now) {
		return
	}
	untilUS := a.worldTarget(now)
	if untilUS <= a.state.NowUS {
		return
	}
	commandAtUS := a.state.NowUS
	// A fire contact may already have applied damage at this exact instant. A
	// second settlement at that instant is invalid, so defer newly received
	// input by this actor's one tick only. Quiet ticks retain their established
	// same-instant command timing.
	if a.state.Damage.HasAppliedMoment && a.state.Damage.AppliedThroughUS == commandAtUS {
		commandAtUS = untilUS
	}
	commands := make([]game.Command, 0, 16)
	inputsRead := uint64(0)
	external := game.ExternalFacts{}
	a.claimTimeouts(now)
	forfeitIDs := make([]string, 0, len(a.pendingForfeits))
	for profileID := range a.pendingForfeits {
		forfeitIDs = append(forfeitIDs, profileID)
	}
	sort.Strings(forfeitIDs)
	for _, profileID := range forfeitIDs {
		external.VoluntaryLeaves = append(external.VoluntaryLeaves, game.VoluntaryLeave{PlayerID: profileID, AtUS: commandAtUS})
	}
	processed := make(map[string]uint64, len(a.cursors))
	for player, cursor := range a.cursors {
		processed[player] = cursor
	}
	// Drain at most one queue capacity so a busy sender cannot starve time.
	actionCommands := make(map[string]input)
	appliedMoves := make(map[string]int64)
	for drained := 0; drained < cap(a.inputs); drained++ {
		select {
		case in := <-a.inputs:
			inputsRead++
			// A websocket message can be queued just before that connection loses
			// control.  The actor is the final fence, so a stale queued message
			// never becomes a world command.
			if (in.sessionID != "" && !a.authorizes(in.profileID, in.sessionID)) || (in.controllerBound && !in.controller.Active()) {
				continue
			}
			if in.kind == "move" && in.cursor <= processed[in.profileID] {
				continue
			}
			if in.kind == "move" {
				processed[in.profileID] = in.cursor
			}
			// One-shot actions, including bombs, share a per-player cursor. This
			// acknowledges a rejected/duplicate action in the next snapshot and
			// prevents a replayed frame from placing another bomb later.
			if (in.kind == "bomb" || in.kind == "select_item" || in.kind == "use_item") && (in.cursor == 0 || in.cursor <= a.actions[in.profileID].Cursor) {
				continue
			}
			a.next++
			at, id := commandAtUS, fmtID(a.next)
			switch in.kind {
			case "forfeit":
				external.VoluntaryLeaves = append(external.VoluntaryLeaves, game.VoluntaryLeave{PlayerID: in.profileID, AtUS: at})
			case "move":
				if d, ok := direction(in.direction); ok {
					commands = append(commands, game.Command{ID: id, AtUS: at, PlayerID: in.profileID, Move: &game.MoveCommand{Action: movement.InputAction{Direction: d, Pressed: in.pressed}}})
					appliedMoves[in.profileID] = at
				}
			case "bomb":
				a.actions[in.profileID] = app.MatchActionResultView{Cursor: in.cursor}
				if cell, ok := a.cellOf(in.profileID); ok {
					commands = append(commands, game.Command{ID: id, AtUS: at, PlayerID: in.profileID, PlaceBomb: &game.PlaceBombCommand{BombID: bomb.BombID(id), TargetCell: cell}})
				}
			case "select_item", "use_item":
				a.actions[in.profileID] = app.MatchActionResultView{Cursor: in.cursor}
				actionCommands[id] = in
				command := game.Command{ID: id, AtUS: at, PlayerID: in.profileID}
				if in.kind == "select_item" {
					command.Select = &equipment.SelectRequest{MatchID: equipment.MatchID(a.state.Scope.MatchID), OwnerID: equipment.OwnerID(in.profileID), ActionID: equipment.ActionID(id), Item: equipment.ItemCode(in.item)}
				} else {
					command.Use = &equipment.UseRequest{MatchID: equipment.MatchID(a.state.Scope.MatchID), OwnerID: equipment.OwnerID(in.profileID), ActionID: equipment.ActionID(id), Item: equipment.ItemCode(in.item), AtUS: at}
				}
				commands = append(commands, command)
			}
		default:
			drained = cap(a.inputs)
		}
	}
	if len(a.pendingTimeouts) != 0 {
		for _, timeout := range a.pendingTimeouts {
			if timeout.AtUS <= untilUS {
				external.SessionTimeouts = append(external.SessionTimeouts, timeout)
			}
		}
		sort.Slice(external.SessionTimeouts, func(i, j int) bool {
			if external.SessionTimeouts[i].AtUS != external.SessionTimeouts[j].AtUS {
				return external.SessionTimeouts[i].AtUS < external.SessionTimeouts[j].AtUS
			}
			return external.SessionTimeouts[i].PlayerID < external.SessionTimeouts[j].PlayerID
		})
	}
	draws := make([]game.TieDraw, 0, len(a.state.Mines.Mines)+len(a.state.Pickups.Bonuses))
	for _, placed := range a.state.Mines.Mines {
		draws = append(draws, game.TieDraw{SubjectID: placed.ID, Value: a.random.Uint64()})
	}
	for _, bonus := range a.state.Pickups.Bonuses {
		draws = append(draws, game.TieDraw{SubjectID: string(bonus.ID), Value: a.random.Uint64()})
	}
	worldStarted := time.Now()
	result, err := game.Step(game.Request{State: a.state, UntilUS: untilUS, Commands: commands, External: external, TieDraws: draws, ReportCommandRejections: true})
	worldElapsed = time.Since(worldStarted)
	if err != nil {
		return
	}
	a.state, a.snapshot, a.cursors = result.State, result.Snapshot, processed
	a.applyPickupDeltas(result.PickupDeltas)
	a.recordPathEvidence(result.AppliedMovement)
	for playerID, atUS := range appliedMoves {
		a.appliedCursors[playerID], a.appliedAtUS[playerID] = processed[playerID], atUS
	}
	a.telemetryMetrics.ObserveInput(inputsRead, uint64(len(appliedMoves)))
	for _, profileID := range forfeitIDs {
		delete(a.pendingForfeits, profileID)
	}
	if len(a.pendingTimeouts) != 0 {
		remaining := 0
		for _, timeout := range a.pendingTimeouts {
			if timeout.AtUS > untilUS {
				a.pendingTimeouts[remaining] = timeout
				remaining++
			}
		}
		a.pendingTimeouts = a.pendingTimeouts[:remaining]
	}
	// The monotonic cursor rejects all older network actions. Keep only recent
	// core receipts for diagnostics, independent of how often a player selects.
	for index := range a.state.Players {
		if len(a.state.Players[index].Equipment.Actions) > 64 {
			items := a.state.Players[index].Equipment.Actions
			a.state.Players[index].Equipment.Actions = append([]equipment.ActionReceipt(nil), items[len(items)-64:]...)
		}
	}
	for _, rejection := range result.Rejections {
		if in, ok := actionCommands[rejection.CommandID]; ok && a.actions[in.profileID].Cursor == in.cursor {
			message := itemError(rejection.Reason)
			if rejection.Reason == equipment.ErrNoUses.Error() {
				message = "Предмет не приобретён для этого комплекта."
				if a.startingUses[in.profileID][in.item] > 0 {
					message = "Запас использован в этом матче. В следующем он восстановится."
				}
			}
			a.actions[in.profileID] = app.MatchActionResultView{Cursor: in.cursor, Error: message}
		}
	}
	if len(result.Intents) != 0 {
		select {
		case a.durable <- DurableEvent{State: result.State, Intents: result.Intents}:
		default:
		}
	}
	if !a.ended && result.State.Round.Result.Status == round.Finished {
		a.ended = true
		select {
		case a.durable <- DurableEvent{State: result.State, Terminal: true}:
		default:
		}
	}
	// Deferred timing includes all actor-local tail work above. Snapshot
	// callback and socket writer durations are separately observed.
	completed = true
}

func (a *Owner) recordPathEvidence(evidence game.MovementEvidence) {
	cutoff := a.state.NowUS - pathEvidenceRetentionUS
	for playerID, path := range a.pathEvidence {
		for len(path.segments) > 0 && path.segments[0].ToUS < cutoff {
			path.segments = path.segments[1:]
		}
		if path.truncatedAtUS != 0 && path.truncatedAtUS < cutoff {
			path.truncatedAtUS = 0
		}
		a.pathEvidence[playerID] = path
	}
	if !evidence.Complete {
		for playerID := range a.names {
			path := a.pathEvidence[playerID]
			path.truncatedAtUS = a.state.NowUS
			a.pathEvidence[playerID] = path
		}
	}
	for _, segment := range evidence.Segments {
		path := a.pathEvidence[segment.PlayerID]
		path.segments = append(path.segments, segment)
		for len(path.segments) > 0 && path.segments[0].ToUS < cutoff {
			path.segments = path.segments[1:]
		}
		for len(path.segments) > maxPathEvidenceSegments {
			path.truncatedAtUS = path.segments[0].ToUS
			path.segments = path.segments[1:]
		}
		if path.truncatedAtUS != 0 && path.truncatedAtUS < cutoff {
			path.truncatedAtUS = 0
		}
		a.pathEvidence[segment.PlayerID] = path
	}
}

func (a *Owner) pathFor(playerID string) ([]app.MatchPathSegmentView, bool) {
	path := a.pathEvidence[playerID]
	segments := make([]app.MatchPathSegmentView, 0, len(path.segments))
	for _, segment := range path.segments {
		segments = append(segments, app.MatchPathSegmentView{FromUS: segment.FromUS, ToUS: segment.ToUS, FromX: segment.From.X, FromY: segment.From.Y, ToX: segment.To.X, ToY: segment.To.Y})
	}
	return segments, path.truncatedAtUS == 0
}

func (a *Owner) authorizes(profileID, sessionID string) bool {
	return a.boundSessions[profileID] == sessionID && sessionID != ""
}

// requestForfeit first reserves a bounded actor-owned control slot and waits
// for the actor's identity/deadline decision. A closed actor can win the send
// race, so only an ACK authorizes HTTP room cleanup.
func (a *Owner) requestForfeit(ctx context.Context, profileID, sessionID string) (ForfeitAck, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	ack := make(chan ForfeitAck, 1)
	state := &forfeitRequestState{}
	state.value.Store(forfeitQueued)
	control := actorControl{profileID: profileID, sessionID: sessionID, forfeit: ack, state: state}
	select {
	case a.controls <- control:
	case <-a.finished:
		return 0, session.ErrExpired
	case <-ctx.Done():
		return 0, ctx.Err()
	default:
		return 0, ErrControlBusy
	}
	select {
	case value := <-ack:
		return value, nil
	case <-a.finished:
		if value, accepted := readForfeitAck(ack); accepted {
			return value, nil
		}
		if state.value.CompareAndSwap(forfeitQueued, forfeitCanceled) {
			return 0, session.ErrExpired
		}
		return a.awaitForfeitDecision(ack)
	case <-ctx.Done():
		if value, accepted := readForfeitAck(ack); accepted {
			return value, nil
		}
		if state.value.CompareAndSwap(forfeitQueued, forfeitCanceled) {
			return 0, ctx.Err()
		}
		// The actor won the request claim. It alone decides whether the action
		// was accepted, so wait for its buffered acknowledgement rather than
		// reporting a cancellation that could be followed by a forfeit.
		return a.awaitForfeitDecision(ack)
	}
}

func (a *Owner) awaitForfeitDecision(ack <-chan ForfeitAck) (ForfeitAck, error) {
	for {
		select {
		case value := <-ack:
			return value, nil
		case <-a.finished:
			if value, accepted := readForfeitAck(ack); accepted {
				return value, nil
			}
			return 0, session.ErrExpired
		}
	}
}

func readForfeitAck(ack <-chan ForfeitAck) (ForfeitAck, bool) {
	select {
	case value := <-ack:
		return value, true
	default:
		return 0, false
	}
}

func (a *Owner) handleControl(control actorControl) { a.handleControlAt(control, time.Now()) }

func (a *Owner) claimForfeitControl(control actorControl) bool {
	return control.state != nil && control.state.value.CompareAndSwap(forfeitQueued, forfeitProcessing)
}

func (a *Owner) handleControlAt(control actorControl, now time.Time) {
	if !a.claimForfeitControl(control) {
		return
	}
	a.handleClaimedControlAt(control, now)
}

// handleClaimedControlAt runs the actor-owned decision after a control has
// atomically left the cancelable queue state. It has no waiting callback.
func (a *Owner) handleClaimedControlAt(control actorControl, now time.Time) {
	if control.death != nil {
		a.ordinaryDeathAt(control, now)
		return
	}
	result := ForfeitRejected
	if a.closed || !a.authorizes(control.profileID, control.sessionID) {
		result = ForfeitExpired
	} else if !a.guard(now) {
		result = ForfeitRejected
	} else {
		for _, binding := range a.deadlines {
			if binding.profileID != control.profileID || binding.sessionID != control.sessionID {
				continue
			}
			if _, renewed := binding.handle.Renew(now); !renewed {
				result = ForfeitExpired
			} else if a.pendingForfeits[control.profileID] {
				result = ForfeitAlreadyAccepted
			} else {
				a.pendingForfeits[control.profileID] = true
				result = ForfeitAccepted
			}
			break
		}
	}
	control.state.value.Store(forfeitCommitted)
	select {
	case control.forfeit <- result:
	default:
	}
}

func (a *Owner) worldTarget(now time.Time) int64 {
	// Unit fixtures without a session binding retain the standalone actor's
	// deterministic fixed-step contract. A published match always has bindings.
	if len(a.deadlines) == 0 {
		return a.state.NowUS + 25_000
	}
	elapsed := now.Sub(a.startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	wallTarget := a.originWorldUS + elapsed.Microseconds()
	target := a.state.NowUS + 25_000
	if wallTarget < target {
		target = wallTarget
	}
	if target < a.state.NowUS {
		return a.state.NowUS
	}
	return target
}

func (a *Owner) claimTimeouts(now time.Time) {
	for index := range a.deadlines {
		binding := &a.deadlines[index]
		if binding.reported {
			continue
		}
		deadline, expired := binding.handle.ClaimExpired(now)
		if !expired {
			deadline, expired = binding.handle.Expired()
		}
		if !expired {
			continue
		}
		binding.reported = true
		atUS := a.originWorldUS + deadline.Sub(a.startedAt).Microseconds() + 1
		a.pendingTimeouts = append(a.pendingTimeouts, game.SessionTimeout{PlayerID: binding.profileID, AtUS: atUS})
	}
}

func itemError(reason string) string {
	switch reason {
	case equipment.ErrHealthFull.Error():
		return "Здоровье полное. Аптечка сохранена."
	case equipment.ErrNoUses.Error():
		return "Нет применений в этом матче."
	case equipment.ErrEffectActive.Error():
		return "Хамелеон уже действует. Предмет сохранён."
	case equipment.ErrOwnerDead.Error():
		return "Герой погиб. Предмет сохранён."
	case equipment.ErrMatchInactive.Error():
		return "Матч окончен. Предмет сохранён."
	case bomb.ErrOccupiedCell.Error():
		return "Клетка занята. Предмет сохранён."
	default:
		return "Предмет сейчас недоступен."
	}
}

func (a *Owner) guard(now time.Time) bool {
	if a.closed {
		return false
	}
	if !a.owner.Snapshot().ValidAt(now) {
		a.closed = true
		select {
		case a.lost <- struct{}{}:
		default:
		}
		return false
	}
	return true
}
func fmtID(n uint64) string { return fmt.Sprintf("input-%020d", n) }
func direction(value string) (geometry.Direction, bool) {
	switch value {
	case "up":
		return geometry.Up, true
	case "down":
		return geometry.Down, true
	case "left":
		return geometry.Left, true
	case "right":
		return geometry.Right, true
	}
	return geometry.Direction(0), false
}
func (a *Owner) cellOf(id string) (geometry.Cell, bool) {
	for _, player := range a.state.Players {
		if player.ID == id {
			return geometry.ResolveCell(player.Movement.Position), true
		}
	}
	return geometry.Cell{}, false
}
func (a *Owner) broadcast() {
	producedAtMS := a.telemetryClock.NowMS()
	a.sequence++
	snapshot := app.MatchView{Phase: "playing", MatchID: a.state.Scope.MatchID, AtUS: a.state.NowUS, Sequence: a.sequence, ArenaCode: a.arenaCode, ServerEpochID: a.telemetryClock.Epoch, ProducedAtMS: producedAtMS, Smoke: make([]app.MatchSmokeView, 0), Players: make([]app.MatchPlayerView, 0), Bombs: make([]app.MatchBombView, 0), Fires: make([]app.MatchFireView, 0), Tiles: make([]app.MatchTileView, 0), Spiral: app.MatchSpiralView{StartsAtUS: spiral.StartDelayUS, Active: a.state.NowUS >= spiral.StartDelayUS}}
	if a.state.Round.Result.Status == round.Finished {
		snapshot.Phase = "result"
		snapshot.Winner = a.names[a.state.Round.Result.WinnerID]
	}
	players := append([]game.PublicPlayer(nil), a.snapshot.Players...)
	sort.Slice(players, func(i, j int) bool { return players[i].ID < players[j].ID })
	for i, p := range players {
		held := []string{}
		carry := int64(0)
		for _, player := range a.state.Players {
			if player.ID == p.ID {
				carry = player.Movement.Carry
				for _, d := range player.Movement.Held {
					held = append(held, directionName(d))
				}
			}
		}
		path, complete := a.pathFor(p.ID)
		snapshot.Players = append(snapshot.Players, app.MatchPlayerView{Name: a.names[p.ID], BotType: a.botTypes[p.ID], PositionX: p.Position.X, PositionY: p.Position.Y, Health: p.Health, Alive: p.Alive, ColorIndex: i, ColorCode: a.colors[p.ID], Cursor: a.cursors[p.ID], Held: held, Speed: p.SpeedMilliCellsPerSecond, Carry: carry, MaxHealth: p.MaxHealth, Charges: p.OrdinaryCharges, Capacity: p.OrdinaryCapacity, Character: a.characters[p.ID], Camouflage: a.camouflage(p.ID), InvulnerableUntilUS: p.InvulnerableUntilUS, Path: path, PathComplete: complete, AppliedCursor: a.appliedCursors[p.ID], AppliedAtUS: a.appliedAtUS[p.ID], OrdinaryPowerCells: p.OrdinaryPowerCells, Level: a.levels[p.ID]})
	}
	for _, b := range a.state.Bombs.Bombs {
		snapshot.Bombs = append(snapshot.Bombs, app.MatchBombView{X: int(b.Cell.Col), Y: int(b.Cell.Row), Owner: string(b.OwnerID), Kind: "ordinary"})
	}
	for _, b := range a.state.Dynamites {
		snapshot.Bombs = append(snapshot.Bombs, app.MatchBombView{X: int(b.Cell.Col), Y: int(b.Cell.Row), Owner: b.OwnerID, Kind: "dynamite"})
	}
	for _, area := range a.snapshot.Smoke.Areas {
		snapshot.Smoke = append(snapshot.Smoke, app.MatchSmokeView{ID: string(area.ID), X: int(area.Origin.Col), Y: int(area.Origin.Row), StartsAtUS: area.StartsAtUS, ExpiresAtUS: area.ExpiresAtUS})
	}
	snapshot.Fires = fireFacts(a.state.Fires)
	for _, cell := range a.snapshot.Map.Cells {
		snapshot.Tiles = append(snapshot.Tiles, app.MatchTileView{X: int(cell.Cell.Col), Y: int(cell.Cell.Row), Kind: string(cell.Kind), Bonus: string(cell.Bonus)})
	}
	var enqueued, dropped uint64
	for profileID, group := range a.subscriptions {
		personal := snapshot
		personal.Equipment = a.equipmentFor(profileID)
		personal.PickupTotals = wirePickupTotalsFromDelta(a.pickupTotals[profileID])
		personal.Mines = make([]app.MatchMineView, 0, len(a.state.Mines.Mines))
		for _, placed := range a.state.Mines.Mines {
			personal.Mines = append(personal.Mines, app.MatchMineView{X: int(placed.Cell.Col), Y: int(placed.Cell.Row), Own: placed.OwnerID == profileID, Armed: a.state.NowUS >= placed.PlacedAtUS+mine.ArmDelayUS})
		}
		for c := range group {
			queued, replaced := c.replaceSnapshot(personal)
			if queued {
				enqueued++
			}
			if replaced || !queued {
				dropped++
			}
		}
	}
	a.telemetryMetrics.ObserveSnapshot(1, enqueued, dropped)
}

// preview is built before Start commits. It deliberately contains the same
// public map/player DTO shape as a live snapshot, but does not run the actor,
// accept input, or advance world time.
func (a *Owner) preview() app.MatchView {
	out := app.MatchView{Phase: "countdown", MatchID: a.state.Scope.MatchID, ArenaCode: a.arenaCode, Players: make([]app.MatchPlayerView, 0, len(a.snapshot.Players)), Tiles: make([]app.MatchTileView, 0, len(a.snapshot.Map.Cells)), Bombs: []app.MatchBombView{}, Fires: []app.MatchFireView{}, Mines: []app.MatchMineView{}, Smoke: []app.MatchSmokeView{}, Spiral: app.MatchSpiralView{StartsAtUS: spiral.StartDelayUS, Active: a.state.NowUS >= spiral.StartDelayUS}, PickupTotals: app.MatchPickupTotalsView{}}
	players := append([]game.PublicPlayer(nil), a.snapshot.Players...)
	sort.Slice(players, func(i, j int) bool { return players[i].ID < players[j].ID })
	for index, player := range players {
		out.Players = append(out.Players, app.MatchPlayerView{Name: a.names[player.ID], BotType: a.botTypes[player.ID], PositionX: player.Position.X, PositionY: player.Position.Y, Health: player.Health, Alive: player.Alive, ColorIndex: index, ColorCode: a.colors[player.ID], Speed: player.SpeedMilliCellsPerSecond, MaxHealth: player.MaxHealth, Charges: player.OrdinaryCharges, Capacity: player.OrdinaryCapacity, Character: a.characters[player.ID], OrdinaryPowerCells: player.OrdinaryPowerCells, Level: a.levels[player.ID], Held: []string{}})
	}
	for _, cell := range a.snapshot.Map.Cells {
		out.Tiles = append(out.Tiles, app.MatchTileView{X: int(cell.Cell.Col), Y: int(cell.Cell.Row), Kind: string(cell.Kind), Bonus: string(cell.Bonus)})
	}
	return out
}

func (a *Owner) applyPickupDeltas(deltas []game.PickupDelta) {
	for _, delta := range deltas {
		total := a.pickupTotals[delta.PlayerID]
		total.PlayerID = delta.PlayerID
		total.Capacity += delta.Capacity
		total.PowerCells += delta.PowerCells
		total.SpeedMilliCellsPerSecond += delta.SpeedMilliCellsPerSecond
		total.HealedHealth += delta.HealedHealth
		total.Gold += delta.Gold
		total.Collected.Add(delta.Collected)
		a.pickupTotals[delta.PlayerID] = total
	}
}

func wirePickupTotalsFromDelta(delta game.PickupDelta) app.MatchPickupTotalsView {
	c := delta.Collected
	return app.MatchPickupTotalsView{Capacity: delta.Capacity, PowerCells: delta.PowerCells, SpeedMilliCellsPerSecond: delta.SpeedMilliCellsPerSecond, HealedHealth: delta.HealedHealth, Gold: delta.Gold,
		Collected: app.MatchPickupCollectionsView{Capacity: c.Capacity, Range: c.Range, Speed: c.Speed, Health: c.Health, Gold: c.Gold}}
}

func fireFacts(fires []game.ActiveFire) []app.MatchFireView {
	result := make([]app.MatchFireView, 0)
	if len(fires) == 0 {
		return result
	}
	indices := make(map[geometry.Cell]int)
	for _, fire := range fires {
		cells := make(map[geometry.Cell]struct{}, len(fire.Cells))
		for _, cell := range fire.Cells {
			cells[cell] = struct{}{}
		}
		for _, cell := range fire.Cells {
			links := fireConnections(cell, cells)
			if index, exists := indices[cell]; exists {
				result[index].Connections |= links
				result[index].Center = result[index].Center || cell == fire.Origin
				continue
			}
			indices[cell] = len(result)
			result = append(result, app.MatchFireView{
				X: int(cell.Col), Y: int(cell.Row), Connections: links, Center: cell == fire.Origin,
			})
		}
	}
	return result
}

var fireNeighbors = [...]struct {
	offset geometry.Cell
	link   app.FireConnections
}{
	{geometry.Cell{Row: -1}, app.FireConnectUp},
	{geometry.Cell{Row: 1}, app.FireConnectDown},
	{geometry.Cell{Col: -1}, app.FireConnectLeft},
	{geometry.Cell{Col: 1}, app.FireConnectRight},
}

func fireConnections(cell geometry.Cell, cells map[geometry.Cell]struct{}) app.FireConnections {
	var links app.FireConnections
	for _, neighbor := range fireNeighbors {
		other := geometry.Cell{Col: cell.Col + neighbor.offset.Col, Row: cell.Row + neighbor.offset.Row}
		if _, found := cells[other]; found {
			links |= neighbor.link
		}
	}
	return links
}

func directionName(value geometry.Direction) string {
	switch value {
	case geometry.Up:
		return "up"
	case geometry.Down:
		return "down"
	case geometry.Left:
		return "left"
	case geometry.Right:
		return "right"
	}
	return ""
}

func (a *Owner) camouflage(profileID string) bool {
	for _, player := range a.state.Players {
		eq := player.Equipment
		if player.ID != profileID || !eq.Hero.Alive {
			continue
		}
		for _, effect := range eq.Effects {
			if effect.Item == equipment.Chameleon && a.state.NowUS < effect.ExpiresAtUS {
				return true
			}
		}
	}
	return false
}
func (a *Owner) equipmentFor(profileID string) app.MatchEquipmentView {
	out := app.MatchEquipmentView{Items: make([]app.MatchItemUsesView, 0), Action: a.actions[profileID]}
	for _, player := range a.state.Players {
		eq := player.Equipment
		if player.ID != profileID {
			continue
		}
		out.Selected = string(eq.SelectedItem)
		out.MineTriggers = player.MineTriggers
		for _, item := range eq.RemainingUses {
			out.Items = append(out.Items, app.MatchItemUsesView{Code: string(item.Item), Uses: item.Uses, Total: a.startingUses[profileID][string(item.Item)]})
		}
	}
	return out
}
