package room

import (
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
)

func TestRoomPreparationTimingContract(t *testing.T) {
	if autoReadyDelay != 19_500*time.Millisecond {
		t.Fatalf("auto ready delay=%s, want 19.5s", autoReadyDelay)
	}
	if gatherSmall != 2_450*time.Millisecond {
		t.Fatalf("small-group gather delay=%s, want 2.45s", gatherSmall)
	}
	if gatherFull != 625*time.Millisecond {
		t.Fatalf("full-group gather delay=%s, want .625s", gatherFull)
	}
	if previewDelay != 3*time.Second {
		t.Fatalf("preview delay=%s, want 3s", previewDelay)
	}
}

func TestRoomTimerStopsWhenAppCloses(t *testing.T) {
	app := &Coordinator{done: make(chan struct{})}
	finished := make(chan bool, 1)
	go func() { finished <- app.waitAttemptTimer(time.Hour) }()
	close(app.done)
	select {
	case fired := <-finished:
		if fired {
			t.Fatal("closed app timer fired")
		}
	case <-time.After(time.Second):
		t.Fatal("timer did not stop when app closed")
	}
}

func TestRoomTimerCallbackAfterCloseDoesNotEnterRoomLifecycle(t *testing.T) {
	app := &Coordinator{done: make(chan struct{}), attempts: map[string]*roomAttempt{
		"room": {roomID: "room", revision: 1, phase: "lobby", ready: map[string]readyParticipant{}},
	}}
	timerFired := make(chan struct{})
	releaseCallback := make(chan struct{})
	app.mu.Lock()
	app.startLifecycleLocked(func() {
		if !app.waitAttemptTimer(0) {
			return
		}
		close(timerFired)
		<-releaseCallback
		// A timer may win its select immediately before Close closes done. The
		// callback must still observe stopping under a.mu and return before it
		// touches the room registry or can publish a pending actor.
		app.autoReady("room", "profile", 1)
	})
	app.mu.Unlock()
	select {
	case <-timerFired:
	case <-time.After(time.Second):
		t.Fatal("timer callback did not reach the close race")
	}
	app.mu.Lock()
	app.stopping = true
	close(app.done)
	app.mu.Unlock()
	close(releaseCallback)
	joined := make(chan struct{})
	go func() {
		app.workers.Wait()
		close(joined)
	}()
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("room lifecycle worker did not join")
	}
}

func TestRoomLifecyclePostCloseGuardsPreventCountdownAndPublication(t *testing.T) {
	countdown := &Coordinator{done: make(chan struct{}), stopping: true, attempts: map[string]*roomAttempt{
		"room": {roomID: "room", revision: 1, phase: "gathering", ready: map[string]readyParticipant{}},
	}}
	// Without the terminal guards both methods would continue to rooms.Current
	// and other runtime dependencies after shutdown. The nil registry makes
	// this a control-sensitive proof rather than a no-op map lookup.
	countdown.beginCountdown("room", 1)
	publish := &Coordinator{done: make(chan struct{}), stopping: true, attempts: map[string]*roomAttempt{
		"room": {roomID: "room", revision: 1, phase: "countdown", ready: map[string]readyParticipant{}},
	}}
	publish.commitStart("room", 1, game.World{}, nil)
}

func TestRoomLifecyclePostCloseGuardsPreventTerminalCallbacks(t *testing.T) {
	actor := match.NewOwner(game.World{}, nil, ownership.StaticView(ownership.ReadyState{Ready: true}))
	go actor.Run()
	actor.Stop()
	app := &Coordinator{done: make(chan struct{}), stopping: true, attempts: map[string]*roomAttempt{
		"room": {roomID: "room", matchID: "match", actor: actor},
	}}
	// The nil room registry makes both guards control-sensitive. Without the
	// early returns these terminal callbacks would mutate cleanup state after
	// Close and dereference runtime dependencies.
	app.handleRoomActor(actor, "room", "match", nil)
	if _, cleaned := app.cleanupRoomTerminalLocked("room", "match", "finished"); cleaned {
		t.Fatal("post-close terminal cleanup was admitted")
	}
}
