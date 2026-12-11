package room

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	lobbyroom "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	lootstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/loot"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
	"github.com/jackc/pgx/v5"
)

const (
	autoReadyDelay  = 19500 * time.Millisecond
	gatherSmall     = 2450 * time.Millisecond
	gatherFull      = 625 * time.Millisecond
	previewDelay    = 3 * time.Second
	startRetryDelay = time.Second
)

var errReadyNotCommitted = errors.New("ready operation conclusively did not commit")

func (a *Coordinator) roomPublicProjection(v lobbyroom.RoomView, arena string) app.Room {
	if arena == "" {
		arena = a.defaultArena(v.LocationCode)
	}
	return app.Room{ID: v.ID, ShortCode: v.ShortCode, Title: v.Title, LocationCode: v.LocationCode, Private: v.Private, Capacity: v.Capacity, MemberCount: len(v.Members), Started: v.Started, ArenaCode: arena, Kind: v.Kind}
}

func (a *Coordinator) defaultArena(locationCode string) string {
	if arena, ok := a.release.DefaultArena(locationCode); ok {
		return arena.Code
	}
	// A test may ask for an already removed room. The current release always
	// has at least one map; this fallback cannot select a live room's arena.
	maps := a.release.Maps()
	if len(maps) != 0 {
		return maps[0].Code
	}
	return ""
}

func (a *Coordinator) attemptLocked(roomID string) *roomAttempt {
	attempt := a.attempts[roomID]
	if attempt != nil {
		return attempt
	}
	locationCode := ""
	if room, ok := a.rooms.Room(roomID); ok {
		locationCode = room.LocationCode
	}
	attempt = &roomAttempt{roomID: roomID, arenaCode: a.defaultArena(locationCode), phase: "lobby", ready: map[string]readyParticipant{}, pendingReady: map[string]pendingReadyParticipant{}, readyVersion: map[string]int{}, autoReadyAt: map[string]time.Time{}, awaitExplicit: map[string]bool{}}
	a.attempts[roomID] = attempt
	return attempt
}

func forfeitCleanupMatches(attempt *roomAttempt, actor *match.Owner) bool {
	if attempt == nil {
		return false
	}
	if attempt.actor == actor && attempt.matchID == actor.MatchID() {
		return true
	}
	// Terminal cleanup may have restored the same old room to an empty lobby
	// before this handler acquires a.mu. Do not alter any new preparation.
	return attempt.actor == nil && attempt.pendingActor == nil && attempt.matchID == "" && attempt.phase == "lobby"
}

// releaseBeforeLeaveLocked requires a.mu. A preview lineage remains cancellable
// through 3→2 gathering rebuilds, while an ordinary lobby preserves another
// member's accepted Ready reservation.
func (a *Coordinator) releaseBeforeLeaveLocked(ctx context.Context, roomID, profileID string) error {
	attempt := a.attempts[roomID]
	if attempt == nil || attempt.matchID == "" {
		return nil
	}
	if attempt.pendingStart != nil {
		return app.ErrBusy
	}
	view, present := a.rooms.Room(roomID)
	if !present {
		return nil
	}
	cancelAttempt := attempt.previewStarted && len(view.Members) <= 2
	return a.releaseReadyLocked(ctx, attempt, profileID, cancelAttempt, view.Members)
}

func (a *Coordinator) releaseReadyLocked(ctx context.Context, attempt *roomAttempt, profileID string, cancelAttempt bool, members []lobbyroom.MemberView) error {
	if cancelAttempt {
		for id := range attempt.pendingReady {
			if err := a.resolvePendingReadyLocked(ctx, attempt, id); err != nil && !errors.Is(err, errReadyNotCommitted) {
				return err
			}
		}
	} else if _, pending := attempt.pendingReady[profileID]; pending {
		if err := a.resolvePendingReadyLocked(ctx, attempt, profileID); err != nil && !errors.Is(err, errReadyNotCommitted) {
			return err
		}
	}
	type release struct {
		profileID, matchID string
		revision           int
	}
	releases := []release{}
	if cancelAttempt {
		for id := range attempt.ready {
			releases = append(releases, release{id, attempt.matchID, attempt.ready[id].revision})
		}
	} else if _, ok := attempt.ready[profileID]; ok {
		releases = append(releases, release{profileID, attempt.matchID, attempt.ready[profileID].revision})
	}
	for _, item := range releases {
		version, err := a.profileReader.Version(ctx, item.profileID)
		if err != nil {
			return err
		}
		id, matchID := item.profileID, item.matchID
		_, err = a.preparation.Leave(ctx, preparation.LeaveInput{Operation: operation.EffectInput{OperationKey: "room:leave:" + matchID + ":" + id + ":" + string(rune(item.revision)), RequestHash: requestHash("leave", matchID, id, string(rune(item.revision))), Kind: "match.leave", ExpectedGeneration: a.owner.Snapshot().Generation, ExistingMatchID: &matchID, RequestProfileID: &id, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: id, ExpectedVersion: version}}}, MatchID: matchID, ProfileID: id, ReadyRevision: item.revision})
		if err != nil {
			return err
		}
	}
	if cancelAttempt {
		attempt.ready = map[string]readyParticipant{}
		attempt.autoReadyAt = map[string]time.Time{}
		attempt.pendingActor = nil
		attempt.phase, attempt.preview, attempt.previewStarted = "lobby", nil, false
		attempt.countdownAt, attempt.gatherAt = time.Time{}, time.Time{}
		attempt.awaitExplicit = map[string]bool{}
		for _, member := range members {
			attempt.awaitExplicit[member.ProfileID] = true
		}
		attempt.revision++
	} else {
		delete(attempt.ready, profileID)
		delete(attempt.autoReadyAt, profileID)
		attempt.revision++
	}
	return nil
}

func (a *Coordinator) membershipChangedLocked(roomID string) {
	attempt := a.attemptLocked(roomID)
	if attempt.pendingStart != nil {
		return
	}
	attempt.revision++
	view, exists := a.rooms.Room(roomID)
	if !exists {
		if attempt.actor != nil && attempt.phase == "playing" {
			return
		}
		delete(a.attempts, roomID)
		return
	}
	members := map[string]struct{}{}
	for _, member := range view.Members {
		members[member.ProfileID] = struct{}{}
		if _, ready := attempt.ready[member.ProfileID]; view.Kind != "quick" && !ready && !attempt.awaitExplicit[member.ProfileID] {
			if _, exists := attempt.autoReadyAt[member.ProfileID]; !exists {
				attempt.autoReadyAt[member.ProfileID] = time.Now().Add(autoReadyDelay)
			}
		}
	}
	for profileID := range attempt.ready {
		if _, ok := members[profileID]; !ok {
			delete(attempt.ready, profileID)
		}
	}
	for profileID := range attempt.autoReadyAt {
		if _, ok := members[profileID]; !ok {
			delete(attempt.autoReadyAt, profileID)
		}
	}
	for profileID := range attempt.awaitExplicit {
		if _, ok := members[profileID]; !ok {
			delete(attempt.awaitExplicit, profileID)
		}
	}
	if attempt.phase != "playing" {
		attempt.phase, attempt.gatherAt, attempt.countdownAt, attempt.preview, attempt.pendingActor = "lobby", time.Time{}, time.Time{}, nil, nil
	}
	a.scheduleAutoReadyLocked(attempt)
	a.maybeGatherLocked(attempt, view)
}

func (a *Coordinator) scheduleAutoReadyLocked(attempt *roomAttempt) {
	for profileID, at := range attempt.autoReadyAt {
		revision, roomID := attempt.revision, attempt.roomID
		delay := time.Until(at)
		if delay < 0 {
			delay = 0
		}
		a.startLifecycleLocked(func() {
			if a.waitAttemptTimer(delay) {
				a.autoReady(roomID, profileID, revision)
			}
		})
	}
}

// startLifecycleLocked records callbacks while the same mutex protects the
// terminal admission flag. Close sets stopping under this lock before Wait,
// so no callback can be added after teardown begins.
func (a *Coordinator) startLifecycleLocked(run func()) {
	if a.stopping {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		run()
	}()
}

// waitAttemptTimer makes every room-lifecycle timer release its goroutine when
// the application generation is stopped. Attempt revision checks still reject
// a timer whose room composition has changed.
func (a *Coordinator) waitAttemptTimer(delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-a.done:
		return false
	case <-timer.C:
		return true
	}
}

func (a *Coordinator) autoReady(roomID, profileID string, revision uint64) {
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	attempt := a.attempts[roomID]
	if attempt == nil || attempt.revision != revision || attempt.phase == "playing" {
		a.mu.Unlock()
		return
	}
	if _, ok := attempt.ready[profileID]; ok {
		a.mu.Unlock()
		return
	}
	if member, present := a.rooms.Current(profileID); !present || member.ID != roomID {
		a.mu.Unlock()
		return
	}
	if !a.sessions.ActiveProfile(profileID) {
		a.mu.Unlock()
		return
	}
	// Keep the preparation serialization while refreshing the durable profile:
	// purchases made before Ready are visible, later changes are not.
	profile, err := a.readProfile(context.Background(), profileID)
	if err == nil {
		err = a.readyProfileLocked(context.Background(), attempt, profile)
	}
	a.mu.Unlock()
	_ = err
}

func maxMillis(value time.Duration) int64 {
	if value < 0 {
		return 0
	}
	return value.Milliseconds()
}

func (a *Coordinator) handleRoomActor(actor *match.Owner, roomID, matchID string, ready []readyParticipant) {
	select {
	case <-actor.Lost():
	case <-actor.Finished():
		// A loss signal is buffered before the owner loop exits. A terminal
		// result also finishes later, but persistRoomTerminal owns that cleanup.
		select {
		case <-actor.Lost():
		default:
			return
		}
	}
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	if attempt := a.attempts[roomID]; attempt != nil && attempt.actor == actor && attempt.matchID == matchID {
		attempt.actor = nil
		delete(a.actorRooms, actor)
		a.activeActors.remove(roomID, actor)
		attempt.phase = "lobby"
		attempt.preview = nil
		_ = a.rooms.MarkWaiting(roomID)
	}
	a.mu.Unlock()
	actor.StopAndRequestTerminal(app.MatchTerminalOwnershipLost)
	_ = ready
}

func (a *Coordinator) persistRoomEvents(events <-chan match.DurableEvent, matchID, roomID string, ready []readyParticipant) {
	for event := range events {
		for _, intent := range event.Intents {
			if intent.Kind == game.IntentGoldCredit && !a.claimGoldUntilStoredFor(matchID, intent, event.State.NowUS) {
				return
			}
		}
		if event.Terminal {
			a.extendParticipation(matchID)
			a.persistRoomTerminal(matchID, roomID, event.State, ready)
			return
		}
	}
}

func (a *Coordinator) claimGoldUntilStoredFor(matchID string, intent game.Intent, atUS int64) bool {
	for attempt := 0; ; attempt++ {
		if !a.owner.Snapshot().ValidAt(time.Now()) {
			return false
		}
		if a.claimGoldFor(matchID, intent, atUS) == nil {
			return true
		}
		if !a.waitAttemptTimer(time.Duration(25*(attempt%8+1)) * time.Millisecond) {
			return false
		}
	}
}
func (a *Coordinator) claimGoldFor(matchID string, intent game.Intent, atUS int64) error {
	version, err := a.profileVersion(intent.PlayerID)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(intent.ID))
	entity := int64(binary.BigEndian.Uint64(sum[:8]) & 0x7fffffffffffffff)
	_, err = a.loot.Claim(context.Background(), lootstore.ClaimInput{OperationKey: "room:gold:" + matchID + ":" + intent.ID, RequestHash: requestHash("gold", matchID, intent.ID), ExpectedGeneration: a.owner.Snapshot().Generation, ExpectedProfileVersion: version, MatchID: matchID, EntityID: entity, ProfileID: intent.PlayerID, Kind: "resource.gold", Amount: int64(intent.Amount), ClaimedAtMS: atUS / 1000})
	return err
}
func (a *Coordinator) persistRoomTerminal(matchID, roomID string, state game.World, ready []readyParticipant) {
	revisions := map[string]int{}
	for _, captured := range ready {
		revisions[captured.profile.ID] = captured.revision
	}
	terminalObservedAt := time.Now()
	finishedAt := terminalObservedAt.UTC()
	var receipt resultstore.Receipt
	var err error
	for retry := 0; ; retry++ {
		if !a.owner.Snapshot().ValidAt(time.Now()) {
			return
		}
		select {
		case <-a.done:
			return
		default:
		}
		participants, participantErr := terminalParticipants(a, state, revisions)
		if participantErr != nil && !errors.Is(participantErr, game.ErrInvalidResultMoment) {
			if !a.waitAttemptTimer(time.Duration(25*(retry%8+1)) * time.Millisecond) {
				return
			}
			continue
		}
		if participantErr != nil {
			canceled := make([]resultstore.Participant, 0, len(ready))
			for _, captured := range ready {
				canceled = append(canceled, resultstore.Participant{ProfileID: captured.profile.ID, ReadyRevision: captured.revision, Outcome: progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure}})
			}
			receipt, err = a.results.Cancel(context.Background(), resultstore.CancelInput{OperationKey: "room:invalid-result:" + matchID, RequestHash: requestHash("invalid-result", matchID), ExpectedGeneration: a.owner.Snapshot().Generation, MatchID: matchID, CanceledAt: finishedAt, FinishReason: "invalid_world_result", Participants: canceled})
		} else {
			receipt, err = a.results.Finish(context.Background(), resultstore.FinishInput{OperationKey: "room:finish:" + matchID, RequestHash: requestHash("finish", matchID), ExpectedGeneration: a.owner.Snapshot().Generation, MatchID: matchID, FinishedAt: finishedAt, FinishReason: "world", Participants: participants})
		}
		if err == nil && (receipt.State == "finished" || receipt.State == "canceled") {
			break
		}
		if !a.waitAttemptTimer(time.Duration(25*(retry%8+1)) * time.Millisecond) {
			return
		}
	}
	// Keep the terminal WS view for three seconds from the terminal event.
	// Persistence may take part (or all) of that window. Starting a fresh
	// three-second wait after COMMIT delays the confirmed result on HTTP and
	// can leave clients displaying a stale playing phase under storage load.
	if !a.waitAttemptTimer(time.Until(terminalObservedAt.Add(3 * time.Second))) {
		return
	}
	a.mu.Lock()
	actor, cleaned := a.cleanupRoomTerminalLocked(roomID, matchID, receipt.State)
	a.mu.Unlock()
	if !cleaned {
		return
	}
	if actor != nil {
		actor.StopAndRequestTerminal(app.MatchTerminalRoundComplete)
	}
	_ = ready
}

// cleanupRoomTerminalLocked owns the post-result room transition. It must not
// run after Close has admitted terminal shutdown, even if its preceding timer
// selected before done was closed.
func (a *Coordinator) cleanupRoomTerminalLocked(roomID, matchID, terminalState string) (*match.Owner, bool) {
	if a.stopping {
		return nil, false
	}
	attempt := a.attempts[roomID]
	if attempt == nil || attempt.matchID != matchID {
		return nil, false
	}
	actor := attempt.actor
	if actor != nil {
		actor.CloseAdmissions()
	}
	if _, quick := a.quickRooms[roomID]; quick {
		for profileID, q := range a.quickByProfile {
			if q.roomID == roomID {
				status := "finished"
				if terminalState == "canceled" {
					status = "cancelled"
				}
				a.terminalQuickProfileLocked(profileID, status)
			}
		}
		for id, assignment := range a.botAssignments {
			if assignment.value.RoomID != roomID {
				continue
			}
			if terminalState == "finished" && assignment.value.PostMatchPurchase != nil {
				assignment.postMatch = true
				assignment.finishBy = a.clock.Now().Add(15 * time.Second)
				assignment.renewAt = a.clock.Now()
				assignment.value.Deadline = a.clock.Now().Add(8 * time.Second)
				assignment.value.LeaseUntil = a.clock.Now().Add(10 * time.Second)
				a.recordAssignmentStatus(id, "postmatch")
				continue
			}
			a.retireBotAssignmentLocked(id, assignment, terminalState)
			if a.bots != nil {
				a.startLifecycleLocked(func() {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					_ = a.bots.Cancel(ctx, id)
				})
			}
		}
		if view, ok := a.rooms.Room(roomID); ok {
			for _, member := range view.Members {
				if current, occupied := a.rooms.Current(member.ProfileID); occupied && current.ID == roomID {
					a.rooms.LeaveProfile(member.ProfileID)
				}
				if _, held := a.botHeld[member.ProfileID]; held {
					postPurchase := false
					for _, assignment := range a.botAssignments {
						if assignment.value.ProfileID == member.ProfileID && assignment.postMatch {
							postPurchase = true
							break
						}
					}
					if !postPurchase {
						delete(a.botHeld, member.ProfileID)
					}
				}
			}
		}
		delete(a.quickRooms, roomID)
	}
	attempt.actor = nil
	delete(a.actorRooms, actor)
	a.activeActors.remove(roomID, actor)
	attempt.matchID = ""
	attempt.ready = map[string]readyParticipant{}
	attempt.readyVersion = map[string]int{}
	attempt.autoReadyAt = map[string]time.Time{}
	attempt.previewStarted = false
	attempt.awaitExplicit = map[string]bool{}
	if view, ok := a.rooms.Room(roomID); ok {
		for _, member := range view.Members {
			attempt.awaitExplicit[member.ProfileID] = true
		}
	}
	attempt.phase = "lobby"
	attempt.preview = nil
	attempt.revision++
	if view, ok := a.rooms.Room(roomID); ok {
		_ = a.rooms.MarkWaiting(roomID)
		a.membershipChangedLocked(view.ID)
	} else {
		delete(a.attempts, roomID)
	}
	return actor, true
}

type terminalProfileVersionReader interface {
	profileVersion(string) (int64, error)
}

func terminalParticipants(a terminalProfileVersionReader, state game.World, revisions map[string]int) ([]resultstore.Participant, error) {
	participants := make([]resultstore.Participant, 0, len(state.Round.Participants))
	finishedAtUS := int64(0)
	moments := make(map[string]int64, len(state.Round.Participants))
	if state.Round.Result.Status != round.Finished {
		return nil, game.ErrInvalidResultMoment
	}
	for _, p := range state.Round.Participants {
		if p.ID == state.Round.Result.WinnerID {
			continue
		}
		at, err := game.ResultMomentUS(state.Scope, p.EliminationBatchID, state.NowUS)
		if err != nil {
			return nil, err
		}
		moments[p.ID] = at
		if at > finishedAtUS {
			finishedAtUS = at
		}
	}
	for _, p := range state.Round.Participants {
		outcome := progression.MatchOutcome{Kind: progression.Ordinary, From: p.Place.From, To: p.Place.To}
		if p.EliminationCause == round.TechnicalTimeout {
			outcome.Kind = progression.TechnicalDefeat
		}
		if p.EliminationCause == round.VoluntaryLeave {
			outcome.Kind = progression.VoluntaryLeave
		}
		if outcome.Kind == progression.Ordinary && state.Round.Result.WinnerID == "" && p.Place.From == 1 && p.Place.To >= 2 {
			outcome.Kind = progression.SimultaneousFinalDefeat
		}
		if outcome.From == 0 {
			outcome.From, outcome.To = 1, 1
		}
		version, err := a.profileVersion(p.ID)
		if err != nil {
			return nil, fmt.Errorf("read terminal profile version: %w", err)
		}
		aliveUS := moments[p.ID]
		if p.ID == state.Round.Result.WinnerID {
			aliveUS = finishedAtUS
		}
		participants = append(participants, resultstore.Participant{ProfileID: p.ID, ExpectedProfileVersion: version, ReadyRevision: revisions[p.ID], Outcome: outcome, AliveCombatUS: aliveUS})
	}
	return participants, nil
}

func (a *Coordinator) readyProfileLocked(ctx context.Context, attempt *roomAttempt, profile domainprofile.Snapshot) error {
	if _, ok := attempt.ready[profile.ID]; ok {
		return nil
	}
	if _, pending := attempt.pendingReady[profile.ID]; pending {
		return a.resolvePendingReadyLocked(ctx, attempt, profile.ID)
	}
	if attempt.matchID == "" {
		id, seed, err := a.createPreparingFor(ctx, attempt.roomID)
		if err != nil {
			return err
		}
		attempt.matchID, attempt.mapSeed = id, seed
	}
	revision := attempt.readyVersion[profile.ID] + 1
	ownedItems := make([]struct {
		Code string `json:"code"`
		Uses int64  `json:"uses"`
	}, len(profile.OwnedItems))
	for index, item := range profile.OwnedItems {
		ownedItems[index] = struct {
			Code string `json:"code"`
			Uses int64  `json:"uses"`
		}{Code: item.Code, Uses: item.OwnedUses}
	}
	var selectedItem *string
	if profile.SelectedItemCode != "" {
		code := profile.SelectedItemCode
		selectedItem = &code
	}
	metadata := map[string]any{"format": "playable-v2", "selected_item_code": selectedItem, "profile_version": profile.Version, "owned_items": ownedItems, "character": map[string]string{"code": profile.SelectedCharacterCode, "color_code": profile.ColorFor(profile.SelectedCharacterCode)}}
	if botType := a.assignedBotTypeLocked(profile, attempt.roomID, attempt.matchID); botType != "" {
		metadata["bot_type"] = botType
	}
	loadout, _ := json.Marshal(metadata)
	profileID, matchID := profile.ID, attempt.matchID
	input := preparation.ReadyInput{Operation: operation.EffectInput{OperationKey: "room:ready:" + matchID + ":" + profileID + ":" + string(rune(revision)), RequestHash: requestHash("ready", matchID, profileID, string(rune(revision))), Kind: "match.ready", ExpectedGeneration: a.owner.Snapshot().Generation, ExistingMatchID: &matchID, RequestProfileID: &profileID, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: profileID, ExpectedVersion: profile.Version}}}, MatchID: matchID, ProfileID: profileID, ReadyRevision: revision, Slot: nextRoomSlot(attempt.ready), Loadout: preparation.Loadout{Format: "playable-v2", ProfileVersion: profile.Version, CharacterCode: profile.SelectedCharacterCode, Snapshot: loadout}}
	attempt.pendingReady[profile.ID] = pendingReadyParticipant{profile: profile, input: input}
	receipt, err := a.preparation.Ready(ctx, input)
	if err != nil {
		if errors.Is(err, operation.ErrOutcomeUnknown) {
			resolveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			return a.resolvePendingReadyLocked(resolveCtx, attempt, profile.ID)
		}
		delete(attempt.pendingReady, profile.ID)
		return err
	}
	input.Loadout = receipt.Loadout
	return a.completeReadyLocked(attempt, profile, input)
}

func (a *Coordinator) resolvePendingReadyLocked(ctx context.Context, attempt *roomAttempt, profileID string) error {
	pending, ok := attempt.pendingReady[profileID]
	if !ok {
		return nil
	}
	receipt, err := a.preparation.ResolveReady(ctx, pending.input)
	if errors.Is(err, pgx.ErrNoRows) {
		receipt, err = a.preparation.Ready(ctx, pending.input)
		// The retry may read the operation key before an earlier COMMIT
		// becomes visible, then wait on its match/profile locks and reject a
		// stale profile version. Resolve the stable key once more after that
		// lock wait before concluding that no Ready was committed.
		if errors.Is(err, operation.ErrInvalidEffect) || errors.Is(err, preparation.ErrPaidParticipation) || errors.Is(err, preparation.ErrParticipation) {
			final, finalErr := a.preparation.ResolveReady(ctx, pending.input)
			if finalErr == nil {
				pending.input.Loadout = final.Loadout
				return a.completeReadyLocked(attempt, pending.profile, pending.input)
			}
			if errors.Is(finalErr, pgx.ErrNoRows) {
				delete(attempt.pendingReady, profileID)
				attempt.readyVersion[profileID] = pending.input.ReadyRevision
				attempt.revision++
				return errReadyNotCommitted
			}
			return finalErr
		}
	}
	if err != nil {
		return err
	}
	pending.input.Loadout = receipt.Loadout
	return a.completeReadyLocked(attempt, pending.profile, pending.input)
}

func (a *Coordinator) completeReadyLocked(attempt *roomAttempt, profile domainprofile.Snapshot, input preparation.ReadyInput) error {
	var freeze struct {
		Selected json.RawMessage `json:"selected_item_code"`
		Owned    []struct {
			Code string `json:"code"`
			Uses int64  `json:"uses"`
		} `json:"owned_items"`
	}
	if input.Loadout.Format != "playable-v2" || json.Unmarshal(input.Loadout.Snapshot, &freeze) != nil || len(freeze.Selected) == 0 {
		return fmt.Errorf("unsupported frozen item loadout")
	}
	var selected *string
	if json.Unmarshal(freeze.Selected, &selected) != nil {
		return fmt.Errorf("invalid frozen item selection")
	}
	profile.SelectedItemCode = ""
	profile.OwnedItems = nil
	if selected != nil {
		profile.SelectedItemCode = *selected
	}
	for _, item := range freeze.Owned {
		if selected == nil || item.Code != *selected || item.Uses <= 0 || len(profile.OwnedItems) > 0 {
			return fmt.Errorf("invalid frozen item stock")
		}
		profile.OwnedItems = append(profile.OwnedItems, domainprofile.OwnedItem{Code: item.Code, OwnedUses: item.Uses})
	}
	if selected != nil && len(profile.OwnedItems) != 1 {
		return fmt.Errorf("missing frozen item stock")
	}
	delete(attempt.pendingReady, profile.ID)
	attempt.ready[profile.ID] = readyParticipant{profile: profile, slot: input.Slot, revision: input.ReadyRevision, botType: frozenBotType(profile, input.Loadout.Snapshot)}
	delete(attempt.awaitExplicit, profile.ID)
	attempt.readyVersion[profile.ID] = input.ReadyRevision
	delete(attempt.autoReadyAt, profile.ID)
	attempt.revision++
	// Ready invalidates composition timers, but each other member keeps the
	// deadline established on their own join. Re-arm them for this revision.
	a.scheduleAutoReadyLocked(attempt)
	view, _ := a.rooms.Room(attempt.roomID)
	a.maybeGatherLocked(attempt, view)
	return nil
}

func nextRoomSlot(ready map[string]readyParticipant) int16 {
	used := map[int16]bool{}
	for _, value := range ready {
		used[value.slot] = true
	}
	for slot := int16(0); slot < 4; slot++ {
		if !used[slot] {
			return slot
		}
	}
	return 4
}

func (a *Coordinator) maybeGatherLocked(attempt *roomAttempt, view lobbyroom.RoomView) {
	if attempt.phase == "playing" || attempt.phase == "countdown" || attempt.phase == "gathering" || len(view.Members) < 2 || len(view.Members) != len(attempt.ready) {
		return
	}
	if view.Kind == "quick" {
		qr := a.quickRooms[view.ID]
		if qr == nil || !matchmaking.MayStart(a.clock.Now(), qr.openedAt, len(view.Members), a.quickPolicy) {
			return
		}
	}
	delay := gatherSmall
	if len(view.Members) == 4 {
		delay = gatherFull
	}
	attempt.phase, attempt.gatherAt, attempt.revision = "gathering", time.Now().Add(delay), attempt.revision+1
	roomID, revision := attempt.roomID, attempt.revision
	a.startLifecycleLocked(func() {
		if a.waitAttemptTimer(delay) {
			a.beginCountdown(roomID, revision)
		}
	})
}

func (a *Coordinator) beginCountdown(roomID string, revision uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return
	}
	attempt := a.attempts[roomID]
	if attempt == nil || attempt.revision != revision || attempt.phase != "gathering" {
		return
	}
	view, ok := a.rooms.Room(roomID)
	if !ok || len(view.Members) < 2 || len(view.Members) != len(attempt.ready) {
		a.membershipChangedLocked(roomID)
		return
	}
	profiles := sortedReady(attempt.ready)
	state, err := match.NewWorldOnMap(a.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, profiles)
	if err != nil {
		attempt.phase = "lobby"
		return
	}
	pendingActor := newRoomActor(state, attempt.arenaCode, attempt.ready, a.owner.ReadOnlyView(), a.clock.Now(), a.telemetryClock, a.telemetryProcessMetrics, attempt.mapSeed)
	preview := pendingActor.Preview()
	attempt.pendingActor, attempt.preview, attempt.phase, attempt.countdownAt, attempt.previewStarted, attempt.revision = pendingActor, &preview, "countdown", time.Now().Add(previewDelay), true, attempt.revision+1
	startRevision := attempt.revision
	a.startLifecycleLocked(func() {
		if a.waitAttemptTimer(previewDelay) {
			a.commitStart(roomID, startRevision, state, profiles)
		}
	})
}

func (a *Coordinator) commitStart(roomID string, revision uint64, state game.World, profiles []domainprofile.Snapshot) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return
	}
	attempt := a.attempts[roomID]
	if attempt == nil || attempt.revision != revision || attempt.phase != "countdown" || attempt.pendingStart != nil {
		return
	}
	view, ok := a.rooms.Room(roomID)
	if !ok || len(view.Members) < 2 || len(view.Members) != len(attempt.ready) {
		a.membershipChangedLocked(roomID)
		return
	}
	actor := attempt.pendingActor
	if actor == nil {
		attempt.phase = "lobby"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	expects := make([]operation.ProfileExpectation, 0, len(profiles))
	for _, p := range profiles {
		version, err := a.profileReader.Version(ctx, p.ID)
		if err != nil {
			// Start has made no durable changes. Retry this countdown, while
			// letting Leave and expiry change its revision and stop the retry.
			a.startLifecycleLocked(func() {
				if a.waitAttemptTimer(startRetryDelay) {
					a.commitStart(roomID, revision, state, profiles)
				}
			})
			return
		}
		expects = append(expects, operation.ProfileExpectation{ProfileID: p.ID, ExpectedVersion: version})
	}
	profileIDs := make([]string, 0, len(profiles))
	for _, profile := range profiles {
		profileIDs = append(profileIDs, profile.ID)
	}
	bindings, epoch, err := a.sessions.BindMatch(profileIDs)
	if err != nil {
		a.membershipChangedLocked(roomID)
		return
	}
	matchID := attempt.matchID
	quickSearches := map[string]string{}
	if view.Kind == "quick" && a.quickAttempts != nil {
		for _, p := range profiles {
			if q := a.quickByProfile[p.ID]; q != nil {
				quickSearches[p.ID] = q.id
			}
		}
	}
	attempt.pendingStart = &pendingRoomStart{
		input: preparation.StartInput{
			Operation: operation.EffectInput{
				OperationKey: "room:start:" + matchID, RequestHash: requestHash("start", matchID), Kind: "match.start",
				ExpectedGeneration: a.owner.Snapshot().Generation, ExistingMatchID: &matchID, ExistingProfiles: expects,
			},
			MatchID: matchID, MapCode: attempt.arenaCode, StartedAt: epoch.UTC(), QuickSearches: quickSearches,
		},
		bindings: bindings, epoch: epoch, quick: view.Kind == "quick",
	}
	a.rooms.SetStartPending(roomID, true)
	a.resolveStartLocked(attempt)
}

func (a *Coordinator) retryStart(roomID string, pending *pendingRoomStart) {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt := a.attempts[roomID]
	if !a.stopping && attempt != nil && attempt.pendingStart == pending {
		a.resolveStartLocked(attempt)
	}
}

// resolveStartLocked retains the original participant set, deadline handles,
// map and start time for every retry. An unresolved transaction keeps the
// countdown and reservation ownership until a receipt or a definitive failure.
func (a *Coordinator) resolveStartLocked(attempt *roomAttempt) {
	pending := attempt.pendingStart
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if !pending.rollingBack {
		err := a.writeStartLocked(ctx, pending)
		switch {
		case err == nil:
			a.publishStartedLocked(attempt, pending)
			return
		case errors.Is(err, preparation.ErrStartComposition), errors.Is(err, preparation.ErrSessionInactive),
			errors.Is(err, preparation.ErrMatchNotPreparing), errors.Is(err, operation.ErrInvalidEffect):
			pending.rollingBack = true
		default:
			pending.uncertain = true
		}
	}
	if pending.rollingBack {
		view, _ := a.rooms.Room(attempt.roomID)
		if err := a.releaseReadyLocked(ctx, attempt, "", true, view.Members); err == nil {
			attempt.pendingStart = nil
			a.rooms.SetStartPending(attempt.roomID, false)
			if qr := a.quickRooms[attempt.roomID]; qr != nil {
				qr.failureMessage = "Не удалось начать матч."
			}
			return
		}
	}
	roomID := attempt.roomID
	a.startLifecycleLocked(func() {
		if a.waitAttemptTimer(startRetryDelay) {
			a.retryStart(roomID, pending)
		}
	})
}

func (a *Coordinator) writeStartLocked(ctx context.Context, pending *pendingRoomStart) error {
	if pending.uncertain {
		if _, err := a.preparation.ResolveStart(ctx, pending.input); !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	_, err := a.preparation.Start(ctx, pending.input)
	if err != nil && (pending.uncertain || !errors.Is(err, operation.ErrOutcomeUnknown)) {
		// The repeat can read the operation before the first transaction
		// commits and then reject stale state after waiting for its locks.
		_, resolved := a.preparation.ResolveStart(ctx, pending.input)
		if !errors.Is(resolved, pgx.ErrNoRows) {
			return resolved
		}
	}
	return err
}

func (a *Coordinator) publishStartedLocked(attempt *roomAttempt, pending *pendingRoomStart) {
	roomID, matchID := attempt.roomID, pending.input.MatchID
	actor := attempt.pendingActor
	bindings, epoch := pending.bindings, pending.epoch
	actor.BindSessions(bindings, epoch)
	a.rememberParticipation(matchID, bindings)
	attempt.pendingStart, attempt.pendingActor, attempt.actor, attempt.phase, attempt.preview = nil, nil, actor, "playing", nil
	if pending.quick {
		for _, participant := range bindings {
			if q := a.quickByProfile[participant.ProfileID]; q != nil {
				q.status = "playing"
			}
		}
		for id, assignment := range a.botAssignments {
			if assignment.value.RoomID == roomID && assignment.admitted {
				a.recordAssignmentStatus(id, "playing")
			}
		}
	}
	a.actorRooms[actor] = roomID
	a.activeActors.publish(roomID, actor)
	_ = a.rooms.MarkStarted(roomID)
	a.rooms.SetStartPending(roomID, false)
	// Copy the composition while a.mu still owns attempt.ready. These workers
	// must never inspect the mutable membership map after publication.
	readyForActor := append([]readyParticipant(nil), readyValues(attempt.ready)...)
	readyForPersistence := append([]readyParticipant(nil), readyValues(attempt.ready)...)
	go actor.Run()
	a.startLifecycleLocked(func() {
		a.handleRoomActor(actor, roomID, matchID, readyForActor)
	})
	a.startLifecycleLocked(func() {
		a.persistRoomEvents(actor.DurableEvents(), matchID, roomID, readyForPersistence)
	})
}

func sortedReady(ready map[string]readyParticipant) []domainprofile.Snapshot {
	values := readyValues(ready)
	sort.Slice(values, func(i, j int) bool { return values[i].slot < values[j].slot })
	out := make([]domainprofile.Snapshot, 0, len(values))
	for _, p := range values {
		out = append(out, p.profile)
	}
	return out
}
func readyValues(ready map[string]readyParticipant) []readyParticipant {
	out := make([]readyParticipant, 0, len(ready))
	for _, p := range ready {
		out = append(out, p)
	}
	return out
}

func newRoomActor(state game.World, arena string, ready map[string]readyParticipant, owner ownership.ReadOnlyView, startedAt time.Time, telemetryClock telemetryarchive.Clock, metrics *telemetryarchive.ActorMetrics, seed uint64) *match.Owner {
	names := map[string]string{}
	for _, p := range ready {
		names[p.profile.ID] = p.profile.Nickname.Display
	}
	characters := map[string]string{}
	colors := map[string]string{}
	levels := map[string]int16{}
	botTypes := map[string]string{}
	for _, p := range ready {
		characters[p.profile.ID] = p.profile.SelectedCharacterCode
		colors[p.profile.ID] = p.profile.ColorFor(p.profile.SelectedCharacterCode)
		levels[p.profile.ID] = p.profile.Level
		botTypes[p.profile.ID] = p.botType
	}
	actor := match.NewOwner(state, names, owner)
	actor.Configure(match.Config{ArenaCode: arena, StartedAt: startedAt, Clock: telemetryClock, Metrics: metrics, Seed: seed, Characters: characters, Colors: colors, Levels: levels, BotTypes: botTypes})
	return actor
}
