package match

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestCanonicalActor_ClaimsBoundSessionDeadlinesAtTheirOwnWorldMoments(t *testing.T) {
	release, profiles, _ := contentWorld(t, "fields-1")
	profiles = append(profiles, domainprofile.Snapshot{ID: "c", SelectedCharacterCode: "joe"})
	state, err := NewWorldOnMap(release, "deadline-match", "fields-1", 1, profiles)
	if err != nil {
		t.Fatal(err)
	}
	actor := NewOwner(state, map[string]string{"a": "A", "b": "B", "c": "C"}, contentActor(t).owner)
	epoch := time.Now()

	first := session.NewDeadlineHandle(epoch.Add(10 * time.Millisecond))
	second := session.NewDeadlineHandle(epoch.Add(30 * time.Millisecond))
	actor.bindSessions([]session.ActorBinding{
		{SessionID: "first-session", ProfileID: "a", Deadline: first},
		{SessionID: "second-session", ProfileID: "b", Deadline: second},
		{SessionID: "third-session", ProfileID: "c", Deadline: session.NewDeadlineHandle(epoch.Add(time.Hour))},
	}, epoch)

	now := epoch.Add(10 * time.Millisecond)
	actor.stepAt(now, now)
	if actor.state.NowUS != 10_000 || participantCause(actor, "a") != "" {
		t.Fatalf("exact deadline changed world=%d cause=%q", actor.state.NowUS, participantCause(actor, "a"))
	}
	now = epoch.Add(10*time.Millisecond + time.Microsecond)
	actor.stepAt(now, now)
	if actor.state.NowUS != 10_001 || participantCause(actor, "a") != round.TechnicalTimeout {
		t.Fatalf("first timeout world=%d cause=%q", actor.state.NowUS, participantCause(actor, "a"))
	}
	if cause := participantCause(actor, "b"); cause != "" {
		t.Fatalf("second deadline was coalesced with first: %q", cause)
	}
	now = epoch.Add(30*time.Millisecond + time.Microsecond)
	actor.stepAt(now, now)
	if actor.state.NowUS != 30_001 || participantCause(actor, "b") != round.TechnicalTimeout {
		t.Fatalf("second timeout world=%d cause=%q", actor.state.NowUS, participantCause(actor, "b"))
	}
}

func TestCanonicalActor_OldSessionHandleDoesNotFollowReplacementLogin(t *testing.T) {
	actor := contentActor(t)
	epoch := time.Now()

	old := session.NewDeadlineHandle(epoch.Add(10 * time.Millisecond))
	replacement := session.NewDeadlineHandle(epoch.Add(time.Hour))
	actor.bindSessions([]session.ActorBinding{{SessionID: "old", ProfileID: "a", Deadline: old}, {SessionID: "other", ProfileID: "b", Deadline: replacement}}, epoch)
	if _, renewed := replacement.Renew(epoch.Add(5 * time.Millisecond)); !renewed {
		t.Fatal("replacement session did not renew")
	}
	now := epoch.Add(10*time.Millisecond + time.Microsecond)
	actor.stepAt(now, now)
	if cause := participantCause(actor, "a"); cause != round.TechnicalTimeout {
		t.Fatalf("old bound session did not expire: %q", cause)
	}
}

func TestCanonicalActor_RetainsDueTimeoutWhenWorldStepRejects(t *testing.T) {
	actor := contentActor(t)
	actor.pendingTimeouts = []game.SessionTimeout{{PlayerID: "missing", AtUS: 25_000}}
	actor.step()
	if len(actor.pendingTimeouts) != 1 {
		t.Fatal("failed world step discarded pending timeout")
	}
}

func TestCanonicalActor_ForfeitMailboxChecksOriginalSessionAndEffectsOnce(t *testing.T) {
	actor := contentActor(t)
	epoch := time.Now()

	handle := session.NewDeadlineHandle(epoch.Add(time.Minute))
	actor.bindSessions([]session.ActorBinding{
		{SessionID: "original", ProfileID: "a", Deadline: handle},
		{SessionID: "other", ProfileID: "b", Deadline: session.NewDeadlineHandle(epoch.Add(time.Minute))},
	}, epoch)

	wrong := make(chan ForfeitAck, 1)
	actor.handleControl(queuedForfeit("a", "replacement", wrong))
	if got := <-wrong; got != ForfeitExpired {
		t.Fatalf("replacement session ack=%v, want expired", got)
	}
	first := make(chan ForfeitAck, 1)
	actor.handleControl(queuedForfeit("a", "original", first))
	if got := <-first; got != ForfeitAccepted {
		t.Fatalf("first forfeit ack=%v", got)
	}
	again := make(chan ForfeitAck, 1)
	actor.handleControl(queuedForfeit("a", "original", again))
	if got := <-again; got != ForfeitAlreadyAccepted {
		t.Fatalf("repeated forfeit ack=%v", got)
	}
	now := epoch.Add(25 * time.Millisecond)
	actor.stepAt(now, now)
	if cause := participantCause(actor, "a"); cause != round.VoluntaryLeave {
		t.Fatalf("forfeit cause=%q", cause)
	}
	if len(actor.pendingForfeits) != 0 {
		t.Fatal("successful step retained applied forfeit")
	}
}

func TestCanonicalActor_ForfeitMailboxFullAndFinishedDoNotTouchDeadline(t *testing.T) {
	actor := contentActor(t)
	epoch := time.Now()
	handle := session.NewDeadlineHandle(epoch.Add(time.Minute))
	actor.bindSessions([]session.ActorBinding{
		{SessionID: "original", ProfileID: "a", Deadline: handle},
		{SessionID: "other", ProfileID: "b", Deadline: session.NewDeadlineHandle(epoch.Add(time.Minute))},
	}, epoch)
	before, _ := handle.ActiveDeadline()
	for range cap(actor.controls) {
		actor.controls <- actorControl{}
	}
	if _, err := actor.requestForfeit(context.Background(), "a", "original"); !errors.Is(err, ErrControlBusy) {
		t.Fatalf("full mailbox error=%v", err)
	}
	if after, _ := handle.ActiveDeadline(); !after.Equal(before) {
		t.Fatalf("full mailbox touched deadline from %v to %v", before, after)
	}
	canceled := contentActor(t)
	canceledHandle := session.NewDeadlineHandle(epoch.Add(time.Minute))
	canceled.bindSessions([]session.ActorBinding{{SessionID: "original", ProfileID: "a", Deadline: canceledHandle}, {SessionID: "other", ProfileID: "b", Deadline: session.NewDeadlineHandle(epoch.Add(time.Minute))}}, epoch)
	canceledBefore, _ := canceledHandle.ActiveDeadline()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := canceled.requestForfeit(ctx, "a", "original"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request error=%v", err)
	}
	if len(canceled.controls) != 0 {
		t.Fatal("canceled request entered mailbox")
	}
	if after, _ := canceledHandle.ActiveDeadline(); !after.Equal(canceledBefore) {
		t.Fatal("canceled request touched deadline")
	}

	finished := contentActor(t)
	finished.bindSessions([]session.ActorBinding{{SessionID: "original", ProfileID: "a", Deadline: session.NewDeadlineHandle(epoch.Add(time.Minute))}}, epoch)
	close(finished.finished)
	if _, err := finished.requestForfeit(context.Background(), "a", "original"); !errors.Is(err, session.ErrExpired) {
		t.Fatalf("finished actor error=%v", err)
	}
}

func TestCanonicalActor_CanceledQueuedForfeitNeverClaimsDeadline(t *testing.T) {
	actor := contentActor(t)
	epoch := time.Now()
	handle := session.NewDeadlineHandle(epoch.Add(time.Minute))
	actor.bindSessions([]session.ActorBinding{{SessionID: "original", ProfileID: "a", Deadline: handle}, {SessionID: "other", ProfileID: "b", Deadline: session.NewDeadlineHandle(epoch.Add(time.Minute))}}, epoch)
	ack := make(chan ForfeitAck, 1)
	control := queuedForfeit("a", "original", ack)
	control.state.value.CompareAndSwap(forfeitQueued, forfeitCanceled)
	before, _ := handle.ActiveDeadline()
	actor.handleControl(control)
	if len(actor.pendingForfeits) != 0 {
		t.Fatal("canceled queued control reached actor state")
	}
	if after, _ := handle.ActiveDeadline(); !after.Equal(before) {
		t.Fatal("canceled queued control touched deadline")
	}
	if _, accepted := readForfeitAck(ack); accepted {
		t.Fatal("canceled queued control sent acknowledgement")
	}
}

func TestCanonicalActor_CancelAfterActorClaimReturnsAcknowledgement(t *testing.T) {
	actor := contentActor(t)
	epoch := time.Now()
	handle := session.NewDeadlineHandle(epoch.Add(time.Minute))
	actor.bindSessions([]session.ActorBinding{{SessionID: "original", ProfileID: "a", Deadline: handle}, {SessionID: "other", ProfileID: "b", Deadline: session.NewDeadlineHandle(epoch.Add(time.Minute))}}, epoch)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan struct {
		ack ForfeitAck
		err error
	}, 1)
	go func() {
		ack, err := actor.requestForfeit(ctx, "a", "original")
		result <- struct {
			ack ForfeitAck
			err error
		}{ack, err}
	}()
	var control actorControl
	select {
	case control = <-actor.controls:
	case <-time.After(time.Second):
		t.Fatal("requestForfeit did not enqueue the real control")
	}
	if !actor.claimForfeitControl(control) {
		t.Fatal("actor did not claim queued control")
	}
	cancel()
	select {
	case value := <-result:
		t.Fatalf("request returned before claimed actor decision: %+v", value)
	case <-time.After(50 * time.Millisecond):
	}
	actor.handleClaimedControlAt(control, epoch)
	select {
	case value := <-result:
		if value.err != nil || value.ack != ForfeitAccepted {
			t.Fatalf("claimed request result=%+v", value)
		}
	case <-time.After(time.Second):
		t.Fatal("claimed actor decision did not acknowledge request")
	}
}

func TestCanonicalActorRetainsBoundedAppliedPathEvidence(t *testing.T) {
	actor := contentActor(t)
	actor.state.NowUS = 100_000
	actor.recordPathEvidence(game.MovementEvidence{Complete: true, Segments: []game.AppliedSegment{{PlayerID: "a", FromUS: 75_000, ToUS: 100_000, From: geometry.Point{X: 1}, To: geometry.Point{X: 2}}}})
	path, complete := actor.pathFor("a")
	if !complete || len(path) != 1 || path[0].FromUS != 75_000 || path[0].ToX != 2 {
		t.Fatalf("path=%+v complete=%t", path, complete)
	}
	actor.recordPathEvidence(game.MovementEvidence{Complete: false})
	if _, complete := actor.pathFor("a"); complete {
		t.Fatal("truncated world evidence was reported complete")
	}
	actor.state.NowUS += pathEvidenceRetentionUS + 1
	actor.recordPathEvidence(game.MovementEvidence{Complete: true})
	if path, complete := actor.pathFor("a"); !complete || len(path) != 0 {
		t.Fatalf("expired path=%+v complete=%t", path, complete)
	}
}

func participantCause(actor *Owner, profileID string) round.EliminationCause {
	for _, participant := range actor.state.Round.Participants {
		if participant.ID == profileID {
			return participant.EliminationCause
		}
	}
	return ""
}

func queuedForfeit(profileID, sessionID string, ack chan ForfeitAck) actorControl {
	state := &forfeitRequestState{}
	state.value.Store(forfeitQueued)
	return actorControl{profileID: profileID, sessionID: sessionID, forfeit: ack, state: state}
}
